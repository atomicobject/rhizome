package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/sourcetxn"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/stretchr/testify/require"
)

func TestPublicImmediateEditsCommitAndReleaseSession(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	coordinator := validate.NewRepairPathCoordinator()
	srv.runtime.SetRepairPathCoordinator(coordinator)
	server := httptest.NewServer(srv.Handler())
	defer server.Close()

	const spec = "specs/100-demo/spec.md"
	const plan = "specs/100-demo/plan.md"
	request := map[string]any{"ops": []OntologyEditOp{
		{Kind: "setField", Path: spec, Field: "summary", Value: "Updated spec"},
		{Kind: "setField", Path: spec + "#^validation", Field: "status", Value: "DONE"},
		{Kind: "setField", Path: plan, Field: "summary", Value: "Updated plan"},
	}}
	var committed OntologyEditSessionResponse
	postJSON(t, server.URL+"/api/v1/edits", request, &committed)
	require.Equal(t, ontology.CommitOutcomeCommitted, committed.Outcome)
	require.Empty(t, committed.Warnings)
	require.ElementsMatch(t, []string{spec, plan}, committed.TouchedPaths)
	require.Len(t, committed.Workspaces, 3)
	require.NotEmpty(t, committed.RefLineage)
	require.False(t, committed.HasUncommittedChanges)

	specSource, err := os.ReadFile(filepath.Join(fixture.root, spec))
	require.NoError(t, err)
	require.Contains(t, string(specSource), "summary: Updated spec")
	require.Contains(t, string(specSource), "status:: DONE")
	planSource, err := os.ReadFile(filepath.Join(fixture.root, plan))
	require.NoError(t, err)
	require.Contains(t, string(planSource), "summary: Updated plan")
	requireImmediateEditReleased(t, srv, server.URL, coordinator, committed.SessionID, spec, plan)

	var unchanged OntologyEditSessionResponse
	postJSON(t, server.URL+"/api/v1/edits", request, &unchanged)
	require.Equal(t, ontology.CommitOutcomeUnchanged, unchanged.Outcome)
	requireImmediateEditReleased(t, srv, server.URL, coordinator, unchanged.SessionID, spec, plan)
}

func TestPublicImmediateEditsRejectWholeBatchAndReleaseSession(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	coordinator := validate.NewRepairPathCoordinator()
	srv.runtime.SetRepairPathCoordinator(coordinator)
	server := httptest.NewServer(srv.Handler())
	defer server.Close()

	const spec = "specs/100-demo/spec.md"
	const plan = "specs/100-demo/plan.md"
	readSource := func(path string) string {
		t.Helper()
		content, err := os.ReadFile(filepath.Join(fixture.root, path))
		require.NoError(t, err)
		return string(content)
	}
	originalSpec := readSource(spec)
	originalPlan := readSource(plan)
	snapshot, err := ontology.BuildDocumentSnapshot(plan, originalPlan, time.Time{})
	require.NoError(t, err)
	externalPlan := strings.Replace(originalPlan, "summary: Demo plan summary", "summary: External edit", 1)
	require.NotEqual(t, originalPlan, externalPlan)
	require.NoError(t, os.WriteFile(filepath.Join(fixture.root, plan), []byte(externalPlan), 0o644))

	specOp := OntologyEditOp{Kind: "setField", Path: spec, Field: "summary", Value: "Keep this out of disk"}
	planOp := OntologyEditOp{
		Kind: "setField", Path: plan, Field: "summary",
		FieldValue: &OntologyEditFieldValue{Kind: "scalar", Scalar: "Conflicting edit"},
		Expected: &OntologyEditExpected{
			Field:      &OntologyEditFieldValue{Kind: "scalar", Scalar: "Demo plan summary"},
			SourceHash: snapshot.ContentFingerprint, SourceContent: originalPlan,
		},
	}
	var conflicted OntologyEditSessionResponse
	postJSONWithStatus(t, server.URL+"/api/v1/edits", map[string]any{"ops": []OntologyEditOp{specOp, planOp}}, http.StatusConflict, &conflicted)
	require.Equal(t, ontology.CommitOutcomeConflicted, conflicted.Outcome)
	require.Len(t, conflicted.Conflicts, 1)
	require.Equal(t, ontology.ConflictKindFieldChanged, conflicted.Conflicts[0].Kind)
	require.Equal(t, originalSpec, readSource(spec))
	require.Equal(t, externalPlan, readSource(plan))
	requireImmediateEditReleased(t, srv, server.URL, coordinator, conflicted.SessionID, spec, plan)

	ownership := "sources:\n  - owner: Synthetic tool\n    reason: Managed externally.\n    paths: [" + plan + "]\n"
	require.NoError(t, os.WriteFile(filepath.Join(fixture.root, ".rhizome", "source-ownership.yml"), []byte(ownership), 0o644))
	var invalid map[string]any
	postJSONWithStatus(t, server.URL+"/api/v1/edits", map[string]any{"ops": []OntologyEditOp{specOp, planOp}}, http.StatusBadRequest, &invalid)
	require.Contains(t, invalid["error"], "Managed externally.")
	require.Equal(t, originalSpec, readSource(spec))
	require.Equal(t, externalPlan, readSource(plan))
}

func requireImmediateEditReleased(t *testing.T, srv *Server, baseURL string, coordinator *validate.RepairPathCoordinator, sessionID string, paths ...string) {
	t.Helper()
	require.NotEmpty(t, sessionID)
	var missing map[string]any
	getJSONStatus(t, baseURL+"/api/v1/edit-sessions/"+sessionID, http.StatusNotFound, &missing)
	reservation, err := coordinator.ReserveRepairPaths(t.Context(), srv.validationVaultIdentity(), paths)
	require.NoError(t, err)
	reservation.Release()
}

func TestPublicEditCommitReportsUnresolvedJournal(t *testing.T) {
	// A rollback can fail after a source conflict. Recovery takes precedence.
	applyErr := errors.Join(&sourcetxn.RecoveryRequiredError{
		CommitErr: sourcetxn.ErrSourceChanged, RecoveryErr: errors.New("journal sync failed"),
	}, errors.New("repair interrupted"))
	w := httptest.NewRecorder()
	writePublicEditCommit(w, OntologyEditSessionResponse{}, applyErr)
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
	var response ErrorResponse
	require.NoError(t, json.NewDecoder(w.Body).Decode(&response))
	require.Equal(t, "EDIT_RECOVERY_REQUIRED", response.Code)
}

func TestPublicImmediateEditBodyLimit(t *testing.T) {
	const payload = `{"ops":[]}`
	atLimit := payload + strings.Repeat(" ", maxImmediateEditBodyBytes-len(payload))
	for _, tc := range []struct {
		body   string
		status int
	}{{atLimit, http.StatusBadRequest}, {atLimit + " ", http.StatusRequestEntityTooLarge}} {
		w := httptest.NewRecorder()
		new(Server).handlePublicEdits(w, httptest.NewRequest(http.MethodPost, "/api/v1/edits", strings.NewReader(tc.body)))
		require.Equal(t, tc.status, w.Code)
	}
}
