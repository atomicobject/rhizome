//go:build e2efake

package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/app/agentchat"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/stretchr/testify/require"
)

func TestAgentFakeDelegatesAndAnswersThroughHTTP(t *testing.T) {
	ctx := vaultconfig.WithEnv(t.Context(), testkit.Env(t))
	service, err := agentchat.NewService(ctx, t.TempDir(), newAgentE2EHarnesses())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Close()) })
	server := &Server{agentService: service}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/agent/sessions", server.handleAgentSessions)
	mux.HandleFunc("/api/agent/sessions/", server.handleAgentSessionByID)
	httpServer := httptest.NewServer(mux)
	t.Cleanup(httpServer.Close)
	require.NoError(t, server.SetPageRelayOrigin(httpServer.URL))
	call := func(method, path, body, bearer string, status int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, httpServer.URL+path, strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := httpServer.Client().Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, status, resp.StatusCode, string(data))
		return data
	}

	const sessions = "/api/agent/sessions"
	var created agentchat.SessionResponse
	require.NoError(t, json.Unmarshal(call(http.MethodPost, sessions, `{"title":"Fixture"}`, "", http.StatusOK), &created))
	root := sessions + "/" + created.Session.ID
	call(http.MethodPost, root+"/messages", `{"content":"[e2e:delegate]"}`, "", http.StatusAccepted)
	call(http.MethodPost, root+"/bridge", `{"tool":"orchestrator_capabilities","arguments":{}}`, "wrong-token", http.StatusUnauthorized)
	var tree agentchat.Tree
	require.Eventually(t, func() bool {
		require.NoError(t, json.Unmarshal(call(http.MethodGet, root+"/tree", "", "", http.StatusOK), &tree))
		return len(tree.Nodes) == 2 && tree.Nodes[0].Status == "completed" && tree.Nodes[1].Status == "completed" && !tree.Root.TurnRunning
	}, 5*time.Second, 15*time.Millisecond)
	require.Equal(t, "Child result: Research notes", tree.Nodes[0].Summary)
	require.Equal(t, "Child result: Check links", tree.Nodes[1].Summary)
	require.Positive(t, tree.Cursor)

	// A separate root avoids depending on the timing of the previous delivery turn.
	require.NoError(t, json.Unmarshal(call(http.MethodPost, sessions, `{"title":"Questions"}`, "", http.StatusOK), &created))
	root = sessions + "/" + created.Session.ID
	call(http.MethodPost, root+"/messages", `{"content":"[e2e:child-ask]"}`, "", http.StatusAccepted)
	require.Eventually(t, func() bool {
		require.NoError(t, json.Unmarshal(call(http.MethodGet, root+"/tree", "", "", http.StatusOK), &tree))
		return len(tree.Pending) == 1
	}, 5*time.Second, 15*time.Millisecond)
	pending := tree.Pending[0]
	require.NotEqual(t, created.Session.ID, pending.SessionID)
	require.Equal(t, "Which notes?", pending.Event.Result.Questions[0].Question)
	require.Equal(t, "Scope", pending.Event.Result.Questions[0].Header)
	owner := sessions + "/" + pending.SessionID
	// A person's message to a busy subagent waits for the subagent's next turn.
	call(http.MethodPost, owner+"/messages", `{"content":"[e2e:queue] while running"}`, "", http.StatusAccepted)
	request := owner + "/requests/" + pending.ID
	answer := `{"answers":[{"questionId":"scope","answers":["Only this note"]}]}`
	call(http.MethodPost, request, answer, "", http.StatusOK)
	call(http.MethodPost, request, answer, "", http.StatusConflict)
	require.Eventually(t, func() bool {
		require.NoError(t, json.Unmarshal(call(http.MethodGet, root+"/tree", "", "", http.StatusOK), &tree))
		return len(tree.Pending) == 0 && len(tree.Nodes) == 1 && tree.Nodes[0].Summary == "Ran queued: [e2e:queue] while running"
	}, 5*time.Second, 15*time.Millisecond)
}
