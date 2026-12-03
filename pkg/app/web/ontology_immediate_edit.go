package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

func (s *Server) handlePublicEdits(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writePublicError(w, http.StatusMethodNotAllowed, PublicErrorMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	var req struct {
		Ops []OntologyEditOp `json:"ops"`
	}
	body, err := io.ReadAll(r.Body)
	if err == nil {
		err = json.Unmarshal(body, &req)
	}
	if err != nil {
		writePublicError(w, http.StatusBadRequest, PublicErrorBadRequest, err)
		return
	}
	resp, err := s.applyOntologyEditsResponse(r.Context(), req.Ops)
	if err != nil {
		writePublicError(w, http.StatusBadRequest, PublicErrorBadRequest, err)
		return
	}
	if resp.Status == OntologyEditSessionStatusConflicted {
		writeJSON(w, http.StatusConflict, resp)
		return
	}
	writeJSON(w, http.StatusOK, resp)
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
	session, err := s.prepareOntologyEditSession(ctx, defs, "", ops)
	if err != nil {
		return OntologyEditSessionResponse{}, err
	}
	defer s.deleteOntologyEditSession(session.ID)
	return s.commitTransientOntologyEditSession(ctx, session, defs, "", 0)
}
