package web

import (
	"errors"
	"net/http"
	"os"
	"syscall"

	"github.com/atomicobject/rhizome/pkg/app/agentchat"
)

func (s *Server) handleAgentAttachments(w http.ResponseWriter, r *http.Request) {
	if s.agentService == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("agent service unavailable"))
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	defer r.Body.Close()
	attachment, err := s.agentService.SaveAttachment(r.URL.Query().Get("name"), http.MaxBytesReader(w, r.Body, 50<<20))
	var tooLarge *http.MaxBytesError
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, attachment)
	case errors.Is(err, agentchat.ErrInvalidAttachmentName):
		writeError(w, http.StatusBadRequest, err)
	case errors.As(err, &tooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, errors.New("an attachment must be at most 50 MiB"))
	case errors.Is(err, os.ErrPermission), errors.Is(err, syscall.EROFS):
		writeError(w, http.StatusForbidden, errors.New("vault is read-only"))
	default:
		writeError(w, http.StatusInternalServerError, errors.New("could not save attachment"))
	}
}
