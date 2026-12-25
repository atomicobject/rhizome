package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func getOntologyTypeJSON(t *testing.T, srv *Server, target string) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.handleOntologyTypeByName(rec, httptest.NewRequest(http.MethodGet, target, nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	return body
}

func TestOntologyTypeNotesNoneReturnsSchemaWithoutNotes(t *testing.T) {
	t.Parallel()
	fixture := prepareInterfaceFixtureVault(t)
	srv := newFixtureServer(t, fixture, &Runtime{IntelStore: fixture.intelStore})

	for _, name := range []string{"ProductSpec", "SpecLike", "SpecMetric", pseudoTypeAll, pseudoTypeIssues, pseudoTypeUntyped} {
		t.Run(name, func(t *testing.T) {
			full := getOntologyTypeJSON(t, srv, "/api/v1/ontology/types/"+name)
			schemaOnly := getOntologyTypeJSON(t, srv, "/api/v1/ontology/types/"+name+"?notes=none")
			require.NotContains(t, schemaOnly, "notes")
			require.NotContains(t, schemaOnly, "authoringGuide")
			require.Equal(t, full["count"], schemaOnly["count"])
			require.Equal(t, full["issueCount"], schemaOnly["issueCount"])
			require.Equal(t, full["type"], schemaOnly["type"])
		})
	}

	schemaOnly := getOntologyTypeJSON(t, srv, "/api/v1/ontology/types/ProductSpec?notes=none")
	typeDoc := schemaOnly["type"].(map[string]any)
	require.Equal(t, "ProductSpec", typeDoc["name"])
	require.Equal(t, "summary", typeDoc["summaryField"])
	for _, raw := range typeDoc["fields"].([]any) {
		field := raw.(map[string]any)
		if field["name"] == "summary" {
			require.Equal(t, map[string]any{"role": "SUMMARY", "importance": "NORMAL"}, field["display"])
		}
	}

	// Unknown and internal types return 400 just like full reads.
	for _, bad := range []string{"NoSuchType", ontoschema.FallbackNoteTypeName} {
		rec := httptest.NewRecorder()
		srv.handleOntologyTypeByName(rec, httptest.NewRequest(http.MethodGet, "/api/v1/ontology/types/"+bad+"?notes=none", nil))
		require.Equal(t, http.StatusBadRequest, rec.Code)
	}
}

func TestOntologyTypeListsFieldIssueOnce(t *testing.T) {
	t.Parallel()
	fixture := prepareInterfaceFixtureVault(t)
	require.NoError(t, os.WriteFile(filepath.Join(fixture.root, "specs", "prod.md"), []byte("# Incomplete spec\n"), 0o644))
	_, err := ontologytest.Publish(context.Background(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)
	srv := newFixtureServer(t, fixture, &Runtime{IntelStore: fixture.intelStore})

	page := getOntologyTypeJSON(t, srv, "/api/v1/ontology/types/ProductSpec")
	notes := page["notes"].([]any)
	require.Len(t, notes, 1)
	issues := notes[0].(map[string]any)["issues"].([]any)
	require.Len(t, issues, 1)
	require.Equal(t, "missing_required_field", issues[0].(map[string]any)["code"])
	require.Equal(t, "summary", issues[0].(map[string]any)["field"])
}

func TestOntologyTypeNotesNonePreservesStagedOverlayAndRepublish(t *testing.T) {
	t.Parallel()
	fixture := prepareInterfaceFixtureVault(t)
	schemaPath := filepath.Join(fixture.root, ".rhizome", "ontology", "schema.graphql")
	data, err := os.ReadFile(schemaPath)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(schemaPath, bytes.ReplaceAll(data, []byte("specs/prod.md"), []byte("specs/prod*.md")), 0o644))
	prod2Body := "# Incomplete spec\n"
	require.NoError(t, os.WriteFile(filepath.Join(fixture.root, "specs", "prod2.md"), []byte(prod2Body), 0o644))
	_, err = ontologytest.Publish(context.Background(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)

	srv := newFixtureServer(t, fixture, &Runtime{IntelStore: fixture.intelStore})

	before := getOntologyTypeJSON(t, srv, "/api/v1/ontology/types/ProductSpec?notes=none")
	require.Equal(t, float64(2), before["count"])
	require.Equal(t, float64(1), before["issueCount"])

	// Stage an embedded node addition and concrete field edit via edit session;
	// POST ?notes=none must reflect the overlay and match full staged POST.
	session, err := srv.createOntologyEditSessionResponse(context.Background(), OntologyEditSessionCreateRequest{
		Ops: []OntologyEditOp{
			{
				Kind:       "addEmbeddedNode",
				Path:       "specs/prod.md#Metrics",
				Collection: "metrics",
				Heading:    "Staged metric",
				Body:       "summary:: Added in session\n",
			},
			{
				Kind:  "setField",
				Path:  "specs/prod2.md",
				Field: "summary",
				Value: "Fixed in session",
			},
		},
	})
	require.NoError(t, err)
	stagedBody, err := json.Marshal(map[string]any{
		"editSession": map[string]any{"sessionId": session.SessionID},
	})
	require.NoError(t, err)
	postStaged := func(target string) map[string]any {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, target, bytes.NewReader(stagedBody))
		req.Header.Set("Content-Type", "application/json")
		srv.handleOntologyTypeByName(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var out map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		return out
	}
	for _, name := range []string{"ProductSpec", "SpecMetric", "SpecLike"} {
		stagedFull := postStaged("/api/v1/ontology/types/" + name)
		stagedDoc := postStaged("/api/v1/ontology/types/" + name + "?notes=none")
		require.NotContains(t, stagedDoc, "notes")
		require.Equal(t, stagedFull["count"], stagedDoc["count"], name)
		require.Equal(t, stagedFull["issueCount"], stagedDoc["issueCount"], name)
	}
	require.Equal(t, float64(2), postStaged("/api/v1/ontology/types/SpecMetric?notes=none")["count"])
	require.Equal(t, float64(1), getOntologyTypeJSON(t, srv, "/api/v1/ontology/types/SpecMetric?notes=none")["count"])

	// A concrete note type overlay with a retyped/added note must bypass committed SQL counts.
	overlayDoc, err := srv.ontologyTypeDoc(context.Background(), "ProductSpec", &noderead.ReadOverlay{
		SourceFormat: "markdown",
		UpdatedContentByPath: map[string]string{
			"specs/prod-staged.md": "---\nsummary: Staged spec\n---\n# Staged spec\n",
		},
	})
	require.NoError(t, err)
	require.Equal(t, 3, overlayDoc.Count)
	require.Empty(t, overlayDoc.Notes)

	// Committed reads remain unaffected until republished.
	stillCommitted := getOntologyTypeJSON(t, srv, "/api/v1/ontology/types/ProductSpec?notes=none")
	require.Equal(t, float64(2), stillCommitted["count"])
	require.Equal(t, float64(1), stillCommitted["issueCount"])

	// Adding and republishing a note immediately updates ?notes=none counts.
	require.NoError(t, os.WriteFile(filepath.Join(fixture.root, "specs", "prod3.md"), []byte("---\nsummary: Third\n---\n# Third\n"), 0o644))
	_, err = ontologytest.Publish(context.Background(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)
	after := getOntologyTypeJSON(t, srv, "/api/v1/ontology/types/ProductSpec?notes=none")
	require.Equal(t, float64(3), after["count"])
	require.Equal(t, float64(1), after["issueCount"])

	// Stale materialization version falls back cleanly and preserves parity.
	state, err := fixture.intelStore.GetOntologySchemaState(context.Background())
	require.NoError(t, err)
	state.MaterializationVersion = 0
	require.NoError(t, fixture.intelStore.UpsertOntologySchemaState(context.Background(), state))
	staleDoc := getOntologyTypeJSON(t, srv, "/api/v1/ontology/types/ProductSpec?notes=none")
	require.Equal(t, float64(3), staleDoc["count"])
	require.Equal(t, float64(1), staleDoc["issueCount"])
}
