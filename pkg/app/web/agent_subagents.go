package web

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"

	"github.com/atomicobject/rhizome/pkg/app/agentchat"
	"github.com/atomicobject/rhizome/pkg/app/agentchat/sessionmcp"
)

func (s *Server) handleAgentBridge(w http.ResponseWriter, r *http.Request, sessionID string) {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !net.ParseIP(host).IsLoopback() || !bearer || token == "" {
		writeJSON(w, http.StatusUnauthorized, sessionmcp.Response{Error: agentchat.ErrPageUnauthorized.Error()})
		return
	}
	defer r.Body.Close()
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var call sessionmcp.Request
	if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
		writeJSON(w, http.StatusBadRequest, sessionmcp.Response{Error: err.Error()})
		return
	}
	text, err := s.agentService.Bridge(r.Context(), sessionID, token, call, s.chatOntologyQuery)
	switch {
	case errors.Is(err, agentchat.ErrPageUnauthorized):
		writeJSON(w, http.StatusUnauthorized, sessionmcp.Response{Error: err.Error()})
	case err != nil:
		writeJSON(w, agentErrorStatus(err), sessionmcp.Response{Error: err.Error()})
	default:
		writeJSON(w, http.StatusOK, sessionmcp.Response{Text: text})
	}
}

func (s *Server) handleAgentInputResponse(w http.ResponseWriter, r *http.Request, sessionID, requestID string) {
	defer r.Body.Close()
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var response agentchat.RespondRequest
	if err := json.NewDecoder(r.Body).Decode(&response); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.agentService.RespondToRequest(sessionID, requestID, response); err != nil {
		writeAgentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"responded": true})
}
