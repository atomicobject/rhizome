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

	server := &Server{agentService: service}

	for _, tc := range []struct {
		kind harness.Kind
		want string
	}{
		{harness.KindClaude, "claude-skill"},
		{harness.KindCodex, "codex-skill"},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/agent/skills?harness="+string(tc.kind), nil)
		server.handleAgentSkills(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		var resp agentchat.SkillsResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		require.Equal(t, tc.kind, resp.Harness)
		require.Len(t, resp.Skills, 1)
		require.Equal(t, tc.want, resp.Skills[0].Name)
	}

	postRec := httptest.NewRecorder()
	server.handleAgentSkills(postRec, httptest.NewRequest(http.MethodPost, "/api/agent/skills", nil))
	require.Equal(t, http.StatusMethodNotAllowed, postRec.Code)

	badRec := httptest.NewRecorder()
	server.handleAgentSkills(badRec, httptest.NewRequest(http.MethodGet, "/api/agent/skills?harness=unknown", nil))
	require.Equal(t, http.StatusBadRequest, badRec.Code)
}
