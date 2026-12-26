package agentchat

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/stretchr/testify/require"
)

func TestReconcileFailedChildrenAndUncertainDeliveries(t *testing.T) {
	rootPath := t.TempDir()
	ctx := t.Context()
	store, err := OpenStore(ctx, rootPath)
	require.NoError(t, err)
	root, err := store.CreateSession(ctx, "Root", harness.KindCodex, "", "", "")
	require.NoError(t, err)
	parentTurn, _, err := store.QueueTurn(ctx, makeTurn(root.ID, humanTrigger, "user", "delegate", nil), nil)
	require.NoError(t, err)
	parentTurn.generation = "parent-process"
	_, err = store.ActivateTurn(ctx, parentTurn, root)
	require.NoError(t, err)
	caller := callerTurn{sessionID: root.ID, turnID: parentTurn.id, generation: parentTurn.generation}
	createChild := func(title string) (Session, turnRecord) {
		result, turn, _, err := store.CreateDelegation(ctx, newDelegation{
			caller: caller, request: DelegateRequest{Agent: harness.KindCodex, Task: title, Title: title},
			maxDepth: 1, mode: harness.PermissionAuto,
		})
		require.NoError(t, err)
		child, err := store.GetSession(ctx, result.ChildSessionID)
		require.NoError(t, err)
		turn.generation = "child-process"
		_, err = store.ActivateTurn(ctx, turn, child)
		require.NoError(t, err)
		return child, turn
	}
	_, completed := createChild("Done before crash")
	child, running := createChild("Running at crash")
	_, missed := createChild("Missing delivery")
	_, _, err = store.FinishTurn(ctx, completed, turnOutcome{status: statusCompleted, requestStatus: statusCancelled, summary: "already dispatched"})
	require.NoError(t, err)
	_, _, err = store.FinishTurn(ctx, parentTurn, turnOutcome{status: statusCompleted, requestStatus: statusCancelled})
	require.NoError(t, err)
	delivery, _, err := store.ClaimNextTurn(ctx, root.ID)
	require.NoError(t, err)
	require.NotEmpty(t, delivery.id)
	delivery.generation = caller.generation
	_, err = store.ActivateTurn(ctx, delivery, root)
	require.NoError(t, err)
	require.NoError(t, store.MarkDispatched(ctx, delivery.id))
	requestCaller := callerTurn{sessionID: child.ID, turnID: running.id, generation: running.generation}
	request, _, err := store.AddRequest(ctx, requestCaller, EventFromHarness(child.ID, harness.Event{
		Kind: harness.EventUserInputRequested, RequestID: "waiting",
		Questions: []harness.UserInputQuestion{{ID: "scope", Question: "Which notes?"}},
	}), harnessSource)
	require.NoError(t, err)
	_, err = store.ClaimRequest(ctx, requestCaller, request.ID, RespondRequest{Decision: harness.DecisionDeny}, false)
	require.NoError(t, err)
	_, _, err = store.FinishTurn(ctx, missed, turnOutcome{status: statusCompleted, requestStatus: statusCancelled, summary: "recovered result"})
	require.NoError(t, err)
	_, err = store.execWrite(ctx, `DELETE FROM agent_deliveries WHERE child_turn_id = ?`, missed.id)
	require.NoError(t, err)
	require.NoError(t, store.Close())

	driver := &childTestHarness{starts: make(chan childTestStart, 1)}
	env := setTestSettings(t, Settings{Harness: harness.KindCodex})
	service, err := NewService(vaultconfig.WithEnv(ctx, env), rootPath, map[harness.Kind]harness.Harness{harness.KindCodex: driver})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Close()) })
	tree, err := service.Tree(ctx, root.ID)
	require.NoError(t, err)
	require.Empty(t, tree.Pending)
	var recovered *SubagentNode
	for i := range tree.Nodes {
		if tree.Nodes[i].SessionID == child.ID {
			recovered = &tree.Nodes[i]
			break
		}
	}
	require.NotNil(t, recovered)
	require.Equal(t, statusFailed, recovered.Status)
	require.Equal(t, "Rhizome restarted", recovered.Failure)
	rootEvents, err := service.EventsAfter(ctx, root.ID, 0)
	require.NoError(t, err)
	require.Condition(t, func() bool {
		for _, event := range rootEvents {
			if event.Type == "descendant-request-resolved" && event.Request.Status == requestExpired {
				return true
			}
		}
		return false
	})
	var state string
	err = service.store.(*Store).db.QueryRowContext(ctx, `SELECT state FROM agent_deliveries WHERE child_turn_id = ?`, completed.id).Scan(&state)
	require.NoError(t, err)
	require.Equal(t, "needs_review", state)

	require.NoError(t, service.SetPageRelayOrigin("http://127.0.0.1:12345"))
	parent := receive(t, driver.starts)
	prompt := receive(t, parent.turns)
	require.Contains(t, prompt, "Running at crash")
	require.Contains(t, prompt, "Rhizome restarted")
	require.Contains(t, prompt, "recovered result")
	require.NotContains(t, prompt, "already dispatched")
	finishTestTurn(parent, "finish", "")
}

func TestBridgeQuestionIsCancelledWhenTurnEnds(t *testing.T) {
	service, root, parent, _, _ := newSubagentTest(t, 0, false)
	require.Contains(t, parent.options.MCPServers[0].AutoApproveTools, "ask_user")
	question := map[string]any{"questions": []harness.UserInputQuestion{{ID: "scope", Question: "Which notes?"}}}
	result := make(chan error, 1)
	go func() {
		_, err := bridgeCall(t, service, root.ID, parent.token(), "ask_user", question)
		result <- err
	}()
	var requestID string
	require.Eventually(t, func() bool {
		tree, err := service.Tree(t.Context(), root.ID)
		if err == nil && len(tree.Pending) == 1 && tree.Pending[0].Source == mcpSource {
			requestID = tree.Pending[0].ID
			return true
		}
		return false
	}, 5*time.Second, 5*time.Millisecond)
	finishTestTurn(parent, "parent-turn", "")
	require.ErrorContains(t, receive(t, result), "question cancelled")
	events, err := service.EventsAfter(t.Context(), root.ID, 0)
	require.NoError(t, err)
	require.Condition(t, func() bool {
		for _, event := range events {
			if event.Type == "user-input-requested" && event.Result.RequestID == requestID && event.Result.Phase == harness.PhaseCancelled {
				return true
			}
		}
		return false
	})
	require.ErrorIs(t, service.RespondToRequest(root.ID, requestID, RespondRequest{Decision: harness.DecisionDeny}), ErrConflict)
}

func TestInterruptLeavesChildRunningAndStopAllCancelsIt(t *testing.T) {
	service, root, parent, _, driver := newSubagentTest(t, 0, true)
	result := testDelegate(t, service, root.ID, parent.token(), DelegateRequest{Task: "research", Agent: harness.KindClaude})
	child := receive(t, driver.starts)
	receive(t, child.turns)
	require.NoError(t, service.Interrupt(t.Context(), root.ID))
	receive(t, parent.interrupts)
	require.Empty(t, child.interrupts)
	tree, err := service.Tree(t.Context(), root.ID)
	require.NoError(t, err)
	require.Equal(t, statusRunning, tree.Nodes[0].Status)
	require.NoError(t, service.StopAll(t.Context(), root.ID))
	require.False(t, service.turnRunning(root.ID))
	receive(t, child.stopped)
	tree, err = service.Tree(t.Context(), root.ID)
	require.NoError(t, err)
	require.Equal(t, result.TaskID, tree.Nodes[0].ID)
	require.Equal(t, statusCancelled, tree.Nodes[0].Status)
	require.False(t, tree.Root.TurnRunning)
}

func TestBridgeQuestionAnswerReachesWaitingTool(t *testing.T) {
	service, root, parent, _, _ := newSubagentTest(t, 0, false)
	question := map[string]any{"questions": []harness.UserInputQuestion{{ID: "scope", Question: "Which notes?"}}}
	type result struct {
		text string
		err  error
	}
	answered := make(chan result, 1)
	go func() {
		text, err := bridgeCall(t, service, root.ID, parent.token(), "ask_user", question)
		answered <- result{text, err}
	}()
	var request InputRequest
	require.Eventually(t, func() bool {
		tree, err := service.Tree(t.Context(), root.ID)
		if err == nil && len(tree.Pending) == 1 {
			request = tree.Pending[0]
			return true
		}
		return false
	}, 5*time.Second, 5*time.Millisecond)
	response := RespondRequest{Answers: []harness.UserInputAnswer{{QuestionID: "scope", Answers: []string{"All notes"}}}}
	require.NoError(t, service.RespondToRequest(root.ID, request.ID, response))
	received := receive(t, answered)
	require.NoError(t, received.err)
	require.JSONEq(t, `{"decision":"","answers":[{"questionId":"scope","answers":["All notes"]}]}`, received.text)
	finishTestTurn(parent, "parent-turn", "")
}

func TestVendorWithdrawalCancelsAnAnswerInFlight(t *testing.T) {
	service, root, parent, _, _ := newSubagentTest(t, 0, true)
	request := harness.Event{Kind: harness.EventUserInputRequested, RequestID: "withdrawn",
		Questions: []harness.UserInputQuestion{{ID: "scope", Question: "Which notes?"}}}
	enter, release := make(chan struct{}), make(chan struct{})
	parent.respondQuestions = func(string, []harness.UserInputAnswer) error {
		close(enter)
		<-release
		return ErrNotFound
	}
	parent.events <- request
	require.Eventually(t, func() bool {
		tree, err := service.Tree(t.Context(), root.ID)
		return err == nil && len(tree.Pending) == 1
	}, 5*time.Second, 5*time.Millisecond)
	answered := make(chan error, 1)
	go func() {
		answered <- service.RespondToRequest(root.ID, request.RequestID, RespondRequest{Answers: []harness.UserInputAnswer{
			{QuestionID: "scope", Answers: []string{"All notes"}},
		}})
	}()
	receive(t, enter)
	request.Phase = harness.PhaseCancelled
	parent.events <- request
	require.Eventually(t, func() bool {
		tree, err := service.Tree(t.Context(), root.ID)
		return err == nil && len(tree.Pending) == 0
	}, 5*time.Second, 5*time.Millisecond)
	close(release)
	require.ErrorIs(t, receive(t, answered), ErrConflict)
	finishTestTurn(parent, "parent-turn", "")
}

func TestBridgeQuestionRejectsSecrets(t *testing.T) {
	service, root, parent, _, _ := newSubagentTest(t, 0, false)
	question := map[string]any{"questions": []harness.UserInputQuestion{{ID: "key", Question: "API key?", Secret: true}}}
	_, err := bridgeCall(t, service, root.ID, parent.token(), "ask_user", question)
	require.ErrorContains(t, err, "cannot ask for secrets")
	tree, err := service.Tree(t.Context(), root.ID)
	require.NoError(t, err)
	require.Empty(t, tree.Pending)
	finishTestTurn(parent, "parent-turn", "")
}

type failingFinishStore struct{ chatStore }

func (failingFinishStore) FinishTurn(context.Context, turnRecord, turnOutcome) ([]Event, string, error) {
	return nil, "", errors.New("disk full")
}

func TestFailedTurnCompletionWriteReleasesTheChat(t *testing.T) {
	env := setTestSettings(t, Settings{Harness: harness.KindCodex})
	fake := newFakeHarness()
	service, err := NewService(vaultconfig.WithEnv(t.Context(), env), t.TempDir(), map[harness.Kind]harness.Harness{harness.KindCodex: fake})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Close()) })
	created, err := service.CreateSession(t.Context(), "Root")
	require.NoError(t, err)
	_, err = service.SendMessage(t.Context(), created.Session.ID, "hello")
	require.NoError(t, err)
	<-fake.starts
	receive(t, fake.session.turns)
	service.mu.Lock()
	service.store = failingFinishStore{service.store}
	turn := service.live[created.Session.ID].turn
	service.mu.Unlock()
	fake.session.events <- harness.Event{Kind: harness.EventTurnCompleted, TurnID: "t1"}
	fake.session.turnResults <- nil
	receive(t, turn.done)
	service.mu.Lock()
	defer service.mu.Unlock()
	require.False(t, service.live[created.Session.ID].running)
}

type failingFinishRequestStore struct {
	chatStore
	err error
}

func (s failingFinishRequestStore) FinishRequest(context.Context, requestRecord, RespondRequest, bool) ([]Event, error) {
	return nil, s.err
}

func TestBridgeQuestionGetsItsAnswerWhenTheFinalWriteFails(t *testing.T) {
	finishErr := errors.New("disk full")
	service, root, parent, _, _ := newSubagentTest(t, 0, false, func(s *Service) {
		s.store = failingFinishRequestStore{chatStore: s.store, err: finishErr}
	})
	events, unsubscribe := service.Subscribe(root.ID)
	t.Cleanup(unsubscribe)
	question := map[string]any{"questions": []harness.UserInputQuestion{{ID: "scope", Question: "Which notes?"}}}
	type result struct {
		text string
		err  error
	}
	answered := make(chan result, 1)
	go func() {
		text, err := bridgeCall(t, service, root.ID, parent.token(), "ask_user", question)
		answered <- result{text, err}
	}()
	var requestID string
	deadline := time.After(5 * time.Second)
	for requestID == "" {
		select {
		case event, ok := <-events:
			require.True(t, ok, "event stream closed before the question")
			if event.Type == string(harness.EventUserInputRequested) {
				require.NotNil(t, event.Result)
				requestID = event.Result.RequestID
			}
		case early := <-answered:
			t.Fatalf("bridge returned before the question was answered: %v", early.err)
		case <-deadline:
			t.Fatal("timed out waiting for the bridge question")
		}
	}
	tree, err := service.Tree(t.Context(), root.ID)
	require.NoError(t, err)
	require.Len(t, tree.Pending, 1)
	require.Equal(t, requestID, tree.Pending[0].ID)
	answers := RespondRequest{Answers: []harness.UserInputAnswer{{QuestionID: "scope", Answers: []string{"All notes"}}}}
	require.ErrorIs(t, service.RespondToRequest(root.ID, requestID, answers), finishErr)
	received := receive(t, answered)
	require.NoError(t, received.err)
	require.Contains(t, received.text, "All notes")
	finishTestTurn(parent, "parent-turn", "")
}
