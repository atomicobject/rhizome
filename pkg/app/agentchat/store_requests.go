package agentchat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
)

const requestColumns = `r.id, r.session_id, r.root_session_id, r.kind, r.source, r.status,
	CASE WHEN owner.role = 'subagent' THEN owner.title ELSE '' END, r.payload_json, r.created_at,
	r.turn_id, r.process_generation, r.harness_request_id`

const requestFrom = ` FROM agent_input_requests r JOIN agent_sessions owner ON owner.id = r.session_id WHERE `

func readRequests(ctx context.Context, q chatReader, predicate string, args ...any) ([]requestRecord, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+requestColumns+requestFrom+predicate+` ORDER BY r.created_at, r.id`, args...)
	if err != nil {
		return nil, err
	}
	return scanChatRows(rows, scanRequest)
}

func scanRequest(row scanner) (requestRecord, error) {
	var request requestRecord
	var payload, created string
	err := row.Scan(&request.ID, &request.SessionID, &request.RootSessionID, &request.Kind, &request.Source, &request.Status,
		&request.Title, &payload, &created, &request.turnID, &request.generation, &request.harnessID)
	if err != nil {
		return request, err
	}
	request.CreatedAt = parseTime(created)
	return request, json.Unmarshal([]byte(payload), &request.Event)
}

func (s *Store) AddRequest(ctx context.Context, caller callerTurn, event Event, source string) (saved requestRecord, events []Event, err error) {
	rawID := event.Result.RequestID
	err = s.withWriteTx(ctx, func(tx *sql.Tx) error {
		events = nil
		owner, err := activeCaller(ctx, tx, caller)
		if err != nil {
			return err
		}
		existing, err := readRequests(ctx, tx, "r.turn_id = ? AND r.source = ? AND r.harness_request_id = ?", caller.turnID, source, rawID)
		if err != nil {
			return err
		}
		if len(existing) != 0 {
			saved = existing[0]
			return nil
		}
		var used bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM agent_input_requests WHERE session_id = ? AND id = ?)`, owner.ID, rawID).Scan(&used)
		if err != nil {
			return err
		}
		result := *event.Result
		if used {
			result.RequestID = newID("req")
		}
		result.Phase = harness.PhaseStarted
		projected := event
		projected.Result = &result
		if err := insertEvent(ctx, tx, &projected); err != nil {
			return err
		}
		events = append(events, projected)
		request := InputRequest{ID: result.RequestID, SessionID: owner.ID, RootSessionID: owner.RootSessionID,
			Kind: approvalKind, Source: source, Status: requestPending, Event: projected, CreatedAt: projected.CreatedAt}
		if owner.Role == subagentRole {
			request.Title = owner.Title
		}
		if event.Type == string(harness.EventUserInputRequested) {
			request.Kind = questionKind
		}
		saved = requestRecord{InputRequest: request, turnID: caller.turnID, generation: caller.generation, harnessID: rawID}
		payload, err := json.Marshal(projected)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO agent_input_requests
			(id, harness_request_id, session_id, root_session_id, turn_id, process_generation, source, kind, payload_json, status, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'pending', ?)`, request.ID, rawID, owner.ID, owner.RootSessionID,
			caller.turnID, caller.generation, source, request.Kind, string(payload), formatTime(request.CreatedAt))
		if err != nil {
			return err
		}
		return appendRequestUpdate(ctx, tx, request, "descendant-request", &events)
	})
	return
}

func (s *Store) ClaimRequest(ctx context.Context, caller callerTurn, requestID string, response RespondRequest, legacy bool) (requestRecord, error) {
	var request requestRecord
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		var err error
		request, err = scanRequest(tx.QueryRowContext(ctx, `SELECT `+requestColumns+requestFrom+`r.session_id = ? AND r.id = ?`, caller.sessionID, requestID))
		if err != nil {
			return err
		}
		if request.Status != requestPending || request.generation != caller.generation || request.turnID != caller.turnID {
			return ErrConflict
		}
		if _, err := activeCaller(ctx, tx, caller); err != nil {
			return err
		}
		if legacy && request.Kind != approvalKind {
			return ErrNotFound
		}
		if err := validateResponse(request, response); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE agent_input_requests SET status = 'answering'
			WHERE session_id = ? AND id = ? AND status = 'pending'`, caller.sessionID, requestID)
		return requireChanged(res, err)
	})
	return request, err
}

func validateResponse(request requestRecord, response RespondRequest) error {
	if request.Kind == approvalKind {
		switch response.Decision {
		case harness.DecisionAllow, harness.DecisionDeny, harness.DecisionAllowForSession:
			if len(response.Answers) == 0 {
				return nil
			}
		}
		return errors.New("an approval requires an allow, deny, or allow-for-session decision")
	}
	if response.Decision == harness.DecisionDeny && len(response.Answers) == 0 {
		return nil
	}
	if response.Decision != "" {
		return errors.New("a question requires answers or a deny decision")
	}
	return validateAnswers(request.Event.Result.Questions, response.Answers)
}

func validateAnswers(questions []harness.UserInputQuestion, answers []harness.UserInputAnswer) error {
	if len(questions) != len(answers) {
		return errors.New("answer each question once")
	}
	byID := make(map[string][]string, len(answers))
	for _, answer := range answers {
		byID[answer.QuestionID] = answer.Answers
	}
	for _, question := range questions {
		values := byID[question.ID]
		if len(values) == 0 || (len(values) > 1 && !question.MultiSelect) {
			return errors.New("invalid number of answers for a question")
		}
		if question.AllowOther || len(question.Options) == 0 {
			continue
		}
		for _, value := range values {
			found := false
			for _, option := range question.Options {
				found = found || value == option.Label
			}
			if !found {
				return errors.New("answer is not a listed option")
			}
		}
	}
	return nil
}

func (s *Store) FinishRequest(ctx context.Context, request requestRecord, response RespondRequest, responded bool) ([]Event, error) {
	var events []Event
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		events = nil
		if !responded {
			caller := callerTurn{sessionID: request.SessionID, turnID: request.turnID, generation: request.generation}
			if _, err := activeCaller(ctx, tx, caller); err == nil {
				res, err := tx.ExecContext(ctx, `UPDATE agent_input_requests SET status = 'pending'
					WHERE session_id = ? AND id = ? AND status = 'answering'`, request.SessionID, request.ID)
				return requireChanged(res, err)
			} else if !errors.Is(err, ErrConflict) {
				return err
			}
			return resolveRequest(ctx, tx, request, statusCancelled, RespondRequest{}, requestAnswering, &events)
		}
		status := requestAnswered
		if response.Decision == harness.DecisionDeny {
			status = requestDeclined
		}
		return resolveRequest(ctx, tx, request, status, response, requestAnswering, &events)
	})
	return events, err
}

func (s *Store) CancelRequests(ctx context.Context, predicate, status string, args ...any) ([]Event, error) {
	var events []Event
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		events = nil
		return resolveRequests(ctx, tx, predicate, status, &events, args...)
	})
	return events, err
}

func resolveRequests(ctx context.Context, tx *sql.Tx, predicate, status string, events *[]Event, args ...any) error {
	requests, err := readRequests(ctx, tx, predicate, args...)
	if err != nil {
		return err
	}
	for _, request := range requests {
		if err := resolveRequest(ctx, tx, request, status, RespondRequest{}, request.Status, events); err != nil {
			return err
		}
	}
	return nil
}

func resolveRequest(ctx context.Context, tx *sql.Tx, request requestRecord, status string, response RespondRequest, expected string, events *[]Event) error {
	var responseJSON any
	if status == requestAnswered || status == requestDeclined {
		safe := RespondRequest{Decision: response.Decision}
		secrets := make(map[string]bool)
		for _, question := range request.Event.Result.Questions {
			secrets[question.ID] = question.Secret
		}
		for _, answer := range response.Answers {
			if !secrets[answer.QuestionID] {
				safe.Answers = append(safe.Answers, answer)
			}
		}
		encoded, err := json.Marshal(safe)
		if err != nil {
			return err
		}
		responseJSON = string(encoded)
	}
	res, err := tx.ExecContext(ctx, `UPDATE agent_input_requests SET status = ?, response_json = ?, resolved_at = ?
		WHERE session_id = ? AND id = ? AND status = ?`, status, responseJSON, formatTime(time.Now().UTC()),
		request.SessionID, request.ID, expected)
	if err := requireChanged(res, err); err != nil {
		return err
	}
	// A CLI's own subagent's view filters by its parent item, so the outcome keeps it.
	event := Event{SessionID: request.SessionID, Result: &EventResult{
		RequestID: request.ID, TurnID: request.Event.Result.TurnID, Status: status,
		ParentItemID: request.Event.Result.ParentItemID,
	}}
	if status == statusCancelled || status == requestExpired {
		event.Type = request.Event.Type
		event.Result.Phase = harness.PhaseCancelled
		event.Result.Reason = fmt.Sprintf("The turn ended before the %s was answered", request.Kind)
	} else if request.Kind == approvalKind {
		event.Type = "approval-decision"
		event.Result.Status = string(response.Decision)
	} else {
		event.Type = "user-input-answered"
	}
	if err := appendChatEvent(ctx, tx, event, events); err != nil {
		return err
	}
	request.Status = status
	return appendRequestUpdate(ctx, tx, request.InputRequest, "descendant-request-resolved", events)
}

func appendRequestUpdate(ctx context.Context, tx *sql.Tx, request InputRequest, eventType string, events *[]Event) error {
	if err := appendAncestorEvent(ctx, tx, request.SessionID, Event{Type: eventType, Request: &request}, events); err != nil {
		return err
	}
	if request.RootSessionID != request.SessionID {
		return appendDelegationUpdates(ctx, tx, request.SessionID, events)
	}
	return nil
}

// PendingHarnessRequests lists the harness ids of a turn's unanswered
// requests. A CLI's background agent keeps its request open past the turn,
// so the service declines these when the turn ends.
func (s *Store) PendingHarnessRequests(ctx context.Context, turnID string) ([]string, error) {
	rows, err := s.reader.QueryContext(ctx, `SELECT harness_request_id FROM agent_input_requests
		WHERE turn_id = ? AND source = 'harness' AND status = 'pending'`, turnID)
	if err != nil {
		return nil, err
	}
	return scanChatRows(rows, func(row scanner) (string, error) {
		var id string
		err := row.Scan(&id)
		return id, err
	})
}
