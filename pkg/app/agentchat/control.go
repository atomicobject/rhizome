package agentchat

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
)

func (s *Service) Interrupt(ctx context.Context, sessionID string) error {
	s.mu.Lock()
	live := s.live[sessionID]
	running := live != nil && live.running
	beforeStart := running && !live.turn.started
	var turnID string
	if running {
		turnID = live.turn.record.providerID
	}
	if beforeStart {
		live.turn.interrupted = true
		live.turn.cancel()
	}
	s.mu.Unlock()
	if !running {
		return fmt.Errorf("%w: no turn is running", ErrConflict)
	}
	if beforeStart {
		// sendTurn records the interrupt and the turn's end, in that order.
		return nil
	}
	// ponytail: a Stop in the microseconds between started and the harness
	// registering its turn gets the harness's "no running turn" error.
	if err := live.session.Interrupt(ctx); err != nil {
		return err
	}
	event := Event{
		SessionID: sessionID,
		Type:      "interrupt-requested",
		Result:    &EventResult{Status: "requested", TurnID: turnID},
	}
	err := s.persistAndPublish(s.ctx, event)
	if err != nil {
		s.publishPersistenceError(event, err)
	}
	return err
}

func (s *Service) sendTurn(session Session, live *liveSession, turn *turnState, content string) {
	defer turn.cancel()
	defer close(turn.sendDone)
	err := live.session.SetModel(turn.ctx, turn.model, turn.effort)
	if err == nil {
		// Before the check below, so a Stop during the write still stops it.
		err = s.store.MarkDispatched(turn.ctx, turn.record.id)
	}
	live.steering.Lock()
	s.mu.Lock()
	interrupted := turn.interrupted
	turn.started = !interrupted && live.turn == turn
	started := turn.started
	s.mu.Unlock()
	live.steering.Unlock()
	if interrupted {
		s.endInterruptedTurn(session.ID, live, turn)
		return
	}
	if !started {
		return
	}
	sent := err == nil
	if sent {
		err = live.session.SendTurn(turn.ctx, content)
	}
	if errors.Is(err, harness.ErrTransportClosed) {
		// The event reader still owns the remaining events and removes the
		// disconnected process before waking a queued turn.
		s.mu.Lock()
		turn.transportErr = err
		s.mu.Unlock()
		_ = stopLiveSession(live)
		return
	}
	if err != nil {
		// No provider turn id means the harness refused the turn (Codex can
		// fail reloading MCP before starting it).
		s.mu.Lock()
		notStarted, turnID := turn.record.providerID == "", turn.record.eventID()
		s.mu.Unlock()
		outcome := turnOutcome{status: statusFailed, failure: err.Error(), requestStatus: statusCancelled, notStarted: notStarted,
			refused: !sent || errors.Is(err, harness.ErrTurnStart)}
		finished, woken := s.finishLiveTurn(live, turn, outcome, failedEnd(session.ID, turnID))
		if finished && s.ctx.Err() == nil {
			if !s.errorShown(turn) {
				s.persistHarnessError(session.ID, turnID, session.Harness, err)
			}
			s.wakeAfterFailure(turn.record, woken)
			if turn.record.trigger == deliveryTrigger && notStarted {
				s.retryDelivery(session.ID, turn.record.stopGeneration)
			}
			s.wakeParent(woken)
		}
	} else if turn.record.trigger == deliveryTrigger {
		s.mu.Lock()
		delete(s.deliveryRetries, session.ID)
		s.mu.Unlock()
	}
}

// retryDelivery tries a refused wake-up turn again after a growing delay, so
// results reach an idle parent without a new message.
// ponytail: three tries per session per runtime; a lasting refusal waits for
// the next turn or a restart.
func (s *Service) retryDelivery(sessionID string, generation int) {
	s.mu.Lock()
	// Stop all may have run since the turn was claimed; its stop stands.
	if s.stopGeneration(sessionID) != generation {
		s.mu.Unlock()
		return
	}
	s.deliveryRetries[sessionID]++
	attempt := s.deliveryRetries[sessionID]
	s.mu.Unlock()
	if attempt <= 3 {
		time.AfterFunc(time.Duration(attempt)*s.deliveryRetryDelay, func() {
			// Stopping the branch, or a later send, retires this retry.
			s.mu.Lock()
			current := s.deliveryRetries[sessionID] == attempt && s.stopGeneration(sessionID) == generation
			s.mu.Unlock()
			if current {
				s.wakeAt(sessionID, generation)
			}
		})
	}
}

// endInterruptedTurn ends a turn stopped before its harness turn started,
// with the events a harness interrupt would leave.
func (s *Service) endInterruptedTurn(sessionID string, live *liveSession, turn *turnState) {
	turnID := turn.record.id
	finished, woken := s.finishLiveTurn(live, turn, turnOutcome{status: statusCancelled, requestStatus: statusCancelled, notStarted: true, refused: true},
		Event{SessionID: sessionID, Type: "interrupt-requested", Result: &EventResult{Status: "requested", TurnID: turnID}},
		Event{SessionID: sessionID, Type: string(harness.EventTurnCompleted), Result: &EventResult{Status: "interrupted", TurnID: turnID}},
	)
	if finished {
		s.wakeAfterFailure(turn.record, woken)
		s.wakeParent(woken)
	}
}
