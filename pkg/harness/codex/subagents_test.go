package codex

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	"github.com/stretchr/testify/require"
)

func startCapturedCodexTurn(t *testing.T, first harnesstest.CaptureFrame) (harness.Session, *harnesstest.ScriptedIO, <-chan error) {
	t.Helper()
	var opened rpcMessage
	require.NoError(t, json.Unmarshal(first.Recv, &opened))
	var params notificationEnvelope
	require.NoError(t, json.Unmarshal(opened.Params, &params))
	thread, err := json.Marshal(map[string]any{"id": 2, "result": map[string]any{"thread": map[string]string{"id": params.ThreadID}}})
	require.NoError(t, err)
	script := harnesstest.NewScriptedIO(`{"id":1,"result":{"userAgent":"codex-cli/0.172.0"}}`, string(thread))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	session, err := testDriver(script).StartSession(ctx, harness.SessionOptions{Cwd: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, session.Stop()) })
	var start rpcMessage
	require.NoError(t, json.Unmarshal([]byte(script.Writes()[2]), &start))
	var args threadParams
	require.NoError(t, json.Unmarshal(start.Params, &args))
	require.Equal(t, map[string]any{"default_mode_request_user_input": true}, args.Config["features"])

	done := make(chan error, 1)
	go func() { done <- session.SendTurn(ctx, "probe") }()
	require.Eventually(t, func() bool { return script.WriteCount() >= 4 }, time.Second, time.Millisecond)
	started, err := json.Marshal(map[string]any{"id": 3, "result": map[string]any{"turn": params.Turn}})
	require.NoError(t, err)
	script.Push(string(started))
	return session, script, done
}

func TestCapturedCodexChildApprovalAndCompletion(t *testing.T) {
	frames := harnesstest.ReadCapture(t, "testdata/child-approval-0.172.0.golden.jsonl")
	session, script, done := startCapturedCodexTurn(t, frames[0])
	var expected rpcMessage
	for _, frame := range frames {
		if frame.Send != nil {
			require.NoError(t, json.Unmarshal(frame.Send, &expected))
			break
		}
		script.Push(string(frame.Recv))
	}
	root := harnesstest.AwaitEvent(t, session.Events(), harness.EventTurnStarted)
	start := harnesstest.AwaitEvent(t, session.Events(), harness.EventSubagent)
	child := harnesstest.AwaitEvent(t, session.Events(), harness.EventTurnStarted)
	require.Equal(t, harness.PhaseStarted, start.Phase)
	require.Equal(t, "/root/probe", start.Name)
	require.Equal(t, root.TurnID, start.TurnID)
	require.Equal(t, start.ItemID, child.ParentItemID)
	require.NotEqual(t, root.TurnID, child.TurnID)

	text := harnesstest.AwaitEvent(t, session.Events(), harness.EventAssistantTextDelta)
	require.Equal(t, start.ItemID, text.ParentItemID)
	request := harnesstest.AwaitEvent(t, session.Events(), harness.EventApprovalRequested)
	require.Equal(t, start.ItemID, request.ParentItemID)
	require.Equal(t, child.TurnID, request.TurnID)
	require.Contains(t, request.Command, "touch approval-probe.txt")
	require.NoError(t, session.Respond(request.RequestID, harness.DecisionDeny))
	require.JSONEq(t, string(expected.Result), string(responseWithID(t, script.Writes(), request.RequestID).Result))

	afterResponse := false
	for _, frame := range frames[0 : len(frames)-1] {
		if afterResponse {
			script.Push(string(frame.Recv))
		}
		if frame.Send != nil {
			afterResponse = true
		}
	}
	finished := harnesstest.AwaitEvent(t, session.Events(), harness.EventSubagent)
	require.Equal(t, harness.PhaseCompleted, finished.Phase)
	require.Equal(t, start.ItemID, finished.ItemID)
	require.Contains(t, finished.Text, "rejected by user")
	select {
	case err := <-done:
		t.Fatalf("child completion ended the root turn: %v", err)
	default:
	}
	script.Push(string(frames[len(frames)-1].Recv))
	require.NoError(t, <-done)
}

func TestCodexCollabReceiverTurnsAreIndependent(t *testing.T) {
	frames := harnesstest.ReadCapture(t, "testdata/child-approval-0.172.0.golden.jsonl")
	session, script, done := startCapturedCodexTurn(t, frames[0])
	script.Push(string(frames[0].Recv))
	root := harnesstest.AwaitEvent(t, session.Events(), harness.EventTurnStarted)
	item := threadItem{ID: "spawn", Type: "collabAgentToolCall", Tool: "spawnAgent", ReceiverThreadIDs: []string{"child-a", "child-b"}}
	collab, err := json.Marshal(map[string]any{
		"method": "item/completed",
		"params": map[string]any{"threadId": session.ID(), "turnId": root.TurnID, "item": item},
	})
	require.NoError(t, err)
	script.Push(string(collab))
	for _, id := range item.ReceiverThreadIDs {
		start := harnesstest.AwaitEvent(t, session.Events(), harness.EventSubagent)
		require.Equal(t, id, start.ItemID)
		require.Equal(t, root.TurnID, start.TurnID)
	}
	script.Push(`{"method":"turn/started","params":{"threadId":"child-a","turn":{"id":"turn-a","status":"inProgress"}}}`)
	script.Push(`{"method":"turn/started","params":{"threadId":"child-b","turn":{"id":"turn-b","status":"inProgress"}}}`)
	script.Push(`{"method":"turn/completed","params":{"threadId":"child-a","turn":{"id":"turn-a","status":"completed"}}}`)
	script.Push(`{"id":60,"method":"item/commandExecution/requestApproval","params":{"threadId":"child-b","turnId":"turn-a","itemId":"stale","command":"pwd"}}`)
	script.Push(`{"id":61,"method":"item/commandExecution/requestApproval","params":{"threadId":"child-b","turnId":"turn-b","itemId":"active","command":"pwd"}}`)

	approval := harnesstest.AwaitEvent(t, session.Events(), harness.EventApprovalRequested)
	require.Equal(t, "61", approval.RequestID)
	require.Equal(t, "child-b", approval.ParentItemID)
	require.Equal(t, "turn-b", approval.TurnID)
	require.JSONEq(t, `{"decision":"decline"}`, string(responseWithID(t, script.Writes(), "60").Result))
	require.NoError(t, session.Respond(approval.RequestID, harness.DecisionDeny))
	script.Push(string(frames[len(frames)-1].Recv))
	require.NoError(t, <-done)
}
