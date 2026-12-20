package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
)

// OntologyReadinessSnapshotForPaths loads the exact readiness snapshot rows
// scoped to paths (plus all type policies) in one consistent read-only
// transaction.
func (s *Store) OntologyReadinessSnapshotForPaths(ctx context.Context, paths []string) (OntologyReadinessSnapshot, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return OntologyReadinessSnapshot{}, err
	}
	defer tx.Rollback()
	state, err := ontologyReadinessState(ctx, tx, "")
	if err != nil {
		return OntologyReadinessSnapshot{}, err
	}
	snapshot, err := ontologyReadinessSnapshotForPathsTx(ctx, tx, state, paths)
	if err != nil {
		return OntologyReadinessSnapshot{}, err
	}
	if err := tx.Commit(); err != nil {
		return OntologyReadinessSnapshot{}, err
	}
	return snapshot, nil
}

func ontologyReadinessSnapshotForPathsTx(ctx context.Context, tx *sql.Tx, state OntologyReadinessState, paths []string) (OntologyReadinessSnapshot, error) {
	paths = normalizeNonEmptyStrings(paths)
	snapshot := OntologyReadinessSnapshot{
		SchemaState:   state.SchemaState,
		MetadataState: state.MetadataState,
		NoteStates:    make(map[string]OntologyNoteStateRow, len(paths)),
		Assessments:   make(map[string]OntologyNoteAssessmentRow, len(paths)),
	}
	if err := queryOntologyReadinessRows(ctx, tx, `
		SELECT type_name, policy_json, schema_hash, updated_at
		FROM ontology_type_policies ORDER BY type_name
	`, func(rows *sql.Rows) error {
		var row OntologyTypePolicyRow
		if err := rows.Scan(&row.TypeName, &row.PolicyJSON, &row.SchemaHash, &row.UpdatedAt); err != nil {
			return err
		}
		snapshot.TypePolicies = append(snapshot.TypePolicies, row)
		return nil
	}); err != nil {
		return OntologyReadinessSnapshot{}, err
	}
	if len(paths) == 0 {
		return snapshot, nil
	}

	if err := queryPathBatches(ctx, tx, paths, `
		SELECT n.id, n.path, COALESCE(n.title, ''), n.content_hash, n.indexer_version,
			n.mtime, n.size, n.indexed_at, n.format_id,
			COALESCE(p.provider_version, ''), COALESCE(p.projection_version, ''), COALESCE(p.source_content_hash, ''),
			COALESCE(p.status, 'stale'), COALESCE(p.diagnostic_code, ''), COALESCE(p.diagnostic_detail, ''), COALESCE(p.updated_at, 0)
		FROM notes n LEFT JOIN note_projection_state p ON p.note_id = n.id
		WHERE n.indexed_at > 0 AND n.path IN (%s)
	`, func(rows *sql.Rows) error {
		var row NoteMetadataRow
		if err := scanNoteMetadataRow(rows, &row); err != nil {
			return err
		}
		snapshot.Metadata = append(snapshot.Metadata, row)
		return nil
	}); err != nil {
		return OntologyReadinessSnapshot{}, err
	}
	sort.Slice(snapshot.Metadata, func(i, j int) bool { return snapshot.Metadata[i].Path < snapshot.Metadata[j].Path })

	if err := queryPathBatches(ctx, tx, paths, `
		SELECT note_path, input_fingerprint, schema_hash, resolved_type, updated_at
		FROM ontology_note_state WHERE note_path IN (%s)
	`, func(rows *sql.Rows) error {
		var row OntologyNoteStateRow
		if err := rows.Scan(&row.NotePath, &row.InputFingerprint, &row.SchemaHash, &row.ResolvedType, &row.UpdatedAt); err != nil {
			return err
		}
		snapshot.NoteStates[row.NotePath] = row
		return nil
	}); err != nil {
		return OntologyReadinessSnapshot{}, err
	}

	if err := queryPathBatches(ctx, tx, paths, `
		SELECT note_path, COALESCE(declared_type, ''), COALESCE(resolved_type, ''), assessment_json,
			has_issues, type_ambiguous, schema_hash, updated_at
		FROM ontology_note_assessments WHERE note_path IN (%s)
	`, func(rows *sql.Rows) error {
		var row OntologyNoteAssessmentRow
		if err := rows.Scan(&row.NotePath, &row.DeclaredType, &row.ResolvedType, &row.AssessmentJSON,
			&row.HasIssues, &row.TypeAmbiguous, &row.SchemaHash, &row.UpdatedAt); err != nil {
			return err
		}
		snapshot.Assessments[row.NotePath] = row
		return nil
	}); err != nil {
		return OntologyReadinessSnapshot{}, err
	}

	if err := queryPathBatches(ctx, tx, paths, `
		SELECT node_id, note_path, node_ref_json, node_kind, type_name, parent_node_id,
			parent_type_name, title, source_locator, fragment, block_id, display_label,
			locator_status, start_byte, end_byte, structural_fingerprint, relocation_fingerprint, schema_hash, updated_at, record_identity_json
		FROM ontology_nodes WHERE note_path IN (%s)
	`, func(rows *sql.Rows) error {
		var row readmodel.NodeRow
		if err := scanOntologyNode(rows, &row); err != nil {
			return err
		}
		snapshot.Nodes = append(snapshot.Nodes, row)
		return nil
	}); err != nil {
		return OntologyReadinessSnapshot{}, err
	}
	sort.Slice(snapshot.Nodes, func(i, j int) bool {
		if snapshot.Nodes[i].NotePath != snapshot.Nodes[j].NotePath {
			return snapshot.Nodes[i].NotePath < snapshot.Nodes[j].NotePath
		}
		return snapshot.Nodes[i].NodeID < snapshot.Nodes[j].NodeID
	})

	if err := queryPathBatches(ctx, tx, paths, `
		SELECT note_path, type_name, schema_hash, updated_at
		FROM ontology_note_types WHERE note_path IN (%s)
	`, func(rows *sql.Rows) error {
		var row OntologyNoteTypeRow
		if err := rows.Scan(&row.NotePath, &row.TypeName, &row.SchemaHash, &row.UpdatedAt); err != nil {
			return err
		}
		snapshot.NoteTypes = append(snapshot.NoteTypes, row)
		return nil
	}); err != nil {
		return OntologyReadinessSnapshot{}, err
	}
	sort.Slice(snapshot.NoteTypes, func(i, j int) bool {
		if snapshot.NoteTypes[i].NotePath != snapshot.NoteTypes[j].NotePath {
			return snapshot.NoteTypes[i].NotePath < snapshot.NoteTypes[j].NotePath
		}
		return snapshot.NoteTypes[i].TypeName < snapshot.NoteTypes[j].TypeName
	})

	if err := queryPathBatches(ctx, tx, paths, `
		SELECT src_path, COALESCE(src_node_id, ''), relation_name, dst_path, COALESCE(dst_node_id, ''),
			dst_type, provenance, structural, schema_hash, updated_at, occurrences_json
		FROM ontology_edges WHERE src_path IN (%s)
	`, func(rows *sql.Rows) error {
		var row OntologyEdgeRow
		if err := rows.Scan(&row.SrcPath, &row.SrcNodeID, &row.RelationName, &row.DstPath, &row.DstNodeID,
			&row.DstType, &row.Provenance, &row.Structural, &row.SchemaHash, &row.UpdatedAt, &row.OccurrencesJSON); err != nil {
			return err
		}
		snapshot.Edges = append(snapshot.Edges, row)
		return nil
	}); err != nil {
		return OntologyReadinessSnapshot{}, err
	}
	sort.Slice(snapshot.Edges, func(i, j int) bool {
		a, b := snapshot.Edges[i], snapshot.Edges[j]
		switch {
		case a.SrcPath != b.SrcPath:
			return a.SrcPath < b.SrcPath
		case a.SrcNodeID != b.SrcNodeID:
			return a.SrcNodeID < b.SrcNodeID
		case a.RelationName != b.RelationName:
			return a.RelationName < b.RelationName
		case a.DstPath != b.DstPath:
			return a.DstPath < b.DstPath
		case a.DstNodeID != b.DstNodeID:
			return a.DstNodeID < b.DstNodeID
		default:
			return a.Provenance < b.Provenance
		}
	})

	if err := queryPathBatches(ctx, tx, paths, `
		SELECT source_note_path, node_id, type_name, field_name, target_input, target_input_norm,
			resolved_target_note_path, resolved_target_type_name, schema_hash, updated_at
		FROM ontology_node_field_value_dependencies WHERE source_note_path IN (%s)
	`, func(rows *sql.Rows) error {
		var row readmodel.LinkDependencyRow
		if err := rows.Scan(&row.SourceNotePath, &row.NodeID, &row.TypeName, &row.FieldName, &row.TargetInput,
			&row.TargetInputNorm, &row.ResolvedTargetNotePath, &row.ResolvedTargetTypeName, &row.SchemaHash, &row.UpdatedAt); err != nil {
			return err
		}
		snapshot.LinkDependencies = append(snapshot.LinkDependencies, row)
		return nil
	}); err != nil {
		return OntologyReadinessSnapshot{}, err
	}
	sort.Slice(snapshot.LinkDependencies, func(i, j int) bool {
		a, b := snapshot.LinkDependencies[i], snapshot.LinkDependencies[j]
		switch {
		case a.SourceNotePath != b.SourceNotePath:
			return a.SourceNotePath < b.SourceNotePath
		case a.NodeID != b.NodeID:
			return a.NodeID < b.NodeID
		case a.FieldName != b.FieldName:
			return a.FieldName < b.FieldName
		default:
			return a.TargetInputNorm < b.TargetInputNorm
		}
	})

	for start := 0; start < len(paths); start += sqliteValuesBatchMaxParams {
		end := min(start+sqliteValuesBatchMaxParams, len(paths))
		batch := paths[start:end]
		holders := sqlPlaceholderList(len(batch))
		rows, err := tx.QueryContext(ctx, fmt.Sprintf(`
			SELECT node_id, note_path, type_name, field_name, field_kind, source_kind,
				value_kind, value_text, value_norm, value_bool, value_int, value_real,
				value_date, value_datetime, target_node_id, target_ref_json, target_note_path,
				target_type_name, target_source_locator, list_ordinal, schema_hash, updated_at, source_presence, source_value_kind, reference_at
			FROM ontology_node_field_values WHERE note_path IN (%s)
			ORDER BY node_id, field_name, list_ordinal, id
		`, holders), sliceAny(batch)...)
		if err != nil {
			return OntologyReadinessSnapshot{}, err
		}
		part, scanErr := scanOntologyNodeFieldValueRows(rows)
		_ = rows.Close()
		if scanErr != nil {
			return OntologyReadinessSnapshot{}, scanErr
		}
		snapshot.FieldValues = append(snapshot.FieldValues, part...)
	}
	return snapshot, nil
}

func collectOntologyDeltaVerifiedPathsTx(ctx context.Context, tx *sql.Tx, delta OntologyDelta, cp OntologyReadinessCheckpoint) ([]string, error) {
	seen := make(map[string]struct{}, len(cp.Pending)+len(delta.DeletePaths)+len(delta.ReplacePaths)+len(delta.EdgeSources))
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" {
			seen[p] = struct{}{}
		}
	}
	for p := range cp.Pending {
		add(p)
	}
	for _, p := range delta.DeletePaths {
		add(p)
	}
	for _, p := range delta.ReplacePaths {
		add(p)
	}
	for _, p := range delta.EdgeSources {
		add(p)
	}
	for _, row := range delta.Assessments {
		add(row.NotePath)
	}
	for _, row := range delta.NoteStates {
		add(row.NotePath)
	}
	for _, row := range delta.NoteTypes {
		add(row.NotePath)
	}
	for _, row := range delta.Edges {
		add(row.SrcPath)
	}
	var nodeIDs []string
	var fieldNodeIDs []string
	for _, model := range delta.ReadModels {
		for _, p := range model.NotePaths {
			add(p)
		}
		for _, n := range model.Nodes {
			add(n.NotePath)
			if id := strings.TrimSpace(n.NodeID); id != "" {
				nodeIDs = append(nodeIDs, id)
			}
		}
		for _, f := range model.FieldValues {
			add(f.NotePath)
			if id := strings.TrimSpace(f.NodeID); id != "" {
				fieldNodeIDs = append(fieldNodeIDs, id)
			}
		}
		for _, d := range model.LinkDependencies {
			add(d.SourceNotePath)
		}
	}
	// Deleting a target path also removes incoming ontology_edges whose
	// src_path may lie outside DeletePaths; include every such src_path so
	// scoped verification checks their post-delete output witnesses.
	if len(delta.DeletePaths) > 0 {
		if err := queryPathBatches(ctx, tx, delta.DeletePaths, `SELECT DISTINCT src_path FROM ontology_edges WHERE dst_path IN (%s)`, func(rows *sql.Rows) error {
			var src string
			if err := rows.Scan(&src); err != nil {
				return err
			}
			add(src)
			return nil
		}); err != nil {
			return nil, err
		}
	}
	// Guard against ON CONFLICT(node_id) or field-value upserts reassigning a
	// node_id that previously belonged to another note path outside the delta.
	if nodeIDs = normalizeNonEmptyStrings(nodeIDs); len(nodeIDs) > 0 {
		if err := queryPathBatches(ctx, tx, nodeIDs, `SELECT DISTINCT note_path FROM ontology_nodes WHERE node_id IN (%s)`, func(rows *sql.Rows) error {
			var p string
			if err := rows.Scan(&p); err != nil {
				return err
			}
			add(p)
			return nil
		}); err != nil {
			return nil, err
		}
	}
	if fieldNodeIDs = normalizeNonEmptyStrings(fieldNodeIDs); len(fieldNodeIDs) > 0 {
		if err := queryPathBatches(ctx, tx, fieldNodeIDs, `SELECT DISTINCT note_path FROM ontology_node_field_values WHERE node_id IN (%s)`, func(rows *sql.Rows) error {
			var p string
			if err := rows.Scan(&p); err != nil {
				return err
			}
			add(p)
			return nil
		}); err != nil {
			return nil, err
		}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out, nil
}
