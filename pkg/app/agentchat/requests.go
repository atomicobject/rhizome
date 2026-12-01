package agentchat

import (
	"context"
	"errors"
	"fmt"
	"github.com/atomicobject/rhizome/pkg/app/agentchat/sessionmcp"
	"log"
	"strings"

	"github.com/atomicobject/rhizome/pkg/harness"
)

func (s *Service) handleHarnessRequest(live *liveSession, caller callerTurn, event Event) {
	result := event.Result
	if result.RequestID == "" {
		s.persistHarnessEvent(event)
		return
	}
	if result.Phase == harness.PhaseCancelled || result.Phase == harness.PhaseDeclined {
		if caller.turnID != "" {
			err := s.writeEvents(func() ([]Event, error) {
				return s.store.CancelRequests(s.ctx, "r.turn_id = ? AND r.source = 'harness' AND r.harness_request_id = ? AND r.status IN ('pending', 'answering')",
					statusCancelled, caller.turnID, result.RequestID)
			})
			if err != nil {
				s.publishPersistenceError(event, err)
			}
		}
		return
	}
	if caller.turnID != "" {
		err := s.writeEvents(func() ([]Event, error) {
			_, events, err := s.store.AddRequest(s.ctx, caller, event, harnessSource)
			return events, err
		})
		if err == nil {
			return
		}
		if !errors.Is(err, ErrConflict) {
			if respondErr := live.session.Respond(result.RequestID, harness.DecisionDeny); respondErr != nil {
				log.Printf("agent chat: deny unpersisted request session_id=%q request_id=%q: %v", event.SessionID, result.RequestID, respondErr)
			}
			s.publishPersistenceError(event, err)
			return
		}
	}
	// A request buffered before a failed send, or from a CLI's background
	// agent, can arrive after the turn ends; declining it keeps the agent
	// from waiting on an answer nobody can give.
	// ponytail: background-agent requests between turns are declined; bind them
	// to the process instead if those agents need approvals answered.
	if err := live.session.Respond(result.RequestID, harness.DecisionDeny); err != nil {
		log.Printf("agent chat: decline unowned request session_id=%q request_id=%q: %v", event.SessionID, result.RequestID, err)
	}
	result.Phase = harness.PhaseCancelled
	result.Status = statusCancelled
	s.persistHarnessEvent(event)
}

func (s *Service) RespondToApproval(sessionID, requestID string, decision harness.Decision) error {
	err := s.respondToRequest(sessionID, requestID, RespondRequest{Decision: decision}, true)
	if errors.Is(err, ErrConflict) {
		return ErrNotFound
	}
	return err
}

func (s *Service) RespondToRequest(sessionID, requestID string, response RespondRequest) error {
	return s.respondToRequest(sessionID, requestID, response, false)
}

func (s *Service) respondToRequest(sessionID, requestID string, response RespondRequest, legacy bool) error {
	s.mu.Lock()
	live := s.live[sessionID]
	caller := callerTurn{sessionID: sessionID}
	if live != nil && live.turn != nil {
		caller.turnID, caller.generation = live.turn.record.id, live.generation
	}
	request, err := s.store.ClaimRequest(s.ctx, caller, requestID, response, legacy)
	if err != nil {
		s.mu.Unlock()
		return sessionError(err)
	}
	reply := live.questions[request.harnessID]
	s.mu.Unlock()

	switch {
	case request.Source == mcpSource:
		if reply == nil {
			err = ErrConflict
		}
	case request.Kind == questionKind && response.Decision == "":
		if live.session.RespondUserInput(request.harnessID, response.Answers) != nil {
			err = errors.New("the agent could not accept the answers")
		}
	default:
		err = live.session.Respond(request.harnessID, response.Decision)
	}
	// The waiting MCP call must see the reply if this commit wins over its cancellation.
	if reply != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
	}
	finishErr := s.writeEventsRetrying(func() ([]Event, error) {
		return s.store.FinishRequest(s.ctx, request, response, err == nil)
	})
	// The answer was accepted; a failed final write must not keep the agent
	// waiting. A conflict means the request was cancelled first.
	if err == nil && reply != nil && !errors.Is(finishErr, ErrConflict) {
		reply <- response
	}
	if finishErr != nil {
		if !errors.Is(finishErr, ErrConflict) {
			s.publishPersistenceError(request.Event, finishErr)
		}
		return finishErr
	}
	return err
}

func (s *Service) askUser(ctx context.Context, live *liveSession, caller callerTurn, questions []harness.UserInputQuestion) (RespondRequest, error) {
	if live.supportsUserInput {
		return RespondRequest{}, errors.New("use the agent's native question tool")
	}
	if len(questions) == 0 {
		return RespondRequest{}, errors.New("at least one question is required")
	}
	ids := make(map[string]struct{}, len(questions))
	for _, question := range questions {
		if strings.TrimSpace(question.ID) == "" || strings.TrimSpace(question.Question) == "" {
			return RespondRequest{}, errors.New("each question requires an id and text")
		}
		if _, used := ids[question.ID]; used {
			return RespondRequest{}, errors.New("question ids must be unique")
		}
		ids[question.ID] = struct{}{}
	}
	ctx, cancel := context.WithTimeout(ctx, sessionmcp.ToolTimeout)
	defer cancel()
	requestID := newID("ask")
	reply := make(chan RespondRequest, 1)

	s.mu.Lock()
	if live.turn == nil || live.turn.record.id != caller.turnID {
		s.mu.Unlock()
		return RespondRequest{}, ErrConflict
	}
	turnDone := live.turn.done
	live.questions[requestID] = reply
	turnID := live.turn.record.providerID
	if turnID == "" {
		turnID = caller.turnID
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(live.questions, requestID)
		s.mu.Unlock()
	}()
	event := EventFromHarness(caller.sessionID, harness.Event{Kind: harness.EventUserInputRequested, RequestID: requestID,
		TurnID: turnID, Questions: questions})
	var request requestRecord
	if err := s.writeEvents(func() ([]Event, error) {
		var events []Event
		var err error
		request, events, err = s.store.AddRequest(s.ctx, caller, event, mcpSource)
		return events, err
	}); err != nil {
		return RespondRequest{}, err
	}
	select {
	case response := <-reply:
		return response, nil
	case <-live.page.ctx.Done():
	case <-turnDone:
	case <-ctx.Done():
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case response := <-reply:
		return response, nil
	default:
	}
	if err := s.writeEvents(func() ([]Event, error) {
		return s.store.CancelRequests(s.ctx, "r.session_id = ? AND r.id = ? AND r.status IN ('pending', 'answering')",
			statusCancelled, caller.sessionID, request.ID)
	}); err != nil {
		return RespondRequest{}, err
	}
	return RespondRequest{}, fmt.Errorf("question cancelled before an answer reached the agent")
}
