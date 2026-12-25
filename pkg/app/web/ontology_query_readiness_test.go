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
	"github.com/atomicobject/rhizome/pkg/ontology"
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

func TestQueryAdmissionStopsWaitingForNewerIndex(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	renameQueryFixturePlan(t, fixture)
	written := make(chan error, 1)
	time.AfterFunc(exactNoteAvailabilityPollInterval, func() {
		_, err := fixture.intelStore.DB().Exec("UPDATE ontology_schema_state SET materialization_version = materialization_version + 1")
		written <- err
	})
	_, err := srv.admitQuery(t.Context(), prepareGraphQL(`{ updatedPlan(first: 2) { path } }`, nil, ""), false)
	require.NoError(t, <-written)
	require.ErrorIs(t, err, errIndexInitializing)
	require.ErrorIs(t, err, ontology.ErrFutureOntologyMaterialization)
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

func TestPublicGraphQLAnswersForUnreadableNote(t *testing.T) {
	const notePath = "specs/100-demo/broken.yaml"
	srv, fixture := newGraphQLReadCacheServer(t)
	vault := obsidian.VaultDefinition{Root: fixture.root, Includes: []string{"**/*.md", "**/*.yaml"}}
	srv.cfg.VaultDef = vault
	write := func(content string) {
		require.NoError(t, os.WriteFile(filepath.Join(fixture.root, notePath), []byte(content), 0o644))
	}
	publish := func() error {
		_, err := ontologytest.Publish(t.Context(), testkit.NoteMetadataIndexer(t), vault, &obsidian.Note{}, fixture.intelStore)
		return err
	}
	query := map[string]any{"query": `{ note(path: "` + notePath + `") { path } }`}
	write("rows: [\n")
	require.NoError(t, publish())
	reply := postGraphQL(t, srv, query)
	require.Equal(t, http.StatusOK, reply.status, string(reply.body))
	require.Contains(t, string(reply.body), `"note":null`)

	write("rows: [1, 2]\n")
	published := make(chan error, 1)
	time.AfterFunc(2*exactNoteAvailabilityPollInterval, func() { published <- publish() })
	reply = postGraphQL(t, srv, query)
	require.NoError(t, <-published)
	require.Equal(t, http.StatusOK, reply.status, string(reply.body))
	require.Contains(t, string(reply.body), notePath, "a repaired file waits for its publication")
}

func TestPublicGraphQLServesIndexAcrossLabelEdit(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	query := map[string]any{"query": `{ plan(first: 2) { path } }`}
	before := postGraphQL(t, srv, query)
	require.Equal(t, http.StatusOK, before.status, string(before.body))

	labelQueryFixturePlan(t, fixture)

	after := postGraphQL(t, srv, query)
	require.Equal(t, http.StatusOK, after.status, string(after.body))
	require.Contains(t, string(after.body), "specs/100-demo/plan.md")
	admitted, err := srv.admitQuery(t.Context(), prepareGraphQL(`{ plan(first: 2) { path } }`, nil, ""), false)
	require.NoError(t, err)
	require.Equal(t, admitCurrent, admitted.admission, "a label edit needs no publication")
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

// A selected-note read admits the schema again when a publication lands while it
// waits for its note.
func TestPublicGraphQLReadmitsSchemaChangedDuringSelectedPathPolling(t *testing.T) {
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
	query, err := srv.admitQuery(t.Context(), prepareGraphQL(`{ node(ref: "specs/100-demo/late.md") { __typename path } }`, nil, ""), false)
	require.NoError(t, err)
	require.Equal(t, admitCurrent, query.admission)
	require.Contains(t, query.defs.schema.Types, "UpdatedPlan")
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
