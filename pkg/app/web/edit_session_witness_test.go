package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/stretchr/testify/require"
)

const witnessPlan = "specs/100-demo/plan.md"

func witnessSummary(value string) []OntologyEditOp {
	return []OntologyEditOp{{ID: "summary", Kind: "setField", Path: witnessPlan, Field: "summary", Value: value}}
}

func guardedSave(accepted OntologyEditSessionResponse) OntologyEditSessionCommitRequest {
	return OntologyEditSessionCommitRequest{
		RequestID: "save", ExpectedRevision: accepted.Revision, ExpectedWitness: accepted.SessionWitness,
		Snapshot: &OntologyEditSessionSnapshot{
			Version: 3, SessionID: accepted.SessionID, Revision: accepted.Revision,
			Ops: accepted.Ops, BaseDocuments: accepted.BaseDocuments,
		},
	}
}

func TestOntologyEditSessions_GuardedSaveReplay(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	server := httptest.NewServer(srv.Handler())
	defer server.Close()
	url := server.URL + "/api/v1/edit-sessions"
	var created, staged, preview, saved, clean OntologyEditSessionResponse
	postJSON(t, url, map[string]any{}, &created)
	require.NotEmpty(t, created.SessionWitness)
	url += "/" + created.SessionID
	stage := OntologyEditSessionStageRequest{
		RequestID: "stage", ExpectedRevision: created.Revision, ExpectedWitness: created.SessionWitness,
		Ops: witnessSummary("Accepted save"),
	}
	postJSON(t, url+"/stage", stage, &staged)
	require.NotEmpty(t, staged.SessionWitness)
	require.NotEqual(t, created.SessionWitness, staged.SessionWitness)
	postJSON(t, url+"/preview", map[string]any{}, &preview)
	require.Equal(t, staged.SessionWitness, preview.SessionWitness)
	require.Empty(t, preview.CommittedWitness)

	save := guardedSave(staged)
	postJSON(t, url+"/commit", save, &saved)
	require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
	require.Equal(t, staged.SessionWitness, saved.CommittedWitness)
	require.NotEmpty(t, saved.SessionWitness)
	require.NotEqual(t, saved.SessionWitness, saved.CommittedWitness)
	postJSON(t, url+"/preview", map[string]any{}, &clean)
	require.Equal(t, clean.SessionWitness, saved.SessionWitness)
	require.Equal(t, staged.Revision+1, clean.Revision)
	path := filepath.Join(fixture.root, witnessPlan)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, strings.Replace(staged.BaseDocuments[0].Content, "Demo plan summary", "Accepted save", 1), string(data))

	var duplicate OntologyEditSessionResponse
	postJSON(t, url+"/stage", stage, &duplicate)
	require.Equal(t, staged.SessionWitness, duplicate.SessionWitness)
	for _, change := range []func(*OntologyEditSessionStageRequest){
		func(r *OntologyEditSessionStageRequest) { r.ExpectedRevision++ },
		func(r *OntologyEditSessionStageRequest) { r.ExpectedWitness = staged.SessionWitness },
		func(r *OntologyEditSessionStageRequest) { r.ExpectedWitness = "" },
	} {
		reused := stage
		change(&reused)
		_, err = srv.stageOntologyEditSessionResponse(t.Context(), created.SessionID, reused)
		require.ErrorContains(t, err, "reused")
	}
	later, err := srv.stageOntologyEditSessionResponse(t.Context(), created.SessionID, OntologyEditSessionStageRequest{
		RequestID: "later", ExpectedRevision: saved.Revision, ExpectedWitness: saved.SessionWitness, Ops: witnessSummary("New draft"),
	})
	require.NoError(t, err)
	_, err = srv.commitOntologyEditSessionResponse(t.Context(), created.SessionID, save)
	require.NoError(t, err)
	current, err := srv.getOntologyEditSessionResponse(t.Context(), created.SessionID)
	require.NoError(t, err)
	require.Equal(t, later.SessionWitness, current.SessionWitness)

	receiptPath, err := srv.ontologyCommitReceiptPath(created.SessionID, save.RequestID)
	require.NoError(t, err)
	receipt, err := os.ReadFile(receiptPath)
	require.NoError(t, err)
	require.Less(t, len(receipt), 4096)
	require.NotContains(t, string(receipt), "Accepted save")
	require.NotContains(t, string(receipt), "Demo plan summary")
	external := append(data, []byte("\nLater change\n")...)
	require.NoError(t, os.WriteFile(path, external, 0o644))
	restarted := newFixtureServer(t, fixture, nil)
	replay, err := restarted.commitOntologyEditSessionResponse(t.Context(), created.SessionID, save)
	require.NoError(t, err)
	require.Equal(t, saved.CommittedWitness, replay.CommittedWitness)
	require.Equal(t, saved.SessionWitness, replay.SessionWitness)
	require.Equal(t, saved.Revision, replay.Revision)
	require.Nil(t, replay.Plan)
	require.Empty(t, replay.BaseDocuments)
	require.Empty(t, replay.Ops)
	for _, change := range []func(*OntologyEditSessionCommitRequest){
		func(r *OntologyEditSessionCommitRequest) { r.ExpectedWitness = created.SessionWitness },
		func(r *OntologyEditSessionCommitRequest) { r.Snapshot = nil },
		func(r *OntologyEditSessionCommitRequest) { r.Snapshot.Ops = witnessSummary("Not saved") },
		func(r *OntologyEditSessionCommitRequest) { r.Snapshot.BaseDocuments = nil },
		func(r *OntologyEditSessionCommitRequest) { r.Snapshot.SessionID = "other" },
		func(r *OntologyEditSessionCommitRequest) { r.Snapshot.Revision++ },
		func(r *OntologyEditSessionCommitRequest) { r.Snapshot.Version = 2 },
	} {
		reused := guardedSave(staged)
		change(&reused)
		_, err = restarted.commitOntologyEditSessionResponse(t.Context(), created.SessionID, reused)
		require.Error(t, err)
	}
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, external, after)
}

func TestOntologyEditSessions_GuardChecksLiveOpsAndBasesAtSameRevision(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	path := filepath.Join(fixture.root, witnessPlan)
	create := func(value string) OntologyEditSessionResponse {
		t.Helper()
		created, err := srv.createOntologyEditSessionResponse(t.Context(), OntologyEditSessionCreateRequest{
			SessionID: "same-session", Ops: witnessSummary(value),
		})
		require.NoError(t, err)
		return created
	}
	first := create("First")
	require.True(t, srv.deleteOntologyEditSession(first.SessionID))
	second := create("Second")
	require.True(t, srv.deleteOntologyEditSession(second.SessionID))
	external := second.BaseDocuments[0].Content + "\nChanged base\n"
	require.NoError(t, os.WriteFile(path, []byte(external), 0o644))
	live := create("Second")
	require.Equal(t, second.Ops, live.Ops)
	require.NotEqual(t, first.SessionWitness, second.SessionWitness)
	for _, stale := range []OntologyEditSessionResponse{first, second} {
		require.Equal(t, stale.Revision, live.Revision)
		require.NotEqual(t, stale.SessionWitness, live.SessionWitness)
		_, err := srv.stageOntologyEditSessionResponse(t.Context(), live.SessionID, OntologyEditSessionStageRequest{
			RequestID: "stage", ExpectedRevision: stale.Revision, ExpectedWitness: stale.SessionWitness,
			Ops: witnessSummary("Clobber"), Replace: true,
		})
		require.Error(t, err)
		require.True(t, strings.HasPrefix(err.Error(), "edit session witness changed"), err)
		_, err = srv.commitOntologyEditSessionResponse(t.Context(), live.SessionID, guardedSave(stale))
		require.Error(t, err)
		require.True(t, strings.HasPrefix(err.Error(), "edit session witness changed"), err)
	}
	wrong := guardedSave(live)
	wrong.Snapshot.Ops = first.Ops
	_, err := srv.commitOntologyEditSessionResponse(t.Context(), live.SessionID, wrong)
	require.ErrorContains(t, err, "edit session witness changed")
	current, err := srv.getOntologyEditSessionResponse(t.Context(), live.SessionID)
	require.NoError(t, err)
	require.Equal(t, live.SessionWitness, current.SessionWitness)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, external, string(data))

	require.True(t, srv.deleteOntologyEditSession(live.SessionID))
	_, err = srv.commitOntologyEditSessionResponse(t.Context(), live.SessionID, wrong)
	require.Error(t, err)
	_, err = srv.getOntologyEditSessionResponse(t.Context(), live.SessionID)
	require.ErrorContains(t, err, "not found")
	saved, err := srv.commitOntologyEditSessionResponse(t.Context(), live.SessionID, guardedSave(live))
	require.NoError(t, err)
	require.Equal(t, live.SessionWitness, saved.CommittedWitness)
}

func TestOntologyEditSessions_GuardedUnchangedAndInvalidRequests(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	created, err := srv.createOntologyEditSessionResponse(t.Context(), OntologyEditSessionCreateRequest{})
	require.NoError(t, err)
	server := httptest.NewServer(srv.Handler())
	defer server.Close()
	url := server.URL + "/api/v1/edit-sessions/" + created.SessionID
	for _, action := range []string{"/stage", "/commit"} {
		for _, bad := range []map[string]any{{"requestId": " "}, {"expectedRevision": 0}, {"expectedWitness": ""}, {"expectedWitness": nil}} {
			req := map[string]any{"requestId": "invalid", "expectedRevision": created.Revision, "expectedWitness": created.SessionWitness,
				"snapshot": guardedSave(created).Snapshot, "ops": witnessSummary("Rejected")}
			for key, value := range bad {
				req[key] = value
			}
			var failure map[string]any
			postJSONWithStatus(t, url+action, req, http.StatusBadRequest, &failure)
		}
	}
	req := guardedSave(created)
	req.Snapshot.BaseDocuments = []ontology.EditBaseDocument{}
	saved, err := srv.commitOntologyEditSessionResponse(t.Context(), created.SessionID, req)
	require.NoError(t, err)
	require.Equal(t, ontology.CommitOutcomeUnchanged, saved.Outcome)
	require.Equal(t, created.SessionWitness, saved.CommittedWitness)
	require.NotEmpty(t, saved.SessionWitness)
	restarted := newFixtureServer(t, fixture, nil)
	replay, err := restarted.commitOntologyEditSessionResponse(t.Context(), created.SessionID, req)
	require.NoError(t, err)
	require.Equal(t, saved.SessionWitness, replay.SessionWitness)
	require.Equal(t, saved.CommittedWitness, replay.CommittedWitness)
}

func TestOntologyEditSessions_GuardedConflictHasNoSuccessReceipt(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	created, err := srv.createOntologyEditSessionResponse(t.Context(), OntologyEditSessionCreateRequest{Ops: witnessSummary("Draft")})
	require.NoError(t, err)
	path := filepath.Join(fixture.root, witnessPlan)
	external := strings.Replace(created.BaseDocuments[0].Content, "Demo plan summary", "External edit", 1)
	require.NoError(t, os.WriteFile(path, []byte(external), 0o644))
	req := guardedSave(created)
	conflict, err := srv.commitOntologyEditSessionResponse(t.Context(), created.SessionID, req)
	require.NoError(t, err)
	require.Equal(t, ontology.CommitOutcomeConflicted, conflict.Outcome)
	require.Empty(t, conflict.CommittedWitness)
	receipt, err := srv.ontologyCommitReceiptPath(created.SessionID, req.RequestID)
	require.NoError(t, err)
	require.NoFileExists(t, receipt)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, external, string(data))
}

func TestOntologyEditSessions_GuardedStageRacingSave(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	created, err := srv.createOntologyEditSessionResponse(t.Context(), OntologyEditSessionCreateRequest{Ops: witnessSummary("Accepted save")})
	require.NoError(t, err)
	stage := OntologyEditSessionStageRequest{
		RequestID: "stage", ExpectedRevision: created.Revision, ExpectedWitness: created.SessionWitness,
		Ops: witnessSummary("Later draft"), Replace: true,
	}
	start := make(chan struct{})
	done := make(chan struct{})
	var staged OntologyEditSessionResponse
	var stageErr error
	go func() {
		defer close(done)
		<-start
		staged, stageErr = srv.stageOntologyEditSessionResponse(t.Context(), created.SessionID, stage)
	}()
	close(start)
	saved, saveErr := srv.commitOntologyEditSessionResponse(t.Context(), created.SessionID, guardedSave(created))
	<-done
	current, err := srv.getOntologyEditSessionResponse(t.Context(), created.SessionID)
	require.NoError(t, err)
	require.Equal(t, created.Revision+1, current.Revision)
	want := created.BaseDocuments[0].Content
	if stageErr == nil {
		require.ErrorContains(t, saveErr, "edit session revision changed")
		require.Empty(t, saved.CommittedWitness)
		require.Equal(t, staged.SessionWitness, current.SessionWitness)
		require.Equal(t, "Later draft", current.Ops[0].Value)
	} else {
		require.NoError(t, saveErr)
		require.ErrorContains(t, stageErr, "edit session revision changed")
		require.Equal(t, created.SessionWitness, saved.CommittedWitness)
		require.Equal(t, saved.SessionWitness, current.SessionWitness)
		want = strings.Replace(want, "Demo plan summary", "Accepted save", 1)
	}
	data, err := os.ReadFile(filepath.Join(fixture.root, witnessPlan))
	require.NoError(t, err)
	require.Equal(t, want, string(data))
}

func TestOntologyEditSessions_LegacyReceiptCannotConfirmGuardedSave(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	created, err := srv.createOntologyEditSessionResponse(t.Context(), OntologyEditSessionCreateRequest{Ops: witnessSummary("Legacy save")})
	require.NoError(t, err)
	req := guardedSave(created)
	legacy := req
	legacy.ExpectedWitness = ""
	saved, err := srv.commitOntologyEditSessionResponse(t.Context(), created.SessionID, legacy)
	require.NoError(t, err)
	require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
	require.Empty(t, saved.CommittedWitness)
	restarted := newFixtureServer(t, fixture, nil)
	_, err = restarted.commitOntologyEditSessionResponse(t.Context(), created.SessionID, req)
	require.ErrorContains(t, err, "edit session witness changed")
	replay, err := restarted.commitOntologyEditSessionResponse(t.Context(), created.SessionID, legacy)
	require.NoError(t, err)
	require.Equal(t, saved.Revision, replay.Revision)
	require.Empty(t, replay.CommittedWitness)
}

func TestOntologyEditSessions_DuplicateChangedSaveAfterReceiptMiss(t *testing.T) {
	for _, mode := range []string{"guarded", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			fixture := prepareOntologyFixtureVault(t)
			srv := newFixtureServer(t, fixture, nil)
			ctx := t.Context()
			created, err := srv.createOntologyEditSessionResponse(ctx, OntologyEditSessionCreateRequest{Ops: witnessSummary("First save")})
			require.NoError(t, err)
			req := guardedSave(created)
			if mode == "legacy" {
				req.ExpectedWitness = ""
			}

			_, found, err := srv.readOntologyCommitReceipt(created.SessionID, req)
			require.NoError(t, err)
			require.False(t, found)
			defs, err := srv.requireOntologyDefinitions()
			require.NoError(t, err)
			session, err := srv.ensureEditSessionWithWitness(defs, created.SessionID, req.Snapshot, req.ExpectedRevision, req.ExpectedWitness)
			require.NoError(t, err)

			first, err := srv.commitOntologyEditSessionResponse(ctx, created.SessionID, req)
			require.NoError(t, err)
			require.Equal(t, ontology.CommitOutcomeCommitted, first.Outcome)
			later, err := srv.stageOntologyEditSessionResponse(ctx, created.SessionID, OntologyEditSessionStageRequest{
				RequestID: "next", ExpectedRevision: first.Revision, ExpectedWitness: first.SessionWitness, Ops: witnessSummary("Later draft"),
			})
			require.NoError(t, err)
			duplicate, err := srv.commitTransientOntologyEditSession(ctx, session, defs, req)
			require.NoError(t, err)
			require.Equal(t, first.Revision, duplicate.Revision)
			require.Equal(t, first.Outcome, duplicate.Outcome)
			require.Equal(t, first.SessionWitness, duplicate.SessionWitness)
			require.Equal(t, req.ExpectedWitness, duplicate.CommittedWitness)
			require.Nil(t, duplicate.Plan)
			require.Empty(t, duplicate.BaseDocuments)

			for _, change := range []func(*OntologyEditSessionSnapshot){
				func(s *OntologyEditSessionSnapshot) { s.Ops = later.Ops },
				func(s *OntologyEditSessionSnapshot) { s.BaseDocuments = later.BaseDocuments },
			} {
				reused := req
				snapshot := *req.Snapshot
				change(&snapshot)
				reused.Snapshot = &snapshot
				_, err = srv.commitTransientOntologyEditSession(ctx, session, defs, reused)
				require.Error(t, err)
			}
			current, err := srv.getOntologyEditSessionResponse(ctx, created.SessionID)
			require.NoError(t, err)
			require.Equal(t, later.SessionWitness, current.SessionWitness)
			require.Equal(t, later.Ops, current.Ops)
			replay, err := srv.commitOntologyEditSessionResponse(ctx, created.SessionID, req)
			require.NoError(t, err)
			require.Equal(t, first.SessionWitness, replay.SessionWitness)
			data, err := os.ReadFile(filepath.Join(fixture.root, witnessPlan))
			require.NoError(t, err)
			require.Equal(t, strings.Replace(created.BaseDocuments[0].Content, "Demo plan summary", "First save", 1), string(data))
		})
	}
}

func TestOntologyEditSessions_CreateIdentityBelongsOnlyToTheOriginalRevision(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	server := httptest.NewServer(srv.Handler())
	defer server.Close()
	url := server.URL + "/api/v1/edit-sessions"
	var created, preview, staged OntologyEditSessionResponse
	postJSON(t, url, OntologyEditSessionCreateRequest{
		SessionID: "draft", RequestID: "first-create", Ops: witnessSummary("Initial edit"),
	}, &created)
	require.Equal(t, "first-create", created.CreateRequestID)
	url += "/" + created.SessionID
	postJSON(t, url+"/preview", map[string]any{}, &preview)
	require.Equal(t, created.CreateRequestID, preview.CreateRequestID)
	postJSON(t, url+"/stage", OntologyEditSessionStageRequest{
		RequestID: "stage", ExpectedRevision: created.Revision, ExpectedWitness: created.SessionWitness,
		Ops: witnessSummary("Next edit"),
	}, &staged)
	require.Empty(t, staged.CreateRequestID)
	require.True(t, srv.deleteOntologyEditSession(created.SessionID))
	var restored OntologyEditSessionResponse
	postJSON(t, url+"/preview", OntologyEditSessionPreviewRequest{Snapshot: guardedSave(created).Snapshot}, &restored)
	require.Equal(t, created.Revision, restored.Revision)
	require.Equal(t, created.SessionWitness, restored.SessionWitness)
	require.Empty(t, restored.CreateRequestID)
}

func TestOntologyEditSessions_RefusalReleasesOnlyAnUnwrittenSave(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	server := httptest.NewServer(srv.Handler())
	defer server.Close()
	url := server.URL + "/api/v1/edit-sessions"
	keep := OntologyEditOp{ID: "keep", Kind: "setField", Path: "specs/100-demo/spec.md", Field: "summary", Value: "Kept change"}
	var created, staged, saved OntologyEditSessionResponse
	postJSON(t, url, OntologyEditSessionCreateRequest{Ops: append(witnessSummary("Removed"), keep)}, &created)
	url += "/" + created.SessionID
	require.NoError(t, os.Remove(filepath.Join(fixture.root, witnessPlan)))
	var refusal ErrorResponse
	postJSONWithStatus(t, url+"/commit", guardedSave(created), http.StatusBadRequest, &refusal)
	require.Equal(t, "EDIT_COMMIT_REFUSED", refusal.Code)
	postJSON(t, url+"/stage", OntologyEditSessionStageRequest{
		RequestID: "remove", Replace: true, Ops: []OntologyEditOp{keep},
		ExpectedRevision: created.Revision, ExpectedWitness: created.SessionWitness,
	}, &staged)
	save := guardedSave(staged)
	save.RequestID = "save-corrected"
	postJSON(t, url+"/commit", save, &saved)
	require.Equal(t, staged.SessionWitness, saved.CommittedWitness)
	require.NoFileExists(t, filepath.Join(fixture.root, witnessPlan))
	data, err := os.ReadFile(filepath.Join(fixture.root, keep.Path))
	require.NoError(t, err)
	require.Contains(t, string(data), "summary: Kept change")

	receipt, err := srv.ontologyCommitReceiptPath(created.SessionID, save.RequestID)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(receipt, []byte("{"), 0o600))
	var unknown ErrorResponse
	postJSONWithStatus(t, url+"/commit", save, http.StatusBadRequest, &unknown)
	require.NotEqual(t, "EDIT_COMMIT_REFUSED", unknown.Code)
	require.Contains(t, unknown.Error, "read edit commit receipt")

	// After a server restart, a pre-write restore refusal (such as source ownership)
	// confirms no prior receipt exists and returns EDIT_COMMIT_REFUSED.
	ownedEdit := keep
	ownedEdit.Value = "Owned after restart"
	var restarted OntologyEditSessionResponse
	postJSON(t, server.URL+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{Ops: []OntologyEditOp{ownedEdit}}, &restarted)
	require.Len(t, restarted.Ops, 1)
	require.True(t, srv.deleteOntologyEditSession(restarted.SessionID))
	ownershipPath := filepath.Join(fixture.root, ".rhizome", "source-ownership.yml")
	require.NoError(t, os.WriteFile(ownershipPath, []byte("sources:\n  - owner: External\n    reason: Managed externally.\n    paths:\n      - specs/100-demo/spec.md\n"), 0o600))
	var restartRefusal ErrorResponse
	postJSONWithStatus(t, server.URL+"/api/v1/edit-sessions/"+restarted.SessionID+"/commit", guardedSave(restarted), http.StatusBadRequest, &restartRefusal)
	require.Equal(t, "EDIT_COMMIT_REFUSED", restartRefusal.Code)
}
