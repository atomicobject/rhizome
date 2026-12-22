package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	"github.com/atomicobject/rhizome/pkg/vault/identity"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestPublicGraphQLRejectsUnpublishedSchema(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	before := postGraphQL(t, srv, map[string]any{"query": `{ plan(first: 2) { path } }`})
	require.Equal(t, http.StatusOK, before.status, string(before.body))
	require.Contains(t, string(before.body), "specs/100-demo/plan.md")

	renameQueryFixturePlan(t, fixture)
	const query = `{ updatedPlan(first: 2) { path } }`
	payload := map[string]any{"query": query}
	pendingCtx, cancel := context.WithTimeout(t.Context(), 2*exactNoteAvailabilityPollInterval)
	defer cancel()
	req := newApplicationRequest(http.MethodPost, "/api/v1/graphql", strings.NewReader(`{"query":"`+query+`"}`)).WithContext(pendingCtx)
	req.Header.Set("Content-Type", "application/json")
	pending := httptest.NewRecorder()
	srv.Handler().ServeHTTP(pending, req)
	require.Equal(t, http.StatusServiceUnavailable, pending.Code, pending.Body.String())
	require.Contains(t, pending.Body.String(), PublicErrorIndexInitializing)

	raw := postGraphQL(t, srv, map[string]any{"query": planQuery})
	require.Equal(t, http.StatusOK, raw.status, string(raw.body))
	require.Contains(t, string(raw.body), "specs/100-demo/plan.md")

	_, err := ontologytest.Publish(t.Context(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)
	after := postGraphQL(t, srv, payload)
	require.Equal(t, http.StatusOK, after.status, string(after.body))
	require.NotContains(t, after.decoded, "errors")
	require.Contains(t, string(after.body), "specs/100-demo/plan.md")
	repeated := postGraphQL(t, srv, payload)
	require.Equal(t, after.body, repeated.body)
	require.EqualValues(t, 1, srv.reads.Metrics().Queries[readQueryHash("graphql", query, "")].Hits)
}

func TestPublicGraphQLStopsWaitingForNewerIndex(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	renameQueryFixturePlan(t, fixture)
	written := make(chan error, 1)
	time.AfterFunc(exactNoteAvailabilityPollInterval, func() {
		_, err := fixture.intelStore.DB().Exec("UPDATE ontology_schema_state SET materialization_version = materialization_version + 1")
		written <- err
	})
	started := time.Now()
	reply := postGraphQL(t, srv, map[string]any{"query": `{ updatedPlan(first: 2) { path } }`})
	require.NoError(t, <-written)
	require.Equal(t, http.StatusServiceUnavailable, reply.status, string(reply.body))
	require.Less(t, time.Since(started), queryPublicationWait/2)
}

func TestPublicGraphQLRejectsSchemaReplacedWhileWaiting(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	setReady := func(ready int) error {
		_, err := fixture.intelStore.DB().Exec("UPDATE ontology_schema_state SET ready = ?", ready)
		return err
	}
	require.NoError(t, setReady(0))
	written := make(chan error, 1)
	time.AfterFunc(exactNoteAvailabilityPollInterval/2, func() {
		err := errors.New("the fixture schema was not written")
		defer func() { written <- err }()
		renameQueryFixturePlan(t, fixture)
		err = setReady(1)
	})
	reply := postGraphQL(t, srv, map[string]any{"query": `{ plan(first: 2) { path } }`})
	require.NoError(t, <-written)
	require.Equal(t, http.StatusServiceUnavailable, reply.status, string(reply.body))
}

// A selected-note read can wait for its note after the schema was admitted once.
func TestSchemaAdmissionRejectsPublishedSchemaReplacedOnDisk(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	defs, err := srv.ontologyDefinitions()
	require.NoError(t, err)
	require.NoError(t, srv.awaitPublishedQuerySchema(t.Context(), fixture.intelStore, defs.schema))
	renameQueryFixturePlan(t, fixture)
	require.ErrorIs(t, srv.awaitPublishedQuerySchema(t.Context(), fixture.intelStore, defs.schema), errIndexInitializing)
}

func TestPublicGraphQLWaitsForPendingSchemaPublication(t *testing.T) {
	for name, query := range map[string]string{
		"typed root":    `{ updatedPlan(first: 2) { path } }`,
		"selected note": `{ node(ref: "specs/100-demo/plan.md") { ... on UpdatedPlan { path } } }`,
	} {
		t.Run(name, func(t *testing.T) {
			srv, fixture := newGraphQLReadCacheServer(t)
			renameQueryFixturePlan(t, fixture)
			published := make(chan error, 1)
			time.AfterFunc(exactNoteAvailabilityPollInterval, func() {
				_, err := ontologytest.Publish(t.Context(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
				published <- err
			})
			reply := postGraphQL(t, srv, map[string]any{"query": query})
			require.NoError(t, <-published)
			require.Equal(t, http.StatusOK, reply.status, string(reply.body))
			require.NotContains(t, reply.decoded, "errors")
			require.Contains(t, string(reply.body), "specs/100-demo/plan.md")
		})
	}
}

func TestPublicGraphQLServesIndexAcrossLabelEdit(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	query := map[string]any{"query": `{ plan(first: 2) { path } }`}
	before := postGraphQL(t, srv, query)
	require.Equal(t, http.StatusOK, before.status, string(before.body))

	labelQueryFixturePlan(t, fixture)

	start := time.Now()
	after := postGraphQL(t, srv, query)
	require.Equal(t, http.StatusOK, after.status, string(after.body))
	require.Contains(t, string(after.body), "specs/100-demo/plan.md")
	require.Less(t, time.Since(start), queryPublicationWait, "a label edit needs no publication")
	defs, err := srv.ontologyDefinitions()
	require.NoError(t, err)
	require.Equal(t, "Roadmap", defs.schema.Types["Plan"].Label)
	require.NotEqual(t, replyGeneration(t, before), replyGeneration(t, after), "open pages must refetch the new label")
}

func TestPublicGraphQLResolvesCurrentUserAcrossLabelEdit(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	_, err := identity.WriteCurrentUser(fixture.root, "specs/100-demo/plan.md")
	require.NoError(t, err)
	setReady := func(ready int) error {
		_, err := fixture.intelStore.DB().Exec("UPDATE ontology_schema_state SET ready = ?", ready)
		return err
	}
	require.NoError(t, setReady(0))
	written := make(chan error, 1)
	time.AfterFunc(exactNoteAvailabilityPollInterval/2, func() {
		err := errors.New("the fixture schema was not written")
		defer func() { written <- err }()
		labelQueryFixturePlan(t, fixture)
		err = setReady(1)
	})
	reply := postGraphQL(t, srv, map[string]any{"query": `{ ontology { currentUser { path } } }`})
	require.NoError(t, <-written)
	require.Equal(t, http.StatusOK, reply.status, string(reply.body))
	require.NotContains(t, string(reply.body), "executable schema")
	require.Contains(t, string(reply.body), "specs/100-demo/plan.md")
}

func TestPreparedGraphQLRejectsSchemaChangedBeforeAdmission(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	defs, err := srv.ontologyDefinitions()
	require.NoError(t, err)
	prepared, errs := ontologyquery.Prepare(defs.exec, `{ plan(first: 2) { path } }`)
	require.Empty(t, errs)

	renameQueryFixturePlan(t, fixture)
	_, err = ontologytest.Publish(t.Context(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)
	_, err = srv.ontologyQueryDepsForPrepared(t.Context(), defs, prepared)
	require.ErrorIs(t, err, errIndexInitializing)
}

func TestPublicGraphQLRejectsSchemaChangedDuringSelectedPathPolling(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	path := "specs/100-demo/late.md"
	require.NoError(t, os.WriteFile(filepath.Join(fixture.root, path), []byte("# Late\n"), 0o644))
	var change sync.Once
	srv.noteReader = schemaChangeReadObserver{
		NoteReader: &obsidian.Note{},
		beforeStat: func() {
			change.Do(func() {
				renameQueryFixturePlan(t, fixture)
				_, err := ontologytest.Publish(t.Context(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
				require.NoError(t, err)
			})
		},
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	req := newApplicationRequest(http.MethodPost, "/api/v1/graphql", strings.NewReader(`{"query":"{ node(ref: \"specs/100-demo/late.md\") { __typename path } }"}`)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	srv.Handler().ServeHTTP(res, req)
	require.NoError(t, ctx.Err(), "a schema mismatch must fail before the selected-path deadline")
	require.Equal(t, http.StatusServiceUnavailable, res.Code, res.Body.String())
	require.Contains(t, res.Body.String(), PublicErrorIndexInitializing)

	after := postGraphQL(t, srv, map[string]any{"query": `{ node(ref: "specs/100-demo/late.md") { __typename path } }`})
	require.Equal(t, http.StatusOK, after.status, string(after.body))
	require.NotContains(t, after.decoded, "errors")
	require.Contains(t, string(after.body), path)
}

func labelQueryFixturePlan(t *testing.T, fixture fixtureVault) {
	t.Helper()
	path := filepath.Join(fixture.root, ".rhizome/ontology/schema.graphql")
	sdl, err := os.ReadFile(path)
	require.NoError(t, err)
	labelled := strings.Replace(string(sdl), "type Plan\n", "type Plan @display(singular: \"Roadmap\")\n", 1)
	require.NotEqual(t, string(sdl), labelled)
	require.NoError(t, os.WriteFile(path, []byte(labelled), 0o644))
}

func renameQueryFixturePlan(t *testing.T, fixture fixtureVault) {
	t.Helper()
	path := filepath.Join(fixture.root, ".rhizome/ontology/schema.graphql")
	schema, err := os.ReadFile(path)
	require.NoError(t, err)
	updated := strings.NewReplacer("type Plan\n", "type UpdatedPlan\n", "[Plan!]", "[UpdatedPlan!]", "plan: Plan!", "plan: UpdatedPlan!").Replace(string(schema))
	require.NotEqual(t, string(schema), updated)
	require.NoError(t, os.WriteFile(path, []byte(updated), 0o644))
}

type schemaChangeReadObserver struct {
	obsidian.NoteReader
	beforeStat func()
}

func (r schemaChangeReadObserver) GetModTime(vault obsidian.VaultDefinition, path string) (time.Time, error) {
	r.beforeStat()
	return r.NoteReader.GetModTime(vault, path)
}
