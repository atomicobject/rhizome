package agentchat

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

func makeTurn(sessionID, trigger, role, text string, view *ViewContext) turnRecord {
	return turnRecord{
		id: newID("turn"), sessionID: sessionID, trigger: trigger, status: statusQueued,
		message: Message{SessionID: sessionID, Role: role, Content: text, Context: view, CreatedAt: time.Now().UTC()},
	}
}

func insertTurn(ctx context.Context, tx *sql.Tx, turn *turnRecord) error {
	if err := insertMessage(ctx, tx, &turn.message); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO agent_turns (id, session_id, message_id, trigger, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`, turn.id, turn.sessionID, turn.message.ID, turn.trigger, turn.status, formatTime(turn.message.CreatedAt))
	return err
}

func hasActiveTurn(ctx context.Context, tx *sql.Tx, sessionID string) (bool, error) {
	var active bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM agent_turns WHERE session_id = ? AND status IN ('queued', 'running'))`, sessionID).Scan(&active)
	return active, err
}

func (s *Store) QueueTurn(ctx context.Context, turn turnRecord, caller *callerTurn) (turnRecord, []Event, error) {
	var events []Event
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		events = nil
		if caller != nil {
			if _, err := activeCaller(ctx, tx, *caller); err != nil {
				return err
			}
		}
		session, err := readSession(ctx, tx, turn.sessionID)
		if err != nil {
			return err
		}
		// A retry after a lost response finds its message, even while the
		// turn it started still runs.
		if turn.message.ClientSubmissionID != "" {
			if replayed, err := findSubmission(ctx, tx, &turn); err != nil || replayed {
				return err
			}
		}
		if err := s.checkAttachments(turn.message.Citations); err != nil {
			return err
		}
		if session.Archived || session.ReadOnly {
			return fmt.Errorf("%w: chat is read-only", ErrConflict)
		}
		active, err := hasActiveTurn(ctx, tx, session.ID)
		if err != nil {
			return err
		}
		// Messages a restart left waiting run first, in order, once a new one
		// arrives; until then they wait, as after a Stop.
		var waiting bool
		if !active {
			err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM agent_turns WHERE session_id = ? AND status = 'waiting')`, session.ID).Scan(&waiting)
			if err != nil {
				return err
			}
		}
		turn.status = statusQueued
		if active || waiting {
			turn.status = statusWaiting
		} else if session.Role == subagentRole {
			if err := checkChildCapacity(ctx, tx, session.RootSessionID); err != nil {
				return err
			}
		}
		if err := insertTurn(ctx, tx, &turn); err != nil {
			return err
		}
		if err := appendMessageUpdate(ctx, tx, turn.message.ID, &events); err != nil {
			return err
		}
		if session.Role == subagentRole && turn.status == statusQueued {
			return appendDelegationUpdates(ctx, tx, session.ID, &events)
		}
		return nil
	})
	return turn, events, err
}

// findSubmission reports whether an earlier request with the turn's
// submission id stored its message. Another message under that id conflicts.
func findSubmission(ctx context.Context, tx *sql.Tx, turn *turnRecord) (bool, error) {
	var content string
	var citations sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT content, citations_json FROM agent_messages WHERE session_id = ? AND client_submission_id = ?`,
		turn.sessionID, turn.message.ClientSubmissionID).Scan(&content, &citations)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	sent, err := encodeCitations(turn.message.Citations)
	if err != nil {
		return false, err
	}
	if content != turn.message.Content || citations != sent {
		return false, fmt.Errorf("%w: clientSubmissionId already names a different message", ErrConflict)
	}
	turn.replayed = true
	return true, nil
}

func (s *Store) ActivateTurn(ctx context.Context, turn turnRecord, session Session) ([]Event, error) {
	var events []Event
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		events = nil
		result, err := tx.ExecContext(ctx, `UPDATE agent_turns SET status = 'running', process_generation = ?
			WHERE id = ? AND status = 'queued' AND EXISTS (SELECT 1 FROM agent_sessions WHERE id = session_id AND archived = 0)`, turn.generation, turn.id)
		if err := requireChanged(result, err); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE agent_sessions SET permission_mode = ?, model = ? WHERE id = ?`,
			session.PermissionMode, session.Model, session.ID)
		if err != nil {
			return err
		}
		if session.Role == subagentRole && turn.trigger != humanTrigger {
			_, err = tx.ExecContext(ctx, `UPDATE agent_delegations SET status = 'running', updated_at = ?, completed_at = NULL
				WHERE child_session_id = ?`, formatTime(time.Now().UTC()), session.ID)
			if err != nil {
				return err
			}
		}
		if session.Role == subagentRole {
			return appendDelegationUpdates(ctx, tx, session.ID, &events)
		}
		return nil
	})
	return events, err
}

func requireChanged(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return ErrConflict
	}
	return err
}

// TurnPending reports whether the session has a turn that waits, or that is
// claimed but does not run yet.
func (s *Store) TurnPending(ctx context.Context, sessionID string) (bool, error) {
	var pending bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM agent_turns WHERE session_id = ? AND status IN ('waiting', 'queued'))`, sessionID).Scan(&pending)
	return pending, err
}

func (s *Store) TurnQueued(ctx context.Context, id string) error {
	var queued bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM agent_turns WHERE id = ? AND status = 'queued')`, id).Scan(&queued)
	if err == nil && !queued {
		return ErrConflict
	}
	return err
}

// MarkDispatched records that the turn's message is about to go to the
// harness, so a turn that dies before the harness names it still counts as one
// the agent may have read.
func (s *Store) MarkDispatched(ctx context.Context, turnID string) error {
	res, err := s.execWrite(ctx, `UPDATE agent_turns SET dispatched = 1 WHERE id = ? AND status = 'running'`, turnID)
	return requireChanged(res, err)
}

type turnOutcome struct {
	status, failure, transcript, summary string
	requestStatus                        string
	// The send failed before the harness started a turn, so a delivery's
	// results can go again rather than wait for review.
	notStarted bool
	// The harness said the agent never had the message.
	refused bool
}

func (s *Store) FinishTurn(ctx context.Context, turn turnRecord, outcome turnOutcome) (events []Event, wake string, err error) {
	err = s.withWriteTx(ctx, func(tx *sql.Tx) error {
		events = nil
		wake = ""
		wake, err = finishStoredTurn(ctx, tx, turn, outcome, &events)
		return err
	})
	return
}

func finishStoredTurn(ctx context.Context, tx *sql.Tx, turn turnRecord, outcome turnOutcome, events *[]Event) (string, error) {
	now := formatTime(time.Now().UTC())
	var dispatched bool
	err := tx.QueryRowContext(ctx, `UPDATE agent_turns SET status = ?, failure = ?, completed_at = ?, maybe_read = maybe_read OR (dispatched AND NOT ?)
		WHERE id = ? AND status IN ('queued', 'running') RETURNING dispatched`, outcome.status, outcome.failure, now, outcome.refused, turn.id).Scan(&dispatched)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	// A steer the turn ended without reading waits for a turn of its own, in
	// its place among waiting messages. A failed turn may have read it without
	// saying so, which its own turn then tells the agent.
	unread, err := tx.QueryContext(ctx, `UPDATE agent_turns SET steered_into = NULL, maybe_read = maybe_read OR ? = 'failed'
		WHERE steered_into = ? AND status = 'waiting' RETURNING message_id`, outcome.status, turn.id)
	if err != nil {
		return "", err
	}
	requeued, err := scanChatRows(unread, func(row scanner) (int64, error) {
		var id int64
		err := row.Scan(&id)
		return id, err
	})
	if err != nil {
		return "", err
	}
	for _, id := range requeued {
		if err := appendMessageUpdate(ctx, tx, id, events); err != nil {
			return "", err
		}
	}
	if strings.TrimSpace(outcome.transcript) != "" {
		msg := Message{SessionID: turn.sessionID, Role: "assistant", Content: outcome.transcript, CreatedAt: time.Now().UTC()}
		if err := insertMessage(ctx, tx, &msg); err != nil {
			return "", err
		}
	}
	requests := "r.turn_id = ? AND r.status = 'pending'"
	if outcome.requestStatus == requestExpired {
		requests = "r.turn_id = ? AND r.status IN ('pending','answering')"
	}
	if err := resolveRequests(ctx, tx, requests, outcome.requestStatus, events, turn.id); err != nil {
		return "", err
	}
	if turn.trigger == deliveryTrigger {
		state := "delivered"
		if outcome.status != statusCompleted {
			state = "pending"
			if dispatched && !outcome.notStarted {
				state = "needs_review"
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE agent_deliveries SET state = ?,
			attached_turn_id = CASE WHEN ? = 'pending' THEN NULL ELSE attached_turn_id END
			WHERE attached_turn_id = ? AND state = 'attached'`, state, state, turn.id); err != nil {
			return "", err
		}
	}
	parent, err := finishDelegation(ctx, tx, turn, outcome.status, outcome.summary, outcome.failure, now)
	if err != nil {
		return "", err
	}
	var child bool
	err = tx.QueryRowContext(ctx, `SELECT role = 'subagent' FROM agent_sessions WHERE id = ?`, turn.sessionID).Scan(&child)
	if err == nil && child {
		err = appendDelegationUpdates(ctx, tx, turn.sessionID, events)
	}
	return parent, err
}

func (s *Store) ClaimNextTurn(ctx context.Context, sessionID string) (turnRecord, []Event, error) {
	var next turnRecord
	var events []Event
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		next, events = turnRecord{}, nil
		session, err := readSession(ctx, tx, sessionID)
		if err != nil || session.Archived {
			return err
		}
		active, err := hasActiveTurn(ctx, tx, sessionID)
		if err != nil || active {
			return err
		}
		next, err = claimFollowup(ctx, tx, sessionID, &events)
		if err != nil {
			return err
		}
		if next.id == "" {
			next, err = claimDeliveries(ctx, tx, sessionID)
			if err != nil {
				return err
			}
		}
		if next.id != "" && session.Role == subagentRole {
			return appendDelegationUpdates(ctx, tx, sessionID, &events)
		}
		return nil
	})
	return next, events, err
}

func claimFollowup(ctx context.Context, tx *sql.Tx, sessionID string, events *[]Event) (turnRecord, error) {
	var next turnRecord
	var messageID int64
	err := tx.QueryRowContext(ctx, `SELECT t.id, t.trigger, t.message_id, t.maybe_read FROM agent_turns t
		WHERE t.session_id = ? AND t.status = 'waiting' AND t.steered_into IS NULL ORDER BY t.message_id LIMIT 1`, sessionID).
		Scan(&next.id, &next.trigger, &messageID, &next.retry)
	if errors.Is(err, sql.ErrNoRows) {
		return next, nil
	}
	if err != nil {
		return next, err
	}
	next.sessionID, next.status = sessionID, statusQueued
	if _, err = tx.ExecContext(ctx, `UPDATE agent_turns SET status = 'queued' WHERE id = ?`, next.id); err != nil {
		return next, err
	}
	// The turn sends the message with its view, citations and task run.
	if next.message, err = readMessage(ctx, tx, messageID); err != nil {
		return next, err
	}
	return next, appendMessageUpdate(ctx, tx, messageID, events)
}

func claimDeliveries(ctx context.Context, tx *sql.Tx, sessionID string) (turnRecord, error) {
	rows, err := tx.QueryContext(ctx, `SELECT d.id, child.title, a.status, a.summary, a.failure
		FROM agent_deliveries a JOIN agent_delegations d ON d.id = a.delegation_id
		JOIN agent_sessions child ON child.id = d.child_session_id
		WHERE a.destination_session_id = ? AND a.state = 'pending' ORDER BY a.id`, sessionID)
	if err != nil {
		return turnRecord{}, err
	}
	lines, err := scanChatRows(rows, func(row scanner) (string, error) {
		var id, title, status, summary, failure string
		if err := row.Scan(&id, &title, &status, &summary, &failure); err != nil {
			return "", err
		}
		if failure != "" {
			summary = strings.TrimSpace(summary + "\n" + failureText(failure))
		}
		return fmt.Sprintf("\nTask %s (%s) [%s]\n%s\n", id, title, status, summary), nil
	})
	if err != nil || len(lines) == 0 {
		return turnRecord{}, err
	}
	text := "[Rhizome subagent results]\n" + strings.Join(lines, "") + "\n[/Rhizome subagent results]"
	turn := makeTurn(sessionID, deliveryTrigger, "delivery", text, nil)
	if err := insertTurn(ctx, tx, &turn); err != nil {
		return turnRecord{}, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE agent_deliveries SET state = 'attached', attached_turn_id = ?
		WHERE destination_session_id = ? AND state = 'pending'`, turn.id, sessionID)
	return turn, err
}

// WaitingSessions lists the chats that hold a person's unsent messages.
func (s *Store) WaitingSessions(ctx context.Context) ([]string, error) {
	return s.sessionIDs(ctx, `SELECT DISTINCT session_id FROM agent_turns WHERE status = 'waiting'`)
}

func (s *Store) PendingDestinations(ctx context.Context) ([]string, error) {
	return s.sessionIDs(ctx, `SELECT DISTINCT destination_session_id FROM agent_deliveries WHERE state = 'pending'`)
}

func (s *Store) sessionIDs(ctx context.Context, query string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	return scanChatRows(rows, func(row scanner) (string, error) {
		var id string
		err := row.Scan(&id)
		return id, err
	})
}

// failureText is the reader's wording for a stored failure code.
func failureText(failure string) string {
	if failure == runtimeRestarted {
		return "Rhizome restarted"
	}
	return failure
}
