package web

import (
	"errors"
	"net/http"
)

func (s *Server) handleIndexRetry(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writePublicError(w, http.StatusMethodNotAllowed, PublicErrorMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	if !s.runtime.RetryIndex() {
		writePublicError(w, http.StatusServiceUnavailable, PublicErrorIndexInitializing, errors.New("indexing cannot be retried while the runtime starts"))
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"accepted": true})
}
