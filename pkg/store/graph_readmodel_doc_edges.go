package store

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

func graphDocEdgesForPrefixReadmodelQuery(ctx context.Context, q sqlQueryer, prefix string, limit int, includeCode, includeCodeEdges bool) ([]GraphDocEdge, error) {
	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	if prefix == "" {
		return nil, nil
	}
	like := prefix + "/%"
	where := "(src_path = ? OR dst_path = ? OR src_path LIKE ? OR dst_path LIKE ?)"
	args := []any{prefix, prefix, like, like}
	return graphDocEdgesReadmodelQueryOn(ctx, q, where, args, limit, includeCode, includeCodeEdges)
}

func graphDocEdgesForPathsReadmodelQuery(ctx context.Context, q sqlQueryer, paths []string, limit int, includeCode, includeCodeEdges bool) ([]GraphDocEdge, error) {
	paths = normalizeNonEmptyStrings(paths)
	if len(paths) == 0 {
		return nil, nil
	}
	var out []GraphDocEdge
	seen := map[GraphDocEdge]bool{}
	// Each path binds up to three times per batch (src arm, dst arm, dedupe guard).
	// An edge whose endpoints fall in two batches matches both with the same
	// grouped weight, so keep one copy, then restore section order and limit.
	for batch := range slices.Chunk(paths, sqliteValuesBatchMaxParams/3) {
		rows, err := graphDocEdgesForPathBatchReadmodelQuery(ctx, q, batch, limit, includeCode, includeCodeEdges)
		if err != nil {
			return nil, err
		}
		for _, edge := range rows {
			if !seen[edge] {
				seen[edge] = true
				out = append(out, edge)
			}
		}
	}
	// Sections run note->note, note->code, code->note, then code->code.
	section := func(edge GraphDocEdge) int {
		rank := 0
		if edge.SourceKind == "code" {
			rank += 2
		}
		if edge.TargetKind == "code" {
			rank++
		}
		return rank
	}
	slices.SortStableFunc(out, func(a, b GraphDocEdge) int {
		return cmp.Or(cmp.Compare(section(a), section(b)), compareGraphDocEdgeKeys(a, b))
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

type graphDocEdgeCollector struct {
	limit int
	edges []GraphDocEdge
}

func newGraphDocEdgeCollector(limit int) *graphDocEdgeCollector {
	return &graphDocEdgeCollector{limit: limit, edges: make([]GraphDocEdge, 0)}
}

func (c *graphDocEdgeCollector) remaining() int {
	if c.limit <= 0 {
		return 1
	}
	return c.limit - len(c.edges)
}

func (c *graphDocEdgeCollector) appendRows(rows *sql.Rows) error {
	defer rows.Close()
	for rows.Next() {
		var edge GraphDocEdge
		if err := rows.Scan(&edge.SrcPath, &edge.DstPath, &edge.Kind, &edge.Weight, &edge.Confidence, &edge.ConfidenceScore, &edge.SourceKind, &edge.TargetKind); err != nil {
			return err
		}
		if edge.Weight <= 0 {
			edge.Weight = 1
		}
		c.edges = append(c.edges, edge)
		if c.limit > 0 && len(c.edges) >= c.limit {
			return nil
		}
	}
	return rows.Err()
}

func (c *graphDocEdgeCollector) withLimit(query string, args []any) (string, []any) {
	if c.limit <= 0 {
		return query, args
	}
	return query + "\n\t\t\t\tLIMIT ?", append(args, c.remaining())
}

// graphDocEdgesForPathBatchReadmodelQuery splits OR predicates across endpoints
// into index-seeking UNION ALL arms so local graph queries never scan full edge
// tables. CROSS JOIN fixes the join order from requested paths through the
// endpoint indexes, and unary + on src_type keeps the inbound coderef arm on
// idx_doc_links_dst_path.
func graphDocEdgesForPathBatchReadmodelQuery(ctx context.Context, q sqlQueryer, batch []string, limit int, includeCode, includeCodeEdges bool) ([]GraphDocEdge, error) {
	collector := newGraphDocEdgeCollector(limit)

	holders := sqlPlaceholderList(len(batch))
	batchArgs := sliceAny(batch)

	if collector.remaining() > 0 {
		args := slices.Concat(batchArgs, batchArgs, batchArgs)
		query, args := collector.withLimit(fmt.Sprintf(`
			SELECT src_path, dst_path, kind, COUNT(*) AS weight,
					COALESCE(NULLIF(MAX(confidence), ''), 'extracted') AS confidence,
					COALESCE(NULLIF(MAX(confidence_score), 0), 1.0) AS confidence_score,
					'note' AS source_kind, 'note' AS target_kind
			FROM (
				SELECT src_path, dst_path, kind, confidence, confidence_score
				FROM graph_doc_edges
				WHERE src_path IN (%s) AND (kind = 'wikilink' OR kind = 'mdlink' OR kind GLOB 'note_link:*')
				UNION ALL
				SELECT src_path, dst_path, kind, confidence, confidence_score
				FROM graph_doc_edges
				WHERE dst_path IN (%s) AND src_path NOT IN (%s) AND (kind = 'wikilink' OR kind = 'mdlink' OR kind GLOB 'note_link:*')
			)
			GROUP BY src_path, dst_path, kind
			ORDER BY src_path, dst_path, kind
		`, holders, holders, holders), args)
		rows, err := q.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		if err := collector.appendRows(rows); err != nil {
			return nil, err
		}
	}
	if includeCode && collector.remaining() > 0 {
		args := slices.Concat(batchArgs, batchArgs, batchArgs)
		query, args := collector.withLimit(fmt.Sprintf(`
			SELECT src_path, dst_path, 'mentions' AS kind, COUNT(*) AS weight,
					'extracted' AS confidence, 1.0 AS confidence_score,
					'note' AS source_kind, 'code' AS target_kind
			FROM (
				SELECT d.path AS src_path, a.path AS dst_path
				FROM intel_doc_sections d
				CROSS JOIN intel_edges e ON e.src_type = 'doc_section' AND e.src_row_id = d.id AND e.dst_type = 'anchor' AND e.kind = 'mentions'
				CROSS JOIN intel_code_anchors a ON a.id = e.dst_row_id
				WHERE d.path IN (%s)
				UNION ALL
				SELECT d.path AS src_path, a.path AS dst_path
				FROM intel_code_anchors a
				CROSS JOIN intel_edges e ON e.dst_type = 'anchor' AND e.dst_row_id = a.id AND e.src_type = 'doc_section' AND e.kind = 'mentions'
				CROSS JOIN intel_doc_sections d ON d.id = e.src_row_id
				WHERE a.path IN (%s) AND d.path NOT IN (%s)
			)
			GROUP BY src_path, dst_path
			ORDER BY src_path, dst_path
		`, holders, holders, holders), args)
		rows, err := q.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		if err := collector.appendRows(rows); err != nil {
			return nil, err
		}
	}
	if includeCode && collector.remaining() > 0 {
		args := slices.Concat(batchArgs, batchArgs, batchArgs)
		query, args := collector.withLimit(fmt.Sprintf(`
			SELECT src_path, dst_path, 'coderef' AS kind, COUNT(*) AS weight,
					'extracted' AS confidence, 1.0 AS confidence_score,
					'code' AS source_kind, 'note' AS target_kind
			FROM (
				SELECT l.src_path, l.dst_path
				FROM doc_links l
				WHERE l.src_type = 'code' AND l.dst_kind = 'note' AND l.src_path IN (%s)
				UNION ALL
				SELECT l.src_path, l.dst_path
				FROM doc_links l
				WHERE +l.src_type = 'code' AND l.dst_kind = 'note' AND l.dst_path IN (%s) AND l.src_path NOT IN (%s)
			)
			GROUP BY src_path, dst_path
			ORDER BY src_path, dst_path
		`, holders, holders, holders), args)
		rows, err := q.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		if err := collector.appendRows(rows); err != nil {
			return nil, err
		}
	}
	if includeCode && includeCodeEdges && collector.remaining() > 0 {
		args := slices.Concat(batchArgs, batchArgs, batchArgs)
		query, args := collector.withLimit(fmt.Sprintf(`
			SELECT src_path, dst_path, kind, COUNT(*) AS weight,
					'extracted' AS confidence, 1.0 AS confidence_score,
					'code' AS source_kind, 'code' AS target_kind
			FROM (
				SELECT src.path AS src_path, dst.path AS dst_path, e.kind
				FROM intel_code_anchors src
				CROSS JOIN intel_edges e ON e.src_type = 'anchor' AND e.src_row_id = src.id AND e.dst_type = 'anchor' AND e.kind NOT IN ('defines', 'mentions')
				CROSS JOIN intel_code_anchors dst ON dst.id = e.dst_row_id
				WHERE src.path IN (%s)
				UNION ALL
				SELECT src.path AS src_path, dst.path AS dst_path, e.kind
				FROM intel_code_anchors dst
				CROSS JOIN intel_edges e ON e.dst_type = 'anchor' AND e.dst_row_id = dst.id AND e.src_type = 'anchor' AND e.kind NOT IN ('defines', 'mentions')
				CROSS JOIN intel_code_anchors src ON src.id = e.src_row_id
				WHERE dst.path IN (%s) AND src.path NOT IN (%s)
			)
			GROUP BY src_path, dst_path, kind
			ORDER BY src_path, dst_path, kind
		`, holders, holders, holders), args)
		rows, err := q.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		if err := collector.appendRows(rows); err != nil {
			return nil, err
		}
	}
	return collector.edges, nil
}

func allGraphDocEdgesReadmodelQuery(ctx context.Context, q sqlQueryer, limit int, includeCode, includeCodeEdges bool) ([]GraphDocEdge, error) {
	return graphDocEdgesReadmodelQueryOn(ctx, q, "", nil, limit, includeCode, includeCodeEdges)
}

func graphDocEdgesReadmodelQueryOn(ctx context.Context, q sqlQueryer, filter string, filterArgs []any, limit int, includeCode, includeCodeEdges bool) ([]GraphDocEdge, error) {
	// Docs: [[ontology-indexed-read-model-contract#^spec-0040-table-ownership-docedges]]
	// defines these rows as fallback doc/code graph evidence, not typed ontology edges.
	collector := newGraphDocEdgeCollector(limit)
	queryFilter := func(alias string) string {
		if strings.TrimSpace(filter) == "" {
			return ""
		}
		if alias == "" {
			return " AND " + filter
		}
		replacer := strings.NewReplacer("src_path", alias+".src_path", "dst_path", alias+".dst_path")
		return " AND " + replacer.Replace(filter)
	}
	if collector.remaining() > 0 {
		args := append([]any{}, filterArgs...)
		query, args := collector.withLimit(`
			SELECT src_path, dst_path, kind, COUNT(*) AS weight,
					COALESCE(NULLIF(MAX(confidence), ''), 'extracted') AS confidence,
					COALESCE(NULLIF(MAX(confidence_score), 0), 1.0) AS confidence_score,
					'note' AS source_kind, 'note' AS target_kind
			FROM graph_doc_edges
				WHERE (kind = 'wikilink' OR kind = 'mdlink' OR kind GLOB 'note_link:*')`+queryFilter("")+`
				GROUP BY src_path, dst_path, kind
				ORDER BY src_path, dst_path, kind
			`, args)
		rows, err := q.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		if err := collector.appendRows(rows); err != nil {
			return nil, err
		}
	}
	if includeCode && collector.remaining() > 0 {
		args := append([]any{}, filterArgs...)
		query, args := collector.withLimit(`
			SELECT d.path AS src_path, a.path AS dst_path, 'mentions' AS kind, COUNT(*) AS weight,
					'extracted' AS confidence, 1.0 AS confidence_score,
					'note' AS source_kind, 'code' AS target_kind
				FROM intel_edges e
			JOIN intel_doc_sections d ON e.src_type = 'doc_section' AND d.id = e.src_row_id
			JOIN intel_code_anchors a ON e.dst_type = 'anchor' AND a.id = e.dst_row_id
				WHERE e.kind = 'mentions'`+strings.NewReplacer("src_path", "d.path", "dst_path", "a.path").Replace(queryFilter(""))+`
				GROUP BY d.path, a.path
				ORDER BY d.path, a.path
			`, args)
		rows, err := q.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		if err := collector.appendRows(rows); err != nil {
			return nil, err
		}
	}
	if includeCode && collector.remaining() > 0 {
		args := append([]any{}, filterArgs...)
		query, args := collector.withLimit(`
			SELECT l.src_path, l.dst_path, 'coderef' AS kind, COUNT(*) AS weight,
					'extracted' AS confidence, 1.0 AS confidence_score,
					'code' AS source_kind, 'note' AS target_kind
				FROM doc_links l
				WHERE l.src_type = 'code' AND l.dst_kind = 'note'`+queryFilter("l")+`
				GROUP BY l.src_path, l.dst_path
				ORDER BY l.src_path, l.dst_path
			`, args)
		rows, err := q.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		if err := collector.appendRows(rows); err != nil {
			return nil, err
		}
	}
	if includeCode && includeCodeEdges && collector.remaining() > 0 {
		args := append([]any{}, filterArgs...)
		query, args := collector.withLimit(`
			SELECT src.path AS src_path, dst.path AS dst_path, e.kind, COUNT(*) AS weight,
					'extracted' AS confidence, 1.0 AS confidence_score,
					'code' AS source_kind, 'code' AS target_kind
				FROM intel_edges e
			JOIN intel_code_anchors src ON e.src_type = 'anchor' AND src.id = e.src_row_id
			JOIN intel_code_anchors dst ON e.dst_type = 'anchor' AND dst.id = e.dst_row_id
				WHERE e.kind NOT IN ('defines', 'mentions')`+strings.NewReplacer("src_path", "src.path", "dst_path", "dst.path").Replace(queryFilter(""))+`
				GROUP BY src.path, dst.path, e.kind
				ORDER BY src.path, dst.path, e.kind
			`, args)
		rows, err := q.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		if err := collector.appendRows(rows); err != nil {
			return nil, err
		}
	}
	return collector.edges, nil
}
