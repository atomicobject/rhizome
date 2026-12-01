package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
)

const requestUserInputMethod = "item/tool/requestUserInput"

type userInputParams struct {
	ThreadID  string              `json:"threadId"`
	TurnID    string              `json:"turnId"`
	ItemID    string              `json:"itemId"`
	Questions []userInputQuestion `json:"questions"`
}

type userInputQuestion struct {
	ID       string                    `json:"id"`
	Header   string                    `json:"header"`
	Question string                    `json:"question"`
	IsOther  bool                      `json:"isOther"`
	IsSecret bool                      `json:"isSecret"`
	Options  []harness.UserInputOption `json:"options"`
}

type questionAnswer struct {
	Answers []string `json:"answers"`
}

func (s *session) registerUserInput(message rpcMessage) {
	var params userInputParams
	if json.Unmarshal(message.Params, &params) != nil || params.ThreadID == "" || params.TurnID == "" || params.ItemID == "" || len(params.Questions) == 0 {
		s.sendError(message.ID, -32602, "invalid user input request")
		return
	}
	questions := make([]harness.UserInputQuestion, 0, len(params.Questions))
	seen := make(map[string]bool, len(params.Questions))
	for _, q := range params.Questions {
		if q.ID == "" || q.Question == "" || seen[q.ID] {
			s.sendError(message.ID, -32602, "invalid user input question")
			return
		}
		seen[q.ID] = true
		questions = append(questions, harness.UserInputQuestion{
			ID: q.ID, Header: q.Header, Question: q.Question, Options: q.Options,
			AllowOther: q.IsOther, Secret: q.IsSecret,
		})
	}
	event := harness.Event{
		Kind: harness.EventUserInputRequested, Phase: harness.PhaseStarted, SessionID: params.ThreadID,
		TurnID: params.TurnID, ItemID: params.ItemID, RequestID: displayID(message.ID), Name: message.Method, Questions: questions,
	}
	s.registerPending(message, pendingApproval{id: message.ID, method: message.Method, event: event,
		params: approvalParams{ThreadID: params.ThreadID, TurnID: params.TurnID, ItemID: params.ItemID}})
}

func (s *session) RespondUserInput(requestID string, answers []harness.UserInputAnswer) error {
	s.stateMu.Lock()
	pending, ok := s.pending[requestID]
	if !ok || pending.method != requestUserInputMethod {
		s.stateMu.Unlock()
		return fmt.Errorf("user input request %q not found", requestID)
	}
	values, err := codexAnswers(pending.event.Questions, answers)
	if err != nil {
		s.stateMu.Unlock()
		return err
	}
	delete(s.pending, requestID)
	s.stateMu.Unlock()

	result, _ := json.Marshal(struct {
		Answers map[string]questionAnswer `json:"answers"`
	}{Answers: values})
	return s.sendRequestResult(pending.id, result)
}

func codexAnswers(questions []harness.UserInputQuestion, answers []harness.UserInputAnswer) (map[string]questionAnswer, error) {
	if len(answers) == 0 {
		return nil, fmt.Errorf("user input needs at least one answer")
	}
	ids := make(map[string]bool, len(questions))
	for _, question := range questions {
		ids[question.ID] = true
	}
	values := make(map[string]questionAnswer, len(answers))
	for _, answer := range answers {
		if !ids[answer.QuestionID] {
			return nil, fmt.Errorf("unknown question ID %q", answer.QuestionID)
		}
		if len(answer.Answers) != 1 {
			return nil, fmt.Errorf("invalid answer count for question %q", answer.QuestionID)
		}
		values[answer.QuestionID] = questionAnswer{Answers: answer.Answers}
		delete(ids, answer.QuestionID)
	}
	return values, nil
}

func (s *session) registerPending(message rpcMessage, pending pendingApproval) {
	s.stateMu.Lock()
	threadID := pending.params.ThreadID
	turnScoped := strings.HasPrefix(message.Method, "item/") || (s.threadID != "" && s.parentItemID(threadID) != "")
	stale := turnScoped && s.turnIsStale(message.Method, threadID, pending.params.TurnID)
	if !s.interactive || s.stopped || stale {
		s.stateMu.Unlock()
		_ = s.sendApproval(pending, harness.DecisionDeny)
		return
	}
	if s.threadID != "" {
		pending.event.SessionID = s.threadID
		pending.event.ParentItemID = s.parentItemID(threadID)
	}
	s.pending[pending.event.RequestID] = pending
	s.emit(pending.event)
	s.stateMu.Unlock()
}

func (s *session) sendRequestResult(id, result json.RawMessage) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return s.transport.Send(ctx, rpcMessage{JSONRPC: "2.0", ID: id, Result: result})
}

func (s *session) resolveRequest(message rpcMessage) {
	var params struct {
		ThreadID  string          `json:"threadId"`
		RequestID json.RawMessage `json:"requestId"`
	}
	if json.Unmarshal(message.Params, &params) != nil || len(params.RequestID) == 0 {
		return
	}
	id := displayID(params.RequestID)
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if pending, ok := s.pending[id]; ok && pending.params.ThreadID == params.ThreadID {
		delete(s.pending, id)
		s.emitRequestCancelled(pending.event, "Codex withdrew the request")
	}
}

func (s *session) cancelTurnRequests(threadID, turnID string) {
	for id, pending := range s.pending {
		if pending.params.ThreadID == threadID && pending.params.TurnID == turnID {
			delete(s.pending, id)
			s.emitRequestCancelled(pending.event, "Codex turn ended")
		}
	}
}

func (s *session) emitRequestCancelled(event harness.Event, reason string) {
	if event.Kind != "" {
		event.Phase, event.Reason = harness.PhaseCancelled, reason
		event.Input, event.Questions = nil, nil
		s.emit(event)
	}
}
