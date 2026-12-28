package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/atomicobject/rhizome/pkg/sourcetxn"
	"github.com/atomicobject/rhizome/pkg/validate"
)

const maxImmediateEditBodyBytes = 1 << 20

func (s *Server) handlePublicEdits(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writePublicError(w, http.StatusMethodNotAllowed, PublicErrorMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	var req struct {
		Ops []OntologyEditOp `json:"ops"`
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImmediateEditBodyBytes))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writePublicError(w, http.StatusRequestEntityTooLarge, PublicErrorBadRequest, err)
		return
	}
	if err == nil {
		err = json.Unmarshal(body, &req)
	}
	if err != nil {
		writePublicError(w, http.StatusBadRequest, PublicErrorBadRequest, err)
		return
	}
	resp, err := s.applyOntologyEditsResponse(r.Context(), req.Ops)
	writePublicEditCommit(w, resp, err)
}

func editNeedsRecovery(err error) bool {
	var recovery *sourcetxn.RecoveryRequiredError
	return errors.As(err, &recovery)
}

func editRepairManualOverlap(err error) (*validate.RepairReviewError, bool) {
	var reviewErr *validate.RepairReviewError
	if errors.As(err, &reviewErr) && reviewErr.Code == validate.RepairReviewErrorManualOverlap {
		return reviewErr, true
	}
	return nil, false
}

type editCommitRefusal struct{ error }

func (req OntologyEditSessionCommitRequest) refusedBeforeWrite(err error) error {
	if req.ExpectedWitness == "" || editNeedsRecovery(err) {
		return err
	}
	if _, ok := editRepairManualOverlap(err); ok {
		return err
	}
	return editCommitRefusal{err}
}

func writePublicEditError(w http.ResponseWriter, err error) {
	if editNeedsRecovery(err) {
		writePublicError(w, http.StatusServiceUnavailable, "EDIT_RECOVERY_REQUIRED", errors.New("Rhizome must recover the interrupted save before it can confirm which changes were written"))
		return
	}
	if reviewErr, ok := editRepairManualOverlap(err); ok {
		writePublicErrorDetails(w, http.StatusServiceUnavailable, strings.ToUpper(string(reviewErr.Code)), reviewErr, reviewErr)
		return
	}
	var refused editCommitRefusal
	if errors.As(err, &refused) {
		writePublicError(w, http.StatusBadRequest, "EDIT_COMMIT_REFUSED", err)
		return
	}
	writePublicError(w, http.StatusBadRequest, PublicErrorBadRequest, err)
}

func writePublicEditCommit(w http.ResponseWriter, resp OntologyEditSessionResponse, err error) {
	switch {
	case err != nil:
		writePublicEditError(w, err)
	case resp.Status == OntologyEditSessionStatusConflicted:
		writeJSON(w, http.StatusConflict, resp)
	default:
		writeJSON(w, http.StatusOK, resp)
	}
}

func (s *Server) applyOntologyEditsResponse(ctx context.Context, ops []OntologyEditOp) (OntologyEditSessionResponse, error) {
	if len(ops) == 0 {
		return OntologyEditSessionResponse{}, errors.New("ops are required")
	}
	if err := s.recoverPendingOntologyEditRepairs(ctx); err != nil {
		return OntologyEditSessionResponse{}, err
	}
	defs, err := s.requireOntologyDefinitions()
	if err != nil {
		return OntologyEditSessionResponse{}, err
	}
	session, err := s.prepareOntologyEditSession(ctx, defs, OntologyEditSessionCreateRequest{Ops: ops})
	if err != nil {
		return OntologyEditSessionResponse{}, err
	}
	defer s.deleteOntologyEditSession(session.ID)
	return s.commitTransientOntologyEditSession(ctx, session, defs, OntologyEditSessionCommitRequest{})
}
