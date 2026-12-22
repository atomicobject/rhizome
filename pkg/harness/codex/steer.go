package codex

import (
	"context"
	"errors"

	"github.com/atomicobject/rhizome/pkg/harness"
)

// Steer adds text to the running turn with turn/steer. The read loop reports
// it read once Codex records a user message carrying id as its clientId.
func (s *session) Steer(ctx context.Context, id, text string) error {
	s.stateMu.Lock()
	threadID, turnID := s.threadID, s.turnID
	if s.stopped || !s.running || turnID == "" {
		s.stateMu.Unlock()
		return harness.ErrSteerRefused
	}
	// Registered before sending: Codex can record the steer before it answers.
	if s.steers == nil {
		s.steers = make(map[string]bool)
	}
	s.steers[id] = true
	s.stateMu.Unlock()
	err := s.client.request(ctx, harness.ErrSteerRefused, "turn/steer", turnSteerParams{
		ThreadID: threadID, ClientUserMessageID: id, Input: []userInput{{Type: "text", Text: text}}, ExpectedTurnID: turnID,
	}, nil, nil)
	// An unanswered steer may still be recorded.
	if err != nil && !errors.Is(err, harness.ErrTimeout) {
		s.stateMu.Lock()
		delete(s.steers, id)
		s.stateMu.Unlock()
	}
	return err
}

func (s *session) readSteer(threadID, id string) {
	s.stateMu.Lock()
	read := threadID == s.threadID && s.steers[id]
	delete(s.steers, id)
	sessionID, turnID := s.threadID, s.turnID
	s.stateMu.Unlock()
	if read {
		s.emit(harness.Event{Kind: harness.EventSteer, SessionID: sessionID, TurnID: turnID, ItemID: id, Phase: harness.PhaseCompleted})
	}
}
