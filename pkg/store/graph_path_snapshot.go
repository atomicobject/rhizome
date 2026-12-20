package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
)

// GraphPathSnapshot pins a single read-only SQLite transaction across endpoint
// resolution, limit checks, and lazy hop expansions so concurrent indexing
// writes cannot produce a torn or asymmetric graph view.
type GraphPathSnapshot struct {
	*Store
	tx *sql.Tx
}

// BeginGraphPathSnapshot opens a read-only transaction for consistent graph
// path reads. Callers must Close the returned snapshot.
func (s *Store) BeginGraphPathSnapshot(ctx context.Context) (*GraphPathSnapshot, error) {
	if s == nil || s.db == nil {
		return nil, sql.ErrConnDone
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	return &GraphPathSnapshot{Store: s, tx: tx}, nil
}

// Close releases the read-only snapshot transaction.
func (snap *GraphPathSnapshot) Close() error {
	if snap == nil || snap.tx == nil {
		return nil
	}
	tx := snap.tx
	snap.tx = nil
	err := tx.Rollback()
	if errors.Is(err, sql.ErrTxDone) {
		return nil
	}
	return err
}

func (snap *GraphPathSnapshot) GraphOntologyNodes(ctx context.Context, query readmodel.GraphNodeQuery) ([]readmodel.GraphNodeRow, error) {
	if snap == nil || snap.tx == nil {
		return nil, sql.ErrTxDone
	}
	return graphOntologyNodesQuery(ctx, snap.tx, query)
}

func (snap *GraphPathSnapshot) GraphOntologyEdges(ctx context.Context, query readmodel.GraphEdgeQuery) ([]readmodel.GraphTypedEdgeRow, error) {
	if snap == nil || snap.tx == nil {
		return nil, sql.ErrTxDone
	}
	return graphOntologyEdgesQuery(ctx, snap.tx, query)
}

func (snap *GraphPathSnapshot) GraphDocEdges(ctx context.Context, query readmodel.GraphDocEdgeQuery) ([]readmodel.GraphDocEdgeRow, error) {
	if snap == nil || snap.tx == nil {
		return nil, sql.ErrTxDone
	}
	return graphDocEdgesQuery(ctx, snap.tx, query)
}

func (snap *GraphPathSnapshot) GraphIndexedPaths(ctx context.Context, includeCode bool) ([]readmodel.GraphPathRow, error) {
	if snap == nil || snap.tx == nil {
		return nil, sql.ErrTxDone
	}
	return graphIndexedPathsQuery(ctx, snap.tx, includeCode)
}

// WithinGraphLimits reports whether sound table-row upper bounds guarantee that
// the full GraphFacts graph fits inside nodeLimit and edgeLimit without
// truncation. It also pins the WAL read snapshot on the first query.
func (snap *GraphPathSnapshot) WithinGraphLimits(ctx context.Context, nodeLimit, edgeLimit int) (bool, error) {
	if snap == nil || snap.tx == nil {
		return false, sql.ErrTxDone
	}
	if nodeLimit <= 0 && edgeLimit <= 0 {
		return true, nil
	}
	var nOntologyNodes, nOntologyEdges, nDocEdges, nDocLinks, nIntelMentions, nDocSections, nCodeAnchors, nFiles int64
	err := snap.tx.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM ontology_nodes),
			(SELECT COUNT(*) FROM ontology_edges),
			(SELECT COUNT(*) FROM graph_doc_edges),
			(SELECT COUNT(*) FROM doc_links),
			(SELECT COUNT(*) FROM intel_edges WHERE kind = 'mentions'),
			(SELECT COUNT(*) FROM intel_doc_sections),
			(SELECT COUNT(*) FROM intel_code_anchors),
			(SELECT COUNT(*) FROM files)
	`).Scan(&nOntologyNodes, &nOntologyEdges, &nDocEdges, &nDocLinks, &nIntelMentions, &nDocSections, &nCodeAnchors, &nFiles)
	if err != nil {
		return false, err
	}
	maxEdges := nOntologyEdges + nOntologyNodes + nDocEdges + nDocLinks + nIntelMentions
	maxNodes := nDocSections + nFiles + nCodeAnchors + 2*(nOntologyNodes+nOntologyEdges+nDocEdges+nDocLinks)
	if nodeLimit > 0 && maxNodes > int64(nodeLimit) {
		return false, nil
	}
	if edgeLimit > 0 && maxEdges > int64(edgeLimit) {
		return false, nil
	}
	return true, nil
}

// HasAnyGraphPathEdge reports whether any non-self-loop edge eligible for
// graph_path exists in the pinned snapshot.
func (snap *GraphPathSnapshot) HasAnyGraphPathEdge(ctx context.Context) (bool, error) {
	if snap == nil || snap.tx == nil {
		return false, sql.ErrTxDone
	}
	checks := []string{
		`SELECT 1 FROM ontology_edges WHERE TRIM(src_path) != '' AND TRIM(dst_path) != '' AND TRIM(src_path) != TRIM(dst_path) LIMIT 1`,
		`SELECT 1 FROM graph_doc_edges WHERE (kind = 'wikilink' OR kind = 'mdlink' OR kind GLOB 'note_link:*') AND TRIM(src_path) != '' AND TRIM(dst_path) != '' AND TRIM(src_path) != TRIM(dst_path) LIMIT 1`,
		`SELECT 1 FROM doc_links WHERE src_type = 'code' AND dst_kind = 'note' AND TRIM(src_path) != '' AND TRIM(dst_path) != '' LIMIT 1`,
		`SELECT 1 FROM intel_edges e JOIN intel_doc_sections d ON e.src_type = 'doc_section' AND d.id = e.src_row_id JOIN intel_code_anchors a ON e.dst_type = 'anchor' AND a.id = e.dst_row_id WHERE e.kind = 'mentions' AND TRIM(d.path) != '' AND TRIM(a.path) != '' LIMIT 1`,
		`SELECT 1 FROM ontology_nodes WHERE node_kind = 'EMBEDDED' AND TRIM(note_path) != '' AND TRIM(node_id) != '' LIMIT 1`,
	}
	for _, q := range checks {
		var one int
		err := snap.tx.QueryRowContext(ctx, q).Scan(&one)
		if err == nil {
			return true, nil
		}
		if err != sql.ErrNoRows {
			return false, err
		}
	}
	return false, nil
}

// OntologyNodeNotePathsByIDs resolves owning note paths for a batch of node IDs
// within the pinned snapshot.
func (snap *GraphPathSnapshot) OntologyNodeNotePathsByIDs(ctx context.Context, nodeIDs []string) (map[string]string, error) {
	if snap == nil || snap.tx == nil {
		return nil, sql.ErrTxDone
	}
	out := make(map[string]string, len(nodeIDs))
	err := queryInBatches(ctx, snap.tx, nodeIDs, sqliteValuesBatchMaxParams, func(holders string, batch []any) (string, []any) {
		return `SELECT node_id, note_path FROM ontology_nodes WHERE node_id IN (` + holders + `)`, batch
	}, func(rows *sql.Rows) error {
		var id, notePath string
		if err := rows.Scan(&id, &notePath); err != nil {
			return err
		}
		out[id] = notePath
		return nil
	})
	return out, err
}

type graphAliasNode struct {
	id            string
	isNote        bool
	notePath      string
	path          string
	sourceLocator string
}

// GraphPathEndpointAliases builds the exact authored alias list and canonical
// endpoint map produced by PathInputsFromFacts(fullGraphFacts), without loading
// or sorting graph edges. If section-targeted ontology edges may participate,
// needsFallback is returned as true so the caller uses the full GraphFacts path.
func (snap *GraphPathSnapshot) GraphPathEndpointAliases(ctx context.Context) ([]string, map[string]string, bool, error) {
	if snap == nil || snap.tx == nil {
		return nil, nil, false, sql.ErrTxDone
	}
	nodes := make(map[string]graphAliasNode, 1024)
	addNode := func(n graphAliasNode) {
		if n.id == "" {
			return
		}
		if existing, ok := nodes[n.id]; ok {
			if existing.sourceLocator == "" {
				existing.sourceLocator = n.sourceLocator
			}
			nodes[n.id] = existing
			return
		}
		nodes[n.id] = n
	}

	indexedPaths, err := graphIndexedPathsQuery(ctx, snap.tx, true)
	if err != nil {
		return nil, nil, false, err
	}
	for _, row := range indexedPaths {
		p := strings.TrimSpace(row.Path)
		if p == "" {
			continue
		}
		if row.Kind == "code" {
			addNode(graphAliasNode{id: "code:" + p, path: p, sourceLocator: p})
		} else {
			addNode(graphAliasNode{id: "note:" + p, isNote: true, notePath: p, path: p, sourceLocator: p})
		}
	}

	sectionIDsByPath := map[string]map[string]struct{}{}
	ontRows, err := snap.tx.QueryContext(ctx, `
		SELECT node_id, note_path, node_kind, COALESCE(source_locator, ''), COALESCE(fragment, ''), COALESCE(block_id, ''),
			CASE WHEN node_kind = 'SECTION' THEN COALESCE(node_ref_json, '') ELSE '' END
		FROM ontology_nodes
		ORDER BY note_path, node_kind, node_id
	`)
	if err != nil {
		return nil, nil, false, err
	}
	for ontRows.Next() {
		var nodeID, notePath, nodeKind, sourceLocator, fragment, blockID, refJSON string
		if err := ontRows.Scan(&nodeID, &notePath, &nodeKind, &sourceLocator, &fragment, &blockID, &refJSON); err != nil {
			ontRows.Close()
			return nil, nil, false, err
		}
		if strings.TrimSpace(notePath) == "" {
			continue
		}
		switch nodeKind {
		case "NOTE":
			addNode(graphAliasNode{
				id:            "note:" + strings.TrimSpace(notePath),
				isNote:        true,
				notePath:      notePath,
				path:          notePath,
				sourceLocator: firstNonEmptyGraphPath(sourceLocator, notePath),
			})
		case "EMBEDDED":
			addNode(graphAliasNode{id: "note:" + strings.TrimSpace(notePath), isNote: true, notePath: notePath, path: notePath, sourceLocator: notePath})
			if id := strings.TrimSpace(nodeID); id != "" {
				loc := graphPathPreferredLocator(notePath, sourceLocator, fragment, blockID)
				addNode(graphAliasNode{
					id:            "embedded:" + id,
					notePath:      notePath,
					path:          firstNonEmptyGraphPath(loc, sourceLocator, notePath),
					sourceLocator: loc,
				})
			}
		case "SECTION":
			addNode(graphAliasNode{id: "note:" + strings.TrimSpace(notePath), isNote: true, notePath: notePath, path: notePath, sourceLocator: notePath})
			ids := sectionIDsByPath[notePath]
			if ids == nil {
				ids = map[string]struct{}{}
				sectionIDsByPath[notePath] = ids
			}
			addSectionNodeIdentities(ids, nodeID, blockID, fragment, refJSON)
		default:
			addNode(graphAliasNode{id: "note:" + strings.TrimSpace(notePath), isNote: true, notePath: notePath, path: notePath, sourceLocator: notePath})
		}
	}
	if err := ontRows.Err(); err != nil {
		ontRows.Close()
		return nil, nil, false, err
	}
	ontRows.Close()

	if len(sectionIDsByPath) > 0 {
		hasSecEdge, err := snap.hasAnySectionTargetedEdge(ctx, sectionIDsByPath)
		if err != nil {
			return nil, nil, false, err
		}
		if hasSecEdge {
			return nil, nil, true, nil
		}
	}

	edgePathRows, err := snap.tx.QueryContext(ctx, `
		SELECT DISTINCT src_path FROM ontology_edges WHERE TRIM(src_path) != '' AND TRIM(dst_path) != '' AND TRIM(src_path) != TRIM(dst_path)
		UNION
		SELECT DISTINCT dst_path FROM ontology_edges WHERE TRIM(src_path) != '' AND TRIM(dst_path) != '' AND TRIM(src_path) != TRIM(dst_path)
	`)
	if err != nil {
		return nil, nil, false, err
	}
	for edgePathRows.Next() {
		var p string
		if err := edgePathRows.Scan(&p); err != nil {
			edgePathRows.Close()
			return nil, nil, false, err
		}
		trimmed := strings.TrimSpace(p)
		if trimmed != "" {
			addNode(graphAliasNode{id: "note:" + trimmed, isNote: true, notePath: p, path: p, sourceLocator: p})
		}
	}
	if err := edgePathRows.Err(); err != nil {
		edgePathRows.Close()
		return nil, nil, false, err
	}
	edgePathRows.Close()

	ordered := make([]graphAliasNode, 0, len(nodes))
	for _, n := range nodes {
		ordered = append(ordered, n)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].id < ordered[j].id })

	pathSet := make(map[string]struct{}, len(ordered)*2)
	canonical := make(map[string]string, len(ordered)*3)
	addAlias := func(alias, endpoint string) {
		alias = strings.TrimSpace(alias)
		if alias != "" {
			pathSet[alias] = struct{}{}
			canonical[alias] = strings.TrimSpace(endpoint)
		}
	}
	for _, n := range ordered {
		if !n.isNote {
			addAlias(n.id, n.id)
		}
		addAlias(n.notePath, n.id)
		addAlias(n.path, n.id)
		addAlias(n.sourceLocator, n.id)
	}
	// If an authored alias shadowed any node's canonical ID (e.g. a literal note
	// named "code:pkg/a.md" or "note:a.md"), fall back so edge-level canonical
	// overrides in PathInputsFromFacts match exactly.
	for _, n := range ordered {
		if mapped, ok := canonical[n.id]; ok && mapped != n.id {
			return nil, nil, true, nil
		}
	}

	allPaths := make([]string, 0, len(pathSet))
	for p := range pathSet {
		allPaths = append(allPaths, p)
	}
	sort.Strings(allPaths)
	return allPaths, canonical, false, nil
}

func (snap *GraphPathSnapshot) hasAnySectionTargetedEdge(ctx context.Context, sectionIDsByPath map[string]map[string]struct{}) (bool, error) {
	paths := make([]string, 0, len(sectionIDsByPath))
	for p := range sectionIDsByPath {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for batch := range slices.Chunk(paths, sqliteValuesBatchMaxParams/2) {
		holders := sqlPlaceholderList(len(batch))
		args := slices.Concat(sliceAny(batch), sliceAny(batch))
		rows, err := snap.tx.QueryContext(ctx, fmt.Sprintf(`
			SELECT src_path, src_node_id FROM ontology_edges WHERE src_path IN (%s) AND src_node_id != ''
			UNION ALL
			SELECT dst_path, dst_node_id FROM ontology_edges WHERE dst_path IN (%s) AND dst_node_id != ''
		`, holders, holders), args...)
		if err != nil {
			return false, err
		}
		matched := false
		for rows.Next() {
			var p, refID string
			if err := rows.Scan(&p, &refID); err != nil {
				rows.Close()
				return false, err
			}
			if matchesSectionNodeIdentity(sectionIDsByPath[p], refID) {
				matched = true
				break
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return false, err
		}
		if matched {
			return true, nil
		}
	}
	return false, nil
}
