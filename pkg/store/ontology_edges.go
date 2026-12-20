package store

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

func (s *Store) OntologyEdgesForPath(ctx context.Context, path string, includeAmbient bool, relationFilter string, limit int) ([]OntologyEdgeRow, error) {
	return s.OntologyEdgesForPaths(ctx, []string{path}, includeAmbient, relationFilter, limit)
}

func (s *Store) AllOntologyEdges(ctx context.Context, includeAmbient bool, limit int) ([]OntologyEdgeRow, error) {
	return allOntologyEdgesQuery(ctx, s.db, includeAmbient, limit)
}

func allOntologyEdgesQuery(ctx context.Context, q sqlQueryer, includeAmbient bool, limit int) ([]OntologyEdgeRow, error) {
	conditions := []string{"1 = 1"}
	if !includeAmbient {
		conditions = append(conditions, "structural = 1")
	}
	query := fmt.Sprintf(`
		SELECT src_path, COALESCE(src_node_id, ''), relation_name, dst_path, COALESCE(dst_node_id, ''), dst_type, provenance, structural, schema_hash, updated_at, occurrences_json
		FROM ontology_edges
		WHERE %s
		ORDER BY structural DESC, src_path, relation_name, dst_path, src_node_id, dst_node_id
	`, strings.Join(conditions, " AND "))
	args := []any{}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]OntologyEdgeRow, 0)
	for rows.Next() {
		var row OntologyEdgeRow
		var structural int
		if err := rows.Scan(&row.SrcPath, &row.SrcNodeID, &row.RelationName, &row.DstPath, &row.DstNodeID, &row.DstType, &row.Provenance, &structural, &row.SchemaHash, &row.UpdatedAt, &row.OccurrencesJSON); err != nil {
			return nil, err
		}
		row.Structural = structural != 0
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) OntologyEdgesForPaths(ctx context.Context, paths []string, includeAmbient bool, relationFilter string, limit int) ([]OntologyEdgeRow, error) {
	return ontologyEdgesForPathsQuery(ctx, s.db, paths, includeAmbient, relationFilter, limit)
}

type ontologyEdgeKey struct {
	srcPath      string
	srcNodeID    string
	relationName string
	dstPath      string
	dstNodeID    string
	provenance   string
}

func ontologyEdgesForPathsQuery(ctx context.Context, q sqlQueryer, paths []string, includeAmbient bool, relationFilter string, limit int) ([]OntologyEdgeRow, error) {
	paths = normalizeNonEmptyStrings(paths)
	if len(paths) == 0 {
		return nil, nil
	}
	outCap := len(paths) * 8
	if limit > 0 && limit < outCap {
		outCap = limit
	}
	out := make([]OntologyEdgeRow, 0, outCap)
	batchSize := sqliteValuesBatchMaxParams / 3
	if batchSize < 1 {
		batchSize = 1
	}
	var seen map[ontologyEdgeKey]struct{}
	if len(paths) > batchSize {
		seen = make(map[ontologyEdgeKey]struct{}, outCap)
	}
	for start := 0; start < len(paths); start += batchSize {
		end := start + batchSize
		if end > len(paths) {
			end = len(paths)
		}
		batch := paths[start:end]
		holders := strings.TrimSuffix(strings.Repeat("?,", len(batch)), ",")
		extraConds := ""
		var extraArgs []any
		if !includeAmbient {
			extraConds += " AND structural = 1"
		}
		if strings.TrimSpace(relationFilter) != "" {
			extraConds += " AND relation_name = ?"
			extraArgs = append(extraArgs, relationFilter)
		}
		args := make([]any, 0, len(batch)*3+len(extraArgs)*2)
		args = append(args, sliceAny(batch)...)
		args = append(args, extraArgs...)
		args = append(args, sliceAny(batch)...)
		args = append(args, sliceAny(batch)...)
		args = append(args, extraArgs...)
		query := fmt.Sprintf(`
			SELECT src_path, COALESCE(src_node_id, ''), relation_name, dst_path, COALESCE(dst_node_id, ''), dst_type, provenance, structural, schema_hash, updated_at, occurrences_json
			FROM ontology_edges
			WHERE src_path IN (%s)%s
			UNION ALL
			SELECT src_path, COALESCE(src_node_id, ''), relation_name, dst_path, COALESCE(dst_node_id, ''), dst_type, provenance, structural, schema_hash, updated_at, occurrences_json
			FROM ontology_edges
			WHERE dst_path IN (%s) AND src_path NOT IN (%s)%s
		`, holders, extraConds, holders, holders, extraConds)

		rows, err := q.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var row OntologyEdgeRow
			var structural int
			if err := rows.Scan(&row.SrcPath, &row.SrcNodeID, &row.RelationName, &row.DstPath, &row.DstNodeID, &row.DstType, &row.Provenance, &structural, &row.SchemaHash, &row.UpdatedAt, &row.OccurrencesJSON); err != nil {
				rows.Close()
				return nil, err
			}
			row.Structural = structural != 0
			if seen != nil {
				key := ontologyEdgeKey{
					srcPath:      row.SrcPath,
					srcNodeID:    row.SrcNodeID,
					relationName: row.RelationName,
					dstPath:      row.DstPath,
					dstNodeID:    row.DstNodeID,
					provenance:   row.Provenance,
				}
				if _, dup := seen[key]; dup {
					continue
				}
				seen[key] = struct{}{}
			}
			out = append(out, row)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	sort.SliceStable(out, func(i, j int) bool {
		return ontologyEdgePathOrderLess(out[i], out[j])
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *Store) OntologyAmbientEdgesByTargets(ctx context.Context, paths []string, relation string, limit int) ([]OntologyEdgeRow, error) {
	paths = normalizeNonEmptyStrings(paths)
	if len(paths) == 0 {
		return nil, nil
	}
	var out []OntologyEdgeRow
	for start := 0; start < len(paths); start += sqliteValuesBatchMaxParams {
		end := start + sqliteValuesBatchMaxParams
		if end > len(paths) {
			end = len(paths)
		}
		batch := paths[start:end]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(batch)), ",")
		conditions := []string{fmt.Sprintf("dst_path IN (%s)", placeholders), "structural = 0"}
		args := make([]any, 0, len(batch)+1)
		args = append(args, sliceAny(batch)...)
		if strings.TrimSpace(relation) != "" {
			conditions = append(conditions, "relation_name = ?")
			args = append(args, relation)
		}
		query := fmt.Sprintf(`
			SELECT src_path, COALESCE(src_node_id, ''), relation_name, dst_path, COALESCE(dst_node_id, ''), dst_type, provenance, structural, schema_hash, updated_at, occurrences_json
			FROM ontology_edges
			WHERE %s
			ORDER BY src_path, src_node_id, provenance, relation_name, dst_path, dst_node_id
		`, strings.Join(conditions, " AND "))

		rows, err := s.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var row OntologyEdgeRow
			var structuralInt int
			if err := rows.Scan(&row.SrcPath, &row.SrcNodeID, &row.RelationName, &row.DstPath, &row.DstNodeID, &row.DstType, &row.Provenance, &structuralInt, &row.SchemaHash, &row.UpdatedAt, &row.OccurrencesJSON); err != nil {
				rows.Close()
				return nil, err
			}
			row.Structural = structuralInt != 0
			out = append(out, row)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	sort.SliceStable(out, func(i, j int) bool {
		return ontologyEdgeEndpointOrderLess(out[i], out[j])
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func ontologyEdgeEndpointOrderLess(a, b OntologyEdgeRow) bool {
	if a.SrcPath != b.SrcPath {
		return a.SrcPath < b.SrcPath
	}
	if a.SrcNodeID != b.SrcNodeID {
		return a.SrcNodeID < b.SrcNodeID
	}
	if a.Provenance != b.Provenance {
		return a.Provenance < b.Provenance
	}
	if a.RelationName != b.RelationName {
		return a.RelationName < b.RelationName
	}
	if a.DstPath != b.DstPath {
		return a.DstPath < b.DstPath
	}
	return a.DstNodeID < b.DstNodeID
}

func ontologyEdgePathOrderLess(a, b OntologyEdgeRow) bool {
	if a.Structural != b.Structural {
		return a.Structural
	}
	if a.SrcPath != b.SrcPath {
		return a.SrcPath < b.SrcPath
	}
	if a.RelationName != b.RelationName {
		return a.RelationName < b.RelationName
	}
	if a.DstPath != b.DstPath {
		return a.DstPath < b.DstPath
	}
	if a.SrcNodeID != b.SrcNodeID {
		return a.SrcNodeID < b.SrcNodeID
	}
	return a.DstNodeID < b.DstNodeID
}
