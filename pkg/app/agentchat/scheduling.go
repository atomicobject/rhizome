package agentchat

import (
	"context"
	"errors"
	"log"

	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
)

func (s *Service) startWorker(run func()) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return false
	}
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		run()
	}()
	return true
}

func (s *Service) startBackgroundTurn(record turnRecord) {
	s.startWorker(func() { s.runBackgroundTurn(record) })
}

func (s *Service) runBackgroundTurn(record turnRecord) {
	session, err := s.store.GetSession(s.ctx, record.sessionID)
	if err != nil {
		s.failQueuedTurn(session, record, err)
		return
	}
	settings, err := LoadSettings(vaultconfig.FromContext(s.ctx))
	if err != nil {
		s.failQueuedTurn(session, record, err)
		return
	}
	_ = s.startQueuedTurn(session, record, settings)
}

func (s *Service) failQueuedTurn(session Session, record turnRecord, failure error) {
	if s.ctx.Err() != nil {
		return
	}
	outcome := turnOutcome{status: statusFailed, failure: failure.Error(), requestStatus: statusCancelled}
	var parent string
	err := s.writeEvents(func() ([]Event, error) {
		events, wake, err := s.store.FinishTurn(s.ctx, record, outcome)
		parent = wake
		return events, err
	})
	if err != nil {
		log.Printf("agent chat: fail queued turn: %v", err)
		return
	}
	if !errors.Is(failure, context.Canceled) && !errors.Is(failure, ErrConflict) {
		s.persistHarnessError(record.sessionID, record.eventID(), session.Harness, failure)
	}
	if record.trigger != deliveryTrigger {
		s.wake(record.sessionID)
	} else if !errors.Is(failure, context.Canceled) && !errors.Is(failure, ErrConflict) {
		// The process never started, so the results were never sent.
		s.retryDelivery(record.sessionID, record.stopGeneration)
	}
	s.wake(parent)
}

// wake claims the session's next turn unless a Stop all runs before the
// claim: a wake queued just before the stop must not start work after it.
func (s *Service) wake(sessionID string) { s.wakeAt(sessionID, s.stopGeneration(sessionID)) }

// wakeAt claims the session's next turn only if its stop generation is still
// the one given.
func (s *Service) wakeAt(sessionID string, generation int) {
	if sessionID == "" {
		return
	}
	s.startWorker(func() {
		s.mu.Lock()
		live := s.live[sessionID]
		if live != nil && (live.running || live.starting) {
			s.mu.Unlock()
			return
		}
		if live != nil && live.sendDone != nil {
			done := live.sendDone
			s.mu.Unlock()
			select {
			case <-done:
			case <-s.ctx.Done():
				return
			}
			s.mu.Lock()
		}
		if s.closing || s.stopping[sessionID] || s.held[sessionID] || s.stopGeneration(sessionID) != generation {
			s.mu.Unlock()
			return
		}
		var next turnRecord
		err := s.writeEvents(func() ([]Event, error) {
			var events []Event
			var err error
			next, events, err = s.store.ClaimNextTurn(s.ctx, sessionID)
			return events, err
		})
		next.stopGeneration, next.claimed = generation, true
		s.mu.Unlock()
		if err != nil {
			log.Printf("agent chat: claim next turn: %v", err)
			return
		}
		if next.id != "" {
			s.runBackgroundTurn(next)
		}
	})
}

func (s *Service) stopGeneration(sessionID string) int {
	s.stopMu.Lock()
	defer s.stopMu.Unlock()
	return s.stopGenerations[sessionID]
}
