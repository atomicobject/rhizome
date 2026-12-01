package claude

import (
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"

	"github.com/atomicobject/rhizome/pkg/harness"
)

func claudeQuestions(input map[string]any) []harness.UserInputQuestion {
	raw, _ := json.Marshal(input["questions"])
	var questions []harness.UserInputQuestion
	if json.Unmarshal(raw, &questions) != nil {
		return nil
	}
	seen := make(map[string]bool, len(questions))
	for i := range questions {
		q := &questions[i]
		if q.Question == "" || seen[q.Question] {
			return nil // Claude keys answers by the question text.
		}
		seen[q.Question] = true
		q.ID = strconv.Itoa(i + 1)
		q.AllowOther = true
	}
	return questions
}

func (s *session) RespondUserInput(requestID string, answers []harness.UserInputAnswer) error {
	s.stateMu.Lock()
	pending, ok := s.pending[requestID]
	if !ok || pending.event.Kind != harness.EventUserInputRequested {
		s.stateMu.Unlock()
		return fmt.Errorf("user input request %q not found", requestID)
	}
	values, err := claudeAnswers(pending.event.Questions, answers)
	if err != nil {
		s.stateMu.Unlock()
		return err
	}
	delete(s.pending, requestID)
	s.stateMu.Unlock()

	request := pending.request
	request.Input = maps.Clone(request.Input)
	request.Input["answers"] = values
	return s.sendApproval(requestID, request, harness.DecisionAllow)
}

func claudeAnswers(questions []harness.UserInputQuestion, answers []harness.UserInputAnswer) (map[string]string, error) {
	if len(answers) == 0 {
		return nil, fmt.Errorf("user input needs at least one answer")
	}
	byID := make(map[string]harness.UserInputQuestion, len(questions))
	for _, question := range questions {
		byID[question.ID] = question
	}
	values := make(map[string]string, len(answers))
	for _, answer := range answers {
		question, ok := byID[answer.QuestionID]
		if !ok {
			return nil, fmt.Errorf("unknown question ID %q", answer.QuestionID)
		}
		if len(answer.Answers) == 0 || (!question.MultiSelect && len(answer.Answers) != 1) {
			return nil, fmt.Errorf("invalid answer count for question %q", answer.QuestionID)
		}
		values[question.Question] = strings.Join(answer.Answers, ", ")
		delete(byID, answer.QuestionID)
	}
	return values, nil
}

func (s *session) cancelQuestionsLocked(parentID, reason string) {
	for id, pending := range s.pending {
		if pending.event.Kind == harness.EventUserInputRequested && pending.event.ParentItemID == parentID {
			delete(s.pending, id)
			s.emitRequestCancelled(pending.event, reason)
		}
	}
}

func (s *session) emitRequestCancelled(event harness.Event, reason string) {
	if event.Kind != "" {
		event.Phase, event.Reason = harness.PhaseCancelled, reason
		event.Input, event.Questions = nil, nil
		s.stream.Emit(event)
	}
}

func (s *session) Respond(requestID string, decision harness.Decision) error {
	if !validDecision(decision) {
		return fmt.Errorf("invalid approval decision %q", decision)
	}
	s.stateMu.Lock()
	pending, ok := s.pending[requestID]
	if ok && pending.event.Kind == harness.EventUserInputRequested && decision != harness.DecisionDeny {
		s.stateMu.Unlock()
		return fmt.Errorf("user input request %q needs answers or a denial", requestID)
	}
	if ok && decision == harness.DecisionAllowForSession && !supportsAllowForSession(pending.request) {
		s.stateMu.Unlock()
		return fmt.Errorf("approval request %q does not support allow-for-session", requestID)
	}
	if ok {
		delete(s.pending, requestID)
	}
	s.stateMu.Unlock()
	if !ok {
		return fmt.Errorf("approval request %q not found", requestID)
	}
	return s.sendApproval(requestID, pending.request, decision)
}

func supportsAllowForSession(request controlRequest) bool {
	for _, suggestion := range request.PermissionSuggestions {
		if suggestion.Destination == "session" {
			return true
		}
	}
	return false
}
