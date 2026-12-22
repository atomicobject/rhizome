package agentchat

import (
	"context"
	"database/sql"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
)

type stoppedTree struct {
	turns    []turnRecord
	sessions []string
	events   []Event
	wakes    []string
}

const subtreeCTE = `WITH RECURSIVE subtree(id) AS (
	SELECT id FROM agent_sessions WHERE id = ?
	UNION ALL SELECT s.id FROM agent_sessions s JOIN subtree p ON p.id = s.parent_session_id
) `

func (s *Store) StopTree(ctx context.Context, sessionID string, archive bool, caller *callerTurn, snapshot map[string]turnOutcome) (stoppedTree, error) {
	var stopped stoppedTree
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		stopped = stoppedTree{}
		if caller != nil {
			if _, err := activeCaller(ctx, tx, *caller); err != nil {
				return err
			}
		}
		if _, err := readSession(ctx, tx, sessionID); err != nil {
			return err
		}
		turns, err := readUnfinishedTurns(ctx, tx, subtreeCTE, "AND session_id IN (SELECT id FROM subtree)", sessionID)
		if err != nil {
			return err
		}
		stopped.turns = turns
		now := formatTime(time.Now().UTC())
		// Stop every process in the branch: an idle one can still run a CLI's
		// own background agents.
		query, queryArgs := subtreeCTE+`SELECT id FROM subtree`, []any{sessionID}
		if archive {
			query = subtreeCTE + `UPDATE agent_sessions SET archived = 1, updated_at = ?
				WHERE id IN (SELECT id FROM subtree) RETURNING id`
			queryArgs = append(queryArgs, now)
		}
		rows, err := tx.QueryContext(ctx, query, queryArgs...)
		if err != nil {
			return err
		}
		stopped.sessions, err = scanChatRows(rows, func(row scanner) (string, error) {
			var id string
			err := row.Scan(&id)
			return id, err
		})
		if err != nil {
			return err
		}
		cancelled, err := tx.QueryContext(ctx, subtreeCTE+`UPDATE agent_turns SET status = 'cancelled', completed_at = ?
			WHERE session_id IN (SELECT id FROM subtree) AND status = 'waiting' RETURNING message_id, steered_into IS NULL`, sessionID, now)
		if err != nil {
			return err
		}
		dequeued, err := scanChatRows(cancelled, func(row scanner) (int64, error) {
			var id int64
			var queued bool
			if err := row.Scan(&id, &queued); err != nil || !queued {
				return 0, err
			}
			return id, nil
		})
		if err != nil {
			return err
		}
		for _, turn := range turns {
			outcome := snapshot[turn.id]
			outcome.status, outcome.requestStatus = statusCancelled, statusCancelled
			parent, err := finishStoredTurn(ctx, tx, turn, outcome, &stopped.events)
			if err != nil {
				return err
			}
			// A parent inside the stopped branch stays stopped; its results
			// wait until that branch runs again.
			var inside bool
			if parent != "" {
				err = tx.QueryRowContext(ctx, subtreeCTE+`SELECT EXISTS(SELECT 1 FROM subtree WHERE id = ?)`, sessionID, parent).Scan(&inside)
				if err != nil {
					return err
				}
			}
			if parent != "" && !inside {
				stopped.wakes = append(stopped.wakes, parent)
			}
			if err := appendStoppedTurn(ctx, tx, turn, "interrupted", "", &stopped.events); err != nil {
				return err
			}
		}
		// After their turn's end, so these messages show below it, not inside it.
		for _, id := range dequeued {
			if id != 0 {
				if err := appendMessageUpdate(ctx, tx, id, &stopped.events); err != nil {
					return err
				}
			}
		}
		if err := resolveRequests(ctx, tx, "r.session_id IN ("+subtreeCTE+"SELECT id FROM subtree) AND r.status = 'answering'",
			statusCancelled, &stopped.events, sessionID); err != nil {
			return err
		}
		if archive {
			_, err = tx.ExecContext(ctx, subtreeCTE+`DELETE FROM agent_deliveries WHERE destination_session_id IN (SELECT id FROM subtree)
				AND state IN ('pending', 'attached', 'needs_review')`, sessionID)
		}
		return err
	})
	return stopped, err
}

func readUnfinishedTurns(ctx context.Context, tx *sql.Tx, prefix, filter string, args ...any) ([]turnRecord, error) {
	rows, err := tx.QueryContext(ctx, prefix+`SELECT id, session_id, trigger, status, process_generation, provider_turn_id
		FROM agent_turns WHERE status IN ('queued', 'running') `+filter, args...)
	if err != nil {
		return nil, err
	}
	return scanChatRows(rows, func(row scanner) (turnRecord, error) {
		var turn turnRecord
		err := row.Scan(&turn.id, &turn.sessionID, &turn.trigger, &turn.status, &turn.generation, &turn.providerID)
		return turn, err
	})
}

func appendStoppedTurn(ctx context.Context, tx *sql.Tx, turn turnRecord, status, reason string, events *[]Event) error {
	return appendChatEvent(ctx, tx, Event{SessionID: turn.sessionID, Type: string(harness.EventTurnCompleted),
		Content: reason, Result: &EventResult{TurnID: turn.eventID(), Status: status, Reason: reason}}, events)
}

func (s *Store) Reconcile(ctx context.Context) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		var events []Event
		turns, err := readUnfinishedTurns(ctx, tx, "", "")
		if err != nil {
			return err
		}
		for _, turn := range turns {
			outcome := turnOutcome{status: statusFailed, failure: runtimeRestarted, requestStatus: requestExpired}
			if _, err := finishStoredTurn(ctx, tx, turn, outcome, &events); err != nil {
				return err
			}
			if err := appendStoppedTurn(ctx, tx, turn, statusFailed, "Rhizome restarted", &events); err != nil {
				return err
			}
			// Results a turn was delivering wait for review, not Retry.
			if turn.trigger == deliveryTrigger {
				continue
			}
			if err := appendChatEvent(ctx, tx, Event{SessionID: turn.sessionID, Type: string(harness.EventError),
				Content: providerErrorText("", runtimeRestarted, ""), Result: &EventResult{TurnID: turn.eventID(), Status: "turn"}}, &events); err != nil {
				return err
			}
		}
		now := formatTime(time.Now().UTC())
		// A person's waiting messages stay queued, a steer the old process may
		// not have read with them; they run once the person sends again.
		if _, err := tx.ExecContext(ctx, `UPDATE agent_turns SET status = 'failed', failure = ?, completed_at = ? WHERE status = 'waiting' AND trigger != 'human'`, runtimeRestarted, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE agent_turns SET steered_into = NULL WHERE status = 'waiting'`); err != nil {
			return err
		}
		if err := resolveRequests(ctx, tx, "r.status IN ('pending','answering')", requestExpired, &events); err != nil {
			return err
		}
		owners, err := tx.QueryContext(ctx, `SELECT DISTINCT session_id FROM agent_events WHERE type = 'subagent'`)
		if err != nil {
			return err
		}
		sessions, err := scanChatRows(owners, func(row scanner) (string, error) {
			var id string
			err := row.Scan(&id)
			return id, err
		})
		if err != nil {
			return err
		}
		for _, id := range sessions {
			if err := finishNativeNodes(ctx, tx, id, "Rhizome restarted", -1, &events); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO agent_deliveries
			(destination_session_id, delegation_id, child_turn_id, state, status, summary, failure, created_at)
			SELECT parent.id, d.id, t.id, 'pending', d.status, d.summary, d.failure, ?
			FROM agent_delegations d JOIN agent_sessions parent ON parent.id = d.parent_session_id
			JOIN agent_turns t ON t.id = (
				SELECT id FROM agent_turns WHERE session_id = d.child_session_id AND trigger != 'human'
					AND completed_at = d.completed_at ORDER BY message_id DESC LIMIT 1
			)
			WHERE parent.archived = 0 AND d.status IN ('completed','failed','cancelled')
			ON CONFLICT(child_turn_id) DO NOTHING`, now)
		return err
	})
}

func (s *Store) BindProviderTurn(ctx context.Context, turn turnRecord, providerID string) ([]Event, error) {
	var events []Event
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		events = nil
		res, err := tx.ExecContext(ctx, `UPDATE agent_turns SET provider_turn_id = ?
			WHERE id = ? AND status = 'running' AND provider_turn_id = ''`, providerID, turn.id)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		nodes, err := readDelegatedNodes(ctx, tx, "d.parent_turn_id = ?", turn.id)
		if err != nil {
			return err
		}
		for _, node := range nodes {
			if err := appendAncestorEvent(ctx, tx, node.SessionID, Event{Type: "subagent-updated", Subagent: &node}, &events); err != nil {
				return err
			}
		}
		return nil
	})
	return events, err
}
