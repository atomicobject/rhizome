package claude

import (
	"context"
	"crypto/rand"
	"fmt"

	"github.com/atomicobject/rhizome/pkg/harness"
)

// Steer queues text behind the running turn. Claude reports a queued prompt's
// command_lifecycle: started means it reads the steer in this turn, and
// cancelled, discarded or refused means it dropped it unread.
func (s *session) Steer(ctx context.Context, id, text string) error {
	uuid, err := newUUID()
	if err != nil {
		return err
	}
	s.stateMu.Lock()
	if s.stopped || !s.running || s.turn == nil || s.turn.finished() || !s.canSteer {
		s.stateMu.Unlock()
		return harness.ErrSteerRefused
	}
	// Registered before sending, so a result already on its way holds the
	// turn open for the steer Claude will run right after it.
	if s.steers == nil {
		s.steers = make(map[string]string)
	}
	s.steers[uuid] = id
	turn := s.turn
	s.stateMu.Unlock()
	if err := s.transport.Send(ctx, steerMessage(uuid, text)); err != nil {
		s.stateMu.Lock()
		if s.turn == turn {
			delete(s.steers, uuid)
			s.releaseHeldLocked()
		}
		s.stateMu.Unlock()
		return classifyError(ctx, harness.ErrSteerRefused, err)
	}
	return nil
}

func (s *session) steerLifecycle(uuid, state string) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	id, ok := s.steers[uuid]
	if !ok {
		return
	}
	switch state {
	case "started":
		delete(s.steers, uuid)
		// Claude answers the steer now; that answer's result ends the turn.
		s.held = nil
		s.stream.Emit(harness.Event{Kind: harness.EventSteer, SessionID: s.sessionID, TurnID: s.turnID, ItemID: id, Phase: harness.PhaseCompleted})
	case "cancelled", "discarded", "refused":
		delete(s.steers, uuid)
		s.releaseHeldLocked()
	}
}

// releaseHeldLocked ends a turn whose result was held for steers once none
// is left to read.
func (s *session) releaseHeldLocked() {
	if len(s.steers) > 0 || len(s.held) == 0 {
		return
	}
	held := s.held
	s.held = nil
	s.cancelQuestionsLocked("", "Claude turn ended")
	for _, event := range held {
		s.stream.Emit(event)
	}
	if s.turn != nil {
		s.turn.finish(nil)
	}
}

func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}
