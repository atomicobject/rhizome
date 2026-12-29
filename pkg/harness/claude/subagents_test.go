package claude

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	"github.com/stretchr/testify/require"
)

func startCapturedClaudeTurn(t *testing.T) (harness.Session, *harnesstest.ScriptedIO, <-chan error) {
	t.Helper()
	script := harnesstest.NewScriptedIO(`{"type":"control_response","response":{"subtype":"success","request_id":"init-1","response":{}}}`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	session, err := testDriver(script).StartSession(ctx, harness.SessionOptions{Cwd: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, session.Stop()) })
	done := make(chan error, 1)
	go func() { done <- session.SendTurn(ctx, "probe") }()
	require.Eventually(t, func() bool { return script.WriteCount() >= 2 }, time.Second, time.Millisecond)
	return session, script, done
}

func TestCapturedClaudeAgentLifecycle(t *testing.T) {
	for _, name := range []string{"foreground", "background"} {
		t.Run(name, func(t *testing.T) {
			session, script, done := startCapturedClaudeTurn(t)
			for _, frame := range harnesstest.ReadCapture(t, "testdata/"+name+"-agent-2.1.333.golden.jsonl") {
				script.Push(string(frame.Recv))
			}
			start := harnesstest.AwaitEvent(t, session.Events(), harness.EventSubagent)
			require.Equal(t, harness.PhaseStarted, start.Phase)
			require.Equal(t, "Explore", start.Name)
			require.NotEmpty(t, start.Text)
			var updates, commands, summaries, childReplies int
			rootCompleted := false
			for summaries == 0 {
				select {
				case event, ok := <-session.Events():
					require.True(t, ok)
					switch event.Kind {
					case harness.EventCommandExecution:
						require.Equal(t, start.ItemID, event.ParentItemID)
						require.Equal(t, start.TurnID, event.TurnID)
						commands++
					case harness.EventAssistantTextDelta:
						require.Equal(t, start.ItemID, event.ParentItemID)
						childReplies++
					case harness.EventTurnCompleted:
						rootCompleted = true
					case harness.EventSubagent:
						require.Equal(t, start.ItemID, event.ItemID)
						if event.Phase == harness.PhaseUpdated {
							updates++
						}
						if event.Phase == harness.PhaseCompleted {
							require.Contains(t, strings.ToLower(event.Text), "done")
							require.Equal(t, name == "background", rootCompleted)
							summaries++
						}
					}
				case <-time.After(time.Second):
					t.Fatal("missing agent completion")
				}
			}
			require.Positive(t, updates)
			require.GreaterOrEqual(t, commands, 2)
			if name == "background" {
				require.Positive(t, childReplies)
			}
			require.NoError(t, <-done)
			require.NoError(t, session.Stop())
			for event := range session.Events() {
				if event.Kind == harness.EventSubagent {
					require.NotEqual(t, harness.PhaseCompleted, event.Phase)
				}
			}
		})
	}
}

func TestClaudeTaskNotificationResultDoesNotFinishNewTurn(t *testing.T) {
	frames := harnesstest.ReadCapture(t, "testdata/background-agent-2.1.333.golden.jsonl")
	session, script, first := startCapturedClaudeTurn(t)
	var result, backgroundResult string
	for _, frame := range frames {
		var msg message
		require.NoError(t, json.Unmarshal(frame.Recv, &msg))
		if msg.Type != "result" {
			continue
		}
		if msg.Origin == nil {
			result = string(frame.Recv)
		} else {
			backgroundResult = string(frame.Recv)
		}
	}
	require.NotEmpty(t, result)
	require.NotEmpty(t, backgroundResult)
	script.Push(result)
	require.NoError(t, <-first)
	harnesstest.AwaitEvent(t, session.Events(), harness.EventTurnCompleted)

	done := make(chan error, 1)
	go func() { done <- session.SendTurn(t.Context(), "second turn") }()
	require.Eventually(t, func() bool { return script.WriteCount() >= 3 }, time.Second, time.Millisecond)
	script.Push(backgroundResult)
	script.Push(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"second reply"}}}`)
	select {
	case err := <-done:
		t.Fatalf("the background notification ended the next turn: %v", err)
	case event := <-session.Events():
		require.Equal(t, harness.EventTurnStarted, event.Kind)
	case <-time.After(time.Second):
		t.Fatal("missing turn start")
	}
	reply := harnesstest.AwaitEvent(t, session.Events(), harness.EventAssistantTextDelta)
	require.Equal(t, "second reply", reply.Text)
	script.Push(result)
	require.NoError(t, <-done)
}

func TestCapturedClaudeBackgroundApproval(t *testing.T) {
	frames := harnesstest.ReadCapture(t, "testdata/background-approval-2.1.333.golden.jsonl")
	session, script, done := startCapturedClaudeTurn(t)
	var expected message
	for _, frame := range frames {
		if frame.Send != nil {
			require.NoError(t, json.Unmarshal(frame.Send, &expected))
			break
		}
		script.Push(string(frame.Recv))
	}
	child := harnesstest.AwaitEvent(t, session.Events(), harness.EventSubagent)
	require.Equal(t, harness.PhaseStarted, child.Phase)
	require.NoError(t, <-done)
	approval := harnesstest.AwaitEvent(t, session.Events(), harness.EventApprovalRequested)
	require.Equal(t, child.ItemID, approval.ParentItemID)
	require.Equal(t, child.TurnID, approval.TurnID)
	require.Contains(t, approval.Command, "touch approval-probe.txt")
	require.NoError(t, session.Respond(approval.RequestID, harness.DecisionDeny))
	reply := controlResponseFor(t, script.Writes(), approval.RequestID)
	require.JSONEq(t, string(expected.Response), string(reply.Response))
}
