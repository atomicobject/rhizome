package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func newGraphQLReadCacheServer(t *testing.T) (*Server, fixtureVault) {
	t.Helper()
	fixture := prepareOntologyFixtureVault(t)
	runtime := &Runtime{IntelStore: fixture.intelStore}
	runtime.EnableIndexGate()
	runtime.MarkIndexReady()
	srv := newFixtureServer(t, fixture, runtime)
	srv.cfg.NotePathOwned = func(string, *paths.SymlinkCache) bool { return true }
	return srv, fixture
}

type graphQLReply struct {
	status               int
	generation           string
	validationGeneration string
	body                 []byte
	decoded              map[string]any
}

func postGraphQL(t *testing.T, srv *Server, payload map[string]any) graphQLReply {
	t.Helper()
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req := newApplicationRequest(http.MethodPost, "/api/v1/graphql", bytes.NewReader(body)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	srv.Handler().ServeHTTP(res, req)
	reply := graphQLReply{
		status:               res.Code,
		generation:           res.Header().Get(GenerationHeader),
		validationGeneration: res.Header().Get(ValidationGenerationHeader),
		body:                 res.Body.Bytes(),
	}
	_ = json.Unmarshal(reply.body, &reply.decoded)
	return reply
}

func replyGeneration(t *testing.T, reply graphQLReply) string {
	t.Helper()
	extensions, ok := reply.decoded["extensions"].(map[string]any)
	require.True(t, ok, string(reply.body))
	generation, _ := extensions["generation"].(string)
	require.NotEmpty(t, generation)
	require.Equal(t, reply.generation, generation, "header and extensions carry the same generation")
	return generation
}

func replyValidationGeneration(t *testing.T, reply graphQLReply) string {
	t.Helper()
	extensions, ok := reply.decoded["extensions"].(map[string]any)
	require.True(t, ok, string(reply.body))
	generation, _ := extensions["validationGeneration"].(string)
	require.NotEmpty(t, generation)
	require.Equal(t, reply.validationGeneration, generation, "header and extensions carry the same validationGeneration")
	return generation
}

const planQuery = `query { node(ref: "specs/100-demo/plan.md") { path title } }`

func TestGraphQLReadCacheServesARepeatAtOneGenerationAndRereadsAfterAWrite(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	hash := readQueryHash("graphql", planQuery, "")
	payload := map[string]any{"query": planQuery}

	first := postGraphQL(t, srv, payload)
	require.Equal(t, http.StatusOK, first.status, string(first.body))
	require.Empty(t, first.validationGeneration, "non-validation query must not set validation header")
	require.NotContains(t, first.decoded["extensions"], "validationGeneration")
	second := postGraphQL(t, srv, payload)
	require.Equal(t, first.body, second.body)
	require.Equal(t, replyGeneration(t, first), replyGeneration(t, second))
	stats := srv.reads.Metrics().Queries[hash]
	require.EqualValues(t, 1, stats.Executions)
	require.EqualValues(t, 1, stats.Hits)

	// A content write that changes nothing the query reads still moves the generation.
	require.NoError(t, fixture.intelStore.ReplaceGraphDocScores(context.Background(), nil))
	third := postGraphQL(t, srv, payload)
	require.NotEqual(t, replyGeneration(t, first), replyGeneration(t, third))
	require.Equal(t, first.decoded["data"], third.decoded["data"])
	require.EqualValues(t, 2, srv.reads.Metrics().Queries[hash].Executions)
}

// The panel and a page running one query cause one execution (SPEC-0136 US5).
func TestGraphQLReadCacheRunsConcurrentIdenticalReadsOnce(t *testing.T) {
	srv, _ := newGraphQLReadCacheServer(t)
	hash := readQueryHash("graphql", planQuery, "")
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reply := postGraphQL(t, srv, map[string]any{"query": planQuery})
			require.Equal(t, http.StatusOK, reply.status, string(reply.body))
		}()
	}
	wg.Wait()
	require.EqualValues(t, 1, srv.reads.Metrics().Queries[hash].Executions)
}

func TestGraphQLReadCacheBypassesReadsTheGenerationDoesNotCover(t *testing.T) {
	cases := []struct {
		name    string
		payload map[string]any
	}{
		{"currentUser read", map[string]any{"query": `query { ontology { currentUser { title } } }`}},
		{"nextId read", map[string]any{"query": `query { ontology { nextId(type: "Spec") { ids } } }`}},
		// Embedding-only updates write through their own runtime and never move
		// the generation, so these must execute every time.
		{"semantic read after an embedding-only update", map[string]any{"query": `query { notes(semantic: ["demo"]) { nodes { path } } }`}},
		{"search read after an embedding-only update", map[string]any{"query": `query { search(query: ["demo"]) { nodes { path } } }`}},
		{"edit session by ID only", map[string]any{"query": planQuery, "editSession": map[string]any{"id": "session-1"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := newGraphQLReadCacheServer(t)
			query := tc.payload["query"].(string)
			for range 2 {
				postGraphQL(t, srv, tc.payload)
			}
			stats := srv.reads.Metrics()
			require.EqualValues(t, 2, stats.Queries[readQueryHash("graphql", query, "")].Bypasses)
			require.Zero(t, stats.Queries[readQueryHash("graphql", query, "")].Hits)
			require.Zero(t, stats.Entries)
		})
	}
}

// writingNoteReader commits a store write the first time a read consults the
// note source, which is a publish landing while the read executes.
type writingNoteReader struct {
	obsidian.NoteReader
	write func()
	once  sync.Once
	wrote atomic.Bool
}

func (r *writingNoteReader) GetModTime(vault obsidian.VaultDefinition, path string) (time.Time, error) {
	r.once.Do(func() {
		r.write()
		r.wrote.Store(true)
	})
	return r.NoteReader.GetModTime(vault, path)
}

func TestGraphQLReadCacheDoesNotStoreAReadThatAPublishOverlapped(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	reader := &writingNoteReader{NoteReader: &obsidian.Note{}, write: func() {
		require.NoError(t, fixture.intelStore.ReplaceGraphDocScores(context.Background(), nil))
	}}
	srv.noteReader = reader
	hash := readQueryHash("graphql", planQuery, "")

	reply := postGraphQL(t, srv, map[string]any{"query": planQuery})
	require.Equal(t, http.StatusOK, reply.status, string(reply.body))
	require.True(t, reader.wrote.Load(), "the read consulted its source during execution")
	require.Zero(t, srv.reads.Metrics().Entries, "a read whose generation changed is not stored")
	postGraphQL(t, srv, map[string]any{"query": planQuery})
	require.EqualValues(t, 2, srv.reads.Metrics().Queries[hash].Executions)
}

// Every Query root and every `ontology` field must be classified: covered by
// the generation, or bypassed. A new root fails here until someone decides.
func TestGraphQLReadCacheClassifiesEveryQueryRoot(t *testing.T) {
	srv, _ := newGraphQLReadCacheServer(t)
	defs, err := srv.ontologyDefinitions()
	require.NoError(t, err)
	require.NotNil(t, defs.exec)
	schema := defs.exec.Schema
	for _, field := range schema.Query.Fields {
		if field.Name == "__schema" || field.Name == "__type" {
			continue
		}
		covered := graphQLCoveredRoots[field.Name] || defs.exec.RootTypes[field.Name] != ""
		require.True(t, covered != graphQLBypassRoots[field.Name], "root %q must be either covered or bypassed", field.Name)
	}
	runtime := schema.Types["OntologyRuntime"]
	require.NotNil(t, runtime)
	for _, field := range runtime.Fields {
		require.True(t, graphQLCoveredOntologyFields[field.Name] != graphQLCallerDependentFields[field.Name],
			"ontology field %q must be either covered or caller-dependent", field.Name)
	}
}

// RECORD-backed EmbeddedNode types implement Node (not Section) in the GraphQL
// schema. Selecting their index-backed built-in fields must hit the read cache,
// while selecting file-reading fields (like content or workspace) must bypass.
func TestGraphQLReadCacheCachesEmbeddedRecordIndexFieldsAndBypassesFileReads(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	schemaFile := filepath.Join(fixture.root, ".rhizome", "ontology", "schema.graphql")
	existing, err := os.ReadFile(schemaFile)
	require.NoError(t, err)
	recordSDL := `
type KbItem
  @node(locator: EMBEDDED)
  @source(shape: RECORD, paths: ["model/*.yaml"], select: "items", key: {field: "id"}, title: ["name", "$key"], space: "ao-kb", logicalKind: "item") {
  aoId: String @field(path: "id")
  name: String @field(path: "name")
}
`
	require.NoError(t, os.WriteFile(schemaFile, append(existing, []byte(recordSDL)...), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(fixture.root, "model"), 0o755))
	itemsFile := filepath.Join(fixture.root, "model", "items.yaml")
	require.NoError(t, os.WriteFile(itemsFile, []byte("items:\n  - id: comp-1\n    name: Billing API\n"), 0o644))

	require.NoError(t, os.WriteFile(filepath.Join(fixture.root, ".rhizome", "config.yml"), []byte("notes:\n  includes: [\"**/*.md\", \"model/*.yaml\"]\n"), 0o644))
	fixture.vaultDef.Root = fixture.root
	fixture.vaultDef.Path = ""
	fixture.vaultDef.Includes = []string{"**/*.md", "model/*.yaml"}
	srv.cfg.VaultDef = fixture.vaultDef
	_, err = ontologytest.Publish(t.Context(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)

	// File-reading fields on RECORD types must bypass the read cache.
	for _, bypassQuery := range []string{
		`query { kbItem(first: 10) { aoId content } }`,
		`query { kbItem(first: 10) { aoId workspace { version } } }`,
	} {
		for range 2 {
			replyData(t, postGraphQL(t, srv, map[string]any{"query": bypassQuery}))
		}
		stats := srv.reads.Metrics().Queries[readQueryHash("graphql", bypassQuery, "")]
		require.EqualValues(t, 2, stats.Bypasses, bypassQuery)
		require.Zero(t, stats.Hits, bypassQuery)
	}

	// Index-backed built-in + authored fields on RECORD types must be cached and
	// stay identical to a fresh re-execution even if the YAML file changes on disk.
	srv.reads.verifyRate = 1
	indexQuery := `query { kbItem(first: 10) { aoId title notePath path id nodeId nodeKind resolvedType updatedAt issueCount ref { ref notePath } } }`
	hash := readQueryHash("graphql", indexQuery, "")
	payload := map[string]any{"query": indexQuery}

	first := postGraphQL(t, srv, payload)
	data := replyData(t, first)
	items, _ := data["kbItem"].([]any)
	require.Len(t, items, 1, string(first.body))
	item := items[0].(map[string]any)
	require.Equal(t, "comp-1", item["aoId"])
	require.Equal(t, "Billing API", item["title"])
	require.Equal(t, "model/items.yaml", item["notePath"])

	// Modify the YAML file on disk without re-indexing; cached read must match fresh index read.
	require.NoError(t, os.WriteFile(itemsFile, []byte("items:\n  - id: comp-1\n    name: Renamed On Disk\n"), 0o644))
	second := postGraphQL(t, srv, payload)
	require.Equal(t, first.body, second.body)

	// Confirm the bypassed content query reads the fresh YAML from disk.
	freshContent := replyData(t, postGraphQL(t, srv, map[string]any{"query": `query { kbItem(first: 10) { aoId content } }`}))
	freshItems := freshContent["kbItem"].([]any)
	require.Len(t, freshItems, 1)
	require.Contains(t, freshItems[0].(map[string]any)["content"], "Renamed On Disk")

	var flushed ReadCacheMetrics
	srv.reads.record = func(metrics ReadCacheMetrics) { flushed = metrics }
	srv.reads.Close()
	stats := flushed.Queries[hash]
	require.EqualValues(t, 1, stats.Executions, "%+v", stats)
	require.EqualValues(t, 1, stats.Hits, "%+v", stats)
	require.Zero(t, stats.Bypasses, "%+v", stats)
	require.Zero(t, stats.Mismatches, "an index field on EmbeddedNode read the changed YAML file")
}

func TestGraphQLReadCacheDecouplesValidationAndContentQueries(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	ctx := t.Context()

	contentQuery := `query { plan(first: 10) { path title } }`
	validationRootQuery := `query { validation { status generation publishedGeneration issueCount } }`
	issueCountQuery := `query { plan(first: 10) { path title issueCount } }`

	contentHash := readQueryHash("graphql", contentQuery, "")
	valRootHash := readQueryHash("graphql", validationRootQuery, "")
	issueHash := readQueryHash("graphql", issueCountQuery, "")

	// Warm all three queries and verify repeats hit.
	c1 := postGraphQL(t, srv, map[string]any{"query": contentQuery})
	require.Equal(t, http.StatusOK, c1.status, string(c1.body))
	require.Empty(t, c1.validationGeneration)
	require.NotContains(t, c1.decoded["extensions"], "validationGeneration")
	c2 := postGraphQL(t, srv, map[string]any{"query": contentQuery})
	require.Equal(t, c1.body, c2.body)
	require.EqualValues(t, 1, srv.reads.Metrics().Queries[contentHash].Hits)

	v1 := postGraphQL(t, srv, map[string]any{"query": validationRootQuery})
	require.Equal(t, http.StatusOK, v1.status, string(v1.body))
	valGen1 := replyValidationGeneration(t, v1)
	v2 := postGraphQL(t, srv, map[string]any{"query": validationRootQuery})
	require.Equal(t, v1.body, v2.body)
	require.EqualValues(t, 1, srv.reads.Metrics().Queries[valRootHash].Hits)

	i1 := postGraphQL(t, srv, map[string]any{"query": issueCountQuery})
	require.Equal(t, http.StatusOK, i1.status, string(i1.body))
	require.Equal(t, valGen1, replyValidationGeneration(t, i1))
	i2 := postGraphQL(t, srv, map[string]any{"query": issueCountQuery})
	require.Equal(t, i1.body, i2.body)
	require.EqualValues(t, 1, srv.reads.Metrics().Queries[issueHash].Hits)

	// 1) SetValidationRunning moves ValidationGeneration without moving
	// IndexGeneration: contentQuery stays cached, validation queries miss.
	gen, err := fixture.intelStore.SetValidationRunning(ctx)
	require.NoError(t, err)
	c3 := postGraphQL(t, srv, map[string]any{"query": contentQuery})
	require.Equal(t, replyGeneration(t, c1), replyGeneration(t, c3))
	require.EqualValues(t, 1, srv.reads.Metrics().Queries[contentHash].Executions, "SetValidationRunning must not evict content queries")
	require.EqualValues(t, 2, srv.reads.Metrics().Queries[contentHash].Hits)

	v3 := postGraphQL(t, srv, map[string]any{"query": validationRootQuery})
	valGen2 := replyValidationGeneration(t, v3)
	require.NotEqual(t, valGen1, valGen2)
	require.EqualValues(t, 2, srv.reads.Metrics().Queries[valRootHash].Executions)

	i3 := postGraphQL(t, srv, map[string]any{"query": issueCountQuery})
	require.Equal(t, valGen2, replyValidationGeneration(t, i3))
	require.EqualValues(t, 2, srv.reads.Metrics().Queries[issueHash].Executions)

	// 2) Cross-process PublishValidationSnapshot (second store handle) updates
	// published_generation without incrementing generation: validation queries
	// must invalidate and observe the newly published issueCount, while
	// contentQuery stays cached!
	other, err := semdb.Open(filepath.Join(fixture.root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = other.Close() })
	published, err := other.PublishValidationSnapshot(ctx, semdb.ValidationSnapshot{
		VaultIdentity:     "test-vault",
		Generation:        gen,
		Scope:             "vault",
		SelectedChecks:    []string{"ontology"},
		Completion:        semdb.ValidationCompletionComplete,
		IssueCount:        1,
		AffectedFileCount: 1,
		AffectedNoteCount: 1,
		Checks:            []semdb.ValidationCheckSnapshot{{Check: "ontology", Outcome: semdb.ValidationCheckOutcomeCompleted}},
		Diagnostics: []semdb.ValidationDiagnostic{{
			IssueKey:          "plan-issue-1",
			Check:             "ontology",
			Code:              "missing_field",
			Message:           "plan issue",
			PrimaryPath:       "specs/100-demo/plan.md",
			AffectedPaths:     []string{"specs/100-demo/plan.md"},
			AffectedNotePaths: []string{"specs/100-demo/plan.md"},
		}},
	})
	require.NoError(t, err)
	require.True(t, published)

	c4 := postGraphQL(t, srv, map[string]any{"query": contentQuery})
	require.Equal(t, replyGeneration(t, c1), replyGeneration(t, c4))
	require.EqualValues(t, 1, srv.reads.Metrics().Queries[contentHash].Executions, "PublishValidationSnapshot must not evict content queries")
	require.EqualValues(t, 3, srv.reads.Metrics().Queries[contentHash].Hits)

	v4 := postGraphQL(t, srv, map[string]any{"query": validationRootQuery})
	valGen3 := replyValidationGeneration(t, v4)
	require.NotEqual(t, valGen2, valGen3)
	require.EqualValues(t, 3, srv.reads.Metrics().Queries[valRootHash].Executions)
	require.EqualValues(t, 1, replyData(t, v4)["validation"].(map[string]any)["issueCount"])

	i4 := postGraphQL(t, srv, map[string]any{"query": issueCountQuery})
	require.Equal(t, valGen3, replyValidationGeneration(t, i4))
	require.EqualValues(t, 3, srv.reads.Metrics().Queries[issueHash].Executions)
	plans := replyData(t, i4)["plan"].([]any)
	require.Len(t, plans, 1)
	require.EqualValues(t, 1, plans[0].(map[string]any)["issueCount"])

	// 3) MarkPublishedValidationStale invalidates validation queries, not contentQuery.
	_, err = fixture.intelStore.MarkPublishedValidationStale(ctx, "stale")
	require.NoError(t, err)
	c5 := postGraphQL(t, srv, map[string]any{"query": contentQuery})
	require.Equal(t, replyGeneration(t, c1), replyGeneration(t, c5))
	require.EqualValues(t, 1, srv.reads.Metrics().Queries[contentHash].Executions)
	require.EqualValues(t, 4, srv.reads.Metrics().Queries[contentHash].Hits)

	v5 := postGraphQL(t, srv, map[string]any{"query": validationRootQuery})
	require.NotEqual(t, valGen3, replyValidationGeneration(t, v5))
	require.EqualValues(t, 4, srv.reads.Metrics().Queries[valRootHash].Executions)

	i5 := postGraphQL(t, srv, map[string]any{"query": issueCountQuery})
	require.NotEqual(t, valGen3, replyValidationGeneration(t, i5))
	require.EqualValues(t, 4, srv.reads.Metrics().Queries[issueHash].Executions)

	// 4) An open validation write bypasses validation queries without bypassing
	// non-validation content queries!
	locker := openFixtureDB(t, fixture, sqliteutil.TxLockImmediate)
	tx, err := locker.BeginTx(ctx, nil)
	require.NoError(t, err)
	valDone := make(chan error, 1)
	go func() {
		_, err := fixture.intelStore.SetValidationRunning(context.Background())
		valDone <- err
	}()
	require.Eventually(t, func() bool { return semdb.ValidationWritesOpen(semdb.ValidationWriteSequence()) }, 10*time.Second, time.Millisecond)
	require.False(t, semdb.WritesOpen(semdb.WriteSequence()), "open validation write must not mark content writes open")

	c6 := postGraphQL(t, srv, map[string]any{"query": contentQuery})
	require.Equal(t, http.StatusOK, c6.status)
	require.EqualValues(t, 5, srv.reads.Metrics().Queries[contentHash].Hits, "content query still hits cache during open validation write")
	require.Zero(t, srv.reads.Metrics().Queries[contentHash].Bypasses)

	v6 := postGraphQL(t, srv, map[string]any{"query": validationRootQuery})
	require.Equal(t, http.StatusOK, v6.status)
	require.EqualValues(t, 1, srv.reads.Metrics().Queries[valRootHash].Bypasses, "validation query bypasses cache during open validation write")

	require.NoError(t, tx.Rollback())
	require.NoError(t, <-valDone)
	require.False(t, semdb.ValidationWritesOpen(semdb.ValidationWriteSequence()))
}

func TestGraphQLReadCacheCachesRecordAndIndexBackedSectionQueries(t *testing.T) {
	fx := buildWebScaleBenchFixture(t, 5)
	srv := fx.server

	// RECORD embedded-node root query hits the server read cache.
	recordQuery := `{ modelEntity(first: 5000) { id path title name tier updatedAt } }`
	recordHash := readQueryHash("graphql", recordQuery, "")
	r1 := postGraphQL(t, srv, map[string]any{"query": recordQuery})
	require.Equal(t, http.StatusOK, r1.status, string(r1.body))
	require.NotEmpty(t, replyData(t, r1)["modelEntity"])
	r2 := postGraphQL(t, srv, map[string]any{"query": recordQuery})
	require.Equal(t, r1.body, r2.body)
	require.EqualValues(t, 1, srv.reads.Metrics().Queries[recordHash].Executions)
	require.EqualValues(t, 1, srv.reads.Metrics().Queries[recordHash].Hits)

	// RECORD selecting note-file fields (content / children) still bypasses cache.
	for _, bypassQuery := range []string{
		`{ modelEntity(first: 10) { id content } }`,
		`{ modelEntity(first: 10) { id children { path } } }`,
	} {
		h := readQueryHash("graphql", bypassQuery, "")
		for range 2 {
			replyData(t, postGraphQL(t, srv, map[string]any{"query": bypassQuery}))
		}
		require.EqualValues(t, 2, srv.reads.Metrics().Queries[h].Bypasses, bypassQuery)
		require.Zero(t, srv.reads.Metrics().Queries[h].Hits, bypassQuery)
	}

	// Index-backed Markdown section query with authored scalar and outbound
	// SUBTREE @neighbors hits the server read cache.
	sectionQuery := `{ claimNote(first: 5000) { path title status sourcesSection { title confidence sources { path title } } } }`
	sectionHash := readQueryHash("graphql", sectionQuery, "")
	s1 := postGraphQL(t, srv, map[string]any{"query": sectionQuery})
	require.Equal(t, http.StatusOK, s1.status, string(s1.body))
	require.NotEmpty(t, replyData(t, s1)["claimNote"])
	s2 := postGraphQL(t, srv, map[string]any{"query": sectionQuery})
	require.Equal(t, s1.body, s2.body)
	require.EqualValues(t, 1, srv.reads.Metrics().Queries[sectionHash].Executions)
	require.EqualValues(t, 1, srv.reads.Metrics().Queries[sectionHash].Hits)

	// Section queries selecting content, children, or level still bypass cache.
	for _, bypassQuery := range []string{
		`{ claimNote(first: 10) { path sourcesSection { title content } } }`,
		`{ claimNote(first: 10) { path sourcesSection { title level } } }`,
		`{ claimNote(first: 10) { path sourcesSection { title children { title } } } }`,
	} {
		h := readQueryHash("graphql", bypassQuery, "")
		for range 2 {
			replyData(t, postGraphQL(t, srv, map[string]any{"query": bypassQuery}))
		}
		require.EqualValues(t, 2, srv.reads.Metrics().Queries[h].Bypasses, bypassQuery)
		require.Zero(t, srv.reads.Metrics().Queries[h].Hits, bypassQuery)
	}

	// Inbound SUBTREE @neighbors on a Section still bypasses cache.
	schemaFile := filepath.Join(srv.cfg.VaultPath, ".rhizome", "ontology", "schema.graphql")
	rawSchema, err := os.ReadFile(schemaFile)
	require.NoError(t, err)
	updatedSchema := string(rawSchema) + "\ntype InboundSection implements Section {\n  backRefs: [SourceDoc!] @neighbors(direction: INBOUND, type: \"SourceDoc\", scope: SUBTREE)\n}\n"
	updatedSchema = strings.Replace(updatedSchema, "  sourcesSection: SourcesSection @contains(level: H2, heading: \"Sources\")\n", "  sourcesSection: SourcesSection @contains(level: H2, heading: \"Sources\")\n  inboundSection: InboundSection @contains(level: H2, heading: \"Sources\")\n", 1)
	require.NoError(t, os.WriteFile(schemaFile, []byte(updatedSchema), 0o644))
	_, err = ontologytest.Publish(t.Context(), testkit.NoteMetadataIndexer(t), srv.cfg.VaultDef, &obsidian.Note{}, fx.store)
	require.NoError(t, err)

	inboundQuery := `{ claimNote(first: 10) { path inboundSection { title backRefs { path } } } }`
	inboundHash := readQueryHash("graphql", inboundQuery, "")
	for range 2 {
		replyData(t, postGraphQL(t, srv, map[string]any{"query": inboundQuery}))
	}
	require.EqualValues(t, 2, srv.reads.Metrics().Queries[inboundHash].Bypasses)
	require.Zero(t, srv.reads.Metrics().Queries[inboundHash].Hits)
}

func TestGraphQLReadCacheCachesIndexBackedItemSectionsAndRereadsAfterAnEdit(t *testing.T) {
	fx := buildWebScaleBenchFixture(t, 1)
	srv := fx.server
	schemaFile := filepath.Join(srv.cfg.VaultPath, ".rhizome", "ontology", "schema.graphql")
	rawSchema, err := os.ReadFile(schemaFile)
	require.NoError(t, err)
	updatedSchema := strings.Replace(string(rawSchema), "  confidence: String @field\n}", "  confidence: String @field\n  citations: [Citation!] @contains(shape: LIST_ITEM)\n}", 1) +
		"\ntype Citation implements Section @node(locator: EMBEDDED) {\n  recordedLink: String @field(sourceKind: ITEM_SUMMARY)\n}\n"
	require.Contains(t, updatedSchema, "citations: [Citation!]")
	require.NoError(t, os.WriteFile(schemaFile, []byte(updatedSchema), 0o644))
	claimFile := filepath.Join(srv.cfg.VaultPath, "claims", "claim-0000.md")
	writeClaim := func(bullets string) {
		body := "---\ntype: ClaimNote\nsummary: Claim\n---\n# Claim\n\n## Sources\n\nconfidence:: high\n\n" + bullets
		require.NoError(t, os.WriteFile(claimFile, []byte(body), 0o644))
		_, err := ontologytest.Publish(t.Context(), testkit.NoteMetadataIndexer(t), srv.cfg.VaultDef, &obsidian.Note{}, fx.store)
		require.NoError(t, err)
	}
	citations := func(reply graphQLReply) []any {
		claims := replyData(t, reply)["claimNote"].([]any)
		require.Len(t, claims, 1)
		return claims[0].(map[string]any)["sourcesSection"].(map[string]any)["citations"].([]any)
	}
	writeClaim("- [[source-000]]\n- unresolved [[missing]]\n")

	query := `{ claimNote(first: 10) { path sourcesSection { citations { id recordedLink } } } }`
	hash := readQueryHash("graphql", query, "")
	first := postGraphQL(t, srv, map[string]any{"query": query})
	require.Len(t, citations(first), 2)
	second := postGraphQL(t, srv, map[string]any{"query": query})
	require.Equal(t, first.body, second.body)
	require.EqualValues(t, 1, srv.reads.Metrics().Queries[hash].Executions)
	require.EqualValues(t, 1, srv.reads.Metrics().Queries[hash].Hits)

	writeClaim("- [[source-000]]\n- unresolved [[missing]]\n- added after edit\n")
	third := postGraphQL(t, srv, map[string]any{"query": query})
	require.NotEqual(t, replyGeneration(t, first), replyGeneration(t, third))
	got := citations(third)
	require.Len(t, got, 3)
	require.Equal(t, "added after edit", got[2].(map[string]any)["recordedLink"])
	require.EqualValues(t, 2, srv.reads.Metrics().Queries[hash].Executions)

	// Item content, and item titles (the catalog stores the file stem for an
	// empty item), still read the note file and bypass the cache.
	for _, bypass := range []string{
		`{ claimNote(first: 10) { path sourcesSection { citations { id content } } } }`,
		`{ claimNote(first: 10) { path sourcesSection { citations { title } } } }`,
	} {
		bypassHash := readQueryHash("graphql", bypass, "")
		for range 2 {
			replyData(t, postGraphQL(t, srv, map[string]any{"query": bypass}))
		}
		require.EqualValues(t, 2, srv.reads.Metrics().Queries[bypassHash].Bypasses, bypass)
	}
}
