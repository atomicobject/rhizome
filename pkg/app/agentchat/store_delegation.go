package agentchat

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
)

type newDelegation struct {
	caller        callerTurn
	request       DelegateRequest
	requestHash   string
	model, effort string
	mode          harness.PermissionMode
	maxDepth      int
}

func (s *Store) CreateDelegation(ctx context.Context, create newDelegation) (result DelegateResult, turn turnRecord, events []Event, err error) {
	err = s.withWriteTx(ctx, func(tx *sql.Tx) error {
		events = nil
		parent, err := activeCaller(ctx, tx, create.caller)
		if err != nil {
			return err
		}
		if create.request.ClientRequestID != "" {
			var hash string
			err = tx.QueryRowContext(ctx, `SELECT id, child_session_id, status, request_hash FROM agent_delegations
				WHERE parent_session_id = ? AND client_request_id = ?`, parent.ID, create.request.ClientRequestID).
				Scan(&result.TaskID, &result.ChildSessionID, &result.Status, &hash)
			switch {
			case err == nil && hash != create.requestHash:
				return fmt.Errorf("%w: clientRequestId already names a different delegation", ErrConflict)
			case err == nil:
				turn = turnRecord{}
				return nil
			case !errors.Is(err, sql.ErrNoRows):
				return err
			}
		}
		if parent.Depth >= create.maxDepth {
			return fmt.Errorf("%w: maximum delegation depth (%d) reached", ErrConflict, create.maxDepth)
		}
		if err := checkChildCapacity(ctx, tx, parent.RootSessionID); err != nil {
			return err
		}
		now := time.Now().UTC()
		mode := lowerPermission(parent.PermissionMode, create.mode)
		child := Session{
			ID: newID("agt"), Title: create.request.Title, Harness: create.request.Agent, Model: create.model, effort: create.effort,
			Task: create.request.Task, Role: subagentRole, Depth: parent.Depth + 1, ParentSessionID: parent.ID,
			RootSessionID: parent.RootSessionID, PermissionMode: mode, permissionCeiling: mode, CreatedAt: now, UpdatedAt: now,
		}
		if err := insertSession(ctx, tx, child); err != nil {
			return err
		}
		result = DelegateResult{TaskID: newID("task"), ChildSessionID: child.ID, Status: statusQueued}
		_, err = tx.ExecContext(ctx, `INSERT INTO agent_delegations
			(id, parent_session_id, parent_turn_id, child_session_id, client_request_id, request_hash, status, created_at, updated_at)
			VALUES (?, ?, ?, ?, NULLIF(?, ''), ?, 'queued', ?, ?)`, result.TaskID, parent.ID, create.caller.turnID, child.ID,
			create.request.ClientRequestID, create.requestHash, formatTime(now), formatTime(now))
		if err != nil {
			return err
		}
		turn = makeTurn(child.ID, delegationTrigger, "delegation", child.Task, nil)
		if err := insertTurn(ctx, tx, &turn); err != nil {
			return err
		}
		return appendDelegationUpdates(ctx, tx, child.ID, &events)
	})
	return
}

func activeCaller(ctx context.Context, q chatReader, caller callerTurn) (Session, error) {
	var active bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM agent_turns t JOIN agent_sessions s ON s.id = t.session_id
		WHERE t.id = ? AND t.session_id = ? AND t.process_generation = ? AND t.status = 'running' AND s.archived = 0)`,
		caller.turnID, caller.sessionID, caller.generation).Scan(&active)
	if err != nil {
		return Session{}, err
	}
	if !active {
		return Session{}, fmt.Errorf("%w: the calling turn has ended", ErrConflict)
	}
	return readSession(ctx, q, caller.sessionID)
}

func checkChildCapacity(ctx context.Context, tx *sql.Tx, rootID string) error {
	var unfinished int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_sessions child WHERE root_session_id = ? AND role = 'subagent'
		AND EXISTS (SELECT 1 FROM agent_turns WHERE session_id = child.id AND status IN ('waiting', 'queued', 'running'))`, rootID).Scan(&unfinished)
	if err == nil && unfinished >= maxUnfinishedChildren {
		return fmt.Errorf("%w: maximum of %d unfinished subagents reached", ErrConflict, maxUnfinishedChildren)
	}
	return err
}

func lowerPermission(a, b harness.PermissionMode) harness.PermissionMode {
	rank := map[harness.PermissionMode]int{
		harness.PermissionApprovalRequired: 0, harness.PermissionAutoAcceptEdits: 1, harness.PermissionAuto: 2, harness.PermissionFullAccess: 3,
	}
	if rank[b] < rank[a] {
		return b
	}
	return a
}

func (s *Store) FindDelegation(ctx context.Context, parentID, key, hash string) (DelegateResult, error) {
	var result DelegateResult
	var savedHash string
	err := s.db.QueryRowContext(ctx, `SELECT id, child_session_id, status, request_hash FROM agent_delegations
		WHERE parent_session_id = ? AND client_request_id = ?`, parentID, key).Scan(&result.TaskID, &result.ChildSessionID, &result.Status, &savedHash)
	if err == nil && hash != savedHash {
		return DelegateResult{}, fmt.Errorf("%w: clientRequestId already names a different delegation", ErrConflict)
	}
	return result, err
}

func (s *Store) Delegation(ctx context.Context, accessID, taskID string, fromRoot bool) (SubagentNode, error) {
	predicate := "d.id = ? AND d.parent_session_id = ?"
	if fromRoot {
		predicate = "d.id = ? AND child.root_session_id = ?"
	}
	nodes, err := readDelegatedNodes(ctx, s.db, predicate, taskID, accessID)
	if err != nil {
		return SubagentNode{}, err
	}
	if len(nodes) == 0 {
		return SubagentNode{}, ErrNotFound
	}
	return nodes[0], nil
}

func appendDelegationUpdates(ctx context.Context, tx *sql.Tx, childID string, events *[]Event) error {
	nodes, err := readDelegatedNodes(ctx, tx, "child.id = ?", childID)
	if err != nil || len(nodes) == 0 {
		return err
	}
	node := nodes[0]
	return appendAncestorEvent(ctx, tx, childID, Event{Type: "subagent-updated", Subagent: &node}, events)
}

func appendAncestorEvent(ctx context.Context, tx *sql.Tx, ownerID string, event Event, events *[]Event) error {
	rows, err := tx.QueryContext(ctx, `WITH RECURSIVE parents(id, parent_session_id, depth) AS (
		SELECT id, parent_session_id, depth FROM agent_sessions WHERE id = ?
		UNION ALL SELECT s.id, s.parent_session_id, s.depth FROM agent_sessions s JOIN parents p ON s.id = p.parent_session_id
	) SELECT id FROM parents WHERE id != ? ORDER BY depth DESC`, ownerID, ownerID)
	if err != nil {
		return err
	}
	ids, err := scanChatRows(rows, func(row scanner) (string, error) {
		var id string
		err := row.Scan(&id)
		return id, err
	})
	if err != nil {
		return err
	}
	for _, id := range ids {
		event.SessionID = id
		if err := appendChatEvent(ctx, tx, event, events); err != nil {
			return err
		}
	}
	return nil
}

func appendChatEvent(ctx context.Context, tx *sql.Tx, event Event, events *[]Event) error {
	if err := insertEvent(ctx, tx, &event); err != nil {
		return err
	}
	*events = append(*events, event)
	return nil
}

func finishDelegation(ctx context.Context, tx *sql.Tx, turn turnRecord, status, summary, failure, now string) (string, error) {
	var id, parent string
	err := tx.QueryRowContext(ctx, `UPDATE agent_delegations SET status = ?, summary = ?, failure = ?, updated_at = ?, completed_at = ?
		WHERE child_session_id = ? RETURNING id, parent_session_id`, status, summary, failure, now, now, turn.sessionID).Scan(&id, &parent)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	// A person's direct reply updates the child's outcome; the parent is not rerun.
	if turn.trigger == humanTrigger {
		return "", nil
	}
	err = insertDelivery(ctx, tx, parent, id, turn.id, status, summary, failure, now)
	return parent, err
}

func insertDelivery(ctx context.Context, tx *sql.Tx, parent, delegationID, turnID, status, summary, failure, now string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO agent_deliveries
		(destination_session_id, delegation_id, child_turn_id, state, status, summary, failure, created_at)
		SELECT id, ?, ?, 'pending', ?, ?, ?, ? FROM agent_sessions WHERE id = ? AND archived = 0
		ON CONFLICT(child_turn_id) DO NOTHING`, delegationID, turnID, status, summary, failure, now, parent)
	return err
}
