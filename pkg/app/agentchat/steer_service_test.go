package agentchat

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/stretchr/testify/require"
)

// steerCall is one Steer the service made; the test answers it on result.
type steerCall struct {
	id, text string
	result   chan error
}

type steerableSession struct {
	*fakeSession
	steers chan steerCall
}

func (s steerableSession) Steer(ctx context.Context, id, text string) error {
	call := steerCall{id: id, text: text, result: make(chan error, 1)}
	s.steers <- call
	select {
	case err := <-call.result:
		return err
	case <-ctx.Done():
		return harness.Phase(harness.ErrTimeout, ctx.Err())
	}
}

type steerChat struct {
	ctx       context.Context
	service   *Service
	fake      *fakeHarness
	sessionID string
	vaultPath string
}

// newSteerChat opens a chat whose first turn, "work", is running in the
// harness as turn-1.
func newSteerChat(t *testing.T, steerable bool) steerChat {
	t.Helper()
	env := setTestSettings(t, Settings{Harness: harness.KindCodex})
	chat := steerChat{ctx: vaultconfig.WithEnv(context.Background(), env), fake: newFakeHarness(), vaultPath: t.TempDir()}
	if steerable {
		chat.fake.steers = make(chan steerCall, 4)
	}
	var err error
	chat.service, err = NewService(chat.ctx, chat.vaultPath, map[harness.Kind]harness.Harness{harness.KindCodex: chat.fake})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, chat.service.Close()) })
	created, err := chat.service.CreateSession(chat.ctx, "Steer")
	require.NoError(t, err)
	chat.sessionID = created.Session.ID
	_, err = chat.service.SendMessage(chat.ctx, chat.sessionID, "work")
	require.NoError(t, err)
	require.Equal(t, "work", receive(t, chat.fake.session.turns))
	chat.fake.session.events <- harness.Event{Kind: harness.EventTurnStarted, TurnID: "turn-1"}
	return chat
}

// sendAsync sends content without waiting, for a send held by its Steer.
func (c steerChat) sendAsync(content string) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := c.service.SendMessage(c.ctx, c.sessionID, content)
		done <- err
	}()
	return done
}

func (c steerChat) finish(turnID string) {
	c.fake.session.events <- harness.Event{Kind: harness.EventTurnCompleted, TurnID: turnID}
	c.fake.session.turnResults <- nil
}

func (c steerChat) message(t *testing.T, content string) Message {
	t.Helper()
	thread, err := c.service.GetSession(c.ctx, c.sessionID)
	require.NoError(t, err)
	for _, message := range thread.Messages {
		if message.Content == content {
			return message
		}
	}
	t.Fatalf("no message %q", content)
	return Message{}
}

func (c steerChat) turnRow(t *testing.T, content string) (status, steeredInto string) {
	t.Helper()
	var into *string
	require.NoError(t, c.service.store.(*Store).db.QueryRow(`SELECT t.status, t.steered_into FROM agent_turns t
		JOIN agent_messages m ON m.id = t.message_id WHERE m.content = ? ORDER BY t.rowid DESC LIMIT 1`, content).Scan(&status, &into))
	if into != nil {
		steeredInto = *into
	}
	return status, steeredInto
}

// nextTurnIs proves no turn ran in between: a duplicate would reach the
// harness before content does.
func (c steerChat) nextTurnIs(t *testing.T, content string) {
	t.Helper()
	require.Eventually(t, func() bool { return !c.service.turnRunning(c.sessionID) }, 5*time.Second, time.Millisecond)
	_, err := c.service.SendMessage(c.ctx, c.sessionID, content)
	require.NoError(t, err)
	require.Equal(t, content, receive(t, c.fake.session.turns))
}

func TestSteerReachesTheRunningTurnAndStartsNoTurnOfItsOwn(t *testing.T) {
	chat := newSteerChat(t, true)
	done := chat.sendAsync("also check the tests")
	call := receive(t, chat.fake.steers)
	require.Contains(t, call.text, "also check the tests")
	call.result <- nil
	require.NoError(t, receive(t, done))
	require.False(t, chat.message(t, "also check the tests").Queued, "a steered message waits for no turn")

	chat.fake.session.events <- harness.Event{Kind: harness.EventSteer, ItemID: call.id, TurnID: "turn-1", Phase: harness.PhaseCompleted}
	require.Eventually(t, func() bool {
		status, _ := chat.turnRow(t, "also check the tests")
		return status == statusCompleted
	}, 5*time.Second, time.Millisecond)
	chat.finish("turn-1")
	chat.nextTurnIs(t, "next")
	_, into := chat.turnRow(t, "also check the tests")
	require.NotEmpty(t, into, "the message records the turn that read it")
}

func TestSteerTheHarnessRefusesWaitsForTheNextTurn(t *testing.T) {
	chat := newSteerChat(t, true)
	done := chat.sendAsync("also check the tests")
	call := receive(t, chat.fake.steers)
	call.result <- fmt.Errorf("%w: turn id mismatch", harness.ErrSteerRefused)
	require.NoError(t, receive(t, done))
	require.True(t, chat.message(t, "also check the tests").Queued)

	chat.finish("turn-1")
	require.Contains(t, receive(t, chat.fake.session.turns), "also check the tests")
	require.False(t, chat.message(t, "also check the tests").Queued)
}

// T3's requeueUnreadSteers: Stop or a finished turn can drop a steer the CLI
// took; only the agent reading it proves delivery.
func TestSteerTheTurnEndsWithoutReadingRunsAsTheNextTurn(t *testing.T) {
	chat := newSteerChat(t, true)
	done := chat.sendAsync("also check the tests")
	call := receive(t, chat.fake.steers)
	call.result <- nil
	require.NoError(t, receive(t, done))
	sent := chat.message(t, "also check the tests").CreatedAt

	chat.finish("turn-1")
	require.Contains(t, receive(t, chat.fake.session.turns), "also check the tests")
	require.Equal(t, sent, chat.message(t, "also check the tests").CreatedAt, "the message keeps the time it was sent")
	chat.finish("turn-2")
	chat.nextTurnIs(t, "next")
}

func TestSteerTheTurnEndsBetweenClaimAndSteerRunsTheMessageOnce(t *testing.T) {
	chat := newSteerChat(t, true)
	done := chat.sendAsync("also check the tests")
	call := receive(t, chat.fake.steers)
	// The turn ends while the service waits on the harness, whose answer the
	// next turn waits for: a late steer would land in it.
	chat.finish("turn-1")
	require.Eventually(t, func() bool {
		return chat.message(t, "also check the tests").Queued || chat.service.turnRunning(chat.sessionID)
	}, 5*time.Second, time.Millisecond)
	require.Never(t, func() bool { return len(chat.fake.session.turns) > 0 }, 50*time.Millisecond, time.Millisecond)
	call.result <- fmt.Errorf("%w: no running turn", harness.ErrSteerRefused)
	require.NoError(t, receive(t, done))
	require.Contains(t, receive(t, chat.fake.session.turns), "also check the tests")
	chat.finish("turn-2")
	chat.nextTurnIs(t, "next")
}

func TestSteerMessagesWaitInOrderWhenTheHarnessCannotSteer(t *testing.T) {
	chat := newSteerChat(t, false)
	for _, content := range []string{"first", "second"} {
		_, err := chat.service.SendMessage(chat.ctx, chat.sessionID, content)
		require.NoError(t, err)
		require.True(t, chat.message(t, content).Queued)
	}
	chat.finish("turn-1")
	require.Contains(t, receive(t, chat.fake.session.turns), "first")
	require.True(t, chat.message(t, "second").Queued)
	chat.finish("turn-2")
	require.Contains(t, receive(t, chat.fake.session.turns), "second")
}

// A hidden page keeps its connection for a turn that is about to ask for its text.
func TestTurnShowsAsPendingBeforeItsAgentRuns(t *testing.T) {
	chat := newSteerChat(t, false)
	created, err := chat.service.CreateSession(chat.ctx, "Claimed")
	require.NoError(t, err)
	chat.sessionID = created.Session.ID
	turn, _, err := chat.service.store.QueueTurn(chat.ctx, makeTurn(chat.sessionID, humanTrigger, "user", "then this", nil), nil)
	require.NoError(t, err)
	require.False(t, chat.message(t, "then this").Queued)
	thread, err := chat.service.GetSession(chat.ctx, chat.sessionID)
	require.NoError(t, err)
	require.True(t, thread.Session.TurnPending)
	require.False(t, thread.Session.TurnRunning, "Stop has nothing to interrupt yet")

	// A steer its turn ended without reading waits again until the next claim.
	setStatus := func(status string) {
		_, err := chat.service.store.(*Store).execWrite(chat.ctx, `UPDATE agent_turns SET status = ? WHERE id = ?`, status, turn.id)
		require.NoError(t, err)
	}
	setStatus(statusWaiting)
	thread, err = chat.service.GetSession(chat.ctx, chat.sessionID)
	require.NoError(t, err)
	require.True(t, thread.Session.TurnPending)
	setStatus(statusQueued)

	_, _, err = chat.service.store.FinishTurn(chat.ctx, turn, turnOutcome{status: statusFailed, requestStatus: statusCancelled})
	require.NoError(t, err)
	thread, err = chat.service.GetSession(chat.ctx, chat.sessionID)
	require.NoError(t, err)
	require.False(t, thread.Session.TurnPending)
}

func TestSteerNeverOvertakesAMessageThatWaits(t *testing.T) {
	chat := newSteerChat(t, true)
	for _, content := range []string{"/compact", "then this"} {
		_, err := chat.service.SendMessage(chat.ctx, chat.sessionID, content)
		require.NoError(t, err)
		require.True(t, chat.message(t, content).Queued)
	}
	require.Empty(t, chat.fake.steers)
	chat.finish("turn-1")
	require.Contains(t, receive(t, chat.fake.session.turns), "/compact")
	chat.finish("turn-2")
	require.Contains(t, receive(t, chat.fake.session.turns), "then this")
}

func TestSteerUnansweredReleasesTheSendAndIsSettledByItsTurn(t *testing.T) {
	chat := newSteerChat(t, true)
	chat.service.steerTimeout = 10 * time.Millisecond
	done := chat.sendAsync("also check the tests")
	call := receive(t, chat.fake.steers)
	require.NoError(t, receive(t, done))
	_, into := chat.turnRow(t, "also check the tests")
	require.NotEmpty(t, into, "the agent may still have it")

	chat.fake.session.events <- harness.Event{Kind: harness.EventSteer, ItemID: call.id, TurnID: "turn-1", Phase: harness.PhaseCompleted}
	chat.finish("turn-1")
	chat.nextTurnIs(t, "next")
}

// The agent can act on a steer before Rhizome stores that it read it.
func TestSteerAFailedTurnMayHaveReadSaysSoWhenItRuns(t *testing.T) {
	chat := newSteerChat(t, true)
	done := chat.sendAsync("also check the tests")
	call := receive(t, chat.fake.steers)
	call.result <- nil
	require.NoError(t, receive(t, done))
	chat.fake.session.turnResults <- errors.New("boom")
	prompt := receive(t, chat.fake.session.turns)
	require.Contains(t, prompt, "[Rhizome retry]")
	require.Contains(t, prompt, "also check the tests")

	// The note stays until a try gets through, also when one never starts.
	chat.fake.session.turnResults <- harness.Phase(harness.ErrTurnStart, errors.New("mcp reload failed"))
	require.Eventually(t, func() bool { return !chat.service.turnRunning(chat.sessionID) }, 5*time.Second, time.Millisecond)
	_, err := chat.service.Retry(chat.ctx, chat.sessionID, "")
	require.NoError(t, err)
	require.Contains(t, receive(t, chat.fake.session.turns), "[Rhizome retry]")
}

// T3 queues input while a run is still starting, so steering cannot reject it.
func TestSteerAMessageSentWhileTheTurnStartsWaits(t *testing.T) {
	env := setTestSettings(t, Settings{Harness: harness.KindCodex})
	ctx := vaultconfig.WithEnv(context.Background(), env)
	fake := newFakeHarness()
	fake.steers = make(chan steerCall, 4)
	fake.session.modelGate = make(chan struct{})
	service, err := NewService(ctx, t.TempDir(), map[harness.Kind]harness.Harness{harness.KindCodex: fake})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Close()) })
	created, err := service.CreateSession(ctx, "Startup")
	require.NoError(t, err)
	_, err = service.SendMessage(ctx, created.Session.ID, "work")
	require.NoError(t, err)
	receive(t, fake.session.models)

	_, err = service.SendMessage(ctx, created.Session.ID, "early")
	require.NoError(t, err)
	require.Empty(t, fake.steers, "no steer reaches a turn that has not started")
	close(fake.session.modelGate)
	require.Equal(t, "work", receive(t, fake.session.turns))
	fake.session.events <- harness.Event{Kind: harness.EventTurnCompleted, TurnID: "turn-1"}
	fake.session.turnResults <- nil
	require.Contains(t, receive(t, fake.session.turns), "early")
}

// T3's CommandPolicy: the CLI would run a steered command in place of the
// turn's task, so commands wait.
func TestSteerASlashCommandWaitsForItsOwnTurn(t *testing.T) {
	chat := newSteerChat(t, true)
	_, err := chat.service.SendMessage(chat.ctx, chat.sessionID, "/compact")
	require.NoError(t, err)
	require.Empty(t, chat.fake.steers)
	require.True(t, chat.message(t, "/compact").Queued)
	require.False(t, isSlashCommand(Message{Content: "/src/a.ts is wrong"}))
}

// T3 steers a person's message even while the turn waits on a request; only
// automatic sends hold back.
func TestSteerReachesATurnWaitingOnAnApproval(t *testing.T) {
	chat := newSteerChat(t, true)
	chat.fake.session.events <- harness.Event{Kind: harness.EventApprovalRequested, RequestID: "approval-1", Command: "make check"}
	require.Eventually(t, func() bool {
		thread, err := chat.service.GetSession(chat.ctx, chat.sessionID)
		return err == nil && len(thread.Events) > 0 && thread.Events[len(thread.Events)-1].Type == string(harness.EventApprovalRequested)
	}, 5*time.Second, time.Millisecond)
	done := chat.sendAsync("deny it and use the fast tests")
	call := receive(t, chat.fake.steers)
	call.result <- nil
	require.NoError(t, receive(t, done))
}

func TestSteerStopRunsTheMessagesWaitingBehindTheTurn(t *testing.T) {
	chat := newSteerChat(t, false)
	_, err := chat.service.SendMessage(chat.ctx, chat.sessionID, "afterwards")
	require.NoError(t, err)
	require.NoError(t, chat.service.Interrupt(chat.ctx, chat.sessionID))
	receive(t, chat.fake.session.interrupts)
	chat.fake.session.events <- harness.Event{Kind: harness.EventTurnCompleted, TurnID: "turn-1", Status: "interrupted", Phase: harness.PhaseDeclined}
	chat.fake.session.turnResults <- nil
	require.Contains(t, receive(t, chat.fake.session.turns), "afterwards")
}

func TestSteerStopAllCancelsTheWaitingMessages(t *testing.T) {
	chat := newSteerChat(t, false)
	_, err := chat.service.SendMessage(chat.ctx, chat.sessionID, "afterwards")
	require.NoError(t, err)
	stream, unsubscribe := chat.service.Subscribe(chat.sessionID)
	defer unsubscribe()
	require.NoError(t, chat.service.StopAll(chat.ctx, chat.sessionID))
	stopped := false
	for event := range stream {
		stopped = stopped || event.Type == string(harness.EventTurnCompleted)
		if event.Type == "message-updated" && event.Message.Content == "afterwards" {
			require.False(t, event.Message.Queued)
			require.True(t, stopped, "the message shows below the turn it waited for")
			break
		}
	}
	require.False(t, chat.message(t, "afterwards").Queued)
	status, _ := chat.turnRow(t, "afterwards")
	require.Equal(t, statusCancelled, status)
}

// T3 pauses the queue after a restart; the person's next send resumes it.
func TestSteerARestartPausesWaitingMessagesUntilTheNextSend(t *testing.T) {
	chat := newSteerChat(t, false)
	_, err := chat.service.SendMessage(chat.ctx, chat.sessionID, "afterwards")
	require.NoError(t, err)
	require.NoError(t, chat.service.Close())

	fake := newFakeHarness()
	reopened, err := NewService(chat.ctx, chat.vaultPath, map[harness.Kind]harness.Harness{harness.KindCodex: fake})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, reopened.Close()) })
	chat.service, chat.fake = reopened, fake
	require.True(t, chat.message(t, "afterwards").Queued)
	require.False(t, reopened.turnRunning(chat.sessionID))

	_, err = reopened.SendMessage(chat.ctx, chat.sessionID, "resume")
	require.NoError(t, err)
	require.Contains(t, receive(t, fake.session.turns), "afterwards")
	chat.finish("turn-1")
	require.Contains(t, receive(t, fake.session.turns), "resume")
}

// A subagent's results wake its parent, which must not send what the restart paused.
func TestSteerARestartsWakesLeaveWaitingMessagesPaused(t *testing.T) {
	chat := newSteerChat(t, false)
	_, err := chat.service.SendMessage(chat.ctx, chat.sessionID, "afterwards")
	require.NoError(t, err)
	require.NoError(t, chat.service.Close())
	fake := newFakeHarness()
	reopened, err := NewService(chat.ctx, chat.vaultPath, map[harness.Kind]harness.Harness{harness.KindCodex: fake})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, reopened.Close()) })
	chat.service, chat.fake = reopened, fake
	reopened.wake(chat.sessionID)
	reopened.workers.Wait()
	require.True(t, chat.message(t, "afterwards").Queued)
	require.Empty(t, fake.session.turns)
}

func TestSteerASubmissionRepeatedStoresAndSteersOnce(t *testing.T) {
	chat := newSteerChat(t, true)
	request := SendMessageRequest{Content: "also check the tests", ClientSubmissionID: "submit-1"}
	done := make(chan error, 1)
	go func() {
		_, err := chat.service.Submit(chat.ctx, chat.sessionID, request)
		done <- err
	}()
	call := receive(t, chat.fake.steers)
	call.result <- nil
	require.NoError(t, receive(t, done))
	_, err := chat.service.Submit(chat.ctx, chat.sessionID, request)
	require.NoError(t, err)
	require.Empty(t, chat.fake.steers, "a repeated submission is not steered again")

	queued := SendMessageRequest{Content: "/compact", ClientSubmissionID: "submit-2"}
	for range 2 {
		_, err = chat.service.Submit(chat.ctx, chat.sessionID, queued)
		require.NoError(t, err)
	}
	thread, err := chat.service.GetSession(chat.ctx, chat.sessionID)
	require.NoError(t, err)
	require.Len(t, thread.Messages, 3, "work, the steer and the command, each once")
}

func TestRetryRunsTheFailedTurnsMessageWithoutStoringItAgain(t *testing.T) {
	chat := newSteerChat(t, false)
	_, err := chat.service.Retry(chat.ctx, chat.sessionID, "")
	require.ErrorIs(t, err, ErrConflict, "a running turn cannot be retried")

	chat.fake.session.turnResults <- fmt.Errorf("%w: context deadline exceeded", harness.ErrTimeout)
	var errorsShown []Event
	require.Eventually(t, func() bool {
		thread, err := chat.service.GetSession(chat.ctx, chat.sessionID)
		errorsShown = nil
		for _, event := range thread.Events {
			if event.Type == string(harness.EventError) {
				errorsShown = append(errorsShown, event)
			}
		}
		return err == nil && len(errorsShown) > 0 && !chat.service.turnRunning(chat.sessionID)
	}, 5*time.Second, time.Millisecond)
	require.Len(t, errorsShown, 1)
	require.Equal(t, "Codex didn't respond in time. Retry to send the message again.", errorsShown[0].Content)
	require.Contains(t, errorsShown[0].Error, "context deadline exceeded")

	_, err = chat.service.Retry(chat.ctx, chat.sessionID, "")
	require.NoError(t, err)
	prompt := receive(t, chat.fake.session.turns)
	require.Contains(t, prompt, "[Rhizome retry]", "the provider started turn-1, so its context may hold part of the work")
	require.Contains(t, prompt, "work")
	chat.finish("turn-2")
	require.Eventually(t, func() bool { return !chat.service.turnRunning(chat.sessionID) }, 5*time.Second, time.Millisecond)
	thread, err := chat.service.GetSession(chat.ctx, chat.sessionID)
	require.NoError(t, err)
	require.Len(t, thread.Messages, 1, "the retry reuses the stored message")
	_, err = chat.service.Retry(chat.ctx, chat.sessionID, "")
	require.ErrorIs(t, err, ErrConflict, "the last turn did not fail")
}

func TestRetryFromAWindowLeftBehindDoesNotRerunALaterTurn(t *testing.T) {
	chat := newSteerChat(t, false)
	fail := func() {
		chat.fake.session.turnResults <- errors.New("boom")
		require.Eventually(t, func() bool { return !chat.service.turnRunning(chat.sessionID) }, 5*time.Second, time.Millisecond)
	}
	// failures are the turns the person sees Retry on.
	failures := func() (turns []string) {
		thread, err := chat.service.GetSession(chat.ctx, chat.sessionID)
		require.NoError(t, err)
		for _, event := range thread.Events {
			if event.Type == string(harness.EventError) {
				turns = append(turns, event.Result.TurnID)
			}
		}
		return turns
	}
	require.Eventually(t, func() bool {
		chat.service.mu.Lock()
		defer chat.service.mu.Unlock()
		return chat.service.live[chat.sessionID].turn.record.providerID != ""
	}, 5*time.Second, time.Millisecond)
	fail()
	require.Eventually(t, func() bool { return len(failures()) == 1 }, 5*time.Second, time.Millisecond)
	_, err := chat.service.SendMessage(chat.ctx, chat.sessionID, "later")
	require.NoError(t, err)
	require.Contains(t, receive(t, chat.fake.session.turns), "later")
	fail()
	require.Eventually(t, func() bool { return len(failures()) == 2 }, 5*time.Second, time.Millisecond)

	seen := failures()
	_, err = chat.service.Retry(chat.ctx, chat.sessionID, seen[0])
	require.ErrorIs(t, err, ErrConflict)
	_, err = chat.service.Retry(chat.ctx, chat.sessionID, seen[1])
	require.NoError(t, err)
	require.Contains(t, receive(t, chat.fake.session.turns), "later")
}

// Codex can exit before it answers turn/start, and the error then has no turn id.
func TestRetryAnErrorBeforeTheProviderNamesTheTurnNamesItAnyway(t *testing.T) {
	env := setTestSettings(t, Settings{Harness: harness.KindCodex})
	ctx := vaultconfig.WithEnv(context.Background(), env)
	fake := newFakeHarness()
	service, err := NewService(ctx, t.TempDir(), map[harness.Kind]harness.Harness{harness.KindCodex: fake})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Close()) })
	created, err := service.CreateSession(ctx, "Unnamed")
	require.NoError(t, err)
	_, err = service.SendMessage(ctx, created.Session.ID, "work")
	require.NoError(t, err)
	receive(t, fake.session.turns)
	fake.session.events <- harness.Event{Kind: harness.EventError, Text: "codex exited"}
	require.Eventually(t, func() bool {
		thread, err := service.GetSession(ctx, created.Session.ID)
		return err == nil && len(thread.Events) > 0 && thread.Events[len(thread.Events)-1].Result != nil &&
			thread.Events[len(thread.Events)-1].Result.TurnID != ""
	}, 5*time.Second, time.Millisecond)
	fake.session.turnResults <- errors.New("codex exited")
}

func TestRestartLeavesTheInterruptedTurnAFailureToRetry(t *testing.T) {
	chat := newSteerChat(t, false)
	require.Eventually(t, func() bool {
		chat.service.mu.Lock()
		defer chat.service.mu.Unlock()
		return chat.service.live[chat.sessionID].turn.record.providerID != ""
	}, 5*time.Second, time.Millisecond)
	// Reconcile runs as a new process would, over a turn a crash left running.
	require.NoError(t, chat.service.store.(*Store).Reconcile(chat.ctx))
	thread, err := chat.service.GetSession(chat.ctx, chat.sessionID)
	require.NoError(t, err)
	last := thread.Events[len(thread.Events)-1]
	require.Equal(t, string(harness.EventError), last.Type)
	require.Equal(t, "Rhizome restarted during this turn. Retry to run it again.", last.Content)
	require.Contains(t, last.Result.TurnID, "turn-1")
}

func TestRetryATurnTheAgentNeverStartedSendsTheMessageAsItWas(t *testing.T) {
	env := setTestSettings(t, Settings{Harness: harness.KindCodex})
	ctx := vaultconfig.WithEnv(context.Background(), env)
	fake := newFakeHarness()
	service, err := NewService(ctx, t.TempDir(), map[harness.Kind]harness.Harness{harness.KindCodex: fake})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Close()) })
	created, err := service.CreateSession(ctx, "Never started")
	require.NoError(t, err)
	_, err = service.SendMessage(ctx, created.Session.ID, "work")
	require.NoError(t, err)
	require.Equal(t, "work", receive(t, fake.session.turns))
	fake.session.turnResults <- harness.Phase(harness.ErrTurnStart, errors.New("mcp reload failed"))
	require.Eventually(t, func() bool { return !service.turnRunning(created.Session.ID) }, 5*time.Second, time.Millisecond)

	_, err = service.Retry(ctx, created.Session.ID, "")
	require.NoError(t, err)
	require.Equal(t, "work", receive(t, fake.session.turns))
}

// The second try never reached the provider, but the first one did.
func TestRetryAfterATryThatNeverStartedStillSaysItIsARetry(t *testing.T) {
	chat := newSteerChat(t, false)
	fail := func(cause error) {
		chat.fake.session.turnResults <- cause
		require.Eventually(t, func() bool { return !chat.service.turnRunning(chat.sessionID) }, 5*time.Second, time.Millisecond)
	}
	fail(errors.New("boom"))
	for range 2 {
		_, err := chat.service.Retry(chat.ctx, chat.sessionID, "")
		require.NoError(t, err)
		require.Contains(t, receive(t, chat.fake.session.turns), "[Rhizome retry]")
		fail(harness.Phase(harness.ErrTurnStart, errors.New("mcp reload failed")))
	}
}

func TestRetryWaitsForMessagesAlreadyQueued(t *testing.T) {
	chat := newSteerChat(t, false)
	_, err := chat.service.SendMessage(chat.ctx, chat.sessionID, "afterwards")
	require.NoError(t, err)
	chat.fake.session.turnResults <- errors.New("boom")
	require.Contains(t, receive(t, chat.fake.session.turns), "afterwards")
	_, err = chat.service.Retry(chat.ctx, chat.sessionID, "")
	require.ErrorIs(t, err, ErrConflict)
}
