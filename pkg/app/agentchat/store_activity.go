package agentchat

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

func (s *Store) RecordActivity(ctx context.Context, event Event, child, native bool) ([]Event, error) {
	var events []Event
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		events = nil
		if err := appendChatEvent(ctx, tx, event, &events); err != nil {
			return err
		}
		if native {
			return recordNativeUpdate(ctx, tx, events[0], &events)
		}
		if !child {
			return nil
		}
		return recordDelegatedActivity(ctx, tx, events[0], &events)
	})
	return events, err
}

func recordDelegatedActivity(ctx context.Context, tx *sql.Tx, event Event, events *[]Event) error {
	var seen bool
	if event.Result.ItemID != "" {
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM agent_events WHERE session_id = ? AND type = ? AND id < ?
			AND json_extract(NULLIF(result_json, ''), '$.turnId') IS ?
			AND json_extract(NULLIF(result_json, ''), '$.itemId') = ?)`,
			event.SessionID, event.Type, event.ID, optionalString(event.Result.TurnID), event.Result.ItemID).Scan(&seen)
		if err != nil {
			return err
		}
	}
	var lastPublished int64
	err := tx.QueryRowContext(ctx, `UPDATE agent_delegations SET activity = ?, updated_at = ?, tool_count = tool_count + ?
		WHERE child_session_id = ? RETURNING activity_published_at`, activityLine(event), formatTime(event.CreatedAt), !seen,
		event.SessionID).Scan(&lastPublished)
	if err != nil || event.CreatedAt.UnixNano()-lastPublished < int64(time.Second) {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE agent_delegations SET activity_published_at = ? WHERE child_session_id = ?`, event.CreatedAt.UnixNano(), event.SessionID); err != nil {
		return err
	}
	return appendDelegationUpdates(ctx, tx, event.SessionID, events)
}

func optionalString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func recordNativeUpdate(ctx context.Context, tx *sql.Tx, event Event, events *[]Event) error {
	item := event.Result.ParentItemID
	if event.Type == "subagent" {
		item = event.Result.ItemID
	}
	if item == "" {
		return nil
	}
	id := nativeNodeID(event.SessionID, item)
	if event.Type != "subagent" {
		var recent bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM agent_events WHERE session_id = ? AND type = 'subagent-updated' AND created_at >= ?
			AND json_extract(NULLIF(subagent_json,''), '$.id') = ?)`, event.SessionID, formatTime(event.CreatedAt.Add(-time.Second)), id).Scan(&recent)
		if err != nil || recent {
			return err
		}
	}
	nodes, err := readNativeNode(ctx, tx, event.SessionID, item)
	if err != nil {
		return err
	}
	for _, node := range nodes {
		if node.ID != id {
			continue
		}
		update := Event{SessionID: event.SessionID, Type: "subagent-updated", Subagent: &node}
		if err := appendChatEvent(ctx, tx, update, events); err != nil {
			return err
		}
		return appendAncestorEvent(ctx, tx, event.SessionID, update, events)
	}
	return nil
}

// FinishNativeNodes ends a session's CLI subagents that were still running
// when its process stopped, so they stop showing as running.
// Only events through `through` count, so a replacement process's agents,
// which arrive later, are never ended by the old process's cleanup; a
// negative value means every event.
func (s *Store) FinishNativeNodes(ctx context.Context, sessionID, reason string, through int64) ([]Event, error) {
	var events []Event
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		events = nil
		return finishNativeNodes(ctx, tx, sessionID, reason, through, &events)
	})
	return events, err
}

// LastEventID is the session's newest stored event id, or zero.
func (s *Store) LastEventID(ctx context.Context, sessionID string) (int64, error) {
	var id int64
	err := s.reader.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM agent_events WHERE session_id = ?`, sessionID).Scan(&id)
	return id, err
}

func finishNativeNodes(ctx context.Context, tx *sql.Tx, sessionID, reason string, through int64, events *[]Event) error {
	nodes, err := readNativeNodesWhere(ctx, tx, "owner.id = ? AND (? < 0 OR e.id <= ?)", sessionID, through, through)
	if err != nil {
		return err
	}
	for _, node := range nodes {
		if node.CompletedAt != nil {
			continue
		}
		ended := Event{SessionID: sessionID, Type: "subagent", Result: &EventResult{
			ItemID: strings.TrimPrefix(node.ID, nativeNodeID(sessionID, "")), TurnID: node.ParentTurnID,
			Phase: statusCancelled, Reason: reason,
		}}
		if err := appendChatEvent(ctx, tx, ended, events); err != nil {
			return err
		}
		if err := recordNativeUpdate(ctx, tx, (*events)[len(*events)-1], events); err != nil {
			return err
		}
	}
	return nil
}
