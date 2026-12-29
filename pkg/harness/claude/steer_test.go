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

const steerInit = `{"type":"system","subtype":"init","session_id":"sid","claude_code_version":"2.1.355","capabilities":["msg_lifecycle_v1","interrupt_cancel_queued_v1"]}`

// startSteerableTurn starts a turn on a Claude that advertised steering.
func startSteerableTurn(t *testing.T) (*harnesstest.ScriptedIO, harness.Session, chan error) {
	t.Helper()
	script := harnesstest.NewScriptedIO(initResponse("init-1"))
	session, err := testDriver(script).StartSession(context.Background(), harness.SessionOptions{Cwd: "/tmp/project"})
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- session.SendTurn(context.Background(), "work") }()
	require.Eventually(t, func() bool { return script.WriteCount() >= 2 }, time.Second, time.Millisecond)
	script.Push(steerInit)
	script.Push(`{"type":"stream_event","event":{"type":"message_start"},"session_id":"sid"}`)
	harnesstest.AwaitEvent(t, session.Events(), harness.EventTurnStarted)
	return script, session, done
}

func steerSent(t *testing.T, script *harnesstest.ScriptedIO, session harness.Session, id, text string) message {
	t.Helper()
	before := script.WriteCount()
	require.NoError(t, session.(harness.Steerer).Steer(context.Background(), id, text))
	writes := script.Writes()
	require.Len(t, writes, before+1)
	var sent message
	require.NoError(t, json.Unmarshal([]byte(writes[before]), &sent))
	return sent
}

func lifecycle(uuid, state string) string {
	return `{"type":"command_lifecycle","command_uuid":"` + uuid + `","state":"` + state + `","session_id":"sid"}`
}

func requireRunning(t *testing.T, done chan error) {
	t.Helper()
	select {
	case err := <-done:
		t.Fatalf("turn ended early: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestSteerNeedsARunningTurnOnASteerableClaude(t *testing.T) {
	script := harnesstest.NewScriptedIO(initResponse("init-1"))
	session, err := testDriver(script).StartSession(context.Background(), harness.SessionOptions{Cwd: "/tmp/project"})
	require.NoError(t, err)
	require.ErrorIs(t, session.(harness.Steerer).Steer(context.Background(), "s1", "idle"), harness.ErrSteerRefused)
	done := make(chan error, 1)
	go func() { done <- session.SendTurn(context.Background(), "work") }()
	require.Eventually(t, func() bool { return script.WriteCount() >= 2 }, time.Second, time.Millisecond)
	// An init without prompt lifecycles cannot prove a steer read or dropped.
	script.Push(`{"type":"stream_event","event":{"type":"message_start"},"session_id":"sid"}`)
	harnesstest.AwaitEvent(t, session.Events(), harness.EventTurnStarted)
	require.ErrorIs(t, session.(harness.Steerer).Steer(context.Background(), "s1", "old cli"), harness.ErrSteerRefused)
	script.Push(resultMessage("success", false))
	require.NoError(t, <-done)
	require.NoError(t, session.Stop())
}

// Live evidence (claude 2.1.355): a steer sent during a tool call is started
// at the tool boundary and both prompts share one result.
func TestSteerFoldedIntoTheRunningTurnIsReadAndEndsWithItsResult(t *testing.T) {
	script, session, done := startSteerableTurn(t)
	sent := steerSent(t, script, session, "s1", "also this")
	require.Equal(t, "user", sent.Type)
	require.Equal(t, "next", sent.Priority)
	require.Len(t, sent.UUID, 36)
	require.Contains(t, string(sent.Message), "also this")

	script.Push(lifecycle(sent.UUID, "queued"))
	script.Push(lifecycle(sent.UUID, "started"))
	read := harnesstest.AwaitEvent(t, session.Events(), harness.EventSteer)
	require.Equal(t, "s1", read.ItemID)
	require.Equal(t, harness.PhaseCompleted, read.Phase)
	script.Push(resultMessage("success", false))
	require.NoError(t, <-done)
	require.NoError(t, session.Stop())
}

// Live evidence (claude 2.1.355): with no tool boundary, Claude ends the turn
// with a result and then starts the queued steer, which ends with a second
// result. The turn stays open across both.
func TestSteerQueuedAtAResultHoldsTheTurnForItsAnswer(t *testing.T) {
	script, session, done := startSteerableTurn(t)
	sent := steerSent(t, script, session, "s1", "and then")
	script.Push(resultMessage("success", false))
	requireRunning(t, done)
	require.ErrorIs(t, session.SendTurn(context.Background(), "overlap"), harness.ErrTurnStart)

	script.Push(lifecycle(sent.UUID, "started"))
	require.Equal(t, "s1", harnesstest.AwaitEvent(t, session.Events(), harness.EventSteer).ItemID)
	script.Push(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"answer"}},"session_id":"sid"}`)
	requireRunning(t, done)
	script.Push(resultMessage("success", false))
	require.NoError(t, <-done)
	completions := 0
	for _, event := range drainAvailable(session.Events()) {
		if event.Kind == harness.EventTurnCompleted {
			completions++
		}
	}
	require.Equal(t, 1, completions)
	require.NoError(t, session.Stop())
}

func TestSteerDroppedAfterAHeldResultEndsTheTurnUnread(t *testing.T) {
	script, session, done := startSteerableTurn(t)
	sent := steerSent(t, script, session, "s1", "too late")
	script.Push(resultMessage("success", false))
	requireRunning(t, done)
	script.Push(lifecycle(sent.UUID, "discarded"))
	require.NoError(t, <-done)
	for _, event := range drainAvailable(session.Events()) {
		require.NotEqual(t, harness.EventSteer, event.Kind)
	}
	require.NoError(t, session.Stop())
}

// A failed result ends the chat's turn, so it waits like any other result.
func TestSteerQueuedAtAFailedResultHoldsItsErrorToo(t *testing.T) {
	script, session, done := startSteerableTurn(t)
	sent := steerSent(t, script, session, "s1", "and then")
	script.Push(resultMessage("error_max_turns", true))
	requireRunning(t, done)
	script.Push(lifecycle(sent.UUID, "started"))
	script.Push(resultMessage("success", false))
	require.NoError(t, <-done)
	for _, event := range drainAvailable(session.Events()) {
		require.NotEqual(t, harness.EventError, event.Kind)
	}
	require.NoError(t, session.Stop())
}

// Live evidence (claude 2.1.355): a plain interrupt leaves a queued steer to
// run as a turn of its own, so Stop asks Claude to cancel queued prompts.
func TestInterruptCancelsQueuedSteers(t *testing.T) {
	script, session, done := startSteerableTurn(t)
	sent := steerSent(t, script, session, "s1", "never mind")
	interrupted := make(chan error, 1)
	go func() { interrupted <- session.Interrupt(context.Background()) }()
	require.Eventually(t, func() bool {
		return strings.Contains(script.Writes()[script.WriteCount()-1], `"cancel_queued":true`)
	}, time.Second, time.Millisecond)
	script.Push(lifecycle(sent.UUID, "cancelled"))
	script.Push(`{"type":"result","subtype":"error_during_execution","is_error":true,"terminal_reason":"aborted_tools","session_id":"sid"}`)
	require.NoError(t, <-interrupted)
	require.NoError(t, <-done)
	var completed harness.Event
	for _, event := range drainAvailable(session.Events()) {
		require.NotEqual(t, harness.EventSteer, event.Kind)
		require.NotEqual(t, harness.EventError, event.Kind)
		if event.Kind == harness.EventTurnCompleted {
			completed = event
		}
	}
	require.Equal(t, harness.PhaseDeclined, completed.Phase)
	require.Equal(t, "interrupted", completed.Status)
	require.NoError(t, session.Stop())
}

func TestSteerUnreadWhenClaudeExits(t *testing.T) {
	script, session, done := startSteerableTurn(t)
	steerSent(t, script, session, "s1", "lost")
	require.NoError(t, script.Close())
	require.ErrorIs(t, <-done, harness.ErrTransportClosed)
	for event := range session.Events() {
		require.NotEqual(t, harness.EventSteer, event.Kind)
	}
}
