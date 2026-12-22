package agentchat

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

func readMessage(ctx context.Context, q chatReader, id int64) (Message, error) {
	return scanMessage(q.QueryRowContext(ctx, `SELECT `+messageColumns+` FROM agent_messages WHERE id = ?`, id))
}

// appendMessageUpdate records a message-updated event carrying the message
// as it now stands, so other windows add it or follow its queued state.
func appendMessageUpdate(ctx context.Context, tx *sql.Tx, messageID int64, events *[]Event) error {
	msg, err := readMessage(ctx, tx, messageID)
	if err != nil {
		return err
	}
	return appendChatEvent(ctx, tx, Event{SessionID: msg.SessionID, Type: "message-updated", Message: &msg}, events)
}

// ClaimSteer marks a waiting message as sent into the running turn into, and
// reports whether it could: a wake may have claimed it first, and a message
// behind another waiting one keeps its place.
func (s *Store) ClaimSteer(ctx context.Context, steerID, into string) (bool, []Event, error) {
	var events []Event
	var claimed bool
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		events, claimed = nil, false
		var messageID int64
		err := tx.QueryRowContext(ctx, `UPDATE agent_turns AS steer SET steered_into = ?
			WHERE id = ? AND status = 'waiting' AND steered_into IS NULL
			AND NOT EXISTS (SELECT 1 FROM agent_turns ahead WHERE ahead.session_id = steer.session_id AND ahead.status = 'waiting'
				AND ahead.steered_into IS NULL AND ahead.message_id < steer.message_id)
			AND EXISTS (SELECT 1 FROM agent_turns running WHERE running.id = ? AND running.status = 'running')
			RETURNING message_id`, into, steerID, into).Scan(&messageID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		claimed = true
		return appendMessageUpdate(ctx, tx, messageID, &events)
	})
	return claimed, events, err
}

// UnclaimSteer returns a steer the harness refused to waiting, unless its
// turn has already ended and done so.
func (s *Store) UnclaimSteer(ctx context.Context, steerID string) ([]Event, error) {
	var events []Event
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		events = nil
		var messageID int64
		err := tx.QueryRowContext(ctx, `UPDATE agent_turns SET steered_into = NULL
			WHERE id = ? AND status = 'waiting' AND steered_into IS NOT NULL RETURNING message_id`, steerID).Scan(&messageID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return appendMessageUpdate(ctx, tx, messageID, &events)
	})
	return events, err
}

// ReadSteer settles a steer the agent read: its message belongs to the turn
// it was sent into, from here on, and never runs a turn of its own.
func (s *Store) ReadSteer(ctx context.Context, steerID, into string) ([]Event, error) {
	var events []Event
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		events = nil
		var messageID int64
		err := tx.QueryRowContext(ctx, `UPDATE agent_turns SET status = 'completed', completed_at = ?
			WHERE id = ? AND steered_into = ? AND status = 'waiting' RETURNING message_id`, formatTime(time.Now().UTC()), steerID, into).Scan(&messageID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return appendMessageUpdate(ctx, tx, messageID, &events)
	})
	return events, err
}

func (s *Store) HasWaitingTurn(ctx context.Context, sessionID string) (bool, error) {
	var waiting bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM agent_turns WHERE session_id = ? AND status = 'waiting' AND steered_into IS NULL)`, sessionID).Scan(&waiting)
	return waiting, err
}

// QueueRetry queues a new turn for the message of the session's last turn
// when that turn, which turnID names if set, failed or was stopped, reusing
// the stored message.
func (s *Store) QueueRetry(ctx context.Context, sessionID, turnID string) (turnRecord, []Event, error) {
	var turn turnRecord
	var events []Event
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		turn, events = turnRecord{}, nil
		session, err := readSession(ctx, tx, sessionID)
		if err != nil {
			return err
		}
		if session.Archived || session.ReadOnly {
			return fmt.Errorf("%w: chat is read-only", ErrConflict)
		}
		var busy bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM agent_turns WHERE session_id = ? AND status IN ('waiting', 'queued', 'running'))`, sessionID).Scan(&busy)
		if err != nil {
			return err
		}
		if busy {
			return fmt.Errorf("%w: a turn is running or messages are waiting", ErrConflict)
		}
		// Turns are ordered by insertion: a retry reuses an older message.
		var last turnRecord
		var messageID int64
		err = tx.QueryRowContext(ctx, `SELECT id, trigger, status, provider_turn_id, message_id FROM agent_turns
			WHERE session_id = ? AND steered_into IS NULL ORDER BY rowid DESC LIMIT 1`, sessionID).
			Scan(&last.id, &last.trigger, &last.status, &last.providerID, &messageID)
		if errors.Is(err, sql.ErrNoRows) || err == nil && last.status != statusFailed && last.status != statusCancelled {
			return fmt.Errorf("%w: the last turn did not fail", ErrConflict)
		}
		if err != nil {
			return err
		}
		if turnID != "" && turnID != last.id && turnID != last.providerID {
			return fmt.Errorf("%w: another turn has run since", ErrConflict)
		}
		if last.trigger == deliveryTrigger {
			return fmt.Errorf("%w: the last turn returned subagent results, which wait for review", ErrConflict)
		}
		if session.Role == subagentRole {
			if err := checkChildCapacity(ctx, tx, session.RootSessionID); err != nil {
				return err
			}
		}
		msg, err := readMessage(ctx, tx, messageID)
		if err != nil {
			return err
		}
		if err := s.checkAttachments(msg.Citations); err != nil {
			return err
		}
		turn = turnRecord{id: newID("turn"), sessionID: sessionID, trigger: last.trigger, status: statusQueued, message: msg}
		// Any earlier try that reached the agent may have done part of the work.
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM agent_turns
			WHERE message_id = ? AND (provider_turn_id != '' OR maybe_read))`, messageID).Scan(&turn.retry)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO agent_turns (id, session_id, message_id, trigger, status, created_at)
			VALUES (?, ?, ?, ?, ?, ?)`, turn.id, sessionID, messageID, turn.trigger, turn.status, formatTime(time.Now().UTC()))
		if err != nil {
			return err
		}
		if session.Role == subagentRole {
			return appendDelegationUpdates(ctx, tx, sessionID, &events)
		}
		return nil
	})
	return turn, events, err
}
