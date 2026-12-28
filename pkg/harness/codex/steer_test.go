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

func requestWithMethod(t *testing.T, lines []string, method string) rpcMessage {
	t.Helper()
	for _, line := range lines {
		var message rpcMessage
		require.NoError(t, json.Unmarshal([]byte(line), &message))
		if message.Method == method {
			return message
		}
	}
	t.Fatalf("request %s not found in %v", method, lines)
	return rpcMessage{}
}

func TestSteerReachesTheRunningTurnAndIsReadOnceRecorded(t *testing.T) {
	script := approvalScript()
	session, err := testDriver(script).StartSession(context.Background(), harness.SessionOptions{Cwd: "/tmp/project"})
	require.NoError(t, err)
	steerer := session.(harness.Steerer)
	require.ErrorIs(t, steerer.Steer(context.Background(), "s0", "too early"), harness.ErrSteerRefused)

	done := make(chan error, 1)
	go func() { done <- session.SendTurn(context.Background(), "work") }()
	require.Eventually(t, func() bool { return containsMethod(script.Writes(), "turn/start") }, time.Second, time.Millisecond)
	script.Push(`{"jsonrpc":"2.0","method":"turn/started","params":{"threadId":"thr_1","turn":{"id":"turn_1","status":"inProgress"}}}`)
	harnesstest.AwaitEvent(t, session.Events(), harness.EventTurnStarted)

	steered := make(chan error, 1)
	go func() { steered <- steerer.Steer(context.Background(), "s1", "also this") }()
	require.Eventually(t, func() bool { return containsMethod(script.Writes(), "turn/steer") }, time.Second, time.Millisecond)
	request := requestWithMethod(t, script.Writes(), "turn/steer")
	var params turnSteerParams
	require.NoError(t, json.Unmarshal(request.Params, &params))
	require.Equal(t, turnSteerParams{ThreadID: "thr_1", ClientUserMessageID: "s1", Input: []userInput{{Type: "text", Text: "also this"}}, ExpectedTurnID: "turn_1"}, params)
	// A caller that stops waiting still hears that Codex read its steer.
	timeout, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	require.ErrorIs(t, steerer.Steer(timeout, "s0", "unanswered"), harness.ErrTimeout)
	script.Push(`{"jsonrpc":"2.0","method":"item/started","params":{"threadId":"thr_1","turnId":"turn_1","item":{"type":"userMessage","id":"u0","clientId":"s0","content":[]}}}`)
	require.Equal(t, "s0", harnesstest.AwaitEvent(t, session.Events(), harness.EventSteer).ItemID)
	// Codex records the steer before it answers the request.
	script.Push(`{"jsonrpc":"2.0","method":"item/started","params":{"threadId":"thr_1","turnId":"turn_1","item":{"type":"userMessage","id":"u1","clientId":"s1","content":[]}}}`)
	script.Push(`{"jsonrpc":"2.0","id":` + string(request.ID) + `,"result":{"turnId":"turn_1"}}`)
	require.NoError(t, <-steered)
	read := harnesstest.AwaitEvent(t, session.Events(), harness.EventSteer)
	require.Equal(t, "s1", read.ItemID)
	require.Equal(t, harness.PhaseCompleted, read.Phase)

	script.Push(`{"jsonrpc":"2.0","method":"turn/completed","params":{"threadId":"thr_1","turn":{"id":"turn_1","status":"completed"}}}`)
	require.NoError(t, <-done)
	require.ErrorIs(t, steerer.Steer(context.Background(), "s2", "after the end"), harness.ErrSteerRefused)
	require.NoError(t, session.Stop())
}

// A mismatched expectedTurnId, or a review or compaction turn, comes back as
// a JSON-RPC error; the caller sends the message as the next turn instead.
func TestSteerCodexRefusesIsRefusedAndNeverRead(t *testing.T) {
	script := approvalScript()
	session, err := testDriver(script).StartSession(context.Background(), harness.SessionOptions{Cwd: "/tmp/project"})
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- session.SendTurn(context.Background(), "work") }()
	require.Eventually(t, func() bool { return containsMethod(script.Writes(), "turn/start") }, time.Second, time.Millisecond)
	script.Push(`{"jsonrpc":"2.0","method":"turn/started","params":{"threadId":"thr_1","turn":{"id":"turn_1","status":"inProgress"}}}`)
	harnesstest.AwaitEvent(t, session.Events(), harness.EventTurnStarted)

	steered := make(chan error, 1)
	go func() { steered <- session.(harness.Steerer).Steer(context.Background(), "s1", "redirect") }()
	require.Eventually(t, func() bool { return containsMethod(script.Writes(), "turn/steer") }, time.Second, time.Millisecond)
	request := requestWithMethod(t, script.Writes(), "turn/steer")
	script.Push(`{"jsonrpc":"2.0","id":` + string(request.ID) + `,"error":{"code":-32600,"message":"active turn is not steerable","data":{"codexErrorInfo":{"activeTurnNotSteerable":{"turnKind":"review"}}}}}`)
	require.ErrorIs(t, <-steered, harness.ErrSteerRefused)

	// A late record of a refused steer is not reported as read.
	script.Push(`{"jsonrpc":"2.0","method":"item/started","params":{"threadId":"thr_1","turnId":"turn_1","item":{"type":"userMessage","id":"u1","clientId":"s1","content":[]}}}`)
	script.Push(`{"jsonrpc":"2.0","method":"turn/completed","params":{"threadId":"thr_1","turn":{"id":"turn_1","status":"completed"}}}`)
	require.NoError(t, <-done)
	for {
		select {
		case event := <-session.Events():
			require.NotEqual(t, harness.EventSteer, event.Kind)
			continue
		default:
		}
		break
	}
	require.NoError(t, session.Stop())
}
