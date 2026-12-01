package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/atomicobject/rhizome/pkg/app/agentchat"
	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	"github.com/stretchr/testify/require"
)

func TestHandleAgentSkills(t *testing.T) {
	service, err := agentchat.NewService(context.Background(), t.TempDir(), map[harness.Kind]harness.Harness{
		harness.KindClaude: &harnesstest.Harness{
			StatusResult: harness.Status{Installed: true, LoggedIn: true},
			Skills:       []harness.Skill{{Name: "claude-skill", Description: "Claude only", Scope: "user"}},
		},
		harness.KindCodex: &harnesstest.Harness{
			StatusResult: harness.Status{Installed: true, LoggedIn: true},
			Skills:       []harness.Skill{{Name: "codex-skill", Description: "Codex only", Scope: "user"}},
		},
	})
	require.NoError(t, err)
	defer service.Close()

	server := &Server{agentService: service, mux: http.NewServeMux()}
	server.registerRoutes()
	handler := server.Handler()

	newLoopbackReq := func(method, target string) *http.Request {
		req := httptest.NewRequest(method, target, nil)
		req.Host = "127.0.0.1:8080"
		req.RemoteAddr = "127.0.0.1:54321"
		return req
	}

	for _, tc := range []struct {
		kind harness.Kind
		want string
	}{
		{harness.KindClaude, "claude-skill"},
		{harness.KindCodex, "codex-skill"},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, newLoopbackReq(http.MethodGet, "/api/agent/skills?harness="+string(tc.kind)))
		require.Equal(t, http.StatusOK, rec.Code)
		var resp agentchat.SkillsResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		require.Equal(t, tc.kind, resp.Harness)
		require.Len(t, resp.Skills, 1)
		require.Equal(t, tc.want, resp.Skills[0].Name)
	}

	postRec := httptest.NewRecorder()
	handler.ServeHTTP(postRec, newLoopbackReq(http.MethodPost, "/api/agent/skills"))
	require.Equal(t, http.StatusMethodNotAllowed, postRec.Code)

	badRec := httptest.NewRecorder()
	handler.ServeHTTP(badRec, newLoopbackReq(http.MethodGet, "/api/agent/skills?harness=unknown"))
	require.Equal(t, http.StatusBadRequest, badRec.Code)
	var errBody map[string]any
	require.NoError(t, json.Unmarshal(badRec.Body.Bytes(), &errBody))
	require.Contains(t, errBody["error"], "unavailable")

	deniedRec := httptest.NewRecorder()
	deniedReq := httptest.NewRequest(http.MethodGet, "/api/agent/skills?harness=claude", nil)
	deniedReq.Host = "evil.example:8080"
	deniedReq.RemoteAddr = "198.51.100.10:54321"
	handler.ServeHTTP(deniedRec, deniedReq)
	require.Equal(t, http.StatusForbidden, deniedRec.Code)
}
