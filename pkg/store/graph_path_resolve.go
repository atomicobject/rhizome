package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

// ResolveGraphPathEndpointExact resolves an exact-case authored path, embedded
// source locator, or non-note canonical endpoint ID when guaranteed to match
// PathInputsFromFacts + ResolvePathFuzzy. Any ambiguous, trimmed, case-folded,
// or colliding input returns ok=false so the caller falls back cleanly.
func (snap *GraphPathSnapshot) ResolveGraphPathEndpointExact(ctx context.Context, raw string) (string, bool, error) {
	if snap == nil || snap.tx == nil {
		return "", false, sql.ErrTxDone
	}
	if raw == "" || strings.TrimSpace(raw) != raw {
		return "", false, nil
	}
	if strings.HasPrefix(raw, "note:") || strings.HasPrefix(raw, "section:") {
		return "", false, nil
	}

	if rest, ok := strings.CutPrefix(raw, "embedded:"); ok {
		if rest == "" {
			return "", false, nil
		}
		var one int
		err := snap.tx.QueryRowContext(ctx, `SELECT 1 FROM ontology_nodes WHERE node_id = ? AND node_kind = 'EMBEDDED' AND TRIM(note_path) != '' LIMIT 1`, rest).Scan(&one)
		if err == sql.ErrNoRows {
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}
		if conflict, err := snap.hasHigherPrecedenceAlias(ctx, raw, ""); err != nil || conflict {
			return "", false, err
		}
		return raw, true, nil
	}

	if rest, ok := strings.CutPrefix(raw, "code:"); ok {
		if rest == "" {
			return "", false, nil
		}
		isNote, err := snap.hasNoteGraphPath(ctx, rest)
		if err != nil {
			return "", false, err
		}
		isCode, err := snap.hasCodeGraphPath(ctx, rest, isNote)
		if err != nil || !isCode {
			return "", false, err
		}
		if conflict, err := snap.hasHigherPrecedenceAlias(ctx, raw, ""); err != nil || conflict {
			return "", false, err
		}
		return raw, true, nil
	}

	isNote, err := snap.hasNoteGraphPath(ctx, raw)
	if err != nil {
		return "", false, err
	}
	if isNote {
		if conflict, err := snap.hasOntologySourceLocatorMatch(ctx, raw, raw); err != nil || conflict {
			return "", false, err
		}
		if secConflict, err := snap.hasSectionEdgeForPath(ctx, raw); err != nil || secConflict {
			return "", false, err
		}
		return "note:" + raw, true, nil
	}

	if strings.Contains(raw, "#") {
		ep, found, err := snap.resolveEmbeddedLocatorExact(ctx, raw)
		if err != nil || found {
			return ep, found, err
		}
	}

	isCode, err := snap.hasCodeGraphPath(ctx, raw, false)
	if err != nil || !isCode {
		return "", false, err
	}
	if conflict, err := snap.hasOntologySourceLocatorMatch(ctx, raw, ""); err != nil || conflict {
		return "", false, err
	}
	return "code:" + raw, true, nil
}

func (snap *GraphPathSnapshot) resolveEmbeddedLocatorExact(ctx context.Context, raw string) (string, bool, error) {
	notePart, _, _ := strings.Cut(raw, "#")
	rows, err := snap.tx.QueryContext(ctx, `
		SELECT node_id, note_path, COALESCE(source_locator, ''), COALESCE(fragment, ''), COALESCE(block_id, '')
		FROM ontology_nodes
		WHERE note_path = ? AND node_kind = 'EMBEDDED'
		UNION
		SELECT node_id, note_path, COALESCE(source_locator, ''), COALESCE(fragment, ''), COALESCE(block_id, '')
		FROM ontology_nodes
		WHERE source_locator = ? AND node_kind = 'EMBEDDED'
	`, notePart, raw)
	if err != nil {
		return "", false, err
	}
	defer rows.Close()

	bestNodeID := ""
	for rows.Next() {
		var nodeID, notePath, sourceLocator, fragment, blockID string
		if err := rows.Scan(&nodeID, &notePath, &sourceLocator, &fragment, &blockID); err != nil {
			return "", false, err
		}
		if strings.TrimSpace(notePath) == "" || strings.TrimSpace(nodeID) == "" {
			continue
		}
		loc := graphPathPreferredLocator(notePath, sourceLocator, fragment, blockID)
		epPath := firstNonEmptyGraphPath(loc, sourceLocator, notePath)
		if loc != raw && epPath != raw {
			continue
		}
		if bestNodeID == "" || nodeID > bestNodeID {
			bestNodeID = nodeID
		}
	}
	if err := rows.Err(); err != nil {
		return "", false, err
	}
	if bestNodeID == "" {
		return "", false, nil
	}
	var one int
	err = snap.tx.QueryRowContext(ctx, `SELECT 1 FROM ontology_nodes WHERE source_locator = ? AND node_kind = 'NOTE' LIMIT 1`, raw).Scan(&one)
	if err == nil {
		return "", false, nil
	}
	if err != sql.ErrNoRows {
		return "", false, err
	}
	if secConflict, err := snap.hasSectionEdgeForPath(ctx, notePart); err != nil || secConflict {
		return "", false, err
	}
	return "embedded:" + bestNodeID, true, nil
}

func (snap *GraphPathSnapshot) hasHigherPrecedenceAlias(ctx context.Context, raw, excludeNotePath string) (bool, error) {
	if isNote, err := snap.hasNoteGraphPath(ctx, raw); err != nil || isNote {
		return isNote, err
	}
	return snap.hasOntologySourceLocatorMatch(ctx, raw, excludeNotePath)
}

func (snap *GraphPathSnapshot) hasOntologySourceLocatorMatch(ctx context.Context, locator, excludeNotePath string) (bool, error) {
	var one int
	var err error
	if excludeNotePath == "" {
		err = snap.tx.QueryRowContext(ctx, `SELECT 1 FROM ontology_nodes WHERE source_locator = ? LIMIT 1`, locator).Scan(&one)
	} else {
		err = snap.tx.QueryRowContext(ctx, `SELECT 1 FROM ontology_nodes WHERE source_locator = ? AND note_path != ? LIMIT 1`, locator, excludeNotePath).Scan(&one)
	}
	if err == nil {
		return true, nil
	}
	if err == sql.ErrNoRows {
		return false, nil
	}
	return false, err
}

func (snap *GraphPathSnapshot) hasSectionEdgeForPath(ctx context.Context, path string) (bool, error) {
	rows, err := snap.tx.QueryContext(ctx, `
		SELECT node_id, COALESCE(block_id, ''), COALESCE(fragment, ''), COALESCE(node_ref_json, '')
		FROM ontology_nodes
		WHERE note_path = ? AND node_kind = 'SECTION'
	`, path)
	if err != nil {
		return false, err
	}
	sectionIDs := map[string]struct{}{}
	for rows.Next() {
		var nodeID, blockID, fragment, refJSON string
		if err := rows.Scan(&nodeID, &blockID, &fragment, &refJSON); err != nil {
			rows.Close()
			return false, err
		}
		addSectionNodeIdentities(sectionIDs, nodeID, blockID, fragment, refJSON)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return false, err
	}
	rows.Close()
	if len(sectionIDs) == 0 {
		return false, nil
	}

	edgeRows, err := snap.tx.QueryContext(ctx, `
		SELECT src_node_id FROM ontology_edges WHERE src_path = ? AND src_node_id != ''
		UNION ALL
		SELECT dst_node_id FROM ontology_edges WHERE dst_path = ? AND dst_node_id != ''
	`, path, path)
	if err != nil {
		return false, err
	}
	defer edgeRows.Close()
	for edgeRows.Next() {
		var refID string
		if err := edgeRows.Scan(&refID); err != nil {
			return false, err
		}
		if matchesSectionNodeIdentity(sectionIDs, refID) {
			return true, nil
		}
	}
	return false, edgeRows.Err()
}

func addSectionNodeIdentities(out map[string]struct{}, nodeID, blockID, fragment, refJSON string) {
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		out[v] = struct{}{}
		trimmed := strings.TrimPrefix(v, "^")
		if trimmed != "" {
			out[trimmed] = struct{}{}
			out["^"+trimmed] = struct{}{}
		}
	}
	add(nodeID)
	add(blockID)
	add(strings.TrimPrefix(strings.TrimSpace(fragment), "#"))
	if strings.TrimSpace(refJSON) != "" {
		var ref struct {
			NodeID string `json:"nodeId"`
		}
		if err := json.Unmarshal([]byte(refJSON), &ref); err == nil {
			add(ref.NodeID)
		}
	}
}

func matchesSectionNodeIdentity(sectionIDs map[string]struct{}, refID string) bool {
	refID = strings.TrimSpace(refID)
	if refID == "" || len(sectionIDs) == 0 {
		return false
	}
	if _, ok := sectionIDs[refID]; ok {
		return true
	}
	trimmed := strings.TrimPrefix(refID, "^")
	_, ok := sectionIDs[trimmed]
	return ok
}

func (snap *GraphPathSnapshot) hasNoteGraphPath(ctx context.Context, path string) (bool, error) {
	queries := []struct {
		sql  string
		args []any
	}{
		{`SELECT 1 FROM intel_doc_sections WHERE path = ? LIMIT 1`, []any{path}},
		{`SELECT 1 FROM ontology_nodes WHERE note_path = ? LIMIT 1`, []any{path}},
		{`SELECT 1 FROM ontology_edges WHERE src_path = ? AND TRIM(dst_path) != '' AND src_path != dst_path LIMIT 1`, []any{path}},
		{`SELECT 1 FROM ontology_edges WHERE dst_path = ? AND TRIM(src_path) != '' AND src_path != dst_path LIMIT 1`, []any{path}},
		{`SELECT 1 FROM graph_doc_edges WHERE src_path = ? AND TRIM(dst_path) != '' AND (kind = 'wikilink' OR kind = 'mdlink' OR kind GLOB 'note_link:*') LIMIT 1`, []any{path}},
		{`SELECT 1 FROM graph_doc_edges WHERE dst_path = ? AND TRIM(src_path) != '' AND (kind = 'wikilink' OR kind = 'mdlink' OR kind GLOB 'note_link:*') LIMIT 1`, []any{path}},
		{`SELECT 1 FROM doc_links WHERE +src_type = 'code' AND dst_kind = 'note' AND dst_path = ? AND TRIM(src_path) != '' LIMIT 1`, []any{path}},
	}
	for _, q := range queries {
		var one int
		err := snap.tx.QueryRowContext(ctx, q.sql, q.args...).Scan(&one)
		if err == nil {
			return true, nil
		}
		if err != sql.ErrNoRows {
			return false, err
		}
	}
	return false, nil
}

func (snap *GraphPathSnapshot) hasCodeGraphPath(ctx context.Context, path string, isNote bool) (bool, error) {
	queries := []struct {
		sql  string
		args []any
	}{
		{`SELECT 1 FROM files WHERE path = ? LIMIT 1`, []any{path}},
		{`SELECT 1 FROM doc_links WHERE src_type = 'code' AND src_path = ? LIMIT 1`, []any{path}},
		{`SELECT 1 FROM intel_code_anchors a CROSS JOIN intel_edges e ON e.dst_type = 'anchor' AND e.dst_row_id = a.id AND e.kind = 'mentions' WHERE a.path = ? LIMIT 1`, []any{path}},
	}
	if !isNote {
		queries = append(queries,
			struct {
				sql  string
				args []any
			}{`SELECT 1 FROM intel_code_anchors src CROSS JOIN intel_edges e ON e.src_type = 'anchor' AND e.src_row_id = src.id AND e.dst_type = 'anchor' AND e.kind NOT IN ('defines', 'mentions') CROSS JOIN intel_code_anchors dst ON dst.id = e.dst_row_id WHERE src.path = ? AND TRIM(dst.path) != '' LIMIT 1`, []any{path}},
			struct {
				sql  string
				args []any
			}{`SELECT 1 FROM intel_code_anchors dst CROSS JOIN intel_edges e ON e.dst_type = 'anchor' AND e.dst_row_id = dst.id AND e.src_type = 'anchor' AND e.kind NOT IN ('defines', 'mentions') CROSS JOIN intel_code_anchors src ON src.id = e.src_row_id WHERE dst.path = ? AND TRIM(src.path) != '' LIMIT 1`, []any{path}},
		)
	}
	for _, q := range queries {
		var one int
		err := snap.tx.QueryRowContext(ctx, q.sql, q.args...).Scan(&one)
		if err == nil {
			return true, nil
		}
		if err != sql.ErrNoRows {
			return false, err
		}
	}
	return false, nil
}

func graphPathPreferredLocator(notePath, sourceLocator, fragment, blockID string) string {
	notePath = strings.TrimSpace(notePath)
	if notePath != "" && strings.TrimSpace(blockID) != "" {
		return notePath + "#^" + strings.TrimPrefix(strings.TrimSpace(blockID), "^")
	}
	if notePath != "" && strings.TrimSpace(fragment) != "" {
		return notePath + "#" + strings.TrimPrefix(strings.TrimSpace(fragment), "#")
	}
	return strings.TrimSpace(sourceLocator)
}

func firstNonEmptyGraphPath(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
