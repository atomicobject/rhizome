package store

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/indexprogress"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"slices"
	"sort"
	"strings"
)

type OntologyNoteStateRow struct {
	NotePath         string
	InputFingerprint string
	SchemaHash       string
	ResolvedType     string
	UpdatedAt        int64
}

type OntologyDelta struct {
	// ReadModels are published in order in the same transaction as the derived facts.
	ReadModels   []readmodel.NodeReadModel
	FullRebuild  bool
	DeletePaths  []string
	ReplacePaths []string
	EdgeSources  []string
	Assessments  []OntologyNoteAssessmentRow
	NoteStates   []OntologyNoteStateRow
	NoteTypes    []OntologyNoteTypeRow
	Edges        []OntologyEdgeRow
	TypePolicies []OntologyTypePolicyRow
	// ReplaceTypePolicies replaces the entire schema policy set, including an empty set.
	ReplaceTypePolicies bool
	SchemaState         *OntologySchemaState
	// PublishedSchema saves the authored schema behind the published rows.
	// Alone, it applies only when the store still holds rows for its hash.
	PublishedSchema *PublishedOntologySchema
	Readiness       *OntologyReadinessPublication
}

func (d OntologyDelta) RowCount() int {
	count := len(d.DeletePaths) + len(d.ReplacePaths) + len(d.EdgeSources) +
		len(d.Assessments) + len(d.NoteStates) + len(d.NoteTypes) + len(d.Edges) + len(d.TypePolicies)
	if d.SchemaState != nil {
		count++
	}
	if d.PublishedSchema != nil {
		count++
	}
	if d.Readiness != nil {
		count++
	}
	if d.ReplaceTypePolicies {
		count++
	}
	for _, model := range d.ReadModels {
		count += len(model.Nodes) + len(model.FieldValues) + len(model.LinkDependencies)
	}
	return count
}

func MergeOntologyDelta(dst *OntologyDelta, src OntologyDelta) {
	if dst == nil {
		return
	}
	if src.FullRebuild {
		*dst = OntologyDelta{}
	}
	if src.PublishedSchema != nil {
		// Applying a rebuild saves its schema without a check, so a stale save
		// queued behind one must not replace that schema.
		if !dst.FullRebuild || src.PublishedSchema.describes(cmp.Or(src.SchemaState, dst.SchemaState)) {
			dst.PublishedSchema = src.PublishedSchema
		}
		src.PublishedSchema = nil
	}
	// A later partial write cannot inherit an earlier complete-sync validator.
	// Saving the schema's text changes no row, so it does not count as one.
	if src.FullRebuild || src.RowCount() > 0 || len(src.ReadModels) > 0 {
		dst.Readiness = nil
	}
	if src.Readiness != nil {
		publication := *src.Readiness
		dst.Readiness = &publication
	}
	dst.ReadModels = append(dst.ReadModels, src.ReadModels...)
	dst.FullRebuild = dst.FullRebuild || src.FullRebuild
	dst.DeletePaths = append(dst.DeletePaths, src.DeletePaths...)
	dst.ReplacePaths = append(dst.ReplacePaths, src.ReplacePaths...)
	dst.EdgeSources = append(dst.EdgeSources, src.EdgeSources...)
	dst.Assessments = append(dst.Assessments, src.Assessments...)
	dst.NoteStates = append(dst.NoteStates, src.NoteStates...)
	dst.NoteTypes = append(dst.NoteTypes, src.NoteTypes...)
	dst.Edges = append(dst.Edges, src.Edges...)
	if src.ReplaceTypePolicies {
		dst.TypePolicies = nil
	}
	dst.ReplaceTypePolicies = dst.ReplaceTypePolicies || src.ReplaceTypePolicies
	dst.TypePolicies = append(dst.TypePolicies, src.TypePolicies...)
	if src.SchemaState != nil {
		stateCopy := *src.SchemaState
		dst.SchemaState = &stateCopy
	}
}

func NormalizeOntologyDelta(delta OntologyDelta) OntologyDelta {
	delta.DeletePaths = normalizeNonEmptyStrings(delta.DeletePaths)
	delta.ReplacePaths = normalizeNonEmptyStrings(delta.ReplacePaths)
	delta.EdgeSources = normalizeNonEmptyStrings(delta.EdgeSources)
	sort.Slice(delta.Assessments, func(i, j int) bool { return delta.Assessments[i].NotePath < delta.Assessments[j].NotePath })
	sort.Slice(delta.NoteStates, func(i, j int) bool { return delta.NoteStates[i].NotePath < delta.NoteStates[j].NotePath })
	sort.Slice(delta.NoteTypes, func(i, j int) bool {
		if delta.NoteTypes[i].NotePath != delta.NoteTypes[j].NotePath {
			return delta.NoteTypes[i].NotePath < delta.NoteTypes[j].NotePath
		}
		return delta.NoteTypes[i].TypeName < delta.NoteTypes[j].TypeName
	})
	if len(delta.TypePolicies) > 1 {
		// Queue merges retain publication order. Keep the last valid policy for
		// each type before sorting so ordering cannot revive an older upsert.
		latest := make(map[string]OntologyTypePolicyRow, len(delta.TypePolicies))
		for _, row := range delta.TypePolicies {
			if strings.TrimSpace(row.TypeName) != "" && strings.TrimSpace(row.PolicyJSON) != "" {
				latest[row.TypeName] = row
			}
		}
		delta.TypePolicies = make([]OntologyTypePolicyRow, 0, len(latest))
		for _, row := range latest {
			delta.TypePolicies = append(delta.TypePolicies, row)
		}
	}
	sort.Slice(delta.TypePolicies, func(i, j int) bool { return delta.TypePolicies[i].TypeName < delta.TypePolicies[j].TypeName })
	// Stable: a queue merge appends publications in order, so the latest row
	// for a key is inserted last and replaces the earlier one deterministically.
	sort.SliceStable(delta.Edges, func(i, j int) bool {
		a := delta.Edges[i]
		b := delta.Edges[j]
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
	return delta
}

func (s *Store) DeleteOntologyForPaths(ctx context.Context, paths []string) error {
	paths = normalizeNonEmptyStrings(paths)
	if len(paths) == 0 {
		return nil
	}
	ctx = indexingperf.WithOp(ctx, "intel.delete_ontology_paths")
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		return deleteOntologyForPathsTx(ctx, tx, paths, true)
	})
}

func (s *Store) UpsertOntologyAssessments(ctx context.Context, rows []OntologyNoteAssessmentRow) error {
	ctx = indexingperf.WithOp(ctx, "intel.upsert_ontology_assessments")
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		return insertOntologyAssessments(ctx, tx, rows)
	})
}

func (s *Store) UpsertOntologyTypes(ctx context.Context, rows []OntologyNoteTypeRow) error {
	ctx = indexingperf.WithOp(ctx, "intel.upsert_ontology_types")
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		return insertOntologyNoteTypes(ctx, tx, rows)
	})
}

func (s *Store) UpsertOntologyNoteStates(ctx context.Context, rows []OntologyNoteStateRow) error {
	ctx = indexingperf.WithOp(ctx, "intel.upsert_ontology_note_state")
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		return insertOntologyNoteStates(ctx, tx, rows)
	})
}

func (s *Store) ReplaceOntologyEdgesForSources(ctx context.Context, paths []string, rows []OntologyEdgeRow) error {
	paths = normalizeNonEmptyStrings(paths)
	ctx = indexingperf.WithOp(ctx, "intel.replace_ontology_edges")
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if err := deleteOntologyEdgesForSourcesTx(ctx, tx, paths); err != nil {
			return err
		}
		return insertOntologyEdges(ctx, tx, rows)
	})
}

func (s *Store) UpsertOntologySchemaState(ctx context.Context, state OntologySchemaState) error {
	ctx = indexingperf.WithOp(ctx, "intel.upsert_ontology_schema_state")
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		return replaceOntologySchemaStateTx(ctx, tx, state)
	})
}

func (s *Store) OntologyNoteStatesByPaths(ctx context.Context, paths []string) (map[string]OntologyNoteStateRow, error) {
	paths = normalizeNonEmptyStrings(paths)
	if len(paths) == 0 {
		return map[string]OntologyNoteStateRow{}, nil
	}
	out := make(map[string]OntologyNoteStateRow, len(paths))
	for start := 0; start < len(paths); start += sqliteValuesBatchMaxParams {
		end := min(start+sqliteValuesBatchMaxParams, len(paths))
		batch := paths[start:end]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(batch)), ",")
		rows, err := s.db.QueryContext(ctx, fmt.Sprintf(`
			SELECT note_path, input_fingerprint, schema_hash, resolved_type, updated_at
			FROM ontology_note_state
			WHERE note_path IN (%s)
		`, placeholders), sliceAny(batch)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var row OntologyNoteStateRow
			if err := rows.Scan(&row.NotePath, &row.InputFingerprint, &row.SchemaHash, &row.ResolvedType, &row.UpdatedAt); err != nil {
				rows.Close()
				return nil, err
			}
			out[row.NotePath] = row
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}

func (s *Store) ApplyOntologyDelta(ctx context.Context, delta OntologyDelta) error {
	return s.applyOntologyDelta(ctx, delta, false)
}

// ApplyOntologyDeltaPreservingSemantic publishes validation facts and the node
// catalog without pruning independently maintained semantic data.
func (s *Store) ApplyOntologyDeltaPreservingSemantic(ctx context.Context, delta OntologyDelta) error {
	return s.applyOntologyDelta(ctx, delta, true)
}

func (s *Store) applyOntologyDelta(ctx context.Context, delta OntologyDelta, preserveSemantic bool) error {
	delta = NormalizeOntologyDelta(delta)
	ctx = indexingperf.WithOp(ctx, "intel.apply_ontology_delta")
	ctx, rows := countOntologyRows(ctx, delta)
	var fieldRowsWritten int
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		fieldRowsWritten = 0
		rows.Restart()
		hasFullReplace := slices.ContainsFunc(delta.ReadModels, func(m readmodel.NodeReadModel) bool { return m.FullReplace })
		var scoped *scopedReadinessContext
		if !delta.FullRebuild && !hasFullReplace && delta.Readiness != nil {
			cp, err := captureReadinessCheckpointTx(ctx, tx)
			if err != nil {
				return err
			}
			if cp.Valid {
				verifiedPaths, err := collectOntologyDeltaVerifiedPathsTx(ctx, tx, delta, cp)
				if err != nil {
					return err
				}
				if err := recordPendingPriorStateTx(ctx, tx, &cp, verifiedPaths); err != nil {
					return err
				}
				if cp.Valid {
					generation, _, err := ownershipReconciliationMetadataSnapshot(ctx, tx)
					if err != nil {
						return err
					}
					scoped = &scopedReadinessContext{
						Checkpoint:            cp,
						VerifiedPaths:         verifiedPaths,
						FullRebuild:           delta.FullRebuild,
						ReconciliationMatches: cp.ReconciliationGeneration == generation,
					}
				}
			}
		}
		if delta.FullRebuild {
			for _, stmt := range []string{
				`DELETE FROM ontology_note_assessments`,
				`DELETE FROM ontology_note_state`,
				`DELETE FROM ontology_note_types`,
				`DELETE FROM ontology_edges`,
				`DELETE FROM ontology_type_policies`,
				`DELETE FROM ontology_schema_state`,
				`DELETE FROM ontology_published_schema`,
			} {
				if _, err := tx.ExecContext(ctx, stmt); err != nil {
					return err
				}
			}
			// A full model reconciles the existing catalog in place. Schema
			// removal and rebuilds with only partial models start from empty.
			if !slices.ContainsFunc(delta.ReadModels, func(m readmodel.NodeReadModel) bool { return m.FullReplace }) {
				if _, err := replaceOntologyNodeReadModelTx(ctx, tx, readmodel.NodeReadModel{FullReplace: true}, preserveSemantic); err != nil {
					return err
				}
			}
		} else {
			if err := deleteOntologyForPathsTx(ctx, tx, delta.DeletePaths, true); err != nil {
				return err
			}
			if err := deleteOntologyForPathsTx(ctx, tx, delta.ReplacePaths, false); err != nil {
				return err
			}
			if err := deleteOntologyEdgesForSourcesTx(ctx, tx, delta.EdgeSources); err != nil {
				return err
			}
		}
		if err := insertOntologyAssessments(ctx, tx, delta.Assessments); err != nil {
			return err
		}
		if err := insertOntologyNoteStates(ctx, tx, delta.NoteStates); err != nil {
			return err
		}
		if err := insertOntologyNoteTypes(ctx, tx, delta.NoteTypes); err != nil {
			return err
		}
		if err := insertOntologyEdges(ctx, tx, delta.Edges); err != nil {
			return err
		}
		if delta.ReplaceTypePolicies && !delta.FullRebuild {
			if _, err := tx.ExecContext(ctx, `DELETE FROM ontology_type_policies`); err != nil {
				return err
			}
		}
		if err := insertOntologyTypePolicies(ctx, tx, delta.TypePolicies); err != nil {
			return err
		}
		if delta.SchemaState != nil {
			if err := replaceOntologySchemaStateTx(ctx, tx, *delta.SchemaState); err != nil {
				return err
			}
		}
		if delta.PublishedSchema != nil {
			if err := savePublishedOntologySchemaTx(ctx, tx, *delta.PublishedSchema, delta.FullRebuild); err != nil {
				return err
			}
		}
		for _, model := range delta.ReadModels {
			written, err := replaceOntologyNodeReadModelTx(ctx, tx, model, preserveSemantic)
			if err != nil {
				return err
			}
			fieldRowsWritten += written
		}
		rows.Finish()
		return publishOntologyReadinessTx(ctx, tx, delta.Readiness, scoped)
	})
	if err == nil {
		indexingperf.AddCount(ctx, indexingperf.OntologyFieldRowsWritten, int64(fieldRowsWritten))
	}
	return err
}

func deleteOntologyForPathsTx(ctx context.Context, tx *sql.Tx, paths []string, deleteIncidentEdges bool) error {
	// Incident edges bind each path twice.
	for batch := range slices.Chunk(normalizeNonEmptyStrings(paths), sqliteValuesBatchMaxParams/2) {
		holders := sqlPlaceholderList(len(batch))
		args := sliceAny(batch)
		for _, stmt := range []string{
			fmt.Sprintf(`DELETE FROM ontology_note_assessments WHERE note_path IN (%s)`, holders),
			fmt.Sprintf(`DELETE FROM ontology_note_state WHERE note_path IN (%s)`, holders),
			fmt.Sprintf(`DELETE FROM ontology_note_types WHERE note_path IN (%s)`, holders),
		} {
			if _, err := tx.ExecContext(ctx, stmt, args...); err != nil {
				return err
			}
		}
		if deleteIncidentEdges {
			if _, err := tx.ExecContext(ctx, fmt.Sprintf(`DELETE FROM ontology_edges WHERE src_path IN (%s) OR dst_path IN (%s)`, holders, holders), slices.Concat(args, args)...); err != nil {
				return err
			}
		}
	}
	return nil
}

func deleteOntologyEdgesForSourcesTx(ctx context.Context, tx *sql.Tx, paths []string) error {
	for batch := range slices.Chunk(normalizeNonEmptyStrings(paths), sqliteValuesBatchMaxParams) {
		if _, err := tx.ExecContext(ctx, `DELETE FROM ontology_edges WHERE src_path IN (`+sqlPlaceholderList(len(batch))+`)`, sliceAny(batch)...); err != nil {
			return err
		}
	}
	return nil
}

func replaceOntologySchemaStateTx(ctx context.Context, tx *sql.Tx, state OntologySchemaState) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM ontology_schema_state`); err != nil {
		return err
	}
	if strings.TrimSpace(state.SchemaHash) == "" && strings.TrimSpace(state.NotesHash) == "" && state.MaterializationVersion == 0 && state.LoadedAt == 0 && !state.Ready && strings.TrimSpace(state.ErrorJSON) == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO ontology_schema_state (schema_hash, notes_hash, materialization_version, loaded_at, ready, error_json)
		VALUES (?, ?, ?, ?, ?, ?)
	`, state.SchemaHash, state.NotesHash, state.MaterializationVersion, state.LoadedAt, boolToInt(state.Ready), state.ErrorJSON)
	if err != nil {
		return err
	}
	return dropReplacedOntologySchemaTx(ctx, tx, state)
}

func insertOntologyNoteStates(ctx context.Context, tx *sql.Tx, rows []OntologyNoteStateRow) error {
	if len(rows) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(ctx, `
		INSERT OR REPLACE INTO ontology_note_state (note_path, input_fingerprint, schema_hash, resolved_type, updated_at)
		VALUES (?, ?, ?, ?, ?)
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	written := indexprogress.CounterFrom(ctx)
	for _, row := range rows {
		written.Add(1)
		if strings.TrimSpace(row.NotePath) == "" {
			continue
		}
		if _, err := stmt.ExecContext(ctx, row.NotePath, row.InputFingerprint, row.SchemaHash, row.ResolvedType, row.UpdatedAt); err != nil {
			return err
		}
	}
	return nil
}
