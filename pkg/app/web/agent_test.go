package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/atomicobject/rhizome/internal/testkit"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/agentchat"
	"github.com/atomicobject/rhizome/pkg/app/tasks"
	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"

	"github.com/stretchr/testify/require"
)

func TestAgentSettingsEndpointUsesHarnessStatuses(t *testing.T) {
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	root := filepath.Join(t.TempDir(), "config")
	file := filepath.Join(root, "config.yml")
	env.CLIConfigFile = file

	fake := &harnesstest.Harness{StatusResult: harness.Status{
		Installed: true, LoggedIn: true, Version: "codex-test", Models: []harness.ModelOption{{ID: "gpt-test", DisplayName: "gpt-test", Efforts: []string{"high"}}},
	}}
	service, err := agentchat.NewService(vaultconfig.WithEnv(context.Background(), env), t.TempDir(), map[harness.Kind]harness.Harness{harness.KindCodex: fake})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Close()) })
	server := &Server{agentService: service}

	get := httptest.NewRequest(http.MethodGet, "/api/agent/settings", nil)
	getResponse := httptest.NewRecorder()
	server.handleAgentSettings(getResponse, get)
	require.Equal(t, http.StatusOK, getResponse.Code)
	var response agentchat.SettingsResponse
	require.NoError(t, json.Unmarshal(getResponse.Body.Bytes(), &response))
	require.Equal(t, harness.KindCodex, response.Resolved.Harness)
	require.Equal(t, "first available", response.Resolved.Reason)
	require.Equal(t, []harness.ModelOption{{ID: "gpt-test", DisplayName: "gpt-test", Efforts: []string{"high"}}}, response.Harnesses[0].Status.Models)

	body := []byte(`{"settings":{"harness":"codex","harnesses":{"codex":{"model":" gpt-test ","permissionMode":"invalid"}}}}`)
	put := httptest.NewRequest(http.MethodPut, "/api/agent/settings", bytes.NewReader(body))
	putResponse := httptest.NewRecorder()
	server.handleAgentSettings(putResponse, put)
	require.Equal(t, http.StatusOK, putResponse.Code)
	require.NoError(t, json.Unmarshal(putResponse.Body.Bytes(), &response))
	require.Equal(t, "configured", response.Resolved.Reason)
	require.Equal(t, "gpt-test", response.Settings.Harnesses[harness.KindCodex].Model)
	require.Equal(t, harness.PermissionAuto, response.Settings.Harnesses[harness.KindCodex].PermissionMode)
}

func TestParseAgentApprovalAndInterruptPaths(t *testing.T) {
	sessionID, action, err := parseAgentSessionPath("/api/agent/sessions/agt-1/approvals/request-1")
	require.NoError(t, err)
	require.Equal(t, "agt-1", sessionID)
	require.Equal(t, "approvals/request-1", action)

	sessionID, action, err = parseAgentSessionPath("/api/agent/sessions/agt-1/interrupt")
	require.NoError(t, err)
	require.Equal(t, "agt-1", sessionID)
	require.Equal(t, "interrupt", action)
}

func TestWriteAgentErrorUsesConflictStatus(t *testing.T) {
	response := httptest.NewRecorder()
	writeAgentError(response, agentchat.ErrConflict)
	require.Equal(t, http.StatusConflict, response.Code)
}

func TestAgentMessageEndpointReturnsAcceptedAndTurnSurvivesRequest(t *testing.T) {
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	root := filepath.Join(t.TempDir(), "config")
	file := filepath.Join(root, "config.yml")
	env.CLIConfigFile = file
	_, err := agentchat.SaveChoice(env, agentchat.Settings{Harness: harness.KindCodex})
	require.NoError(t, err)

	fakeSession := harnesstest.NewSession()
	fakeSession.SessionID = "fake-thread"
	fake := &harnesstest.Harness{
		StatusResult: harness.Status{Installed: true, LoggedIn: true},
		Session:      fakeSession,
	}
	service, err := agentchat.NewService(vaultconfig.WithEnv(context.Background(), env), t.TempDir(), map[harness.Kind]harness.Harness{harness.KindCodex: fake})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Close()) })
	created, err := service.CreateSession(vaultconfig.WithEnv(context.Background(), env), "Async endpoint")
	require.NoError(t, err)
	server := &Server{agentService: service}

	requestCtx, cancel := context.WithCancel(vaultconfig.WithEnv(context.Background(), env))
	request := httptest.NewRequest(http.MethodPost, "/api/agent/sessions/"+created.Session.ID+"/messages", bytes.NewBufferString(`{"content":"ping"}`)).WithContext(requestCtx)
	response := httptest.NewRecorder()
	server.handleAgentSessionByID(response, request)
	require.Equal(t, http.StatusAccepted, response.Code)
	var accepted agentchat.SendMessageResponse
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &accepted))
	require.True(t, accepted.Session.TurnRunning)
	require.Equal(t, "fake-thread", accepted.Session.HarnessSessionID)
	cancel()

	fakeSession.Emit(harness.Event{Kind: harness.EventTurnStarted, TurnID: "turn-1"})
	fakeSession.Emit(harness.Event{Kind: harness.EventAssistantTextDelta, TurnID: "turn-1", Text: "pong"})
	fakeSession.Emit(harness.Event{Kind: harness.EventTurnCompleted, TurnID: "turn-1"})
	require.Eventually(t, func() bool {
		persisted, getErr := service.GetSession(vaultconfig.WithEnv(context.Background(), env), created.Session.ID)
		return getErr == nil && !persisted.Session.TurnRunning && len(persisted.Messages) == 2
	}, time.Second, 10*time.Millisecond)
}

type overlappingAgentEventSource struct {
	broker *agentchat.Broker
	event  agentchat.Event
}

func (s *overlappingAgentEventSource) Subscribe(sessionID string) (<-chan agentchat.Event, func()) {
	return s.broker.Subscribe(sessionID)
}

func (s *overlappingAgentEventSource) EventsAfter(context.Context, string, int64) ([]agentchat.Event, error) {
	s.broker.Publish(s.event)
	return []agentchat.Event{s.event}, nil
}

func TestAgentEventStreamDeliversReplaySubscribeOverlapOnce(t *testing.T) {
	source := &overlappingAgentEventSource{
		broker: agentchat.NewBroker(),
		event:  agentchat.Event{ID: 7, SessionID: "agt-1", Type: "turn-completed"},
	}
	stream, err := newAgentEventStream(context.Background(), source, "agt-1", 0)
	require.NoError(t, err)
	t.Cleanup(stream.close)

	event, ok := stream.next(context.Background())
	require.True(t, ok)
	require.Equal(t, int64(7), event.ID)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, ok = stream.next(ctx)
	require.False(t, ok)
}

func TestAgentSessionReadDeleteAndSSEMissingReturnNotFound(t *testing.T) {
	service, err := agentchat.NewService(context.Background(), t.TempDir(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Close()) })
	server := &Server{agentService: service}

	for _, test := range []struct {
		name   string
		method string
		path   string
	}{
		{name: "get", method: http.MethodGet, path: "/api/agent/sessions/missing"},
		{name: "delete", method: http.MethodDelete, path: "/api/agent/sessions/missing"},
		{name: "events", method: http.MethodGet, path: "/api/agent/sessions/missing/events"},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			server.handleAgentSessionByID(response, httptest.NewRequest(test.method, test.path, nil))
			require.Equal(t, http.StatusNotFound, response.Code)
			require.NotEqual(t, "text/event-stream", response.Header().Get("Content-Type"))
		})
	}
}

func TestAgentEventsHonorsLastEventIDAndWritesSSEIDs(t *testing.T) {
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	root := filepath.Join(t.TempDir(), "config")
	file := filepath.Join(root, "config.yml")
	env.CLIConfigFile = file
	_, err := agentchat.SaveChoice(env, agentchat.Settings{Harness: harness.KindCodex})
	require.NoError(t, err)

	fakeSession := harnesstest.NewSession()
	fakeSession.SessionID = "fake-thread"
	driver := &harnesstest.Harness{
		StatusResult: harness.Status{Installed: true, LoggedIn: true},
		Session:      fakeSession,
	}
	service, err := agentchat.NewService(vaultconfig.WithEnv(context.Background(), env), t.TempDir(), map[harness.Kind]harness.Harness{harness.KindCodex: driver})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Close()) })
	created, err := service.CreateSession(vaultconfig.WithEnv(context.Background(), env), "SSE cursor")
	require.NoError(t, err)
	_, err = service.SendMessage(vaultconfig.WithEnv(context.Background(), env), created.Session.ID, "ping")
	require.NoError(t, err)
	fakeSession.Emit(harness.Event{Kind: harness.EventTurnStarted, TurnID: "turn-1"})
	fakeSession.Emit(harness.Event{Kind: harness.EventAssistantTextDelta, TurnID: "turn-1", Text: "pong"})
	fakeSession.Emit(harness.Event{Kind: harness.EventTurnCompleted, TurnID: "turn-1"})

	var persisted []agentchat.Event
	require.Eventually(t, func() bool {
		persisted, err = service.EventsAfter(vaultconfig.WithEnv(context.Background(), env), created.Session.ID, 0)
		// The stored message, then the turn's three events.
		return err == nil && len(persisted) == 4
	}, time.Second, 10*time.Millisecond)
	persisted = persisted[1:]

	server := &Server{agentService: service}
	httpServer := httptest.NewServer(http.HandlerFunc(server.handleAgentSessionByID))
	defer httpServer.Close()
	ctx, cancel := context.WithCancel(vaultconfig.WithEnv(context.Background(), env))
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, httpServer.URL+"/api/agent/sessions/"+created.Session.ID+"/events?after=0", nil)
	require.NoError(t, err)
	request.Header.Set("Last-Event-ID", strconv.FormatInt(persisted[1].ID, 10))
	response, err := httpServer.Client().Do(request)
	require.NoError(t, err)
	defer response.Body.Close()

	// Headers arrive after session and replay admission; bound only stream collection.
	timer := time.AfterFunc(20*time.Millisecond, cancel)
	defer timer.Stop()
	body, readErr := io.ReadAll(response.Body)
	require.Equal(t, http.StatusOK, response.StatusCode, "response body: %s", body)
	require.ErrorIs(t, readErr, context.Canceled, "response body: %s", body)
	require.Contains(t, string(body), fmt.Sprintf("id: %d\n", persisted[2].ID))
	require.NotContains(t, string(body), fmt.Sprintf("id: %d\n", persisted[0].ID))
	require.NotContains(t, string(body), fmt.Sprintf("id: %d\n", persisted[1].ID))
}

func TestAgentSettingsRefreshProbesAgain(t *testing.T) {
	env := testkit.Env(t)
	env.CLIConfigFile = filepath.Join(t.TempDir(), "config.yml")
	fake := &harnesstest.Harness{StatusResult: harness.Status{Installed: false}}
	service, err := agentchat.NewService(vaultconfig.WithEnv(context.Background(), env), t.TempDir(), map[harness.Kind]harness.Harness{harness.KindCodex: fake})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Close()) })
	server := &Server{agentService: service}

	installed := func(target string) bool {
		recorder := httptest.NewRecorder()
		server.handleAgentSettings(recorder, httptest.NewRequest(http.MethodGet, target, nil))
		require.Equal(t, http.StatusOK, recorder.Code)
		var response agentchat.SettingsResponse
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
		return response.Harnesses[0].Status.Installed
	}

	require.False(t, installed("/api/agent/settings"))
	fake.StatusResult = harness.Status{Installed: true, LoggedIn: true}
	require.False(t, installed("/api/agent/settings"), "a plain read keeps the cached probe")
	require.True(t, installed("/api/agent/settings?refresh=1"), "refresh probes the harness again")
}

func TestScheduledTaskChatHydratesEvidence(t *testing.T) {
	env := testkit.Env(t)
	env.CLIConfigFile = filepath.Join(env.ConfigDir, "config.yml")
	_, err := agentchat.SaveChoice(env, agentchat.Settings{Harness: harness.KindCodex})
	require.NoError(t, err)
	ctx := vaultconfig.WithEnv(t.Context(), env)
	fake := &harnesstest.Harness{StatusResult: harness.Status{Installed: true, LoggedIn: true}, Session: harnesstest.NewSession()}
	service, err := agentchat.NewService(ctx, t.TempDir(), map[harness.Kind]harness.Harness{harness.KindCodex: fake})
	require.NoError(t, err)
	defer service.Close()
	api := &fakeTasks{report: tasks.Report{DefaultLand: "in-place", Tasks: []tasks.TaskStatus{{ID: "tend", Name: "Tend notes"}}}}
	server, _ := newTasksTestServer(api)
	server.agentService = service
	getCode, _ := serveTasks(t, server, http.MethodGet, "/api/tasks/chat/tend", "")
	require.Equal(t, http.StatusNotFound, getCode)
	code, payload := serveTasks(t, server, http.MethodPost, "/api/tasks/chat/tend", "")
	require.Equal(t, http.StatusOK, code, payload)
	session := payload["session"].(map[string]any)
	require.Equal(t, "Tend notes", session["title"])
	require.Equal(t, "tend", session["scheduledTaskId"])
	id := session["id"].(string)
	send := func(task, run string) int {
		body := fmt.Sprintf(`{"content":"review","taskRunRef":{"taskId":%q,"scope":"run","runId":%q,"pushed":true,"summary":"forged","definitionPath":"forged"}}`, task, run)
		req := httptest.NewRequest(http.MethodPost, "/api/agent/sessions/"+id+"/messages", bytes.NewBufferString(body)).WithContext(ctx)
		rec := httptest.NewRecorder()
		server.handleAgentSessionByID(rec, req)
		return rec.Code
	}
	require.Equal(t, http.StatusBadRequest, send("other", taskRunID))
	require.Equal(t, http.StatusBadRequest, send("tend", "bad"))
	api.detailErr = tasks.ErrRunNotFound
	require.Equal(t, http.StatusNotFound, send("tend", taskRunID))
	api.detailErr = nil
	api.detail.Run.Task = "other"
	require.Equal(t, http.StatusBadRequest, send("tend", taskRunID))
	api.detail.Run.RunRecord = tasks.RunRecord{ID: taskRunID, Task: "tend", Landed: "abc", Worktree: filepath.Join(t.TempDir(), "gone"), Result: &tasks.RunResult{Summary: "verified"}}
	require.Equal(t, http.StatusAccepted, send("tend", taskRunID))
	stored, err := service.GetSession(ctx, id)
	require.NoError(t, err)
	require.Len(t, stored.Messages, 1)
	ref := stored.Messages[0].TaskRunRef
	require.NotNil(t, ref)
	require.Equal(t, "verified", ref.Summary)
	require.Equal(t, "abc", ref.Landed)
	require.False(t, ref.Pushed)
	require.Empty(t, ref.DefinitionPath)
	require.NotNil(t, ref.WorktreeExists)
	require.False(t, *ref.WorktreeExists)
	future, _, err := server.hydrateTaskRef(ctx, id, agentchat.TaskRunRef{TaskID: "tend", Scope: "future", RunID: taskRunID, Pushed: true})
	require.NoError(t, err)
	require.Empty(t, future.RunID)
	require.False(t, future.Pushed)
	require.Equal(t, ".rhizome/tasks/tend.yml", future.DefinitionPath)
	require.Equal(t, "origin/main", future.PrimaryRef)
	require.Equal(t, "in-place", future.DefaultLand)
	fake.StatusResult = harness.Status{}
	service.ForgetHarnessStatus()
	reopened, err := service.EnsureTaskSession(ctx, "tend", "Tend notes")
	require.NoError(t, err)
	require.Equal(t, id, reopened.Session.ID)
	require.Equal(t, stored.Messages, reopened.Messages)
	getCode, getPayload := serveTasks(t, server, http.MethodGet, "/api/tasks/chat/tend", "")
	require.Equal(t, http.StatusOK, getCode, getPayload)
	require.Equal(t, id, getPayload["session"].(map[string]any)["id"])
}
