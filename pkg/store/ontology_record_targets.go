package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// OntologyPublishedRoot is one published root note with the source format and
// the named root field values, in list order, that RECORD hosts bind against.
type OntologyPublishedRoot struct {
	NotePath    string
	TypeName    string
	NodeRefJSON string
	FormatID    string
	Fields      map[string][]string // lowercased field name
}

// OntologyPublishedRoots returns the published root notes typed as one of
// typeNames, limited to paths when paths is non-nil, so RECORD hosts can
// rebind without reprojecting every Markdown target.
func (s *Store) OntologyPublishedRoots(ctx context.Context, typeNames, fieldNames, paths []string) ([]OntologyPublishedRoot, error) {
	typeNames = normalizeNonEmptyStrings(typeNames)
	if len(typeNames) == 0 || (paths != nil && len(paths) == 0) {
		return nil, nil
	}
	lowered := make([]string, 0, len(fieldNames))
	for _, name := range normalizeNonEmptyStrings(fieldNames) {
		lowered = append(lowered, strings.ToLower(name))
	}
	batches := [][]string{nil}
	if paths != nil {
		batches = slices.Collect(slices.Chunk(normalizeNonEmptyStrings(paths), 400))
	}
	var out []OntologyPublishedRoot
	for _, batch := range batches {
		roots, err := s.ontologyPublishedRootsBatch(ctx, typeNames, lowered, batch)
		if err != nil {
			return nil, err
		}
		out = append(out, roots...)
	}
	return out, nil
}

func (s *Store) ontologyPublishedRootsBatch(ctx context.Context, typeNames, fieldNames, paths []string) ([]OntologyPublishedRoot, error) {
	typeHolders, typeArgs := placeholders(typeNames)
	pathFilter, pathArgs := "", []any(nil)
	if paths != nil {
		var holders string
		holders, pathArgs = placeholders(paths)
		pathFilter = fmt.Sprintf(" AND o.note_path IN (%s)", holders)
	}
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(`
		SELECT o.note_path, COALESCE(o.type_name, ''), o.node_ref_json, COALESCE(n.format_id, '')
		FROM ontology_nodes o LEFT JOIN notes n ON n.path = o.note_path
		WHERE o.node_kind = 'NOTE' AND o.type_name IN (%s)%s
		ORDER BY o.note_path
	`, typeHolders, pathFilter), joinArgs(typeArgs, pathArgs)...)
	if err != nil {
		return nil, err
	}
	var out []OntologyPublishedRoot
	index := map[string]int{}
	for rows.Next() {
		var root OntologyPublishedRoot
		if err := rows.Scan(&root.NotePath, &root.TypeName, &root.NodeRefJSON, &root.FormatID); err != nil {
			rows.Close()
			return nil, err
		}
		index[root.NotePath] = len(out)
		out = append(out, root)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(out) == 0 || len(fieldNames) == 0 {
		return out, nil
	}
	fieldHolders, fieldArgs := placeholders(fieldNames)
	pathFilter = strings.Replace(pathFilter, "o.note_path", "f.note_path", 1)
	rows, err = s.db.QueryContext(ctx, fmt.Sprintf(`
		SELECT f.note_path, f.field_name, COALESCE(f.value_text, '')
		FROM ontology_node_field_values f JOIN ontology_nodes o ON o.node_id = f.node_id AND o.node_kind = 'NOTE'
		WHERE f.type_name IN (%s) AND f.field_name IN (%s)%s
		ORDER BY f.note_path, f.field_name, f.list_ordinal
	`, typeHolders, fieldHolders, pathFilter), joinArgs(typeArgs, fieldArgs, pathArgs)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var path, field, value string
		if err := rows.Scan(&path, &field, &value); err != nil {
			return nil, err
		}
		i, ok := index[path]
		if !ok {
			continue
		}
		if out[i].Fields == nil {
			out[i].Fields = map[string][]string{}
		}
		out[i].Fields[field] = append(out[i].Fields[field], value)
	}
	return out, rows.Err()
}

// ontologyPublishedRootsByPathsTx captures the currently published typed root
// notes and their root field values for paths inside an open write transaction,
// before ownership retirement deletes those rows.
func ontologyPublishedRootsByPathsTx(ctx context.Context, tx *sql.Tx, paths []string) ([]OntologyPublishedRoot, error) {
	paths = normalizeNonEmptyStrings(paths)
	if len(paths) == 0 {
		return nil, nil
	}
	var out []OntologyPublishedRoot
	for batch := range slices.Chunk(paths, 400) {
		holders, args := placeholders(batch)
		rows, err := tx.QueryContext(ctx, fmt.Sprintf(`
			SELECT o.note_path, COALESCE(o.type_name, ''), o.node_ref_json, COALESCE(n.format_id, '')
			FROM ontology_nodes o LEFT JOIN notes n ON n.path = o.note_path
			WHERE o.node_kind = 'NOTE' AND o.type_name != '' AND o.note_path IN (%s)
			ORDER BY o.note_path
		`, holders), args...)
		if err != nil {
			return nil, err
		}
		batchStart := len(out)
		index := map[string]int{}
		for rows.Next() {
			var root OntologyPublishedRoot
			if err := rows.Scan(&root.NotePath, &root.TypeName, &root.NodeRefJSON, &root.FormatID); err != nil {
				_ = rows.Close()
				return nil, err
			}
			index[root.NotePath] = len(out)
			out = append(out, root)
		}
		err = rows.Err()
		if closeErr := rows.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return nil, err
		}
		if len(out) == batchStart {
			continue
		}
		fieldRows, err := tx.QueryContext(ctx, fmt.Sprintf(`
			SELECT f.note_path, f.field_name, COALESCE(f.value_text, '')
			FROM ontology_node_field_values f JOIN ontology_nodes o ON o.node_id = f.node_id AND o.node_kind = 'NOTE'
			WHERE f.note_path IN (%s)
			ORDER BY f.note_path, f.field_name, f.list_ordinal
		`, holders), args...)
		if err != nil {
			return nil, err
		}
		for fieldRows.Next() {
			var path, field, value string
			if err := fieldRows.Scan(&path, &field, &value); err != nil {
				_ = fieldRows.Close()
				return nil, err
			}
			i, ok := index[path]
			if !ok {
				continue
			}
			if out[i].Fields == nil {
				out[i].Fields = map[string][]string{}
			}
			key := strings.ToLower(field)
			out[i].Fields[key] = append(out[i].Fields[key], value)
		}
		err = fieldRows.Err()
		if closeErr := fieldRows.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// OntologyReferencedTargetPaths returns which of paths a published field row
// of the given owner types and fields resolves to.
func (s *Store) OntologyReferencedTargetPaths(ctx context.Context, typeNames, fieldNames, paths []string) (map[string]bool, error) {
	typeNames, paths = normalizeNonEmptyStrings(typeNames), normalizeNonEmptyStrings(paths)
	out := map[string]bool{}
	if len(typeNames) == 0 || len(fieldNames) == 0 || len(paths) == 0 {
		return out, nil
	}
	lowered := make([]string, 0, len(fieldNames))
	for _, name := range normalizeNonEmptyStrings(fieldNames) {
		lowered = append(lowered, strings.ToLower(name))
	}
	typeHolders, typeArgs := placeholders(typeNames)
	fieldHolders, fieldArgs := placeholders(lowered)
	for batch := range slices.Chunk(paths, 400) {
		pathHolders, pathArgs := placeholders(batch)
		rows, err := s.db.QueryContext(ctx, fmt.Sprintf(`
			SELECT DISTINCT target_note_path FROM ontology_node_field_values
			WHERE type_name IN (%s) AND field_name IN (%s) AND target_note_path != '' AND target_node_id != '' AND target_note_path IN (%s)
		`, typeHolders, fieldHolders, pathHolders), joinArgs(typeArgs, fieldArgs, pathArgs)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var path string
			if err := rows.Scan(&path); err != nil {
				rows.Close()
				return nil, err
			}
			out[path] = true
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func joinArgs(groups ...[]any) []any {
	var out []any
	for _, group := range groups {
		out = append(out, group...)
	}
	return out
}
