package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
)

const (
	graphEndpointSelectorChunkSize = 400
	graphEndpointGeneralBatchSize  = 200
)

func graphOntologyNodeSelectCols(prefix string) string {
	return fmt.Sprintf(`%snode_id, %snote_path, %snode_ref_json, %snode_kind, COALESCE(%stype_name, ''), COALESCE(%sparent_node_id, ''),
	COALESCE(%sparent_type_name, ''), COALESCE(%stitle, ''), %ssource_locator, %sfragment, %sblock_id, %sdisplay_label,
	%slocator_status, %sstart_byte, %send_byte, COALESCE(%sstructural_fingerprint, ''), %srelocation_fingerprint, COALESCE(%sschema_hash, ''), %supdated_at, %srecord_identity_json`,
		prefix, prefix, prefix, prefix, prefix, prefix,
		prefix, prefix, prefix, prefix, prefix, prefix,
		prefix, prefix, prefix, prefix, prefix, prefix, prefix, prefix)
}

var (
	graphOntologyNodeSelectColumns        = graphOntologyNodeSelectCols("")
	graphOntologyNodeAliasedSelectColumns = graphOntologyNodeSelectCols("n.")
)

func ontologyNodesByPathPrefixesQuery(ctx context.Context, q sqlQueryer, prefixes []string, limit int) ([]readmodel.NodeRow, error) {
	conditions, args := graphPrefixConditions("note_path", prefixes)
	if len(conditions) == 0 {
		return nil, nil
	}
	query := fmt.Sprintf(`SELECT %s FROM ontology_nodes WHERE %s ORDER BY note_path, node_kind, node_id`,
		graphOntologyNodeSelectColumns, strings.Join(conditions, " OR "))
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanOntologyNodeRows(rows)
}

type normalizedGraphEndpointSelector struct {
	path, nodeID, nodeBlockID, nodeLocRaw, nodeLocBlk string
	kind, locator                                     string
	fragment, fragBlockID, fragLocRaw, fragLocBlk     string
	structural, structBlk                             string
}

type graphEndpointNodeCandidate struct {
	rowID                                                              int64
	notePath, nodeID, nodeKind, locator, fragment, blockID, structural string
	refNodeID                                                          string
}

type pathEndpointSelectorMatcher struct {
	matchAll       bool
	hasSingle      bool
	singleSimple   normalizedGraphEndpointSelector
	simpleNodeIDs  map[string]struct{}
	simpleBlockIDs map[string]struct{}
	simpleLocators map[string]struct{}
	general        []normalizedGraphEndpointSelector
}

type graphEndpointNodeHit struct {
	rowID    int64
	notePath string
	nodeKind string
	nodeID   string
}

func normalizeGraphEndpointSelector(sel readmodel.GraphEndpointSelector) (normalizedGraphEndpointSelector, bool) {
	n := normalizedGraphEndpointSelector{
		path:       strings.TrimSpace(sel.Path),
		nodeID:     strings.TrimSpace(sel.NodeID),
		kind:       strings.TrimSpace(sel.Kind),
		locator:    strings.TrimSpace(sel.SourceLocator),
		fragment:   strings.TrimPrefix(strings.TrimSpace(sel.Fragment), "#"),
		structural: strings.TrimSpace(sel.Structural),
	}
	if n.path == "" && n.nodeID == "" && n.kind == "" && n.locator == "" && n.fragment == "" && n.structural == "" {
		return normalizedGraphEndpointSelector{}, false
	}
	if n.nodeID != "" {
		n.nodeBlockID = strings.TrimPrefix(n.nodeID, "^")
		if n.path != "" {
			n.nodeLocRaw = n.path + "#" + n.nodeID
			n.nodeLocBlk = n.path + "#^" + n.nodeBlockID
		}
	}
	if n.fragment != "" {
		n.fragBlockID = strings.TrimPrefix(n.fragment, "^")
		if n.path != "" {
			n.fragLocRaw = n.path + "#" + n.fragment
			n.fragLocBlk = n.path + "#^" + n.fragBlockID
		}
	}
	if n.structural != "" {
		n.structBlk = strings.TrimPrefix(n.structural, "^")
	}
	return n, true
}

func (s normalizedGraphEndpointSelector) matches(cand graphEndpointNodeCandidate) bool {
	if s.path != "" && cand.notePath != s.path {
		return false
	}
	if s.nodeID != "" &&
		cand.nodeID != s.nodeID && cand.blockID != s.nodeBlockID &&
		cand.fragment != s.nodeID && cand.fragment != s.nodeBlockID &&
		cand.refNodeID != s.nodeID &&
		(s.path == "" || (cand.locator != s.nodeLocRaw && cand.locator != s.nodeLocBlk)) {
		return false
	}
	if s.kind != "" && cand.nodeKind != s.kind {
		return false
	}
	if s.locator != "" && cand.locator != s.locator {
		return false
	}
	if s.fragment != "" &&
		cand.fragment != s.fragment && cand.blockID != s.fragBlockID &&
		(s.path == "" || (cand.locator != s.fragLocRaw && cand.locator != s.fragLocBlk)) {
		return false
	}
	if s.structural != "" &&
		cand.structural != s.structural && cand.fragment != s.structural && cand.blockID != s.structBlk {
		return false
	}
	return true
}

func (m *pathEndpointSelectorMatcher) add(sel normalizedGraphEndpointSelector) {
	if m.matchAll {
		return
	}
	hasExtra := sel.kind != "" || sel.locator != "" || sel.fragment != "" || sel.structural != ""
	if sel.nodeID == "" && !hasExtra {
		*m = pathEndpointSelectorMatcher{matchAll: true}
		return
	}
	if hasExtra {
		m.general = append(m.general, sel)
		return
	}
	if !m.hasSingle && m.simpleNodeIDs == nil {
		m.hasSingle = true
		m.singleSimple = sel
		return
	}
	if m.simpleNodeIDs == nil {
		m.simpleNodeIDs = make(map[string]struct{}, 4)
		m.simpleBlockIDs = make(map[string]struct{}, 4)
		m.simpleLocators = make(map[string]struct{}, 8)
		m.addSimple(m.singleSimple)
		m.hasSingle = false
	}
	m.addSimple(sel)
}

func (m *pathEndpointSelectorMatcher) addSimple(sel normalizedGraphEndpointSelector) {
	m.simpleNodeIDs[sel.nodeID] = struct{}{}
	m.simpleBlockIDs[sel.nodeBlockID] = struct{}{}
	m.simpleLocators[sel.nodeLocRaw] = struct{}{}
	m.simpleLocators[sel.nodeLocBlk] = struct{}{}
}

func (m *pathEndpointSelectorMatcher) matches(cand graphEndpointNodeCandidate) bool {
	if m.matchAll {
		return true
	}
	if m.hasSingle {
		if m.singleSimple.matches(cand) {
			return true
		}
	} else if m.simpleNodeIDs != nil {
		if _, ok := m.simpleNodeIDs[cand.nodeID]; ok {
			return true
		}
		if _, ok := m.simpleBlockIDs[cand.blockID]; ok {
			return true
		}
		if _, ok := m.simpleNodeIDs[cand.fragment]; ok {
			return true
		}
		if _, ok := m.simpleBlockIDs[cand.fragment]; ok {
			return true
		}
		if cand.refNodeID != "" {
			if _, ok := m.simpleNodeIDs[cand.refNodeID]; ok {
				return true
			}
		}
		if _, ok := m.simpleLocators[cand.locator]; ok {
			return true
		}
	}
	for _, sel := range m.general {
		if sel.matches(cand) {
			return true
		}
	}
	return false
}

func (s *Store) ontologyNodesByEndpointSelectors(ctx context.Context, selectors []readmodel.GraphEndpointSelector, limit int) ([]readmodel.NodeRow, error) {
	return ontologyNodesByEndpointSelectorsQuery(ctx, s.db, selectors, limit)
}

func ontologyNodesByEndpointSelectorsQuery(ctx context.Context, q sqlQueryer, selectors []readmodel.GraphEndpointSelector, limit int) ([]readmodel.NodeRow, error) {
	if len(selectors) == 0 {
		return nil, nil
	}
	byPath := make(map[string]*pathEndpointSelectorMatcher)
	paths := make([]string, 0)
	var unscoped []readmodel.GraphEndpointSelector
	for _, selector := range selectors {
		norm, ok := normalizeGraphEndpointSelector(selector)
		if !ok {
			continue
		}
		if norm.path == "" {
			unscoped = append(unscoped, selector)
			continue
		}
		matcher, exists := byPath[norm.path]
		if !exists {
			matcher = &pathEndpointSelectorMatcher{}
			byPath[norm.path] = matcher
			paths = append(paths, norm.path)
		}
		matcher.add(norm)
	}
	if len(paths) == 0 && len(unscoped) == 0 {
		return nil, nil
	}
	if db, ok := q.(*sql.DB); ok {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return nil, err
		}
		defer func() { _ = tx.Rollback() }()
		q = tx
	}
	if len(paths) == 0 {
		return ontologyNodesByEndpointSelectorsGeneralTx(ctx, q, unscoped, limit)
	}
	sort.Strings(paths)
	hits, err := scanMatchedGraphEndpointNodeHitsTx(ctx, q, paths, byPath)
	if err != nil {
		return nil, err
	}
	if len(unscoped) == 0 {
		if len(hits) == 0 {
			return nil, nil
		}
		if limit > 0 && len(hits) > limit {
			sort.Slice(hits, func(i, j int) bool {
				return compareGraphNodeOrder(hits[i].notePath, hits[i].nodeKind, hits[i].nodeID, hits[j].notePath, hits[j].nodeKind, hits[j].nodeID)
			})
			hits = hits[:limit]
		}
		out, err := loadOntologyNodesByRowIDsTx(ctx, q, hits)
		if err != nil {
			return nil, err
		}
		sortOntologyNodeRows(out)
		return out, nil
	}

	byNodeID := make(map[string]readmodel.NodeRow, len(hits)+len(unscoped))
	if len(hits) > 0 {
		pathNodes, err := loadOntologyNodesByRowIDsTx(ctx, q, hits)
		if err != nil {
			return nil, err
		}
		for _, node := range pathNodes {
			byNodeID[node.NodeID] = node
		}
	}
	unscopedNodes, err := ontologyNodesByEndpointSelectorsGeneralTx(ctx, q, unscoped, 0)
	if err != nil {
		return nil, err
	}
	for _, node := range unscopedNodes {
		byNodeID[node.NodeID] = node
	}
	return collectSortedOntologyNodes(byNodeID, limit), nil
}

func graphEndpointNodeScanSQL(paths []string) (string, []any) {
	values := strings.TrimSuffix(strings.Repeat("(?),", len(paths)), ",")
	args := make([]any, len(paths))
	for i, path := range paths {
		args[i] = path
	}
	query := fmt.Sprintf(`
		WITH requested(note_path) AS MATERIALIZED (VALUES %s)
		SELECT n.id, n.note_path, n.node_id, n.node_kind, n.source_locator, n.fragment, n.block_id,
			COALESCE(n.structural_fingerprint, ''), %s
		FROM requested r
		CROSS JOIN ontology_nodes n ON n.note_path = r.note_path
	`, values, graphNodeRefNodeIDExprSQL("n.node_ref_json"))
	return query, args
}

func graphEndpointNodeLoadSQL(rowIDs []int64) (string, []any) {
	values := strings.TrimSuffix(strings.Repeat("(?),", len(rowIDs)), ",")
	args := make([]any, len(rowIDs))
	for i, id := range rowIDs {
		args[i] = id
	}
	query := fmt.Sprintf(`
		WITH requested(id) AS MATERIALIZED (VALUES %s)
		SELECT %s
		FROM requested r
		CROSS JOIN ontology_nodes n ON n.id = r.id
	`, values, graphOntologyNodeAliasedSelectColumns)
	return query, args
}

func scanMatchedGraphEndpointNodeHitsTx(ctx context.Context, q sqlQueryer, paths []string, byPath map[string]*pathEndpointSelectorMatcher) ([]graphEndpointNodeHit, error) {
	hits := make([]graphEndpointNodeHit, 0, len(paths))
	for batch := range slices.Chunk(paths, graphEndpointSelectorChunkSize) {
		query, args := graphEndpointNodeScanSQL(batch)
		rows, err := q.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var cand graphEndpointNodeCandidate
			if err := rows.Scan(&cand.rowID, &cand.notePath, &cand.nodeID, &cand.nodeKind, &cand.locator, &cand.fragment, &cand.blockID, &cand.structural, &cand.refNodeID); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if matcher := byPath[cand.notePath]; matcher != nil && matcher.matches(cand) {
				hits = append(hits, graphEndpointNodeHit{rowID: cand.rowID, notePath: cand.notePath, nodeKind: cand.nodeKind, nodeID: cand.nodeID})
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return hits, nil
}

func loadOntologyNodesByRowIDsTx(ctx context.Context, q sqlQueryer, hits []graphEndpointNodeHit) ([]readmodel.NodeRow, error) {
	out := make([]readmodel.NodeRow, 0, len(hits))
	rowIDs := make([]int64, 0, min(len(hits), graphEndpointSelectorChunkSize))
	for batch := range slices.Chunk(hits, graphEndpointSelectorChunkSize) {
		rowIDs = rowIDs[:0]
		for _, hit := range batch {
			rowIDs = append(rowIDs, hit.rowID)
		}
		query, args := graphEndpointNodeLoadSQL(rowIDs)
		rows, err := q.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		batchRows, err := scanOntologyNodeRows(rows)
		_ = rows.Close()
		if err != nil {
			return nil, err
		}
		out = append(out, batchRows...)
	}
	return out, nil
}

func ontologyNodesByEndpointSelectorsGeneralTx(ctx context.Context, q sqlQueryer, selectors []readmodel.GraphEndpointSelector, limit int) ([]readmodel.NodeRow, error) {
	if len(selectors) <= graphEndpointGeneralBatchSize {
		return queryOntologyNodesByEndpointSelectorsGeneralTx(ctx, q, selectors, limit)
	}
	byNodeID := make(map[string]readmodel.NodeRow)
	for batch := range slices.Chunk(selectors, graphEndpointGeneralBatchSize) {
		rows, err := queryOntologyNodesByEndpointSelectorsGeneralTx(ctx, q, batch, 0)
		if err != nil {
			return nil, err
		}
		for _, node := range rows {
			byNodeID[node.NodeID] = node
		}
	}
	return collectSortedOntologyNodes(byNodeID, limit), nil
}

func queryOntologyNodesByEndpointSelectorsGeneralTx(ctx context.Context, q sqlQueryer, selectors []readmodel.GraphEndpointSelector, limit int) ([]readmodel.NodeRow, error) {
	conditions := make([]string, 0, len(selectors))
	args := make([]any, 0, len(selectors)*4)
	for _, selector := range selectors {
		condition, conditionArgs := graphEndpointSelectorNodeCondition("", selector)
		if condition == "" {
			continue
		}
		conditions = append(conditions, "("+condition+")")
		args = append(args, conditionArgs...)
	}
	if len(conditions) == 0 {
		return nil, nil
	}
	query := fmt.Sprintf(`SELECT %s FROM ontology_nodes WHERE %s ORDER BY note_path, node_kind, node_id`,
		graphOntologyNodeSelectColumns, strings.Join(conditions, " OR "))
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanOntologyNodeRows(rows)
}

func scanOntologyNodeRows(rows *sql.Rows) ([]readmodel.NodeRow, error) {
	var out []readmodel.NodeRow
	for rows.Next() {
		var node readmodel.NodeRow
		if err := scanOntologyNode(rows, &node); err != nil {
			return nil, err
		}
		out = append(out, node)
	}
	return out, rows.Err()
}

func collectSortedOntologyNodes(byNodeID map[string]readmodel.NodeRow, limit int) []readmodel.NodeRow {
	if len(byNodeID) == 0 {
		return nil
	}
	out := make([]readmodel.NodeRow, 0, len(byNodeID))
	for _, node := range byNodeID {
		out = append(out, node)
	}
	sortOntologyNodeRows(out)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func sortOntologyNodeRows(rows []readmodel.NodeRow) {
	sort.Slice(rows, func(i, j int) bool {
		return compareGraphNodeOrder(rows[i].NotePath, rows[i].NodeKind, rows[i].NodeID, rows[j].NotePath, rows[j].NodeKind, rows[j].NodeID)
	})
}

func compareGraphNodeOrder(pathA, kindA, idA, pathB, kindB, idB string) bool {
	if pathA != pathB {
		return pathA < pathB
	}
	if kindA != kindB {
		return kindA < kindB
	}
	return idA < idB
}
