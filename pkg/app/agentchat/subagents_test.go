package agentchat

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/agentchat/sessionmcp"
	"github.com/atomicobject/rhizome/pkg/harness"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

type childTestSession struct {
	*fakeSession
	respondQuestions func(string, []harness.UserInputAnswer) error
}

func (s *childTestSession) RespondUserInput(id string, answers []harness.UserInputAnswer) error {
	return s.respondQuestions(id, answers)
}

type childTestStart struct {
	*childTestSession
	options harness.SessionOptions
}

func (s childTestStart) token() string {
	for _, option := range s.options.MCPServers[0].Env {
		if path, ok := strings.CutPrefix(option, sessionmcp.TokenFileEnv+"="); ok {
			token, _ := sessionmcp.ReadToken(path)
			return token
		}
	}
	return ""
}

type childTestHarness struct {
	starts    chan childTestStart
	questions bool
	// failStarts fails that many process starts first.
	failStarts atomic.Int32
}

func (h *childTestHarness) Status(context.Context) (harness.Status, error) {
	return harness.Status{Installed: true, LoggedIn: true, Capabilities: harness.Capabilities{SupportsUserInput: h.questions},
		Models: []harness.ModelOption{{ID: "default", Default: true, Efforts: []string{"medium", "high"}},
			{ID: "fast", Efforts: []string{"low"}}}}, nil
}

func (h *childTestHarness) StartSession(_ context.Context, options harness.SessionOptions) (harness.Session, error) {
	if h.failStarts.Add(-1) >= 0 {
		return nil, errors.New("CLI failed to start")
	}
	session := &childTestSession{fakeSession: newFakeSession(), respondQuestions: func(string, []harness.UserInputAnswer) error { return nil }}
	h.starts <- childTestStart{childTestSession: session, options: options}
	return session, nil
}

func (*childTestHarness) Generate(context.Context, harness.GenerateRequest) (harness.GenerateResult, error) {
	return harness.GenerateResult{}, nil
}

func newSubagentTest(t *testing.T, depth int, nativeQuestions bool, beforeStart ...func(*Service)) (*Service, Session, childTestStart, *childTestHarness, *childTestHarness) {
	t.Helper()
	env := setTestSettings(t, Settings{Harness: harness.KindCodex, Harnesses: map[harness.Kind]HarnessSettings{
		harness.KindCodex: {PermissionMode: harness.PermissionApprovalRequired},
	}})
	require.NoError(t, repoconfig.UpdateCliConfig(env, func(cfg *repoconfig.CliConfig) error {
		cfg.Agent.SubagentMaxDepth = depth
		cfg.Agent.Harnesses[string(harness.KindClaude)] = repoconfig.AgentHarnessConfig{PermissionMode: string(harness.PermissionFullAccess)}
		return nil
	}))
	parentDriver := &childTestHarness{starts: make(chan childTestStart, 8), questions: nativeQuestions}
	childDriver := &childTestHarness{starts: make(chan childTestStart, 8), questions: nativeQuestions}
	service, err := NewService(vaultconfig.WithEnv(t.Context(), env), t.TempDir(), map[harness.Kind]harness.Harness{
		harness.KindCodex: parentDriver, harness.KindClaude: childDriver,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Close()) })
	for _, configure := range beforeStart {
		configure(service)
	}
	require.NoError(t, service.SetPageRelayOrigin("http://127.0.0.1:12345"))
	created, err := service.CreateSession(t.Context(), "Root")
	require.NoError(t, err)
	_, err = service.SendMessage(t.Context(), created.Session.ID, "root prompt")
	require.NoError(t, err)
	parent := receive(t, parentDriver.starts)
	require.Equal(t, "root prompt", receive(t, parent.turns))
	parent.events <- harness.Event{Kind: harness.EventTurnStarted, TurnID: "parent-turn"}
	return service, created.Session, parent, parentDriver, childDriver
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the harness")
		var zero T
		return zero
	}
}

func bridgeCall(t *testing.T, service *Service, id, token, tool string, arguments any) (string, error) {
	t.Helper()
	payload, err := json.Marshal(arguments)
	require.NoError(t, err)
	return service.Bridge(t.Context(), id, token, sessionmcp.Request{Tool: tool, Arguments: payload}, nil)
}

func testDelegate(t *testing.T, service *Service, id, token string, request DelegateRequest) DelegateResult {
	t.Helper()
	text, err := bridgeCall(t, service, id, token, "delegate_task", request)
	require.NoError(t, err)
	var result DelegateResult
	require.NoError(t, json.Unmarshal([]byte(text), &result))
	require.NotEmpty(t, result.TaskID)
	require.NotEmpty(t, result.ChildSessionID)
	return result
}

func finishTestTurn(session childTestStart, turnID, result string) {
	if result != "" {
		session.events <- harness.Event{Kind: harness.EventAssistantTextDelta, ItemID: "reply", TurnID: turnID, Text: result}
	}
	session.events <- harness.Event{Kind: harness.EventTurnCompleted, TurnID: turnID}
	session.turnResults <- nil
}

func TestDelegationEnforcesLimitsCeilingAndIdempotency(t *testing.T) {
	service, root, parent, _, childDriver := newSubagentTest(t, 0, true)
	require.NotContains(t, parent.options.MCPServers[0].AutoApproveTools, "ask_user")
	text, err := bridgeCall(t, service, root.ID, parent.token(), "orchestrator_capabilities", nil)
	require.NoError(t, err)
	require.Contains(t, text, `"remainingDepth":1`)
	require.Contains(t, text, `"maxConcurrent":4`)

	_, err = bridgeCall(t, service, root.ID, parent.token(), "delegate_task", DelegateRequest{Task: "work", Agent: harness.KindClaude, Model: "not-offered"})
	require.ErrorContains(t, err, "not offered")
	request := DelegateRequest{Task: "inspect the notes", Title: "Research", Agent: harness.KindClaude, Model: "fast", Effort: "low", ClientRequestID: "stable"}
	first := testDelegate(t, service, root.ID, parent.token(), request)
	child := receive(t, childDriver.starts)
	require.Equal(t, request.Task, receive(t, child.turns))
	require.Equal(t, harness.PermissionApprovalRequired, child.options.PermissionMode)
	require.Equal(t, "fast", child.options.Model)
	require.Equal(t, "low", child.options.Effort)
	require.Contains(t, child.options.Instructions, "You are a subagent")
	require.NotEqual(t, parent.token(), child.token())

	repeated := testDelegate(t, service, root.ID, parent.token(), request)
	require.Equal(t, first.TaskID, repeated.TaskID)
	require.Equal(t, first.ChildSessionID, repeated.ChildSessionID)
	request.Task = "a different task"
	_, err = bridgeCall(t, service, root.ID, parent.token(), "delegate_task", request)
	require.ErrorIs(t, err, ErrConflict)

	_, err = bridgeCall(t, service, first.ChildSessionID, parent.token(), "orchestrator_capabilities", nil)
	require.ErrorIs(t, err, ErrPageUnauthorized)
	_, err = bridgeCall(t, service, first.ChildSessionID, child.token(), "delegate_task", DelegateRequest{Task: "nested"})
	require.ErrorContains(t, err, "maximum delegation depth")

	for range 3 {
		testDelegate(t, service, root.ID, parent.token(), DelegateRequest{Task: "work", Agent: harness.KindClaude})
	}
	_, err = bridgeCall(t, service, root.ID, parent.token(), "delegate_task", DelegateRequest{Task: "fifth", Agent: harness.KindClaude})
	require.ErrorContains(t, err, "maximum of 4")
	sessions, err := service.ListSessions(t.Context())
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	require.Equal(t, &SubagentCounts{Total: 4, Active: 4}, sessions[0].Subagents)
}

func TestDelegatedResultsCoalesceAtIdleAndExcludeChildTimeline(t *testing.T) {
	service, root, parent, _, childDriver := newSubagentTest(t, 0, true)
	nodes := []DelegateResult{}
	for _, task := range []string{"Research notes", "Check links"} {
		node := testDelegate(t, service, root.ID, parent.token(), DelegateRequest{Task: task, Agent: harness.KindClaude})
		nodes = append(nodes, node)
		child := receive(t, childDriver.starts)
		require.Equal(t, task, receive(t, child.turns))
		child.events <- harness.Event{Kind: harness.EventAssistantTextDelta, ItemID: "progress", Text: "child-only progress"}
		child.events <- harness.Event{Kind: harness.EventToolCall, ItemID: "tool", Name: "Read", Output: json.RawMessage(`"child-only tool output"`)}
		child.events <- harness.Event{Kind: harness.EventToolCall, ItemID: "tool", Name: "Read", Phase: harness.PhaseCompleted}
		finishTestTurn(child, "", "result for "+task)
	}
	var tree Tree
	require.Eventually(t, func() bool {
		var err error
		tree, err = service.Tree(t.Context(), root.ID)
		return err == nil && len(tree.Nodes) == 2 && tree.Nodes[0].Status == statusCompleted && tree.Nodes[1].Status == statusCompleted
	}, 5*time.Second, 5*time.Millisecond)
	require.Empty(t, parent.turns, "a running parent has not received a new turn")
	for _, node := range tree.Nodes {
		require.Equal(t, "result for "+node.Title, node.Summary)
		require.Equal(t, "Tool: Read", node.Activity)
		require.Equal(t, 1, node.ToolCount)
		require.True(t, strings.HasSuffix(node.ParentTurnID, ":parent-turn"))
	}
	events, err := service.EventsAfter(t.Context(), root.ID, 0)
	require.NoError(t, err)
	require.Equal(t, events[len(events)-1].ID, tree.Cursor)
	serialized, err := json.Marshal(events)
	require.NoError(t, err)
	require.NotContains(t, string(serialized), "child-only")
	require.Contains(t, string(serialized), "result for Research notes")
	require.Contains(t, string(serialized), "result for Check links")

	finishTestTurn(parent, "parent-turn", "parent reply")
	prompt := receive(t, parent.turns)
	require.Contains(t, prompt, nodes[0].TaskID+" (Research notes) [completed]")
	require.Contains(t, prompt, nodes[1].TaskID+" (Check links) [completed]")
	require.Contains(t, prompt, "result for Research notes")
	require.Contains(t, prompt, "result for Check links")
	transcript, err := service.GetSession(t.Context(), root.ID)
	require.NoError(t, err)
	require.Len(t, transcript.Messages, 3)
	require.Equal(t, "delivery", transcript.Messages[2].Role)
	require.Equal(t, prompt, transcript.Messages[2].Content)
	finishTestTurn(parent, "delivery-turn", "results received")
}

func TestNestedRequestsReachEveryAncestorAndFirstAnswerWins(t *testing.T) {
	service, root, parent, _, driver := newSubagentTest(t, 2, true)
	child := testDelegate(t, service, root.ID, parent.token(), DelegateRequest{Task: "child", Agent: harness.KindClaude})
	childHarness := receive(t, driver.starts)
	receive(t, childHarness.turns)
	grandchild := testDelegate(t, service, child.ChildSessionID, childHarness.token(), DelegateRequest{Task: "grandchild"})
	grandHarness := receive(t, driver.starts)
	receive(t, grandHarness.turns)
	_, err := bridgeCall(t, service, grandchild.ChildSessionID, grandHarness.token(), "delegate_task", DelegateRequest{Task: "too deep"})
	require.ErrorContains(t, err, "maximum delegation depth (2)")

	accepted, release := make(chan []harness.UserInputAnswer, 1), make(chan struct{})
	grandHarness.respondQuestions = func(id string, answers []harness.UserInputAnswer) error {
		if id != "question-1" {
			return ErrNotFound
		}
		accepted <- answers
		<-release
		return nil
	}
	grandHarness.events <- harness.Event{Kind: harness.EventUserInputRequested, RequestID: "question-1",
		Questions: []harness.UserInputQuestion{{ID: "value", Question: "What value?", Secret: true}}}
	var pending InputRequest
	require.Eventually(t, func() bool {
		tree, err := service.Tree(t.Context(), root.ID)
		if err == nil && len(tree.Pending) == 1 {
			pending = tree.Pending[0]
			return true
		}
		return false
	}, 5*time.Second, 5*time.Millisecond)
	require.Equal(t, grandchild.ChildSessionID, pending.SessionID)
	require.Equal(t, "grandchild", pending.Title)
	for _, session := range []string{root.ID, child.ChildSessionID} {
		events, err := service.EventsAfter(t.Context(), session, 0)
		require.NoError(t, err)
		require.Contains(t, eventTypes(events), "descendant-request")
	}
	secret := "synthetic-secret-answer"
	answers := []harness.UserInputAnswer{{QuestionID: "value", Answers: []string{secret}}}
	done := make(chan error, 1)
	go func() {
		done <- service.RespondToRequest(grandchild.ChildSessionID, pending.ID, RespondRequest{Answers: answers})
	}()
	require.Equal(t, answers, receive(t, accepted))
	require.ErrorIs(t, service.RespondToRequest(grandchild.ChildSessionID, pending.ID, RespondRequest{Decision: harness.DecisionDeny}), ErrConflict)
	close(release)
	require.NoError(t, receive(t, done))
	for _, session := range []string{root.ID, child.ChildSessionID, grandchild.ChildSessionID} {
		events, err := service.EventsAfter(t.Context(), session, 0)
		require.NoError(t, err)
		encoded, err := json.Marshal(events)
		require.NoError(t, err)
		require.NotContains(t, string(encoded), secret)
	}
	var response string
	err = service.store.(*Store).db.QueryRow(`SELECT response_json FROM agent_input_requests WHERE session_id = ? AND id = ?`,
		grandchild.ChildSessionID, pending.ID).Scan(&response)
	require.NoError(t, err)
	require.NotContains(t, response, secret)
}

func TestQuestionCancellationAndArchiveCascade(t *testing.T) {
	service, root, parent, _, driver := newSubagentTest(t, 0, true)
	result := testDelegate(t, service, root.ID, parent.token(), DelegateRequest{Task: "research", Agent: harness.KindClaude})
	child := receive(t, driver.starts)
	receive(t, child.turns)
	child.events <- harness.Event{Kind: harness.EventUserInputRequested, RequestID: "abandoned",
		Questions: []harness.UserInputQuestion{{ID: "scope", Question: "Which notes?"}}}
	require.Eventually(t, func() bool {
		tree, err := service.Tree(t.Context(), root.ID)
		return err == nil && len(tree.Pending) == 1 && tree.Nodes[0].Status == statusWaiting
	}, 5*time.Second, 5*time.Millisecond)
	require.NoError(t, service.DeleteSession(t.Context(), root.ID))
	for _, id := range []string{root.ID, result.ChildSessionID} {
		response, err := service.GetSession(t.Context(), id)
		require.NoError(t, err)
		require.True(t, response.Session.Archived)
		_, err = service.SendMessage(t.Context(), id, "new turn")
		require.ErrorIs(t, err, ErrConflict)
	}
	tree, err := service.Tree(t.Context(), root.ID)
	require.NoError(t, err)
	require.Empty(t, tree.Pending)
	require.Equal(t, statusCancelled, tree.Nodes[0].Status)
	require.ErrorIs(t, service.RespondToRequest(result.ChildSessionID, "abandoned", RespondRequest{Decision: harness.DecisionDeny}), ErrConflict)
	rootEvents, err := service.EventsAfter(t.Context(), root.ID, 0)
	require.NoError(t, err)
	require.Contains(t, eventTypes(rootEvents), "descendant-request-resolved")
	childEvents, err := service.EventsAfter(t.Context(), result.ChildSessionID, 0)
	require.NoError(t, err)
	require.Condition(t, func() bool {
		for _, event := range childEvents {
			if event.Type == "user-input-requested" && event.Result.RequestID == "abandoned" && event.Result.Phase == harness.PhaseCancelled {
				return true
			}
		}
		return false
	})
	receive(t, parent.stopped)
	receive(t, child.stopped)
}

func TestNativeSubagentDeltasStayOutOfAssistantReply(t *testing.T) {
	service, root, parent, _, _ := newSubagentTest(t, 0, true)
	parent.events <- harness.Event{Kind: harness.EventSubagent, ItemID: "native-1", Phase: harness.PhaseStarted, Name: "Explorer", Text: "inspect"}
	parent.events <- harness.Event{Kind: harness.EventAssistantTextDelta, ParentItemID: "native-1", ItemID: "child-item", Text: "private native text"}
	parent.events <- harness.Event{Kind: harness.EventToolCall, ParentItemID: "native-1", ItemID: "native-tool", Name: "Read"}
	parent.events <- harness.Event{Kind: harness.EventSubagent, ItemID: "native-1", Phase: harness.PhaseCompleted, Text: "Native done"}
	finishTestTurn(parent, "parent-turn", "parent reply")
	require.Eventually(t, func() bool {
		response, err := service.GetSession(t.Context(), root.ID)
		return err == nil && len(response.Messages) == 2 && response.Messages[1].Content == "parent reply"
	}, 5*time.Second, 5*time.Millisecond)
	tree, err := service.Tree(t.Context(), root.ID)
	require.NoError(t, err)
	require.Len(t, tree.Nodes, 1)
	node := tree.Nodes[0]
	require.Equal(t, "native:"+root.ID+":native-1", node.ID)
	require.True(t, node.ReadOnly)
	require.Equal(t, "Native done", node.Summary)
	require.Equal(t, statusCompleted, node.Status)
	require.Equal(t, "Tool: Read", node.Activity)
}

func TestNestedDeliveryReturnsFollowupResultToRoot(t *testing.T) {
	service, root, parent, _, driver := newSubagentTest(t, 2, true)
	child := testDelegate(t, service, root.ID, parent.token(), DelegateRequest{Task: "child", Agent: harness.KindClaude})
	childHarness := receive(t, driver.starts)
	receive(t, childHarness.turns)
	grandchild := testDelegate(t, service, child.ChildSessionID, childHarness.token(), DelegateRequest{Task: "grandchild"})
	grandHarness := receive(t, driver.starts)
	receive(t, grandHarness.turns)
	finishTestTurn(grandHarness, "grandchild-turn", "grandchild result")
	finishTestTurn(childHarness, "child-turn", "child initial reply")
	childWake := receive(t, childHarness.turns)
	require.Contains(t, childWake, grandchild.TaskID)
	require.Contains(t, childWake, "grandchild result")
	finishTestTurn(childHarness, "child-delivery", "child final result")
	require.Eventually(t, func() bool {
		tree, err := service.Tree(t.Context(), root.ID)
		if err != nil {
			return false
		}
		for _, node := range tree.Nodes {
			if node.ID == child.TaskID {
				return node.Summary == "child final result"
			}
		}
		return false
	}, 5*time.Second, 5*time.Millisecond)
	require.Empty(t, parent.turns, "the root has not gone idle yet")
	finishTestTurn(parent, "parent-turn", "root reply")
	rootWake := receive(t, parent.turns)
	require.Contains(t, rootWake, "child final result")
	finishTestTurn(parent, "root-delivery", "")
}

func TestDeliveryReturnsToPendingWhenTheHarnessNeverStartsTheTurn(t *testing.T) {
	for _, tc := range []struct {
		name, state string
		err         error
	}{
		// Codex can fail reloading MCP before it starts the turn.
		{"refused", "pending", errors.New("reload MCP servers")},
		// A dropped connection may have taken the prompt with it.
		{"disconnected", "needs_review", harness.ErrTransportClosed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, root, parent, _, childDriver := newSubagentTest(t, 0, true)
			testDelegate(t, service, root.ID, parent.token(), DelegateRequest{Task: "Research notes", Agent: harness.KindClaude})
			child := receive(t, childDriver.starts)
			receive(t, child.turns)
			finishTestTurn(child, "", "child result")
			require.Eventually(t, func() bool {
				tree, err := service.Tree(t.Context(), root.ID)
				return err == nil && len(tree.Nodes) == 1 && tree.Nodes[0].Status == statusCompleted
			}, 5*time.Second, 5*time.Millisecond)
			service.mu.Lock()
			service.deliveryRetryDelay = 10 * time.Millisecond
			service.mu.Unlock()
			finishTestTurn(parent, "parent-turn", "parent reply")
			require.Contains(t, receive(t, parent.turns), "child result")
			parent.turnResults <- tc.err
			state := func() string {
				var value string
				err := service.store.(*Store).db.QueryRowContext(t.Context(), `SELECT state FROM agent_deliveries`).Scan(&value)
				require.NoError(t, err)
				return value
			}
			if tc.state == "pending" {
				// A refused wake-up turn returns its results and tries again
				// without a new message.
				require.Contains(t, receive(t, parent.turns), "child result")
				finishTestTurn(parent, "retried-delivery", "")
				require.Eventually(t, func() bool { return state() == "delivered" }, 5*time.Second, 5*time.Millisecond)
				return
			}
			require.Eventually(t, func() bool { return state() == tc.state }, 5*time.Second, 5*time.Millisecond)
		})
	}
}

func TestIdleOwnersBackgroundAgentIsDeclinedAndUpdatesTree(t *testing.T) {
	service, root, parent, _, _ := newSubagentTest(t, 0, true)
	parent.events <- harness.Event{Kind: harness.EventSubagent, ItemID: "bg", Phase: harness.PhaseStarted, Name: "Explorer", Text: "inspect"}
	finishTestTurn(parent, "parent-turn", "parent reply")
	require.Eventually(t, func() bool {
		response, err := service.GetSession(t.Context(), root.ID)
		return err == nil && len(response.Messages) == 2
	}, 5*time.Second, 5*time.Millisecond)
	// Claude's background agents keep working after the turn that started them.
	parent.events <- harness.Event{Kind: harness.EventApprovalRequested, ParentItemID: "bg", RequestID: "late", Name: "Bash"}
	response := receive(t, parent.responses)
	require.Equal(t, "late", response.requestID)
	require.Equal(t, harness.DecisionDeny, response.decision)
	parent.events <- harness.Event{Kind: harness.EventSubagent, ItemID: "bg", Phase: harness.PhaseCompleted, Text: "Background done"}
	require.Eventually(t, func() bool {
		tree, err := service.Tree(t.Context(), root.ID)
		return err == nil && len(tree.Nodes) == 1 && tree.Nodes[0].Status == statusCompleted && tree.Nodes[0].Summary == "Background done"
	}, 5*time.Second, 5*time.Millisecond)
	events, err := service.EventsAfter(t.Context(), root.ID, 0)
	require.NoError(t, err)
	require.Equal(t, "subagent-updated", events[len(events)-1].Type)
}

func TestStopAllDoesNotWakeAnIdleChildInsideTheStoppedTree(t *testing.T) {
	service, root, parent, _, driver := newSubagentTest(t, 2, true)
	child := testDelegate(t, service, root.ID, parent.token(), DelegateRequest{Task: "child", Agent: harness.KindClaude})
	childHarness := receive(t, driver.starts)
	receive(t, childHarness.turns)
	testDelegate(t, service, child.ChildSessionID, childHarness.token(), DelegateRequest{Task: "grandchild"})
	grandHarness := receive(t, driver.starts)
	receive(t, grandHarness.turns)
	finishTestTurn(childHarness, "child-turn", "child waits")
	require.Eventually(t, func() bool {
		tree, err := service.Tree(t.Context(), root.ID)
		if err != nil || len(tree.Nodes) != 2 {
			return false
		}
		for _, node := range tree.Nodes {
			if node.SessionID == child.ChildSessionID {
				return node.Status != statusRunning
			}
		}
		return false
	}, 5*time.Second, 5*time.Millisecond)
	require.NoError(t, service.StopAll(t.Context(), root.ID))
	select {
	case prompt := <-childHarness.turns:
		t.Fatalf("stopped child was woken with %q", prompt)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestChildFollowupDropsToItsParentsLoweredMode(t *testing.T) {
	env := setTestSettings(t, Settings{Harness: harness.KindCodex, Harnesses: map[harness.Kind]HarnessSettings{
		harness.KindCodex: {PermissionMode: harness.PermissionFullAccess},
	}})
	setMode := func(kind harness.Kind, mode harness.PermissionMode) {
		require.NoError(t, repoconfig.UpdateCliConfig(env, func(cfg *repoconfig.CliConfig) error {
			cfg.Agent.Harnesses[string(kind)] = repoconfig.AgentHarnessConfig{PermissionMode: string(mode)}
			return nil
		}))
	}
	setMode(harness.KindClaude, harness.PermissionFullAccess)
	parentDriver := &childTestHarness{starts: make(chan childTestStart, 8)}
	childDriver := &childTestHarness{starts: make(chan childTestStart, 8)}
	service, err := NewService(vaultconfig.WithEnv(t.Context(), env), t.TempDir(), map[harness.Kind]harness.Harness{
		harness.KindCodex: parentDriver, harness.KindClaude: childDriver,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Close()) })
	require.NoError(t, service.SetPageRelayOrigin("http://127.0.0.1:12345"))
	created, err := service.CreateSession(t.Context(), "Root")
	require.NoError(t, err)
	_, err = service.SendMessage(t.Context(), created.Session.ID, "root prompt")
	require.NoError(t, err)
	parent := receive(t, parentDriver.starts)
	receive(t, parent.turns)
	parent.events <- harness.Event{Kind: harness.EventTurnStarted, TurnID: "parent-turn"}

	task := testDelegate(t, service, created.Session.ID, parent.token(), DelegateRequest{Task: "work", Agent: harness.KindClaude})
	child := receive(t, childDriver.starts)
	receive(t, child.turns)
	require.Equal(t, harness.PermissionFullAccess, child.options.PermissionMode)
	finishTestTurn(child, "child-turn", "done")
	require.Eventually(t, func() bool {
		tree, err := service.Tree(t.Context(), created.Session.ID)
		return err == nil && len(tree.Nodes) == 1 && tree.Nodes[0].Status == statusCompleted
	}, 5*time.Second, 5*time.Millisecond)

	setMode(harness.KindCodex, harness.PermissionApprovalRequired)
	_, err = bridgeCall(t, service, created.Session.ID, parent.token(), "task_message", map[string]string{"taskId": task.TaskID, "message": "more"})
	require.NoError(t, err)
	restarted := receive(t, childDriver.starts)
	require.Equal(t, harness.PermissionApprovalRequired, restarted.options.PermissionMode)
	receive(t, restarted.turns)
	finishTestTurn(restarted, "child-followup", "followup done")
	finishTestTurn(parent, "parent-turn", "")

	// The delivery restarts the parent in approval-required. Raising the saved
	// mode mid-turn must not lift the child above the running parent.
	parent = receive(t, parentDriver.starts)
	require.Equal(t, harness.PermissionApprovalRequired, parent.options.PermissionMode)
	require.Contains(t, receive(t, parent.turns), "[Rhizome subagent results]")
	parent.events <- harness.Event{Kind: harness.EventTurnStarted, TurnID: "delivery-turn"}
	setMode(harness.KindCodex, harness.PermissionFullAccess)
	_, err = bridgeCall(t, service, created.Session.ID, parent.token(), "task_message", map[string]string{"taskId": task.TaskID, "message": "again"})
	require.NoError(t, err)
	require.Equal(t, "again", receive(t, restarted.turns))
	require.Empty(t, childDriver.starts, "the child kept its approval-required process")
	finishTestTurn(restarted, "child-again", "")
	finishTestTurn(parent, "delivery-turn", "")
}

func TestStopAllEndsAnIdleOwnersBackgroundAgent(t *testing.T) {
	service, root, parent, _, _ := newSubagentTest(t, 0, true)
	parent.events <- harness.Event{Kind: harness.EventSubagent, ItemID: "bg", Phase: harness.PhaseStarted, Name: "Explorer", Text: "inspect"}
	finishTestTurn(parent, "parent-turn", "parent reply")
	require.Eventually(t, func() bool {
		tree, err := service.Tree(t.Context(), root.ID)
		return err == nil && len(tree.Nodes) == 1 && !tree.Root.TurnRunning
	}, 5*time.Second, 5*time.Millisecond)
	require.NoError(t, service.StopAll(t.Context(), root.ID))
	receive(t, parent.stopped)
	tree, err := service.Tree(t.Context(), root.ID)
	require.NoError(t, err)
	require.Equal(t, statusCancelled, tree.Nodes[0].Status)
	require.Equal(t, "The agent's process ended", tree.Nodes[0].Failure)
}

func TestNativeRequestOutcomeKeepsItsParentItem(t *testing.T) {
	service, root, parent, _, _ := newSubagentTest(t, 0, true)
	parent.events <- harness.Event{Kind: harness.EventApprovalRequested, ParentItemID: "native-1", RequestID: "approve", Name: "Bash"}
	var requestID string
	require.Eventually(t, func() bool {
		tree, err := service.Tree(t.Context(), root.ID)
		if err != nil || len(tree.Pending) != 1 {
			return false
		}
		requestID = tree.Pending[0].ID
		return true
	}, 5*time.Second, 5*time.Millisecond)
	require.NoError(t, service.RespondToRequest(root.ID, requestID, RespondRequest{Decision: harness.DecisionAllow}))
	events, err := service.EventsAfter(t.Context(), root.ID, 0)
	require.NoError(t, err)
	require.Condition(t, func() bool {
		for _, event := range events {
			if event.Type == "approval-decision" && event.Result.ParentItemID == "native-1" {
				return true
			}
		}
		return false
	})
	finishTestTurn(parent, "parent-turn", "")
}

func TestNativeAgentRunsAgainAfterFinishing(t *testing.T) {
	node := SubagentNode{Status: statusRunning}
	tools := map[string]struct{}{}
	at := time.Now()
	applyNativeEvent(&node, Event{Type: "subagent", CreatedAt: at, Content: "first task", Result: &EventResult{Phase: string(harness.PhaseStarted)}}, tools)
	applyNativeEvent(&node, Event{Type: "subagent", CreatedAt: at, Content: "done", Result: &EventResult{Phase: statusCompleted}}, tools)
	require.NotNil(t, node.CompletedAt)
	applyNativeEvent(&node, Event{Type: "subagent", CreatedAt: at, Content: "next step", Result: &EventResult{Phase: string(harness.PhaseUpdated), Status: statusRunning}}, tools)
	require.Equal(t, statusRunning, node.Status)
	require.Nil(t, node.CompletedAt)
	require.Equal(t, "first task", node.Task)
	require.Equal(t, "next step", node.Activity)
}

func TestDeliveryRetriesWhenTheParentProcessFailsToStart(t *testing.T) {
	env := setTestSettings(t, Settings{Harness: harness.KindCodex, Harnesses: map[harness.Kind]HarnessSettings{
		harness.KindCodex: {PermissionMode: harness.PermissionAuto},
	}})
	parentDriver := &childTestHarness{starts: make(chan childTestStart, 8)}
	childDriver := &childTestHarness{starts: make(chan childTestStart, 8)}
	service, err := NewService(vaultconfig.WithEnv(t.Context(), env), t.TempDir(), map[harness.Kind]harness.Harness{
		harness.KindCodex: parentDriver, harness.KindClaude: childDriver,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Close()) })
	service.deliveryRetryDelay = 10 * time.Millisecond
	require.NoError(t, service.SetPageRelayOrigin("http://127.0.0.1:12345"))
	created, err := service.CreateSession(t.Context(), "Root")
	require.NoError(t, err)
	_, err = service.SendMessage(t.Context(), created.Session.ID, "root prompt")
	require.NoError(t, err)
	parent := receive(t, parentDriver.starts)
	receive(t, parent.turns)
	testDelegate(t, service, created.Session.ID, parent.token(), DelegateRequest{Task: "work", Agent: harness.KindClaude})
	child := receive(t, childDriver.starts)
	receive(t, child.turns)
	finishTestTurn(child, "child-turn", "child result")
	require.Eventually(t, func() bool {
		tree, err := service.Tree(t.Context(), created.Session.ID)
		return err == nil && len(tree.Nodes) == 1 && tree.Nodes[0].Status == statusCompleted
	}, 5*time.Second, 5*time.Millisecond)
	// A new mode makes the wake-up turn start a new process, which fails once.
	require.NoError(t, repoconfig.UpdateCliConfig(env, func(cfg *repoconfig.CliConfig) error {
		cfg.Agent.Harnesses[string(harness.KindCodex)] = repoconfig.AgentHarnessConfig{PermissionMode: string(harness.PermissionApprovalRequired)}
		return nil
	}))
	parentDriver.failStarts.Store(1)
	finishTestTurn(parent, "parent-turn", "")
	restarted := receive(t, parentDriver.starts)
	require.Contains(t, receive(t, restarted.turns), "child result")
	finishTestTurn(restarted, "delivery-turn", "")
}

func TestStopAllRetiresAScheduledDeliveryRetry(t *testing.T) {
	service, root, parent, parentDriver, childDriver := newSubagentTest(t, 0, true)
	service.mu.Lock()
	service.deliveryRetryDelay = 100 * time.Millisecond
	service.mu.Unlock()
	testDelegate(t, service, root.ID, parent.token(), DelegateRequest{Task: "work", Agent: harness.KindClaude})
	child := receive(t, childDriver.starts)
	receive(t, child.turns)
	finishTestTurn(child, "child-turn", "child result")
	require.Eventually(t, func() bool {
		tree, err := service.Tree(t.Context(), root.ID)
		return err == nil && len(tree.Nodes) == 1 && tree.Nodes[0].Status == statusCompleted
	}, 5*time.Second, 5*time.Millisecond)
	finishTestTurn(parent, "parent-turn", "")
	receive(t, parent.turns)
	parent.turnResults <- errors.New("reload MCP servers")
	require.Eventually(t, func() bool {
		service.mu.Lock()
		defer service.mu.Unlock()
		return service.deliveryRetries[root.ID] == 1
	}, 5*time.Second, 5*time.Millisecond)
	require.NoError(t, service.StopAll(t.Context(), root.ID))
	select {
	case <-parentDriver.starts:
		t.Fatal("a retry restarted the stopped chat")
	case prompt := <-parent.turns:
		t.Fatalf("a retry sent %q after Stop all", prompt)
	case <-time.After(400 * time.Millisecond):
	}
}

func TestStoppedSessionSchedulesNoDeliveryRetry(t *testing.T) {
	service := &Service{deliveryRetries: map[string]int{}, stopGenerations: map[string]int{"root": 1}, deliveryRetryDelay: time.Hour}
	// Claimed before a Stop all.
	service.retryDelivery("root", 0)
	require.Zero(t, service.deliveryRetries["root"])
	service.retryDelivery("root", 1)
	require.Equal(t, 1, service.deliveryRetries["root"])
}

func TestTurnEndDeclinesABackgroundAgentsOpenApproval(t *testing.T) {
	service, root, parent, _, _ := newSubagentTest(t, 0, true)
	parent.events <- harness.Event{Kind: harness.EventApprovalRequested, ParentItemID: "bg", RequestID: "bg-approval", Name: "Bash"}
	require.Eventually(t, func() bool {
		tree, err := service.Tree(t.Context(), root.ID)
		return err == nil && len(tree.Pending) == 1
	}, 5*time.Second, 5*time.Millisecond)
	finishTestTurn(parent, "parent-turn", "")
	response := receive(t, parent.responses)
	require.Equal(t, "bg-approval", response.requestID)
	require.Equal(t, harness.DecisionDeny, response.decision)
}

func TestWakeAtSkipsAClaimAfterAStop(t *testing.T) {
	service, root, parent, _, childDriver := newSubagentTest(t, 0, true)
	service.mu.Lock()
	service.deliveryRetryDelay = time.Hour
	service.mu.Unlock()
	testDelegate(t, service, root.ID, parent.token(), DelegateRequest{Task: "work", Agent: harness.KindClaude})
	child := receive(t, childDriver.starts)
	receive(t, child.turns)
	finishTestTurn(child, "child-turn", "child result")
	require.Eventually(t, func() bool {
		tree, err := service.Tree(t.Context(), root.ID)
		return err == nil && len(tree.Nodes) == 1 && tree.Nodes[0].Status == statusCompleted
	}, 5*time.Second, 5*time.Millisecond)
	finishTestTurn(parent, "parent-turn", "")
	receive(t, parent.turns)
	parent.turnResults <- errors.New("reload MCP servers")
	require.Eventually(t, func() bool {
		service.mu.Lock()
		defer service.mu.Unlock()
		return service.deliveryRetries[root.ID] == 1
	}, 5*time.Second, 5*time.Millisecond)
	service.stopMu.Lock()
	service.stopGenerations[root.ID]++ // as Stop all would
	service.stopMu.Unlock()
	// A turn that finished before the stop wakes with the generation it read.
	service.wakeSession(turnWake{session: root.ID, sessionGen: 0})
	select {
	case prompt := <-parent.turns:
		t.Fatalf("a stale wake sent %q", prompt)
	case <-time.After(300 * time.Millisecond):
	}
	service.wakeAt(root.ID, 1)
	require.Contains(t, receive(t, parent.turns), "child result")
	finishTestTurn(parent, "delivery-turn", "")
}

func TestDirectReplyUpdatesTheChildsOutcomeWithoutRerunningTheParent(t *testing.T) {
	service, root, parent, _, childDriver := newSubagentTest(t, 0, true)
	task := testDelegate(t, service, root.ID, parent.token(), DelegateRequest{Task: "work", Agent: harness.KindClaude})
	child := receive(t, childDriver.starts)
	receive(t, child.turns)
	finishTestTurn(child, "child-turn", "first result")
	finishTestTurn(parent, "parent-turn", "")
	require.Contains(t, receive(t, parent.turns), "first result")
	finishTestTurn(parent, "delivery-turn", "")

	_, err := service.SendMessage(t.Context(), task.ChildSessionID, "try again")
	require.NoError(t, err)
	require.Equal(t, "try again", receive(t, child.turns))
	finishTestTurn(child, "child-reply", "second result")
	require.Eventually(t, func() bool {
		tree, err := service.Tree(t.Context(), root.ID)
		return err == nil && len(tree.Nodes) == 1 && tree.Nodes[0].Summary == "second result" && tree.Nodes[0].Status == statusCompleted
	}, 5*time.Second, 5*time.Millisecond)
	select {
	case prompt := <-parent.turns:
		t.Fatalf("a direct reply reran the parent with %q", prompt)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestQueuedFollowupRunsAfterTheChildsConnectionDrops(t *testing.T) {
	for _, tc := range []struct {
		name             string
		sendReturnsFirst bool
	}{
		{"send returns first", true},
		{"event stream ends first", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, root, parent, _, childDriver := newSubagentTest(t, 0, true)
			task := testDelegate(t, service, root.ID, parent.token(), DelegateRequest{Task: "work", Agent: harness.KindClaude})
			child := receive(t, childDriver.starts)
			receive(t, child.turns)
			_, err := bridgeCall(t, service, root.ID, parent.token(), "task_message", map[string]string{"taskId": task.TaskID, "message": "more"})
			require.NoError(t, err)

			if !tc.sendReturnsFirst {
				service.mu.Lock()
				drained := service.live[task.ChildSessionID].drained
				service.mu.Unlock()
				child.closeEvents()
				receive(t, drained)
			}
			child.turnResults <- harness.Phase(harness.ErrTransportClosed, errors.New("connection lost"))

			select {
			case prompt := <-child.turns:
				t.Fatalf("the disconnected process received %q", prompt)
			case restarted := <-childDriver.starts:
				require.Equal(t, "more", receive(t, restarted.turns))
				finishTestTurn(restarted, "followup", "")
			case <-time.After(5 * time.Second):
				t.Fatal("the harness did not restart")
			}
			finishTestTurn(parent, "parent-turn", "")
		})
	}
}

func TestOldProcessCleanupLeavesANewProcesssAgentsRunning(t *testing.T) {
	service, root, parent, _, _ := newSubagentTest(t, 0, true)
	nodes := func(n int) []SubagentNode {
		var tree Tree
		require.Eventually(t, func() bool {
			var err error
			tree, err = service.Tree(t.Context(), root.ID)
			return err == nil && len(tree.Nodes) == n
		}, 5*time.Second, 5*time.Millisecond)
		return tree.Nodes
	}
	parent.events <- harness.Event{Kind: harness.EventSubagent, ItemID: "old", Phase: harness.PhaseStarted, Name: "Old"}
	nodes(1)
	through, err := service.store.LastEventID(t.Context(), root.ID)
	require.NoError(t, err)
	// A replacement process reports its own agent before the old cleanup runs.
	parent.events <- harness.Event{Kind: harness.EventSubagent, ItemID: "new", Phase: harness.PhaseStarted, Name: "New"}
	nodes(2)
	_, err = service.store.FinishNativeNodes(t.Context(), root.ID, "The agent's process ended", through)
	require.NoError(t, err)
	status := map[string]string{}
	for _, node := range nodes(2) {
		status[node.Title] = node.Status
	}
	require.Equal(t, map[string]string{"Old": statusCancelled, "New": statusRunning}, status)
	finishTestTurn(parent, "parent-turn", "")
}

func TestStopAllHoldsWakesUntilAPersonRunsTheChatAgain(t *testing.T) {
	service, root, parent, parentDriver, childDriver := newSubagentTest(t, 0, true)
	testDelegate(t, service, root.ID, parent.token(), DelegateRequest{Task: "work", Agent: harness.KindClaude})
	child := receive(t, childDriver.starts)
	receive(t, child.turns)
	require.NoError(t, service.StopAll(t.Context(), root.ID))
	// A wake that raced the stop, from any path, claims nothing.
	service.wake(root.ID)
	select {
	case <-parentDriver.starts:
		t.Fatal("a late wake restarted the stopped chat")
	case <-time.After(300 * time.Millisecond):
	}
	_, err := service.SendMessage(t.Context(), root.ID, "carry on")
	require.NoError(t, err)
	restarted := receive(t, parentDriver.starts)
	require.Equal(t, "carry on", receive(t, restarted.turns))
	finishTestTurn(restarted, "again", "")
	require.Contains(t, receive(t, restarted.turns), "[Rhizome subagent results]")
	finishTestTurn(restarted, "delivery", "")
}
