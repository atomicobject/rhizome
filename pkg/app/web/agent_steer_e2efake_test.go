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

func TestAgentFakeSteersQueuesAndRetriesThroughHTTP(t *testing.T) {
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
	call := func(method, path, body string, status int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, httpServer.URL+path, strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		resp, err := httpServer.Client().Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, status, resp.StatusCode, string(data))
		return data
	}
	newChat := func(title string) string {
		var created agentchat.SessionResponse
		require.NoError(t, json.Unmarshal(call(http.MethodPost, "/api/agent/sessions", `{"title":"`+title+`"}`, http.StatusOK), &created))
		return "/api/agent/sessions/" + created.Session.ID
	}
	read := func(chat string) agentchat.SessionResponse {
		var thread agentchat.SessionResponse
		require.NoError(t, json.Unmarshal(call(http.MethodGet, chat, "", http.StatusOK), &thread))
		return thread
	}
	holding := func(chat string) func() bool {
		return func() bool {
			for _, event := range read(chat).Events {
				if event.Type == "turn-started" {
					return true
				}
			}
			return false
		}
	}
	replied := func(chat, text string) func() bool {
		return func() bool {
			thread := read(chat)
			last := thread.Messages[len(thread.Messages)-1]
			return !thread.Session.TurnRunning && last.Role == "assistant" && last.Content == text
		}
	}

	steered := newChat("Steer")
	call(http.MethodPost, steered+"/messages", `{"content":"[e2e:hold]"}`, http.StatusAccepted)
	require.Eventually(t, holding(steered), 5*time.Second, 15*time.Millisecond)
	call(http.MethodPost, steered+"/messages", `{"content":"also check links"}`, http.StatusAccepted)
	require.Eventually(t, replied(steered, "Steered: also check links"), 5*time.Second, 15*time.Millisecond)

	queued := newChat("Queue")
	call(http.MethodPost, queued+"/messages", `{"content":"[e2e:hold]"}`, http.StatusAccepted)
	require.Eventually(t, holding(queued), 5*time.Second, 15*time.Millisecond)
	call(http.MethodPost, queued+"/messages", `{"content":"[e2e:queue] later"}`, http.StatusAccepted)
	thread := read(queued)
	require.True(t, thread.Messages[len(thread.Messages)-1].Queued)
	require.Eventually(t, replied(queued, "Ran queued: [e2e:queue] later"), 5*time.Second, 15*time.Millisecond)

	failing := newChat("Retry")
	call(http.MethodPost, failing+"/retry", "", http.StatusConflict)
	call(http.MethodPost, failing+"/messages", `{"content":"[e2e:fail-once] flaky"}`, http.StatusAccepted)
	require.Eventually(t, func() bool {
		thread := read(failing)
		for _, event := range thread.Events {
			if event.Type == "error" && !thread.Session.TurnRunning {
				require.Contains(t, event.Content, "stopped this turn with an error")
				require.Contains(t, event.Error, "overloaded")
				return true
			}
		}
		return false
	}, 5*time.Second, 15*time.Millisecond)
	call(http.MethodPost, failing+"/retry", "", http.StatusAccepted)
	require.Eventually(t, replied(failing, "Recovered after retry."), 5*time.Second, 15*time.Millisecond)
	require.Len(t, read(failing).Messages, 2, "the retry sent the stored message again")
	call(http.MethodPost, failing+"/retry", "", http.StatusConflict)
}
