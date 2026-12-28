package web

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	appviews "github.com/atomicobject/rhizome/pkg/app/views"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	embedsqlite "github.com/atomicobject/rhizome/pkg/embeddings/sqlite"
	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
)

func replyData(t *testing.T, reply graphQLReply) map[string]any {
	t.Helper()
	require.Equal(t, http.StatusOK, reply.status, string(reply.body))
	data, _ := reply.decoded["data"].(map[string]any)
	require.NotNil(t, data, string(reply.body))
	return data
}

// The witness stats the note a ref resolves to, not the ref's text, so
// deleting the resolved note misses at once, before the watcher's write
// moves the generation (SPEC-0136 R4).
func TestGraphQLReadCacheWitnessesTheNoteARefResolvesTo(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	const query = `query { node(ref: "plan") { path title resolvedType } }`
	hash := readQueryHash("graphql", query, "")
	payload := map[string]any{"query": query}

	first := replyData(t, postGraphQL(t, srv, payload))
	node, _ := first["node"].(map[string]any)
	require.Equal(t, "specs/100-demo/plan.md", node["path"], "a basename ref resolves to the canonical note")
	replyData(t, postGraphQL(t, srv, payload))
	require.EqualValues(t, 1, srv.reads.Metrics().Queries[hash].Hits)

	generation := srv.IndexGeneration(t.Context())
	require.NoError(t, os.Remove(filepath.Join(fixture.root, "specs", "100-demo", "plan.md")))
	require.Equal(t, generation, srv.IndexGeneration(t.Context()), "no watcher runs, so the generation has not moved")
	after := replyData(t, postGraphQL(t, srv, payload))
	require.Nil(t, after["node"], "the deleted note is not served from the cache")
	require.EqualValues(t, 2, srv.reads.Metrics().Queries[hash].Executions)
}

// A field read from note files bypasses the cache at any depth; a selection
// of index fields is cached and stays equal to a fresh read after the files
// change on disk (SPEC-0136 R4).
func TestGraphQLReadCacheBypassesFieldsReadFromNoteFiles(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	planFile := filepath.Join(fixture.root, "specs", "100-demo", "plan.md")
	for _, query := range []string{
		`query { plan(first: 10) { path content } }`,
		`query { plan(first: 10) { path implementationPhases { content } } }`,
		`query { plan(first: 10) { path implementationPhases { level } } }`,
		`query { plan(first: 10) { path implementationPhases { children { title } } } }`,
		`query { node(ref: "specs/100-demo/spec.md") { ... on Spec { plans { path workspace { version } } } } }`,
		`query { notes(find: "plan", first: 5) { nodes { path locator { ref { notePath } } } } }`,
	} {
		for range 2 {
			replyData(t, postGraphQL(t, srv, map[string]any{"query": query}))
		}
		stats := srv.reads.Metrics().Queries[readQueryHash("graphql", query, "")]
		require.EqualValues(t, 2, stats.Bypasses, query)
		require.Zero(t, stats.Hits, query)
	}

	contentQuery := map[string]any{"query": `query { plan(first: 10) { path content } }`}
	data, err := os.ReadFile(planFile)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(planFile, append(data, []byte("\nEdited on disk.\n")...), 0o644))
	plans, _ := replyData(t, postGraphQL(t, srv, contentQuery))["plan"].([]any)
	require.Len(t, plans, 1)
	require.Contains(t, plans[0].(map[string]any)["content"], "Edited on disk.")

	// Every hit is re-executed and compared: fields classified as index
	// fields must not change when only the files do.
	srv.reads.verifyRate = 1
	indexQuery := map[string]any{"query": `query {
	  plan(first: 10) { __typename path title summary frontmatter tags updatedAt issueCount ref { notePath kind } spec { path title summary } }
	  nodes(refs: ["specs/100-demo/spec.md"]) { items { requestedRef node { path title nodeKind } } pageInfo { returnedCount truncated } }
	  resolve(ref: "spec") { found path title resolvedType ref { notePath } }
	}`}
	before := postGraphQL(t, srv, indexQuery)
	replyData(t, before)
	require.NoError(t, os.WriteFile(planFile, []byte("---\nsummary: Changed only on disk\nspec: specs/100-demo/spec.md\n---\n# Renamed on disk\n"), 0o644))
	hit := postGraphQL(t, srv, indexQuery)
	require.Equal(t, before.body, hit.body)
	// Close waits for the verification and flushes its statistics window.
	var flushed ReadCacheMetrics
	srv.reads.record = func(metrics ReadCacheMetrics) { flushed = metrics }
	srv.reads.Close()
	stats := flushed.Queries[readQueryHash("graphql", indexQuery["query"].(string), "")]
	require.EqualValues(t, 1, stats.Hits, "%+v", stats)
	require.Zero(t, stats.Mismatches, "an index field read the changed file")
}

// A note type's ambient @neighbors and note-typed @reverse lists resolve from
// the index's edges, so they are cached, and a read cached before the linking
// notes change on disk equals a fresh one until the watcher's write moves the
// generation (SPEC-0136 R4).
func TestGraphQLReadCacheCachesNoteRelationsTheIndexHolds(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	schemaFile := filepath.Join(fixture.root, ".rhizome", "ontology", "schema.graphql")
	schema, err := os.ReadFile(schemaFile)
	require.NoError(t, err)
	declared := strings.Replace(string(schema), "  validation: Section @contains(level: H2, heading: \"Validation\", required: true)\n",
		"  validation: Section @contains(level: H2, heading: \"Validation\", required: true)\n  taskLists: [Tasks!] @reverse(field: \"plan\")\n", 1)
	declared = strings.Replace(declared, "  stories: StoriesSection @contains(level: H2, heading: \"Stories\")\n",
		"  stories: StoriesSection @contains(level: H2, heading: \"Stories\")\n  linkedPlans: [Plan!] @neighbors(direction: OUTBOUND, type: \"Plan\")\n  linkingPlans: [Plan!] @neighbors(direction: INBOUND, type: \"Plan\")\n", 1)
	require.NotEqual(t, string(schema), declared)
	require.NoError(t, os.WriteFile(schemaFile, []byte(declared), 0o644))
	_, err = ontologytest.Publish(t.Context(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)

	query := `query {
	  plan(first: 10) { path taskLists { path summary } }
	  spec(first: 10) { path linkedPlans { path title } linkingPlans { path } }
	}`
	hash := readQueryHash("graphql", query, "")
	payload := map[string]any{"query": query}
	first := postGraphQL(t, srv, payload)
	data := replyData(t, first)
	spec := data["spec"].([]any)[0].(map[string]any)
	require.NotEmpty(t, spec["linkedPlans"], string(first.body))
	require.NotEmpty(t, spec["linkingPlans"], string(first.body))
	require.NotEmpty(t, data["plan"].([]any)[0].(map[string]any)["taskLists"], string(first.body))

	// Every hit is re-executed and compared after the links leave the files.
	srv.reads.verifyRate = 1
	for _, note := range []string{"spec.md", "plan.md"} {
		require.NoError(t, os.WriteFile(filepath.Join(fixture.root, "specs", "100-demo", note), []byte("---\nsummary: No links now\n---\n# Unlinked\n"), 0o644))
	}
	require.NoError(t, os.WriteFile(filepath.Join(fixture.root, "specs", "100-demo", "tasks.md"), []byte("---\nsummary: No plan now\n---\n# Tasks\n"), 0o644))
	hit := postGraphQL(t, srv, payload)
	require.Equal(t, first.body, hit.body)
	var flushed ReadCacheMetrics
	srv.reads.record = func(metrics ReadCacheMetrics) { flushed = metrics }
	srv.reads.Close()
	stats := flushed.Queries[hash]
	require.EqualValues(t, 1, stats.Hits, "%+v", stats)
	require.Zero(t, stats.Bypasses, "%+v", stats)
	require.Zero(t, stats.Mismatches, "a relation classified as indexed read the changed files")
}

func TestGraphQLReadCacheRefreshesBacklinksWhenOnlyTheSourceChanges(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	const query = `{ note(path: "specs/100-demo/plan.md") {
		backlinked(type: "Tasks") { path }
		connected(type: "Tasks") { path }
	} }`
	payload := map[string]any{"query": query}
	first := postGraphQL(t, srv, payload)
	note := replyData(t, first)["note"].(map[string]any)
	tasks := []any{map[string]any{"path": "specs/100-demo/tasks.md"}}
	require.Equal(t, tasks, note["backlinked"])
	require.Equal(t, tasks, note["connected"])
	require.Equal(t, first.body, postGraphQL(t, srv, payload).body)
	hash := readQueryHash("graphql", query, "")
	require.EqualValues(t, 1, srv.reads.Metrics().Queries[hash].Hits)

	path := filepath.Join(fixture.root, "specs", "100-demo", "tasks.md")
	require.NoError(t, os.WriteFile(path, []byte("---\nsummary: No plan\n---\n# Tasks\n"), 0o644))
	_, err := ontologytest.Publish(t.Context(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)
	after := postGraphQL(t, srv, payload)
	require.NotEqual(t, replyGeneration(t, first), replyGeneration(t, after))
	require.Equal(t, map[string]any{"backlinked": []any{}, "connected": []any{}}, replyData(t, after)["note"])
}

// A note node resolves the built-in content field even when its type declares
// one, so the classifier follows that precedence and never caches a body read
// from disk as an indexed field.
func TestGraphQLReadCacheFollowsBuiltinPrecedenceOverAuthoredFields(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	schemaFile := filepath.Join(fixture.root, ".rhizome", "ontology", "schema.graphql")
	schema, err := os.ReadFile(schemaFile)
	require.NoError(t, err)
	declared := strings.Replace(string(schema), "type Plan\n  @node(paths: [\"specs/*/plan.md\"], label: \"Plan\", keyField: \"summary\") {\n", "type Plan\n  @node(paths: [\"specs/*/plan.md\"], label: \"Plan\", keyField: \"summary\") {\n  content: String @field\n", 1)
	require.NotEqual(t, string(schema), declared)
	require.NoError(t, os.WriteFile(schemaFile, []byte(declared), 0o644))
	_, err = ontologytest.Publish(t.Context(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)

	query := map[string]any{"query": `query { plan(first: 10) { path content } }`}
	plans, _ := replyData(t, postGraphQL(t, srv, query))["plan"].([]any)
	require.Len(t, plans, 1)
	require.NotContains(t, plans[0].(map[string]any)["content"], "Edited on disk.")

	planFile := filepath.Join(fixture.root, "specs", "100-demo", "plan.md")
	data, err := os.ReadFile(planFile)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(planFile, append(data, []byte("\nEdited on disk.\n")...), 0o644))
	plans, _ = replyData(t, postGraphQL(t, srv, query))["plan"].([]any)
	require.Len(t, plans, 1)
	require.Contains(t, plans[0].(map[string]any)["content"], "Edited on disk.", "the built-in body is read fresh")
	require.Zero(t, srv.reads.Metrics().Queries[readQueryHash("graphql", query["query"].(string), "")].Hits)
}

// A note reached through an authored interface that is not a note interface
// still resolves its built-in fields first, so the read is never cached.
func TestGraphQLReadCacheTreatsAbstractParentsAsPossibleNotes(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	schemaFile := filepath.Join(fixture.root, ".rhizome", "ontology", "schema.graphql")
	schema, err := os.ReadFile(schemaFile)
	require.NoError(t, err)
	declared := strings.Replace(string(schema), "type Plan\n  @node(", "interface Trackable { content: String @field }\n\ntype Plan implements Trackable\n  @node(", 1)
	declared = strings.Replace(declared, "keyField: \"summary\") {\n", "keyField: \"summary\") {\n  content: String @field\n", 1)
	require.NotEqual(t, string(schema), declared)
	require.NoError(t, os.WriteFile(schemaFile, []byte(declared), 0o644))
	_, err = ontologytest.Publish(t.Context(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)

	query := map[string]any{"query": `query { plan(first: 10) { path ... on Trackable { content } } }`}
	plans, _ := replyData(t, postGraphQL(t, srv, query))["plan"].([]any)
	require.Len(t, plans, 1)
	planFile := filepath.Join(fixture.root, "specs", "100-demo", "plan.md")
	data, err := os.ReadFile(planFile)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(planFile, append(data, []byte("\nEdited through an interface.\n")...), 0o644))
	plans, _ = replyData(t, postGraphQL(t, srv, query))["plan"].([]any)
	require.Len(t, plans, 1)
	require.Contains(t, plans[0].(map[string]any)["content"], "Edited through an interface.")
	require.Zero(t, srv.reads.Metrics().Queries[readQueryHash("graphql", query["query"].(string), "")].Hits)

	fromIndex := `{ trackable(first: 10) { path title issueCount } }`
	for range 2 {
		replyData(t, postGraphQL(t, srv, map[string]any{"query": fromIndex}))
	}
	require.EqualValues(t, 1, srv.reads.Metrics().Queries[readQueryHash("graphql", fromIndex, "")].Hits, "built-in index fields of an interface are cached")
}

// Every built-in field the node and note roots can reach, short of a field
// read from note files, is classified by type as an index field or a
// note-file field, and every classified field is reachable. A new field fails
// here until someone decides; until then it bypasses, even when an index
// field on another type shares its name.
func TestGraphQLReadCacheClassifiesEveryReachableField(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	schemaFile := filepath.Join(fixture.root, ".rhizome", "ontology", "schema.graphql")
	rawSchema, err := os.ReadFile(schemaFile)
	require.NoError(t, err)
	withRecord := string(rawSchema) + `
type CatalogItem
  @node(locator: EMBEDDED)
  @source(shape: RECORD, paths: ["catalog/*.yaml"], select: "items", key: { field: "code" }, title: ["name"], space: "catalog", logicalKind: "item") {
  code: String! @field(path: "code")
  name: String! @field(path: "name")
}
`
	require.NoError(t, os.WriteFile(schemaFile, []byte(withRecord), 0o644))
	defs, err := srv.ontologyDefinitions()
	require.NoError(t, err)
	schema := defs.exec.Schema
	for key := range graphQLIndexFields {
		require.False(t, graphQLNoteFileFields[key], "%q is classified twice", key)
	}
	require.False(t, graphQLIndexFields[graphQLFieldKey(defs.schema, &ast.Definition{Name: "FutureType"}, "title")], "a name alone classifies nothing")
	seen := map[string]bool{}
	reached := map[string]bool{}
	var visit func(typeName string)
	visit = func(typeName string) {
		if seen[typeName] {
			return
		}
		seen[typeName] = true
		def := schema.Types[typeName]
		if def == nil {
			return
		}
		for _, possible := range schema.PossibleTypes[typeName] {
			visit(possible.Name)
		}
		authoredType := defs.schema.Types[typeName]
		authoredInterface := defs.schema.Interfaces[typeName]
		for _, field := range def.Fields {
			if strings.HasPrefix(field.Name, "__") {
				continue
			}
			builtinFirst := isNoteDefinition(def) && ontologyquery.NoteBuiltinFieldPrecedes(field.Name)
			if !builtinFirst && ((authoredType != nil && authoredType.ByName[field.Name] != nil) || (authoredInterface != nil && authoredInterface.ByName[field.Name] != nil)) {
				// Authored fields follow the query layer's projection rule.
				visit(field.Type.Name())
				continue
			}
			key := graphQLFieldKey(defs.schema, def, field.Name)
			reached[key] = true
			require.True(t, graphQLIndexFields[key] || graphQLNoteFileFields[key], "field %s.%s (%s) must be classified as an index field or a note-file field", typeName, field.Name, key)
			if graphQLIndexFields[key] {
				visit(field.Type.Name())
			}
		}
	}
	for _, root := range schema.Query.Fields {
		if graphQLCoveredRoots[root.Name] && root.Name != "validation" && root.Name != "ontology" || defs.exec.RootTypes[root.Name] != "" {
			visit(root.Type.Name())
		}
	}
	require.True(t, seen["NoteNode"] && seen["Section"] && seen["CatalogItem"] && seen["NodeRefResolution"] && seen["Plan"], "the walk reached note, section, and RECORD types")
	for _, classified := range []map[string]bool{graphQLIndexFields, graphQLNoteFileFields} {
		for key := range classified {
			require.True(t, reached[key], "%s is classified but unreachable", key)
		}
	}
}

// A store write from another process, which this process's write sequence
// cannot see, moves the generation through the store's write counter.
func TestIndexGenerationMovesForAStoreWriteFromAnotherProcess(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	hash := readQueryHash("graphql", planQuery, "")
	replyData(t, postGraphQL(t, srv, map[string]any{"query": planQuery}))
	before := srv.IndexGeneration(t.Context())

	// A second handle has its own pool and write mutex, as another process's
	// store does; only the process-wide sequence is shared, so compare the
	// counter alone.
	other, err := semdb.Open(filepath.Join(fixture.root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = other.Close() })
	require.NoError(t, other.ReplaceGraphDocScores(t.Context(), nil))

	after := srv.IndexGeneration(t.Context())
	require.NotEqual(t, writeCounter(before), writeCounter(after), "the counter witnesses the other handle's write")
	replyData(t, postGraphQL(t, srv, map[string]any{"query": planQuery}))
	require.EqualValues(t, 2, srv.reads.Metrics().Queries[hash].Executions, "the cached read is not served after another process's write")
}

// The embedding stores share the database file but write on their own
// connections; their commits leave the generation alone, so an embedding
// pass does not make pages refetch (SPEC-0136 R4).
func TestIndexGenerationIgnoresEmbeddingCommits(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	ctx := t.Context()
	notes, err := embedsqlite.OpenNotes(ctx, embedsqlite.File(filepath.Join(fixture.root, ".rhizome", "db.sqlite")), embedsqlite.Options{Access: embedsqlite.WriteIndex, Dimensions: 4})
	require.NoError(t, err)
	t.Cleanup(func() { _ = notes.Close() })
	before := srv.IndexGeneration(ctx)

	sequence := semdb.WriteSequence()
	require.NoError(t, notes.UpsertNoteMeta(ctx, embeddings.NoteFileInfo{ID: "note", Title: "Note", Path: "note.md"}))
	require.NoError(t, notes.UpsertNoteChunks(ctx, "note", []embeddings.ChunkInput{embeddings.NewChunkInput(0, "text", "Note", "Heading")}, []embeddings.Embedding{{1, 0, 0, 0}}))
	require.Equal(t, sequence, semdb.WriteSequence(), "the embedding write bypassed this process's stores")
	require.Equal(t, before, srv.IndexGeneration(ctx))
}

func writeCounter(generation string) string {
	writes := strings.Split(generation, ".")[1]
	return writes[strings.Index(writes, "-")+1:]
}

// While a store write is open, a read neither hits nor stores, so no request
// can pair a committed write with the generation from before it.
func TestGraphQLReadCacheIsNotUsedWhileAWriteIsOpen(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	hash := readQueryHash("graphql", planQuery, "")
	replyData(t, postGraphQL(t, srv, map[string]any{"query": planQuery}))
	require.EqualValues(t, 1, srv.reads.Metrics().Entries)

	// Another connection holds the database's write lock, so the store's
	// write starts and then waits inside its transaction.
	locker := openFixtureDB(t, fixture, sqliteutil.TxLockImmediate)
	tx, err := locker.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	written := make(chan error, 1)
	go func() {
		written <- fixture.intelStore.ReplaceGraphDocScores(context.Background(), nil)
	}()
	require.Eventually(t, func() bool { return semdb.WritesOpen(semdb.WriteSequence()) }, 10*time.Second, time.Millisecond)

	replyData(t, postGraphQL(t, srv, map[string]any{"query": planQuery}))
	stats := srv.reads.Metrics()
	require.Zero(t, stats.Queries[hash].Hits, "no hit while a write is open")
	require.EqualValues(t, 1, stats.Queries[hash].Bypasses)
	require.EqualValues(t, 1, stats.Entries, "nothing stored while a write is open")

	require.NoError(t, tx.Rollback())
	require.NoError(t, <-written)
	require.False(t, semdb.WritesOpen(semdb.WriteSequence()))
	replyData(t, postGraphQL(t, srv, map[string]any{"query": planQuery}))
	require.EqualValues(t, 2, srv.reads.Metrics().Queries[hash].Executions, "the write moved the generation")
}

// Cache keys carry the full SHA-256 digest of the request.
func TestReadCacheKeysUseTheFullDigest(t *testing.T) {
	srv, _ := newGraphQLReadCacheServer(t)
	replyData(t, postGraphQL(t, srv, map[string]any{"query": planQuery}))
	srv.reads.mu.Lock()
	defer srv.reads.mu.Unlock()
	require.Len(t, srv.reads.entries, 1)
	for key := range srv.reads.entries {
		digest := key[strings.LastIndexByte(key, '|')+1:]
		require.Len(t, digest, 64, key)
	}
}

func openFixtureDB(t *testing.T, fixture fixtureVault, txLock string) *sql.DB {
	t.Helper()
	db, err := sqliteutil.OpenDSN(sqliteutil.DSNWithOptions(filepath.Join(fixture.root, ".rhizome", "db.sqlite"), sqliteutil.DSNOptions{TxLockMode: txLock}), sqliteutil.Options{MaxOpenConns: 1})
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// S7: Edit-session GraphQL reads that select validation or issueCount must
// still stamp extensions.validationGeneration and Rhizome-Validation-Generation.
func TestEditSessionGraphQLValidationReadCarriesValidationGeneration(t *testing.T) {
	srv, _ := newGraphQLReadCacheServer(t)
	req := newApplicationRequest(http.MethodPost, "/api/v1/edit-sessions", bytes.NewReader([]byte(`{"baseNotes":{}}`)))
	req.Header.Set("Content-Type", "application/json")
	created := httptest.NewRecorder()
	srv.Handler().ServeHTTP(created, req)
	require.Equal(t, http.StatusOK, created.Code, created.Body.String())
	var session map[string]any
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &session))
	sessionID, _ := session["sessionId"].(string)
	require.NotEmpty(t, sessionID)

	reply := postGraphQL(t, srv, map[string]any{
		"query":       `{ plan(first: 5) { path issueCount } }`,
		"editSession": map[string]any{"sessionId": sessionID},
	})
	require.Equal(t, http.StatusOK, reply.status, string(reply.body))
	require.NotEmpty(t, reply.validationGeneration, "edit-session validation read must set Rhizome-Validation-Generation header")

	extensions, _ := reply.decoded["extensions"].(map[string]any)
	require.Equal(t, reply.validationGeneration, extensions["validationGeneration"], "extensions.validationGeneration must match header")
}

// S8: A configured view backed by a query recipe that selects issueCount must
// set Rhizome-Validation-Generation, while non-validation views omit it.
func TestQueryRecipeViewWithIssueCountCarriesValidationGenerationHeader(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	recipeDir := filepath.Join(fixture.root, ".rhizome", "query-recipes")
	viewsDir := filepath.Join(fixture.root, ".rhizome", "views")
	require.NoError(t, os.MkdirAll(recipeDir, 0o755))
	require.NoError(t, os.MkdirAll(viewsDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(recipeDir, "plans-issues.yml"), []byte(`apiVersion: rhizome.query-recipe.v1
id: plans-issues
name: Plans with issues
problem: List plans with validation issue counts.
inputSpec:
  mode: none
query:
  graphQL: |
    query {
      plan(first: 10) {
        path
        title
        issueCount
      }
    }
outputContract:
  rowPath: plan
  empty: No plans.
adaptationGuidance:
  summary: Inspect plan issue counts.
`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(viewsDir, "plans-issues.yml"), []byte(`apiVersion: rhizome.view.v1
id: plans-issues-view
name: Plans With Issues
source:
  kind: query_recipe
  queryRecipe: plans-issues
mount:
  kind: standalone
variants:
  table:
    columns:
      - field: title
`), 0o644))

	postView := func(viewID string) *httptest.ResponseRecorder {
		r := newApplicationRequest(http.MethodPost, "/api/v1/views/"+viewID+"/execute", bytes.NewReader([]byte(`{}`)))
		r.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, r)
		return rec
	}

	rec := postView("plans-issues-view")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NotEmpty(t, rec.Header().Get(ValidationGenerationHeader),
		"query-recipe view selecting issueCount must set Rhizome-Validation-Generation header")

	// Non-validation generated ontology view must omit Rhizome-Validation-Generation.
	plainRec := postView("generated.type.Plan.table")
	require.Equal(t, http.StatusOK, plainRec.Code, plainRec.Body.String())
	require.Empty(t, plainRec.Header().Get(ValidationGenerationHeader),
		"non-validation ontology view must not set Rhizome-Validation-Generation header")

	// S10: A caller at a newer validation generation joining an in-flight
	// validation-dependent view execution must rerun rather than receive the
	// older validation generation header.
	gen, cacheable := srv.indexGeneration(t.Context())
	require.True(t, cacheable)
	req := appviews.ExecuteRequest{}
	encoded, err := json.Marshal(req)
	require.NoError(t, err)
	defs, err := srv.ontologyDefinitions()
	require.NoError(t, err)
	key := readCacheKey(gen, "view", defs.schema.SourceHash, "plans-issues-view", string(encoded), "false")

	// Seed an in-flight entry stamped with an older validation generation V1,
	// run the caller in a goroutine, wait for the join on the test goroutine,
	// and release the flight deterministically.
	flight := &readFlight{done: make(chan struct{})}
	srv.reads.mu.Lock()
	srv.reads.flights[key] = flight
	srv.reads.mu.Unlock()

	callCtx, cancelCall := context.WithCancel(t.Context())
	t.Cleanup(cancelCall)
	type viewResult struct {
		body   []byte
		valGen string
		err    error
	}
	resCh := make(chan viewResult, 1)
	go func() {
		body, respValGen, err := srv.cachedViewExecution(callCtx, gen, true, "plans-issues-view", req)
		resCh <- viewResult{body: body, valGen: respValGen, err: err}
	}()

	waitForJoins(t, srv.reads, readQueryHash("view", "plans-issues-view"), 1)
	flight.body = []byte(`{"stale":true}`)
	flight.meta = "stale-val-gen-v1"
	srv.reads.mu.Lock()
	delete(srv.reads.flights, key)
	srv.reads.mu.Unlock()
	close(flight.done)

	res := <-resCh
	require.NoError(t, res.err)
	require.NotEqual(t, "stale-val-gen-v1", res.valGen, "caller must not receive older joined validation generation")
	require.NotContains(t, string(res.body), `"stale":true`, "caller must rerun to get fresh validation-dependent view data")
}

// A1 / C5: Cross-process validation_state transitions (such as SetValidationError
// moving status from running -> error without incrementing generation or
// published_generation or this process's validationWriteSequence) must move
// ValidationGeneration and invalidate cached `{ validation { status error } }` reads.
func TestCrossProcessValidationErrorInvalidatesCachedValidationRead(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	ctx := t.Context()

	// Seed a running validation_state row directly on a separate DB handle
	// (simulating another OS process writing without moving ValidationWriteSequence).
	extDB := openFixtureDB(t, fixture, sqliteutil.TxLockImmediate)
	_, err := extDB.ExecContext(ctx, `
		INSERT INTO validation_state (id, status, result_json, error, generation, published_generation, started_at, finished_at, duration_ms)
		VALUES (1, 'running', '', '', 7, 0, 100, 0, 0)
		ON CONFLICT(id) DO UPDATE SET status='running', result_json='', error='', generation=7, finished_at=0
	`)
	require.NoError(t, err)

	valQuery := `{ validation { status error } }`
	seqBefore := semdb.ValidationWriteSequence()
	valGenBefore := srv.ValidationGeneration(ctx)

	first := replyData(t, postGraphQL(t, srv, map[string]any{"query": valQuery}))
	firstVal := first["validation"].(map[string]any)
	require.Equal(t, "running", firstVal["status"])

	// External process transitions status to 'error' with an error message,
	// leaving generation=7 and published_generation=0 unchanged.
	_, err = extDB.ExecContext(ctx, `
		UPDATE validation_state SET status = 'error', error = 'external crash', finished_at = 200 WHERE id = 1
	`)
	require.NoError(t, err)
	require.Equal(t, seqBefore, semdb.ValidationWriteSequence(), "external write must not move in-process sequence")

	valGenAfter := srv.ValidationGeneration(ctx)
	require.NotEqual(t, valGenBefore, valGenAfter, "persisted validation revision must change on external error transition")

	second := replyData(t, postGraphQL(t, srv, map[string]any{"query": valQuery}))
	secondVal := second["validation"].(map[string]any)
	require.Equal(t, "error", secondVal["status"])
	require.Equal(t, "external crash", secondVal["error"])
}

// C2: Index-only Markdown section cache admission must still bypass the cache
// when a nested target selection reads note files (e.g. content) or when a
// section/neighbor field is selected under an EmbeddedNode typed root.
func TestSectionReadCacheBypassesNoteFileTargetsAndEmbeddedSectionNeighbors(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	schemaFile := filepath.Join(fixture.root, ".rhizome", "ontology", "schema.graphql")
	baseSchema, err := os.ReadFile(schemaFile)
	require.NoError(t, err)
	extra := string(baseSchema) + `
type RefDoc @node(paths: ["refs/*.md"]) {
  summary: String
}

type RefSection implements Section @node(locator: EMBEDDED) {
  refs: [RefDoc!] @neighbors(direction: OUTBOUND, type: "RefDoc", scope: SUBTREE)
}

type ClaimWithRefs @node(paths: ["claims/*.md"]) {
  refsSection: RefSection @contains(level: H2, heading: "Refs")
}
`
	require.NoError(t, os.WriteFile(schemaFile, []byte(extra), 0o644))
	defs, err := srv.ontologyDefinitions()
	require.NoError(t, err)

	readsNoteFiles := func(q string) bool {
		p, errs := ontologyquery.Prepare(defs.exec, q)
		require.Empty(t, errs)
		rootField := p.Operation.SelectionSet[0].(*ast.Field)
		return selectionReadsNoteFiles(defs.schema, p.Document, rootField.SelectionSet)
	}

	// Indexed section with indexed target fields is cacheable.
	require.False(t, readsNoteFiles(`{ claimWithRefs(first: 5) { path refsSection { title refs { path summary } } } }`))

	// Indexed section whose target selects content MUST bypass cache.
	require.True(t, readsNoteFiles(`{ claimWithRefs(first: 5) { path refsSection { title refs { path content } } } }`),
		"section target selecting content must bypass read cache")

	// EmbeddedNode typed root selecting a section @neighbors field projects from disk and MUST bypass cache.
	require.True(t, readsNoteFiles(`{ refSection(first: 5) { title refs { path } } }`),
		"EmbeddedNode typed root selecting section @neighbors must bypass read cache")
}
