package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/atomicobject/rhizome/pkg/app/indexwriter"
	"github.com/atomicobject/rhizome/pkg/fileio"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// readPlans is valid before and after moveQueryFixturePlan, which changes
	// the note that answers it.
	readPlans     = `{ plan(first: 5) { path summary } spec(first: 5) { path plans { path } } }`
	previousPlan  = "specs/100-demo/plan.md"
	publishedPlan = "specs/100-demo/research.md"
)

// editQueryFixtureSchema replaces the schema file in one step, so a concurrent
// read never sees half of it.
func editQueryFixtureSchema(t *testing.T, fixture fixtureVault, pairs ...string) {
	t.Helper()
	path := filepath.Join(fixture.root, ".rhizome/ontology/schema.graphql")
	before, err := os.ReadFile(path)
	require.NoError(t, err)
	after := strings.NewReplacer(pairs...).Replace(string(before))
	require.NotEqual(t, string(before), after)
	next := filepath.Join(t.TempDir(), "schema.graphql")
	require.NoError(t, os.WriteFile(next, []byte(after), 0o644))
	// Windows refuses the rename while a concurrent read has the file open.
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		require.NoError(c, fileio.Replace(next, path))
	}, 10*time.Second, time.Millisecond)
}

// moveQueryFixturePlan makes Plan match the research note, and adds a field and
// a type that only the new schema has.
func moveQueryFixturePlan(t *testing.T, fixture fixtureVault) {
	t.Helper()
	editQueryFixtureSchema(t, fixture,
		"specs/*/plan.md", "specs/*/research.md",
		"specs/*/research.md", "specs/*/plan.md",
		"  tasks: [Tasks!] @link(inverse: \"plan\")\n", "  tasks: [Tasks!] @link(inverse: \"plan\")\n  priority: String\n",
		"type Quickstart\n", "type Milestone @node(paths: [\"milestones/*.md\"]) { summary: String }\n\ntype Quickstart\n")
}

// holdPublication starts the index rewrite for the schema on disk and stops it
// before its transaction. The returned function lets it publish.
func holdPublication(t *testing.T, fixture fixtureVault) func() {
	t.Helper()
	metadata := testkit.NoteMetadataIndexer(t)
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	var once, finish sync.Once
	go func() {
		ctx := context.Background()
		queue := indexwriter.New(ctx, indexwriter.Handlers{ApplyOntologyDelta: func(ctx context.Context, delta semdb.OntologyDelta) error {
			once.Do(func() { close(started) })
			<-release
			return fixture.intelStore.ApplyOntologyDeltaPreservingSemantic(ctx, delta)
		}})
		_, err := ontology.SyncPublishedPaths(ctx, metadata, fixture.vaultDef, &obsidian.Note{}, fixture.intelStore, queue, nil, nil)
		if err == nil {
			err = queue.FlushAndWait(ctx)
		}
		_ = queue.Close()
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("the publication ended before it wrote: %v", err)
	}
	publish := func() {
		finish.Do(func() {
			close(release)
			require.NoError(t, <-done)
		})
	}
	t.Cleanup(publish)
	return publish
}

func postRead(t *testing.T, srv *Server, path string, payload any) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	req := newApplicationRequest(http.MethodPost, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	srv.Handler().ServeHTTP(res, req)
	return res
}

func requireIndexInitializing(t *testing.T, res *httptest.ResponseRecorder) {
	t.Helper()
	require.Equal(t, http.StatusServiceUnavailable, res.Code, res.Body.String())
	require.Equal(t, "5", res.Header().Get("Retry-After"))
	require.Contains(t, res.Body.String(), PublicErrorIndexInitializing)
}

func graphQLData(t *testing.T, res *httptest.ResponseRecorder) string {
	t.Helper()
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	var reply struct {
		Data   json.RawMessage
		Errors json.RawMessage
	}
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &reply))
	require.Empty(t, string(reply.Errors))
	return string(reply.Data)
}

func writePlanRecipe(t *testing.T, fixture fixtureVault, id, selection string) {
	t.Helper()
	dir := filepath.Join(fixture.root, ".rhizome", "query-recipes")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, id+".yaml"), []byte(fmt.Sprintf(`apiVersion: rhizome.query-recipe.v1
id: %s
name: %s
problem: List plans.
inputSpec: {mode: none}
query:
  graphQL: |
    query Plans { plans: plan(first: 5) { %s } }
outputContract:
  expectedPaths: [plans.path]
  rowPath: plans
  empty: No plans.
adaptationGuidance:
  summary: Use the rows.
`, id, id, selection)), 0o644))
}

func writePlanView(t *testing.T, fixture fixtureVault, id, column string) {
	t.Helper()
	dir := filepath.Join(fixture.root, ".rhizome", "views")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, id+".yaml"), []byte(fmt.Sprintf(`apiVersion: rhizome.view.v1
id: %s
name: %s
source: {kind: ontology_type, type: Plan}
mount: {kind: workspace}
variants:
  table:
    columns: [{field: title}, {field: %s}]
`, id, id, column)), 0o644))
}

func TestReadsAnswerFromThePreviousIndexDuringARewrite(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	writePlanRecipe(t, fixture, "plans", "path summary")
	writePlanRecipe(t, fixture, "priorities", "path priority")
	writePlanRecipe(t, fixture, "unprioritized", "path")
	recipe := filepath.Join(fixture.root, ".rhizome", "query-recipes", "unprioritized.yaml")
	authored, err := os.ReadFile(recipe)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(recipe, []byte(strings.Replace(string(authored), "plan(first: 5)", `plan(first: 5, filters: [{field: "priority", op: eq, value: "high"}])`, 1)), 0o644))
	writePlanView(t, fixture, "plan-table", "summary")
	writePlanView(t, fixture, "priority-table", "priority")
	reads := map[string]struct {
		path    string
		payload any
	}{
		"graphql":        {"/api/v1/graphql", map[string]any{"query": readPlans}},
		"selected note":  {"/api/v1/graphql", map[string]any{"query": `{ node(ref: "specs/100-demo/plan.md") { __typename path } }`}},
		"recipe":         {"/api/v1/query-recipes/plans/execute", map[string]any{}},
		"view":           {"/api/v1/views/plan-table/execute", map[string]any{}},
		"generated view": {"/api/v1/views/" + viewconfig.GeneratedTypeID("Plan") + "/execute", map[string]any{}},
	}
	newOnly := map[string]struct {
		path    string
		payload any
	}{
		"field":              {"/api/v1/graphql", map[string]any{"query": `{ plan(first: 5) { path priority } }`}},
		"filter argument":    {"/api/v1/graphql", map[string]any{"query": `{ plan(first: 5, filters: [{field: "priority", op: eq, value: "high"}]) { path } }`}},
		"group argument":     {"/api/v1/graphql", map[string]any{"query": `{ groupCounts(type: "Plan", by: [{field: "priority"}]) { groups { count } } }`}},
		"recipe argument":    {"/api/v1/query-recipes/unprioritized/execute", map[string]any{}},
		"type":               {"/api/v1/graphql", map[string]any{"query": `{ milestone(first: 5) { path } }`}},
		"recipe":             {"/api/v1/query-recipes/priorities/execute", map[string]any{}},
		"view column":        {"/api/v1/views/priority-table/execute", map[string]any{}},
		"view filter":        {"/api/v1/views/plan-table/execute", map[string]any{"filters": []map[string]any{{"field": "priority", "op": "eq", "value": "high"}}}},
		"new generated view": {"/api/v1/views/" + viewconfig.GeneratedTypeID("Milestone") + "/execute", map[string]any{}},
	}
	before := map[string]string{}
	for name, read := range reads {
		res := postRead(t, srv, read.path, read.payload)
		require.Equal(t, http.StatusOK, res.Code, "%s: %s", name, res.Body)
		require.Contains(t, res.Body.String(), previousPlan, name)
		before[name] = res.Body.String()
	}

	moveQueryFixturePlan(t, fixture)
	publish := holdPublication(t, fixture)
	during := map[string]string{}
	for name, read := range reads {
		for range 2 {
			res := postRead(t, srv, read.path, read.payload)
			require.Equal(t, http.StatusOK, res.Code, "%s: %s", name, res.Body)
			require.Contains(t, res.Body.String(), previousPlan, name)
			require.NotContains(t, res.Body.String(), publishedPlan, name)
			during[name] = res.Header().Get(GenerationHeader)
		}
	}
	require.Equal(t, graphQLData(t, postRead(t, srv, "/api/v1/graphql", map[string]any{"query": readPlans})), func() string {
		var reply struct{ Data json.RawMessage }
		require.NoError(t, json.Unmarshal([]byte(before["graphql"]), &reply))
		return string(reply.Data)
	}())
	require.Zero(t, srv.reads.Metrics().Queries[readQueryHash("graphql", readPlans, "")].Hits, "previous answers skip the read cache")
	require.Zero(t, srv.reads.Metrics().Queries[readQueryHash("view", "plan-table")].Hits, "previous answers skip the read cache")

	var waits sync.WaitGroup
	waiting := make(map[string]*httptest.ResponseRecorder, len(newOnly))
	var mu sync.Mutex
	for name, read := range newOnly {
		waits.Go(func() {
			res := postRead(t, srv, read.path, read.payload)
			mu.Lock()
			defer mu.Unlock()
			waiting[name] = res
		})
	}
	waits.Wait()
	for name, res := range waiting {
		t.Run("waits for new "+name, func(t *testing.T) { requireIndexInitializing(t, res) })
	}

	publish()
	for name, read := range reads {
		if name == "selected note" {
			continue
		}
		res := postRead(t, srv, read.path, read.payload)
		require.Equal(t, http.StatusOK, res.Code, "%s: %s", name, res.Body)
		require.Contains(t, res.Body.String(), publishedPlan, name)
		require.NotContains(t, res.Body.String(), `"`+previousPlan+`"`, name)
		if name != "recipe" {
			require.NotEqual(t, during[name], res.Header().Get(GenerationHeader), "%s: clients replace the previous answer when the generation moves", name)
		}
	}
	for name, read := range newOnly {
		res := postRead(t, srv, read.path, read.payload)
		require.Equal(t, http.StatusOK, res.Code, "%s: %s", name, res.Body)
		require.NotContains(t, res.Body.String(), PublicErrorGraphQLValidation, name)
	}
}

// Execution errors that the schema on disk would also give are still answered.
func TestPreviousIndexReportsErrorsWaitingCannotFix(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	editQueryFixtureSchema(t, fixture, "type Plan\n", "type Plan {\n")
	res := postRead(t, srv, "/api/v1/graphql", map[string]any{"query": `{ plan(first: 5, filters: [{field: "priority", op: eq, value: "high"}]) { path } }`})
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	require.Contains(t, res.Body.String(), PublicErrorGraphQLValidation)
}

func TestEditSessionReadsNeverUseThePreviousIndex(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	created := postRead(t, srv, "/api/v1/edit-sessions", map[string]any{"baseNotes": map[string]any{}})
	require.Equal(t, http.StatusOK, created.Code, created.Body.String())
	var session struct {
		SessionID string `json:"sessionId"`
	}
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &session))
	require.NotEmpty(t, session.SessionID)
	moveQueryFixturePlan(t, fixture)
	holdPublication(t, fixture)
	view := "/api/v1/views/" + viewconfig.GeneratedTypeID("Plan")
	staged := map[string]any{"editSession": map[string]any{"sessionId": session.SessionID}}
	requireIndexInitializing(t, postRead(t, srv, view+"/execute", staged))
	requireIndexInitializing(t, postRead(t, srv, view+"/field-candidates?field=summary", staged))
}

// The schema can change again while a staged read waits, so its overlay must
// come from the schema that finally answers.
func TestStagedReadBuildsItsOverlayWithTheSchemaThatAnswers(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	created, err := srv.createOntologyEditSessionResponse(t.Context(), OntologyEditSessionCreateRequest{Ops: []OntologyEditOp{
		{ID: "field:plan-summary", Kind: "setField", Path: previousPlan, Field: "summary", Value: "Staged"},
	}})
	require.NoError(t, err)
	editQueryFixtureSchema(t, fixture, "type Quickstart\n", "type Interim @node(paths: [\"interim/*.md\"]) { summary: String }\n\ntype Quickstart\n")
	reads := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		reads <- postRead(t, srv, "/api/v1/graphql", map[string]any{
			"query":       `{ plan(first: 5) { path } }`,
			"editSession": map[string]any{"sessionId": created.SessionID},
		})
	}()
	time.Sleep(exactNoteAvailabilityPollInterval / 2)
	moveQueryFixturePlan(t, fixture)
	holdPublication(t, fixture)()
	data := graphQLData(t, <-reads)
	require.Contains(t, data, publishedPlan)
	require.NotContains(t, data, previousPlan)
}

func TestReadsAnswerFromThePreviousIndexAfterARestart(t *testing.T) {
	_, fixture := newGraphQLReadCacheServer(t)
	moveQueryFixturePlan(t, fixture)
	require.NoError(t, fixture.intelStore.Close())
	reopened, err := semdb.Open(filepath.Join(fixture.root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = reopened.Close() })
	fixture.intelStore = reopened
	srv := newFixtureServer(t, fixture, &Runtime{IntelStore: reopened})

	data := graphQLData(t, postRead(t, srv, "/api/v1/graphql", map[string]any{"query": readPlans}))
	require.Contains(t, data, previousPlan)
	view := postRead(t, srv, "/api/v1/views/"+viewconfig.GeneratedTypeID("Plan")+"/execute", map[string]any{})
	require.Equal(t, http.StatusOK, view.Code, view.Body.String())
	require.Contains(t, view.Body.String(), previousPlan)
	requireIndexInitializing(t, postRead(t, srv, "/api/v1/graphql", map[string]any{"query": `{ plan(first: 5) { priority } }`}))

	holdPublication(t, fixture)()
	data = graphQLData(t, postRead(t, srv, "/api/v1/graphql", map[string]any{"query": readPlans}))
	require.Contains(t, data, publishedPlan)
}

// A query the new schema rejects and the published one accepts answers, and
// one neither accepts fails at once instead of waiting.
func TestQueryAdmissionPrefersTheSchemaThatAcceptsTheQuery(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	renameQueryFixturePlan(t, fixture)
	removed, err := srv.admitQuery(t.Context(), prepareGraphQL(`{ plan(first: 5) { path } }`, nil, ""), false)
	require.NoError(t, err)
	require.Equal(t, admitPrevious, removed.admission)

	_, err = srv.admitQuery(t.Context(), prepareGraphQL(`{ nowhere { path } }`, nil, ""), false)
	require.ErrorAs(t, err, new(queryRejected))

	introspection, err := srv.admitQuery(t.Context(), prepareGraphQL(`{ __type(name: "UpdatedPlan") { name } }`, nil, ""), false)
	require.NoError(t, err)
	require.Equal(t, admitCurrent, introspection.admission, "introspection describes the schema on disk")
	require.True(t, introspection.rowless)

	_, err = srv.admitQuery(t.Context(), prepareGraphQL(`{ plan(first: 5) { path } }`, nil, ""), true)
	require.ErrorAs(t, err, new(queryRejected), "unsaved edits need the current schema")
	_, err = srv.admitQuery(t.Context(), prepareGraphQL(`{ spec(first: 5) { path } }`, nil, ""), true)
	require.ErrorIs(t, err, errIndexInitializing, "unsaved edits need the current schema")
}

func TestReadsAnswerWhileTheSchemaOnDiskIsInvalid(t *testing.T) {
	for name, publish := range map[string]bool{"before the watcher sees it": false, "after the index records it": true} {
		t.Run(name, func(t *testing.T) {
			srv, fixture := newGraphQLReadCacheServer(t)
			editQueryFixtureSchema(t, fixture, "type Plan\n", "type Plan {\n")
			if publish {
				holdPublicationOfInvalidSchema(t, fixture)
			}
			data := graphQLData(t, postRead(t, srv, "/api/v1/graphql", map[string]any{"query": readPlans}))
			require.Contains(t, data, previousPlan)
			view := postRead(t, srv, "/api/v1/views/"+viewconfig.GeneratedTypeID("Plan")+"/execute", map[string]any{})
			require.Equal(t, http.StatusOK, view.Code, view.Body.String())
			require.Contains(t, view.Body.String(), previousPlan)
			unknown := postRead(t, srv, "/api/v1/graphql", map[string]any{"query": `{ plan(first: 5) { priority } }`})
			require.Equal(t, http.StatusBadRequest, unknown.Code, "the schema error is reported: %s", unknown.Body)
		})
	}
}

// holdPublicationOfInvalidSchema records an invalid schema in the index, as a
// sync does.
func holdPublicationOfInvalidSchema(t *testing.T, fixture fixtureVault) {
	t.Helper()
	ctx := t.Context()
	queue := indexwriter.New(ctx, indexwriter.Handlers{ApplyOntologyDelta: fixture.intelStore.ApplyOntologyDeltaPreservingSemantic})
	_, _ = ontology.SyncPublishedPaths(ctx, testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore, queue, nil, nil)
	require.NoError(t, queue.FlushAndWait(ctx))
	require.NoError(t, queue.Close())
	published, err := fixture.intelStore.GetOntologyPublication(ctx)
	require.NoError(t, err)
	require.False(t, published.State.Ready)
}

// An index without a schema this binary can use keeps the established wait.
func TestReadsWaitWithoutAUsablePreviousIndex(t *testing.T) {
	for name, statement := range map[string]string{
		"no saved schema":                   `DELETE FROM ontology_published_schema`,
		"another materialization version":   `UPDATE ontology_published_schema SET materialization_version = materialization_version - 1`,
		"saved schema this binary rejects":  `UPDATE ontology_published_schema SET files_json = '[{"path":"schema.graphql","sdl":"dHlwZSBQbGFuIHs="}]'`,
		"saved schema that does not decode": `UPDATE ontology_published_schema SET files_json = 'broken'`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv, fixture := newGraphQLReadCacheServer(t)
			moveQueryFixturePlan(t, fixture)
			_, err := fixture.intelStore.DB().Exec(statement)
			require.NoError(t, err)
			requireIndexInitializing(t, postRead(t, srv, "/api/v1/graphql", map[string]any{"query": readPlans}))
			requireIndexInitializing(t, postRead(t, srv, "/api/v1/views/"+viewconfig.GeneratedTypeID("Plan")+"/execute", map[string]any{}))
			holdPublication(t, fixture)()
			require.Contains(t, graphQLData(t, postRead(t, srv, "/api/v1/graphql", map[string]any{"query": readPlans})), publishedPlan)
		})
	}
}

// An edit made during a rewrite has no rows until the rewrite ends. The read
// must wait for it rather than report the note missing.
func TestSelectedNoteAddedDuringARewriteWaits(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	moveQueryFixturePlan(t, fixture)
	require.NoError(t, os.WriteFile(filepath.Join(fixture.root, "specs/100-demo/late.md"), []byte("# Late\n"), 0o644))
	requireIndexInitializing(t, postRead(t, srv, "/api/v1/graphql", map[string]any{"query": `{ node(ref: "specs/100-demo/late.md") { __typename path } }`}))
}

// Without a rewrite, the client's own wait bounds how long an unindexed note
// holds the request.
func TestSelectedNoteHonorsTheRequestedWait(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	require.NoError(t, os.WriteFile(filepath.Join(fixture.root, "specs/100-demo/late.md"), []byte("# Late\n"), 0o644))
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req := newApplicationRequest(http.MethodPost, "/api/v1/graphql", strings.NewReader(`{"query":"{ node(ref: \"specs/100-demo/late.md\") { __typename path } }"}`)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Prefer", "wait=1")
	res := httptest.NewRecorder()
	srv.Handler().ServeHTTP(res, req)
	requireIndexInitializing(t, res)
	require.NoError(t, ctx.Err(), "the request ended by itself")
}

func TestAnswerRunsAgainWhenThePublishedSchemaMoves(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	moveQueryFixturePlan(t, fixture)
	publish := holdPublication(t, fixture)
	prepare := prepareGraphQL(readPlans, nil, "")
	var admissions []indexAdmission
	result, err := answerFromIndex(t.Context(), srv, func(currentOnly bool) (admittedQuery, admittedIndex, error) {
		query, err := srv.admitQuery(t.Context(), prepare, currentOnly)
		return query, query.admittedIndex, err
	}, func(query admittedQuery) (string, error) {
		admissions = append(admissions, query.admission)
		// The publication lands after admission, so this run reads new rows
		// with the previous schema.
		publish()
		result, err := srv.runAdmittedQuery(t.Context(), query, query.prepared, query.snapshot, nil)
		if err != nil {
			return "", err
		}
		body, err := json.Marshal(result.Data)
		return string(body), err
	})
	require.NoError(t, err)
	require.Equal(t, []indexAdmission{admitPrevious, admitCurrent}, admissions)
	require.Contains(t, result, publishedPlan)
	require.NotContains(t, result, previousPlan)
}

// The schema that admitted the read is published again when it ends, but another
// schema's rows were there in between.
func TestAnswerRunsAgainWhenARewriteWasUndone(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	runs := 0
	_, err := answerFromIndex(t.Context(), srv, func(currentOnly bool) (admittedQuery, admittedIndex, error) {
		query, err := srv.admitQuery(t.Context(), prepareGraphQL(readPlans, nil, ""), currentOnly)
		return query, query.admittedIndex, err
	}, func(admittedQuery) (string, error) {
		runs++
		if runs == 1 {
			const extra = "type Extra @node(paths: [\"extra/*.md\"]) { summary: String }\n\n"
			editQueryFixtureSchema(t, fixture, "type Quickstart\n", extra+"type Quickstart\n")
			holdPublication(t, fixture)()
			editQueryFixtureSchema(t, fixture, extra, "")
			holdPublication(t, fixture)()
		}
		return "", nil
	})
	require.NoError(t, err)
	require.Equal(t, 2, runs)
}

func TestAnswerStopsWhenThePublishedSchemaKeepsMoving(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	runs := 0
	_, err := answerFromIndex(t.Context(), srv, func(currentOnly bool) (admittedQuery, admittedIndex, error) {
		query, err := srv.admitQuery(t.Context(), prepareGraphQL(readPlans, nil, ""), currentOnly)
		return query, query.admittedIndex, err
	}, func(admittedQuery) (string, error) {
		runs++
		editQueryFixtureSchema(t, fixture, "type Quickstart\n", fmt.Sprintf("type Extra%d @node(paths: [\"extra/*.md\"]) { summary: String }\n\ntype Quickstart\n", runs))
		holdPublication(t, fixture)()
		return "", nil
	})
	require.ErrorIs(t, err, errIndexInitializing)
	require.Equal(t, publicationReruns, runs)
}

// Every answer must be exactly what one schema gives over its own rows.
func TestConcurrentReadsNeverMixSchemas(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	view := "/api/v1/views/" + viewconfig.GeneratedTypeID("Plan") + "/execute"
	// A read may exhaust its reruns and answer 503, returned here as "".
	read := func() (string, string) {
		data, rows := "", ""
		if res := postRead(t, srv, "/api/v1/graphql", map[string]any{"query": readPlans}); res.Code != http.StatusServiceUnavailable {
			data = graphQLData(t, res)
		}
		if res := postRead(t, srv, view, map[string]any{}); res.Code != http.StatusServiceUnavailable {
			var decoded struct {
				Rows []struct {
					Path   string
					Fields struct{ Summary string }
				}
			}
			rows = res.Body.String()
			if err := json.Unmarshal(res.Body.Bytes(), &decoded); err == nil && len(decoded.Rows) == 1 {
				rows = decoded.Rows[0].Path + " " + decoded.Rows[0].Fields.Summary
			}
		}
		return data, rows
	}
	const rewrites = 6
	flip := func(i int) {
		// A new type each time gives every rewrite its own schema hash.
		editQueryFixtureSchema(t, fixture,
			"specs/*/plan.md", "specs/*/research.md", "specs/*/research.md", "specs/*/plan.md",
			"type Quickstart\n", fmt.Sprintf("type Extra%d @node(paths: [\"extra/*.md\"]) { summary: String }\n\ntype Quickstart\n", i))
	}
	allowedData, allowedRows := map[string]bool{}, map[string]bool{}
	for i := range 2 {
		data, rows := read()
		allowedData[data], allowedRows[rows] = true, true
		flip(i)
		holdPublication(t, fixture)()
	}
	require.Len(t, allowedData, 2)
	require.Len(t, allowedRows, 2)
	allowedData[""], allowedRows[""] = true, true

	stop := make(chan struct{})
	var readers sync.WaitGroup
	seen := make([]map[string]bool, 4)
	unexpected := make([][]string, len(seen))
	var answered atomic.Int64
	// Each rewrite waits for answers on both sides of its publication, so a
	// slow reader cannot see only reruns.
	awaitAnswers := func() {
		target := answered.Load() + int64(len(seen))
		require.Eventually(t, func() bool { return answered.Load() >= target }, 30*time.Second, time.Millisecond)
	}
	for worker := range seen {
		seen[worker] = map[string]bool{}
		readers.Go(func() {
			for {
				data, rows := read()
				seen[worker][data] = true
				if data != "" {
					answered.Add(1)
				}
				if !allowedData[data] {
					unexpected[worker] = append(unexpected[worker], data)
				}
				if !allowedRows[rows] {
					unexpected[worker] = append(unexpected[worker], rows)
				}
				select {
				case <-stop:
					return
				default:
				}
			}
		})
	}
	for i := range rewrites {
		flip(i + 2)
		publish := holdPublication(t, fixture)
		awaitAnswers()
		publish()
		awaitAnswers()
	}
	close(stop)
	readers.Wait()
	answers := map[string]bool{}
	for worker := range seen {
		require.Empty(t, unexpected[worker])
		for data := range seen[worker] {
			answers[data] = true
		}
	}
	delete(answers, "")
	require.Len(t, answers, 2, "readers saw both schemas")
}
