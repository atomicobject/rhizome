package antigravity

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	"github.com/stretchr/testify/require"
)

// Frame order below follows transcripts from agy 1.6.1.
func update(body string) string {
	return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-1","update":{` + body + `}}}`
}

func says(text string) string {
	return update(`"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"` + text + `"}`)
}

var (
	replyEnds   = update(`"sessionUpdate":"usage_update","used":10,"size":100`)
	toolStarts  = update(`"sessionUpdate":"tool_call","toolCallId":"c1","name":"run_command","status":"in_progress","kind":"execute","title":"sleep 8"`)
	answersSent = func(id, reason string) string {
		return `{"jsonrpc":"2.0","id":` + id + `,"result":{"stopReason":"` + reason + `"}}`
	}
)

func startTurn(t *testing.T, version string) (*harnesstest.ScriptedIO, *session, chan error) {
	t.Helper()
	script := harnesstest.NewScriptedIO()
	reply(script, `{"jsonrpc":"2.0","id":1,"result":{"agentInfo":{"version":"`+version+`"}}}`, opened)
	opened, err := testDriver(script, nil).StartSession(context.Background(), harness.SessionOptions{Cwd: "/vault"})
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- opened.SendTurn(context.Background(), "work") }()
	awaitWrites(t, script, 3)
	return script, opened.(*session), done
}

// order lists the turn's text and steers as the chat receives them.
func order(events []harness.Event) []string {
	var got []string
	for _, event := range events {
		switch event.Kind {
		case harness.EventAssistantTextDelta:
			got = append(got, event.Text)
		case harness.EventSteer:
			got = append(got, "read "+event.ItemID)
		case harness.EventTurnCompleted:
			got = append(got, event.Status)
		}
	}
	return got
}

func TestSteerContinuesTheTurn(t *testing.T) {
	script, session, done := startTurn(t, "1.6.1")
	script.Push(says("Rivers"))
	collect(session.Events(), harness.EventAssistantTextDelta)
	require.NoError(t, session.Steer(context.Background(), "a", "Say MANGO"))
	require.NoError(t, session.Steer(context.Background(), "b", "Say KIWI"))
	frames := writes(t, script)
	require.Equal(t, "session/prompt", frames[4].Method)
	require.JSONEq(t, `{"sessionId":"sess-1","prompt":[{"type":"text","text":"Say MANGO"}]}`, string(frames[3].Params))

	// agy ends the superseded prompts at once, but finishes its reply first.
	for _, line := range []string{answersSent("3", "end_turn"), answersSent("4", "end_turn"), says(" flow."), replyEnds, says("MANGO KIWI"), replyEnds, answersSent("5", "end_turn")} {
		script.Push(line)
	}
	require.NoError(t, <-done)
	require.Equal(t, []string{" flow.", "read a", "read b", "MANGO KIWI", "completed"}, order(collect(session.Events(), harness.EventTurnCompleted)))
	require.ErrorIs(t, session.Steer(context.Background(), "c", "late"), harness.ErrSteerRefused)
	require.NoError(t, session.Stop())
}

func TestSteerDuringAToolIsReadAtOnce(t *testing.T) {
	script, session, done := startTurn(t, "1.6.1")
	script.Push(toolStarts)
	collect(session.Events(), harness.EventCommandExecution)
	require.NoError(t, session.Steer(context.Background(), "a", "Say MANGO"))
	for _, line := range []string{answersSent("3", "end_turn"), says("DONE MANGO"), replyEnds, answersSent("4", "end_turn")} {
		script.Push(line)
	}
	require.NoError(t, <-done)
	require.Equal(t, []string{"read a", "DONE MANGO", "completed"}, order(collect(session.Events(), harness.EventTurnCompleted)))
	require.NoError(t, session.Stop())
}

func TestSteerWaitsForAgyToStartTheTurn(t *testing.T) {
	script, session, done := startTurn(t, "1.6.1")
	require.NoError(t, session.Steer(context.Background(), "a", "Say MANGO"))
	script.Push(replyEnds)
	require.Len(t, writes(t, script), 3)
	script.Push(toolStarts)
	awaitWrites(t, script, 4)

	// Stop ends the turn at the cancelled steer, whose text agy keeps.
	require.NoError(t, session.Interrupt(context.Background()))
	script.Push(answersSent("3", "end_turn"))
	script.Push(answersSent("4", "cancelled"))
	require.NoError(t, <-done)
	require.Equal(t, []string{"read a", "interrupted"}, order(collect(session.Events(), harness.EventTurnCompleted)))
	require.NoError(t, session.Stop())
}

func TestSteerUnsentWhenTheTurnEndsIsNeverRead(t *testing.T) {
	script, session, done := startTurn(t, "1.6.1")
	require.NoError(t, session.Steer(context.Background(), "a", "Say MANGO"))
	script.Push(answersSent("3", "end_turn"))
	require.NoError(t, <-done)
	require.Equal(t, []string{"completed"}, order(collect(session.Events(), harness.EventTurnCompleted)))
	require.Len(t, writes(t, script), 3)
	require.NoError(t, session.Stop())
}

func TestSteerWaitsForAnOpenApproval(t *testing.T) {
	script, session, done := startTurn(t, "1.6.1")
	require.NoError(t, session.Steer(context.Background(), "a", "Say MANGO"))
	script.Push(`{"jsonrpc":"2.0","id":"1","method":"session/request_permission","params":{"sessionId":"sess-1","toolCall":{"toolCallId":"c1","kind":"execute"},"options":[{"optionId":"no","kind":"reject_once"}]}}`)
	collect(session.Events(), harness.EventApprovalRequested)
	script.Push(toolStarts)
	collect(session.Events(), harness.EventCommandExecution)
	require.Len(t, writes(t, script), 3)

	require.NoError(t, session.Respond("1", harness.DecisionDeny))
	script.Push(says("Rivers"))
	awaitWrites(t, script, 5)
	require.Equal(t, "session/prompt", writes(t, script)[4].Method)
	script.Push(answersSent("3", "end_turn"))
	script.Push(answersSent("4", "end_turn"))
	require.NoError(t, <-done)
	require.NoError(t, session.Stop())
}

func TestSteerBehindACancelledPromptIsNotRead(t *testing.T) {
	script, session, done := startTurn(t, "1.6.1")
	script.Push(toolStarts)
	collect(session.Events(), harness.EventCommandExecution)
	require.NoError(t, session.Steer(context.Background(), "a", "Say MANGO"))
	script.Push(answersSent("3", "cancelled"))
	require.NoError(t, <-done)
	require.NotContains(t, order(collect(session.Events(), harness.EventTurnCompleted)), "read a")
	require.NoError(t, session.Stop())
}

func TestSteerAlreadyCancelledIsNotQueued(t *testing.T) {
	script, session, done := startTurn(t, "1.6.1")
	ctx, cancel := context.WithCancel(context.Background())
	require.NoError(t, session.Steer(ctx, "a", "Say MANGO"))
	cancel()
	err := session.Steer(ctx, "x", "Cancelled")
	require.ErrorIs(t, err, harness.ErrTimeout)
	require.ErrorIs(t, err, context.Canceled)
	require.NoError(t, session.Steer(context.Background(), "b", "Say KIWI"))

	script.Push(toolStarts)
	script.Push(says("Working"))
	collect(session.Events(), harness.EventAssistantTextDelta)
	require.Equal(t, 5, script.WriteCount())
	script.Push(answersSent("3", "end_turn"))
	script.Push(answersSent("4", "end_turn"))
	script.Push(answersSent("5", "end_turn"))
	require.NoError(t, <-done)
	require.Equal(t, []string{"read a", "read b", "completed"}, order(collect(session.Events(), harness.EventTurnCompleted)))
	require.NoError(t, session.Stop())
}

func TestSteerThatWasNotWrittenLeavesNothingToWaitFor(t *testing.T) {
	script, session, done := startTurn(t, "1.6.1")
	// Seeing the second update guarantees the reader finished activating the turn.
	script.Push(says("Working"))
	script.Push(toolStarts)
	collect(session.Events(), harness.EventCommandExecution)
	expired, cancel := context.WithCancel(context.Background())
	cancel()
	err := session.Steer(expired, "a", "Say MANGO")
	require.ErrorIs(t, err, harness.ErrTimeout)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, 3, script.WriteCount())
	script.Push(answersSent("3", "end_turn"))
	require.NoError(t, <-done)
	require.NotContains(t, order(collect(session.Events(), harness.EventTurnCompleted)), "read a")
	require.NoError(t, session.Stop())
}

// agy can answer the prompt while a steer is still being written, and that
// write can fail.
func TestSteerWhoseWriteFailsBesideTheAnswerDoesNotHoldTheTurn(t *testing.T) {
	script, session, done := startTurn(t, "1.6.1")
	script.Push(toolStarts)
	collect(session.Events(), harness.EventCommandExecution)
	session.turnWrite.Lock()
	session.mu.Lock()
	first := session.prompts
	session.prompts = append(first[:1:1], openPrompt{id: "4", steer: "a"})
	session.mu.Unlock()
	script.Push(answersSent("3", "end_turn"))
	select {
	case err := <-done:
		t.Fatalf("turn ended early: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	session.mu.Lock()
	session.prompts = first
	session.mu.Unlock()
	session.turnWrite.Unlock()
	require.NoError(t, <-done)
	require.NotContains(t, order(collect(session.Events(), harness.EventTurnCompleted)), "read a")
	require.NoError(t, session.Stop())
}

func TestSteerAfterTheLastAnswerIsRefused(t *testing.T) {
	script, session, done := startTurn(t, "1.6.1")
	script.Push(toolStarts)
	collect(session.Events(), harness.EventCommandExecution)
	require.True(t, session.answerPrompt(rpcMessage{ID: json.RawMessage("3"), Result: json.RawMessage(`{"stopReason":"end_turn"}`)}))
	require.ErrorIs(t, session.Steer(context.Background(), "a", "Say MANGO"), harness.ErrSteerRefused)
	require.Equal(t, 3, script.WriteCount())
	session.completeTurn(rpcMessage{Result: json.RawMessage(`{"stopReason":"end_turn"}`)})
	require.NoError(t, <-done)
	require.NoError(t, session.Stop())
}

func TestSteerRefused(t *testing.T) {
	script, session, _ := startTurn(t, "1.4.9")
	script.Push(says("Rivers"))
	collect(session.Events(), harness.EventAssistantTextDelta)
	require.ErrorIs(t, session.Steer(context.Background(), "a", "x"), harness.ErrSteerRefused)
	require.NoError(t, session.Stop())

	script, session, _ = startTurn(t, "1.6.1")
	script.Push(`{"jsonrpc":"2.0","id":"1","method":"session/request_permission","params":{"sessionId":"sess-1","toolCall":{"toolCallId":"c1","kind":"execute"},"options":[]}}`)
	collect(session.Events(), harness.EventApprovalRequested)
	require.ErrorIs(t, session.Steer(context.Background(), "a", "x"), harness.ErrSteerRefused)
	require.NoError(t, session.Stop())
}
