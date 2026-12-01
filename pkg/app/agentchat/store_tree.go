package agentchat

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"unicode"

	"github.com/atomicobject/rhizome/pkg/harness"
)

func (s *Store) Tree(ctx context.Context, rootID string) (Tree, error) {
	tree := Tree{Nodes: []SubagentNode{}, Pending: []InputRequest{}}
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Tree{}, err
	}
	defer tx.Rollback()
	tree.Root, err = readSession(ctx, tx, rootID)
	if err != nil {
		return Tree{}, err
	}
	if tree.Root.Role != rootRole {
		return Tree{}, ErrNotFound
	}
	tree.Nodes, err = readDelegatedNodes(ctx, tx, "child.root_session_id = ?", rootID)
	if err != nil {
		return Tree{}, err
	}
	native, err := readNativeNodes(ctx, tx, rootID)
	if err != nil {
		return Tree{}, err
	}
	tree.Nodes = append(tree.Nodes, native...)
	requests, err := readRequests(ctx, tx, "r.root_session_id = ? AND r.status IN ('pending', 'answering')", rootID)
	if err != nil {
		return Tree{}, err
	}
	for _, request := range requests {
		request.Status = requestPending
		tree.Pending = append(tree.Pending, request.InputRequest)
	}
	counts := &SubagentCounts{}
	for _, node := range tree.Nodes {
		counts.add(node.Status)
	}
	tree.Root.Subagents = counts
	err = tx.QueryRowContext(ctx, `SELECT
		COALESCE((SELECT MAX(id) FROM agent_events WHERE session_id = ?), 0),
		EXISTS(SELECT 1 FROM agent_turns WHERE session_id = ? AND status IN ('queued', 'running'))`, rootID, rootID).
		Scan(&tree.Cursor, &tree.Root.TurnRunning)
	if err != nil {
		return Tree{}, err
	}
	return tree, tx.Commit()
}

func (c *SubagentCounts) add(status string) {
	c.Total++
	switch status {
	case statusRunning, statusQueued:
		c.Active++
	case statusWaiting:
		c.Waiting++
	}
}

func (s *Store) SubagentCounts(ctx context.Context, rootID string) (*SubagentCounts, error) {
	counts := &SubagentCounts{}
	rows, err := s.db.QueryContext(ctx, `WITH native AS (
		SELECT json_extract(NULLIF(e.result_json, ''), '$.phase') AS phase,
			ROW_NUMBER() OVER (PARTITION BY e.session_id, json_extract(NULLIF(e.result_json, ''), '$.itemId') ORDER BY e.id DESC) AS latest
		FROM agent_events e JOIN agent_sessions child ON child.id = e.session_id
		WHERE child.root_session_id = ? AND e.type = 'subagent' AND json_extract(NULLIF(e.result_json, ''), '$.itemId') != ''
	)
	SELECT `+delegatedStatus+` FROM agent_delegations d JOIN agent_sessions child ON child.id = d.child_session_id
	WHERE child.root_session_id = ?
	UNION ALL SELECT CASE WHEN phase IN ('started', 'updated') THEN 'running' ELSE phase END FROM native WHERE latest = 1`, rootID, rootID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		if err := rows.Scan(&status); err != nil {
			return nil, err
		}
		counts.add(status)
	}
	return counts, rows.Err()
}

const pendingCount = `(SELECT COUNT(*) FROM agent_input_requests r WHERE r.session_id = child.id AND r.status IN ('pending', 'answering'))`

const delegatedStatus = `CASE
	WHEN ` + pendingCount + ` > 0 THEN 'waiting'
	ELSE COALESCE((SELECT status FROM agent_turns WHERE session_id = child.id AND status IN ('queued', 'running')), d.status)
	END`

func readDelegatedNodes(ctx context.Context, q chatReader, predicate string, args ...any) ([]SubagentNode, error) {
	rows, err := q.QueryContext(ctx, `SELECT d.id, child.id, d.parent_session_id,
		COALESCE(NULLIF(t.provider_turn_id, ''), d.parent_turn_id), child.depth,
		child.title, child.task, child.harness, child.model, `+delegatedStatus+`, d.summary,
		d.activity, d.tool_count, `+pendingCount+`, d.failure, d.created_at, d.updated_at, d.completed_at
		FROM agent_delegations d JOIN agent_sessions child ON child.id = d.child_session_id
		JOIN agent_turns t ON t.id = d.parent_turn_id
		WHERE `+predicate+` ORDER BY d.created_at, d.id`, args...)
	if err != nil {
		return nil, err
	}
	return scanChatRows(rows, func(row scanner) (SubagentNode, error) {
		var node SubagentNode
		var created, updated string
		var completed sql.NullString
		err := row.Scan(&node.ID, &node.SessionID, &node.ParentSessionID, &node.ParentTurnID, &node.Depth, &node.Title,
			&node.Task, &node.Harness, &node.Model, &node.Status, &node.Summary, &node.Activity, &node.ToolCount,
			&node.PendingCount, &node.Failure, &created, &updated, &completed)
		node.Origin = delegatedOrigin
		node.Failure = failureText(node.Failure)
		node.CreatedAt, node.UpdatedAt = parseTime(created), parseTime(updated)
		if completed.Valid {
			t := parseTime(completed.String)
			node.CompletedAt = &t
		}
		return node, err
	})
}

func scanChatRows[T any](rows *sql.Rows, scan func(scanner) (T, error)) ([]T, error) {
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func readNativeNodes(ctx context.Context, q chatReader, rootID string) ([]SubagentNode, error) {
	return readNativeNodesWhere(ctx, q, "owner.root_session_id = ?", rootID)
}

// readNativeNode rebuilds one CLI subagent from its owner's events only.
func readNativeNode(ctx context.Context, q chatReader, sessionID, item string) ([]SubagentNode, error) {
	return readNativeNodesWhere(ctx, q, `owner.id = ? AND (json_extract(NULLIF(e.result_json, ''), '$.itemId') = ?
		OR json_extract(NULLIF(e.result_json, ''), '$.parentItemId') = ?)`, sessionID, item, item)
}

func readNativeNodesWhere(ctx context.Context, q chatReader, predicate string, args ...any) ([]SubagentNode, error) {
	rows, err := q.QueryContext(ctx, `SELECT e.session_id, owner.depth, owner.harness, owner.model, e.type, e.content, e.result_json, e.created_at
		FROM agent_sessions owner JOIN agent_events e ON e.session_id = owner.id
		WHERE `+predicate+` AND (e.type = 'subagent'
		OR (e.type IN ('command-execution', 'tool-call', 'file-change') AND json_extract(NULLIF(e.result_json, ''), '$.parentItemId') != ''))
		ORDER BY e.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var nodes []SubagentNode
	byID := make(map[string]int)
	tools := make(map[string]map[string]struct{})
	for rows.Next() {
		var event Event
		var owner Session
		var raw, created string
		if err := rows.Scan(&owner.ID, &owner.Depth, &owner.Harness, &owner.Model, &event.Type, &event.Content, &raw, &created); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &event.Result); err != nil {
			return nil, err
		}
		if event.Result == nil {
			continue
		}
		event.CreatedAt = parseTime(created)
		item := event.Result.ParentItemID
		if event.Type == "subagent" {
			item = event.Result.ItemID
		}
		if item == "" {
			continue
		}
		id := nativeNodeID(owner.ID, item)
		i, exists := byID[id]
		if !exists {
			i = len(nodes)
			byID[id] = i
			nodes = append(nodes, SubagentNode{ID: id, SessionID: owner.ID, ParentSessionID: owner.ID,
				ParentTurnID: event.Result.TurnID, Depth: owner.Depth + 1, Origin: nativeOrigin,
				Harness: owner.Harness, Model: owner.Model, ReadOnly: true, Status: statusRunning, CreatedAt: event.CreatedAt})
			tools[id] = make(map[string]struct{})
		}
		applyNativeEvent(&nodes[i], event, tools[id])
	}
	return nodes, rows.Err()
}

func nativeNodeID(ownerID, itemID string) string {
	return "native:" + ownerID + ":" + itemID
}

func applyNativeEvent(node *SubagentNode, event Event, tools map[string]struct{}) {
	result := event.Result
	node.UpdatedAt = event.CreatedAt
	if event.Type != "subagent" {
		node.Activity = activityLine(event)
		if result.ItemID != "" {
			key := event.Type + ":" + result.ItemID
			if _, seen := tools[key]; seen {
				return
			}
			tools[key] = struct{}{}
		}
		node.ToolCount++
		return
	}
	if result.Name != "" {
		node.Title = result.Name
	}
	switch result.Phase {
	case statusCompleted, statusFailed, statusCancelled:
		node.Status, node.Summary = result.Phase, event.Content
		node.Failure = result.Reason
		node.CompletedAt = &event.CreatedAt
	default:
		// A finished agent can start another turn (Codex reuses child threads).
		if node.CompletedAt != nil && (result.Phase == string(harness.PhaseStarted) || result.Status == statusRunning) {
			node.Status, node.Summary, node.Failure, node.CompletedAt = statusRunning, "", "", nil
		}
		if event.Content != "" && node.Task == "" {
			node.Task = event.Content
		} else if event.Content != "" {
			node.Activity = event.Content
		}
	}
}

func activityLine(event Event) string {
	result := event.Result
	if result == nil {
		return ""
	}
	caption := ""
	switch event.Type {
	case "command-execution":
		caption = "Command: " + result.Command
	case "file-change":
		caption = "Files: " + strings.Join(result.Paths, ", ")
	case "tool-call":
		caption = "Tool: " + result.Name
	}
	caption = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, caption)
	runes := []rune(strings.Join(strings.Fields(caption), " "))
	if len(runes) > 160 {
		runes = runes[:160]
	}
	return string(runes)
}
