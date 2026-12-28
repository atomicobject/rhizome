package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/stretchr/testify/require"
)

type recordingValidationRefreshRequester struct {
	calls   atomic.Int32
	pending atomic.Bool
}

func (r *recordingValidationRefreshRequester) RequestValidationRefresh() {
	r.calls.Add(1)
	r.pending.Store(true)
}
func (r *recordingValidationRefreshRequester) ValidationRefreshPending() bool {
	return r.pending.Load()
}

func TestManualEditReservationsReleaseAndRequestValidationAfterCommit(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	paths := validate.NewRepairPathCoordinator()
	refresh := &recordingValidationRefreshRequester{}
	srv.runtime.SetRepairPathCoordinator(paths)
	srv.runtime.SetValidationRefreshRequester(refresh)
	ctx := context.Background()
	notePath := "specs/100-demo/plan.md"
	op := OntologyEditOp{Kind: "setField", Path: notePath, Field: "summary", Value: "Reserved summary"}

	created, err := srv.createOntologyEditSessionResponse(ctx, OntologyEditSessionCreateRequest{Ops: []OntologyEditOp{op}})
	require.NoError(t, err)
	_, err = paths.ReserveRepairPaths(ctx, srv.validationVaultIdentity(), []string{notePath})
	requireRepairManualOverlap(t, err)

	committed, err := srv.commitOntologyEditSessionResponse(ctx, created.SessionID, OntologyEditSessionCommitRequest{
		RequestID:        "commit-reservation",
		ExpectedRevision: created.Revision,
	})
	require.NoError(t, err)
	require.Equal(t, OntologyEditSessionStatusClean, committed.Status)
	require.Equal(t, int32(1), refresh.calls.Load())
	reservation, err := paths.ReserveRepairPaths(ctx, srv.validationVaultIdentity(), []string{notePath})
	require.NoError(t, err)
	reservation.Release()
}

func TestCommittedEditRequestsValidationWhenWorkspaceRefreshFails(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	refresh := &recordingValidationRefreshRequester{}
	srv.runtime.SetValidationRefreshRequester(refresh)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	committed := OntologyEditSessionResponse{
		SessionID: "saved-session", Revision: 2, Status: OntologyEditSessionStatusClean,
		Outcome:         ontology.CommitOutcomeCommitted,
		TouchedPaths:    []string{"specs/100-demo/plan.md"},
		TouchedNodeRefs: []ontology.NodeRef{{NotePath: "specs/100-demo/plan.md", Kind: ontology.NodeKindNote}},
		Warnings:        []string{"existing warning"},
	}

	events, unsubscribe := srv.globalEvents.Subscribe()
	defer unsubscribe()
	refreshed := srv.refreshCommittedOntologyEdit(ctx, committed, &validate.PostApplyRefreshResult{Paths: committed.TouchedPaths, Domains: []string{"metadata", "ontology"}})
	select {
	case event := <-events:
		t.Fatalf("workspace refresh failure published freshness: %+v", event)
	default:
	}

	require.Equal(t, int32(1), refresh.calls.Load())
	require.Nil(t, refreshed.Workspaces)
	require.Len(t, refreshed.Warnings, 2)
	require.Equal(t, "existing warning", refreshed.Warnings[0])
	require.Contains(t, refreshed.Warnings[1], "refresh touched workspaces:")
}

func TestRepairReservationBlocksManualCreateAndStageWithoutLosingDraft(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	paths := validate.NewRepairPathCoordinator()
	srv.runtime.SetRepairPathCoordinator(paths)
	ctx := context.Background()
	vault := srv.validationVaultIdentity()
	notePath := "specs/100-demo/plan.md"
	reservation, err := paths.ReserveRepairPaths(ctx, vault, []string{notePath})
	require.NoError(t, err)

	_, err = srv.createOntologyEditSessionResponse(ctx, OntologyEditSessionCreateRequest{Ops: []OntologyEditOp{{
		Kind: "setField", Path: notePath, Field: "summary", Value: "Blocked create",
	}}})
	requireRepairManualOverlap(t, err)
	clean, err := srv.createOntologyEditSessionResponse(ctx, OntologyEditSessionCreateRequest{})
	require.NoError(t, err)
	_, err = srv.stageOntologyEditSessionResponse(ctx, clean.SessionID, OntologyEditSessionStageRequest{Ops: []OntologyEditOp{{
		Kind: "setField", Path: notePath, Field: "summary", Value: "Blocked stage",
	}}})
	requireRepairManualOverlap(t, err)
	current, err := srv.getOntologyEditSessionResponse(ctx, clean.SessionID)
	require.NoError(t, err)
	require.Empty(t, current.Ops)

	reservation.Release()
	staged, err := srv.stageOntologyEditSessionResponse(ctx, clean.SessionID, OntologyEditSessionStageRequest{Ops: []OntologyEditOp{{
		Kind: "setField", Path: notePath, Field: "summary", Value: "Allowed stage",
	}}})
	require.NoError(t, err)
	require.Equal(t, OntologyEditSessionStatusDirty, staged.Status)
}

func TestEditSessionHTTPRepairReservationKeepsSourceDraftRetryable(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	paths := validate.NewRepairPathCoordinator()
	srv.runtime.SetRepairPathCoordinator(paths)
	server := httptest.NewServer(srv.Handler())
	defer server.Close()
	sessions := server.URL + "/api/v1/edit-sessions"
	const note = "specs/100-demo/plan.md"
	file := filepath.Join(fixture.root, note)
	source, err := os.ReadFile(file)
	require.NoError(t, err)
	base, err := ontology.BuildDocumentSnapshot(note, string(source), time.Time{})
	require.NoError(t, err)
	ops := []OntologyEditOp{{
		ID: "source:plan", Kind: "setSource", Path: note,
		Markdown: string(source) + "\nTyped during repair.\n", PreviousMarkdown: string(source),
		Expected: &OntologyEditExpected{SourceHash: base.ContentFingerprint, SourceContent: string(source)},
	}}
	snapshot := &OntologyEditSessionSnapshot{
		Version: 3, SessionID: "local-draft", Ops: ops,
		BaseDocuments: []ontology.EditBaseDocument{{
			NotePath: note, Fingerprint: base.ContentFingerprint, Content: string(source),
		}},
	}
	draft := sessions + "/" + snapshot.SessionID
	retry := OntologyEditSessionStageRequest{RequestID: "retry", Ops: ops, Replace: true, Snapshot: snapshot}
	var existing OntologyEditSessionResponse
	postJSON(t, sessions, OntologyEditSessionCreateRequest{}, &existing)
	reservation, err := paths.ReserveRepairPaths(t.Context(), srv.validationVaultIdentity(), []string{note})
	require.NoError(t, err)
	defer reservation.Release()

	for _, tc := range []struct {
		name, url string
		body      any
	}{
		{"create", sessions, OntologyEditSessionCreateRequest{SessionID: snapshot.SessionID, Ops: ops}},
		{"stage", sessions + "/" + existing.SessionID + "/stage", OntologyEditSessionStageRequest{Ops: ops, ExpectedRevision: existing.Revision}},
		{"reload", draft + "/preview", OntologyEditSessionPreviewRequest{Snapshot: snapshot}},
		{"diff", draft + "/diff", OntologyEditSessionPreviewRequest{Snapshot: snapshot}},
		{"commit", draft + "/commit", OntologyEditSessionCommitRequest{Snapshot: snapshot}},
		{"immediate", server.URL + "/api/v1/edits", OntologyEditSessionCreateRequest{Ops: ops}},
		{"stage from backup", draft + "/stage", retry},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var failure struct {
				Code    string                     `json:"code"`
				Details validate.RepairReviewError `json:"details"`
			}
			postJSONWithStatus(t, tc.url, tc.body, http.StatusServiceUnavailable, &failure)
			require.Equal(t, "REPAIR_MANUAL_OVERLAP", failure.Code)
			require.Equal(t, []string{note}, failure.Details.OverlappingPaths)
		})
	}
	var invalid ErrorResponse
	postJSONWithStatus(t, sessions, OntologyEditSessionCreateRequest{Ops: []OntologyEditOp{{
		Kind: "setSource", Path: note, Markdown: "missing source witness",
	}}}, http.StatusBadRequest, &invalid)
	require.Equal(t, PublicErrorBadRequest, invalid.Code)
	var current OntologyEditSessionResponse
	getJSON(t, sessions+"/"+existing.SessionID, &current)
	require.Equal(t, existing.Revision, current.Revision)
	require.Empty(t, current.Ops)
	unchanged, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, source, unchanged)

	reservation.Release()
	var staged, saved OntologyEditSessionResponse
	postJSON(t, draft+"/stage", retry, &staged)
	require.Equal(t, OntologyEditSessionStatusDirty, staged.Status)
	postJSON(t, draft+"/commit", OntologyEditSessionCommitRequest{RequestID: "save", ExpectedRevision: staged.Revision}, &saved)
	require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
	written, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, ops[0].Markdown, string(written))

	ops[0].Markdown = string(source) + "\nLater patch against the old source.\n"
	live := sessions + "/" + existing.SessionID
	postJSON(t, live+"/stage", OntologyEditSessionStageRequest{Ops: ops, ExpectedRevision: existing.Revision}, &staged)
	require.Equal(t, snapshot.BaseDocuments, staged.BaseDocuments)
	var conflict OntologyEditSessionResponse
	postJSONWithStatus(t, live+"/commit", OntologyEditSessionCommitRequest{
		RequestID: "save-later", ExpectedRevision: staged.Revision,
	}, http.StatusConflict, &conflict)
	require.Equal(t, ontology.CommitOutcomeConflicted, conflict.Outcome)
	require.Equal(t, ops[0].Markdown, conflict.Ops[0].Markdown)
	after, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, written, after)

	const (
		otherNote = "specs/100-demo/tasks.md"
		specNote  = "specs/100-demo/spec.md"
	)
	specFile := filepath.Join(fixture.root, specNote)
	specSource, err := os.ReadFile(specFile)
	require.NoError(t, err)
	specBase, err := ontology.BuildDocumentSnapshot(specNote, string(specSource), time.Time{})
	require.NoError(t, err)
	defs, err := srv.requireOntologyDefinitions()
	require.NoError(t, err)
	specProj, err := ontology.ProjectNodeFromSnapshot(specBase, defs.schema, ontology.NodeRef{NotePath: specNote, Kind: ontology.NodeKindNote})
	require.NoError(t, err)
	reqRef := specProj.Fields["requirements"].ChildRefs[0]
	reqProj, err := ontology.ProjectNodeFromSnapshot(specBase, defs.schema, reqRef)
	require.NoError(t, err)
	blocks := ontology.BuildNodeBody(reqProj, defs.schema)
	require.NotEmpty(t, blocks)
	require.Equal(t, ontology.NodeBodyBlockKindNarrative, blocks[0].Kind)

	tasksOp := OntologyEditOp{
		ID: "field:tasks:summary", Kind: "setField", Path: otherNote, Field: "summary", Value: "Kept edit",
	}
	narrativeOp := OntologyEditOp{
		ID:               "narrative:spec:requirements",
		Kind:             "setNarrative",
		Path:             reqRef.String(),
		NodeID:           reqRef.NodeID,
		RangeStart:       blocks[0].Range.Start,
		RangeEnd:         blocks[0].Range.End,
		PreviousMarkdown: blocks[0].Markdown,
		Markdown:         "- Must support ontology browsing while repair runs.\n- See [[plan]] for execution.\n- ![[quickstart]]",
		Expected:         &OntologyEditExpected{SourceHash: specBase.ContentFingerprint, SourceContent: string(specSource)},
	}
	var narrativeSession OntologyEditSessionResponse
	postJSON(t, sessions, OntologyEditSessionCreateRequest{Ops: []OntologyEditOp{tasksOp}}, &narrativeSession)
	specReservation, err := paths.ReserveRepairPaths(t.Context(), srv.validationVaultIdentity(), []string{specNote})
	require.NoError(t, err)
	defer specReservation.Release()

	narrativeURL := sessions + "/" + narrativeSession.SessionID
	var blocked struct {
		Code    string                     `json:"code"`
		Details validate.RepairReviewError `json:"details"`
	}
	postJSONWithStatus(t, narrativeURL+"/stage", OntologyEditSessionStageRequest{
		Ops:              []OntologyEditOp{narrativeOp},
		ExpectedRevision: narrativeSession.Revision,
	}, http.StatusServiceUnavailable, &blocked)
	require.Equal(t, "REPAIR_MANUAL_OVERLAP", blocked.Code)
	require.Equal(t, []string{specNote}, blocked.Details.OverlappingPaths)

	repairedSpec := strings.Replace(string(specSource), strings.TrimRight(blocks[0].Markdown, "\n"), "- Repaired requirement prose.\n- See [[plan]] for execution.\n- ![[quickstart]]", 1)
	require.NotEqual(t, string(specSource), repairedSpec)
	require.NoError(t, os.WriteFile(specFile, []byte(repairedSpec), 0o644))
	specReservation.Release()

	var narrativeStaged OntologyEditSessionResponse
	postJSON(t, narrativeURL+"/stage", OntologyEditSessionStageRequest{
		Ops:              []OntologyEditOp{tasksOp, narrativeOp},
		ExpectedRevision: narrativeSession.Revision,
		Replace:          true,
	}, &narrativeStaged)
	require.Contains(t, narrativeStaged.BaseDocuments, ontology.EditBaseDocument{
		NotePath: specNote, Fingerprint: specBase.ContentFingerprint, Content: string(specSource),
	})
	var narrativeConflict OntologyEditSessionResponse
	postJSONWithStatus(t, narrativeURL+"/commit", OntologyEditSessionCommitRequest{
		RequestID: "save-narrative", ExpectedRevision: narrativeStaged.Revision,
	}, http.StatusConflict, &narrativeConflict)
	require.Equal(t, ontology.CommitOutcomeConflicted, narrativeConflict.Outcome)
	require.Len(t, narrativeConflict.Ops, 2)
	require.Equal(t, narrativeOp.Markdown, narrativeConflict.Ops[1].Markdown)
	specAfter, err := os.ReadFile(specFile)
	require.NoError(t, err)
	require.Equal(t, repairedSpec, string(specAfter))
}

func TestDeletingEditSessionRejectsAnOperationWaitingOnItsOldPointer(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	paths := validate.NewRepairPathCoordinator()
	srv.runtime.SetRepairPathCoordinator(paths)
	ctx := context.Background()
	notePath := "specs/100-demo/plan.md"
	created, err := srv.createOntologyEditSessionResponse(ctx, OntologyEditSessionCreateRequest{
		Ops: []OntologyEditOp{{Kind: "setField", Path: notePath, Field: "summary", Value: "Reserved summary"}},
	})
	require.NoError(t, err)
	session, ok := srv.ontologyEditSession(created.SessionID)
	require.True(t, ok)

	session.mu.Lock()
	operationReady := make(chan struct{})
	operationResult := make(chan error, 1)
	go func() {
		close(operationReady)
		lockErr := session.lockLive()
		if lockErr == nil {
			session.mu.Unlock()
		}
		operationResult <- lockErr
	}()
	<-operationReady
	deleted := make(chan bool, 1)
	go func() { deleted <- srv.deleteOntologyEditSession(created.SessionID) }()
	require.Eventually(t, session.deleted.Load, time.Second, time.Millisecond)
	session.mu.Unlock()

	require.ErrorContains(t, <-operationResult, "not found")
	require.True(t, <-deleted)
	reservation, err := paths.ReserveRepairPaths(ctx, srv.validationVaultIdentity(), []string{notePath})
	require.NoError(t, err)
	reservation.Release()
}

func TestRestoredEditSessionReservesSnapshotPaths(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	paths := validate.NewRepairPathCoordinator()
	srv.runtime.SetRepairPathCoordinator(paths)
	ctx := context.Background()
	notePath := "specs/100-demo/plan.md"
	source, err := os.ReadFile(filepath.Join(fixture.root, filepath.FromSlash(notePath)))
	require.NoError(t, err)
	document, err := ontology.BuildDocumentSnapshot(notePath, string(source), time.Time{})
	require.NoError(t, err)
	snapshot := &OntologyEditSessionSnapshot{
		Version: 3, Revision: 1, SessionID: "restored",
		Ops: []OntologyEditOp{{
			ID: "field:summary", Kind: "setField", Path: notePath, Field: "summary",
			FieldValue: &OntologyEditFieldValue{Kind: "scalar", Scalar: "Recovered summary"},
			Expected: &OntologyEditExpected{
				Field:         &OntologyEditFieldValue{Kind: "scalar", Scalar: "Demo plan summary"},
				SourceHash:    document.ContentFingerprint,
				SourceContent: string(source),
			},
		}},
		BaseDocuments: []ontology.EditBaseDocument{{
			NotePath: notePath, Fingerprint: document.ContentFingerprint, Content: string(source),
		}},
	}

	_, err = srv.previewOntologyEditSessionResponse(ctx, "restored", OntologyEditSessionPreviewRequest{Snapshot: snapshot})
	require.NoError(t, err)
	_, err = paths.ReserveRepairPaths(ctx, srv.validationVaultIdentity(), []string{notePath})
	requireRepairManualOverlap(t, err)
}

func requireRepairManualOverlap(t *testing.T, err error) {
	t.Helper()
	var reviewErr *validate.RepairReviewError
	require.ErrorAs(t, err, &reviewErr)
	require.Equal(t, validate.RepairReviewErrorManualOverlap, reviewErr.Code)
}
