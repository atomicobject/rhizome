package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// maxCheckpointPendingPaths bounds how many pending paths a trigger-guarded
// checkpoint carries before failing closed to full-vault verification. Bulk
// transitions above this threshold skip pending-table maintenance and let the
// next sync perform a standard full snapshot check.
const maxCheckpointPendingPaths = 512

func hashReadinessText(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func computeReadinessPendingDigest(pending map[string]OntologyReadinessPendingEntry) string {
	h := sha256.New()
	paths := make([]string, 0, len(pending))
	for p := range pending {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	_, _ = fmt.Fprintf(h, "count:%d\n", len(paths))
	for _, p := range paths {
		entry := pending[p]
		_, _ = fmt.Fprintf(h, "%d:%s|%d|%d:%s\n", len(p), p, boolToInt(entry.WasProjectable), len(entry.PriorAssessmentJSON), entry.PriorAssessmentJSON)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// OntologyReadinessPendingEntry records the proven-ready (S0) baseline state
// of a single path before any tracked scoped mutation touched it.
type OntologyReadinessPendingEntry struct {
	WasProjectable      bool
	PriorAssessmentJSON string
}

// OntologyReadinessCheckpoint witnesses that the entire database was proven
// ready at (SchemaState, MetadataState, ProviderHash) and that only paths in
// Pending have been mutated by tracked structural/metadata transitions since.
// Any untracked SQL mutation to any readiness source table deletes this row via
// SQLite triggers, forcing full-vault verification and repair.
type OntologyReadinessCheckpoint struct {
	Valid                    bool
	SchemaState              OntologySchemaState
	MetadataState            NoteMetadataState
	ProviderHash             string
	ProjectableCount         int
	ReconciliationGeneration int64
	Pending                  map[string]OntologyReadinessPendingEntry
}

func (c OntologyReadinessCheckpoint) PendingPaths() []string {
	if len(c.Pending) == 0 {
		return nil
	}
	out := make([]string, 0, len(c.Pending))
	for p := range c.Pending {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// GetOntologyReadinessCheckpoint returns the active trigger-guarded checkpoint
// (or live readiness proof) for providerHash in one consistent read transaction.
func (s *Store) GetOntologyReadinessCheckpoint(ctx context.Context, providerHash string) (OntologyReadinessCheckpoint, error) {
	if strings.TrimSpace(providerHash) == "" {
		return OntologyReadinessCheckpoint{}, nil
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return OntologyReadinessCheckpoint{}, err
	}
	defer tx.Rollback()
	cp, err := captureReadinessCheckpointTx(ctx, tx)
	if err != nil {
		return OntologyReadinessCheckpoint{}, err
	}
	if err := tx.Commit(); err != nil {
		return OntologyReadinessCheckpoint{}, err
	}
	if !cp.Valid || cp.ProviderHash != providerHash {
		return OntologyReadinessCheckpoint{}, nil
	}
	return cp, nil
}

func captureReadinessCheckpointTx(ctx context.Context, tx *sql.Tx) (OntologyReadinessCheckpoint, error) {
	generation, acknowledged, err := ownershipReconciliationMetadataSnapshot(ctx, tx)
	if err != nil {
		return OntologyReadinessCheckpoint{}, err
	}
	// Case 1: Live ontology_readiness proof is present and no ownership
	// reconciliation debt is pending.
	if generation <= acknowledged {
		proof, provider, err := currentTouchReadiness(ctx, tx)
		if err != nil {
			return OntologyReadinessCheckpoint{}, err
		}
		if proof.Ready && strings.TrimSpace(provider) != "" {
			var count int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM ontology_note_state`).Scan(&count); err != nil {
				return OntologyReadinessCheckpoint{}, err
			}
			return OntologyReadinessCheckpoint{
				Valid:                    true,
				SchemaState:              proof.SchemaState,
				MetadataState:            proof.MetadataState,
				ProviderHash:             provider,
				ProjectableCount:         count,
				ReconciliationGeneration: generation,
				Pending:                  map[string]OntologyReadinessPendingEntry{},
			}, nil
		}
	}

	// Case 2: An in-flight scoped transition already created a checkpoint.
	// Verify it still matches the current single ontology_schema_state row and
	// current reconciliation generation.
	return captureActiveCheckpointOnlyTx(ctx, tx, generation)
}

// captureActiveCheckpointOnlyTx reads an already-active checkpoint without
// promoting a live ontology_readiness row. Helper writers inside structural
// publication (UpsertNotesWithCleanupBatch, UpsertNoteMetadataBatch,
// StampNoteIndexerVersion) use this so standalone calls still invalidate live
// readiness while an in-flight Publish keeps its tracked checkpoint intact.
func captureActiveCheckpointOnlyTx(ctx context.Context, tx *sql.Tx, generation int64) (OntologyReadinessCheckpoint, error) {
	if generation < 0 {
		var err error
		generation, _, err = ownershipReconciliationMetadataSnapshot(ctx, tx)
		if err != nil {
			return OntologyReadinessCheckpoint{}, err
		}
	}
	var cp OntologyReadinessCheckpoint
	var cpSchemaHash, cpNotesHash, cpRawNotesHash, cpProvider, cpErrorJSONHash, cpPendingDigest string
	var cpMetaLoadedAt, cpOntLoadedAt, cpReconGen int64
	var cpMatVer, cpProjCount int
	err := tx.QueryRowContext(ctx, `
		SELECT schema_hash, notes_hash, raw_notes_hash, metadata_loaded_at,
			materialization_version, ontology_loaded_at, provider_hash, error_json_hash,
			projectable_count, reconciliation_generation, pending_digest
		FROM ontology_readiness_checkpoint
		WHERE id = 1 AND (SELECT count(*) FROM ontology_schema_state) = 1
	`).Scan(
		&cpSchemaHash, &cpNotesHash, &cpRawNotesHash, &cpMetaLoadedAt,
		&cpMatVer, &cpOntLoadedAt, &cpProvider, &cpErrorJSONHash,
		&cpProjCount, &cpReconGen, &cpPendingDigest,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return OntologyReadinessCheckpoint{}, nil
	}
	if err != nil {
		return OntologyReadinessCheckpoint{}, err
	}
	if cpReconGen != generation {
		return OntologyReadinessCheckpoint{}, nil
	}
	var curSchema OntologySchemaState
	var curReady int
	err = tx.QueryRowContext(ctx, `
		SELECT COALESCE(schema_hash, ''), COALESCE(notes_hash, ''),
			COALESCE(materialization_version, 0), COALESCE(loaded_at, 0),
			COALESCE(ready, 0), COALESCE(error_json, '')
		FROM ontology_schema_state ORDER BY loaded_at DESC LIMIT 1
	`).Scan(&curSchema.SchemaHash, &curSchema.NotesHash, &curSchema.MaterializationVersion, &curSchema.LoadedAt, &curReady, &curSchema.ErrorJSON)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return OntologyReadinessCheckpoint{}, nil
		}
		return OntologyReadinessCheckpoint{}, err
	}
	curSchema.Ready = curReady != 0
	if !curSchema.Ready ||
		curSchema.SchemaHash != cpSchemaHash ||
		curSchema.NotesHash != cpNotesHash ||
		curSchema.MaterializationVersion != cpMatVer ||
		curSchema.LoadedAt != cpOntLoadedAt ||
		hashReadinessText(curSchema.ErrorJSON) != cpErrorJSONHash {
		return OntologyReadinessCheckpoint{}, nil
	}

	pending := map[string]OntologyReadinessPendingEntry{}
	rows, err := tx.QueryContext(ctx, `SELECT note_path, was_projectable, prior_assessment_json FROM ontology_readiness_pending`)
	if err != nil {
		return OntologyReadinessCheckpoint{}, err
	}
	for rows.Next() {
		var p, priorJSON string
		var wasProj int
		if err := rows.Scan(&p, &wasProj, &priorJSON); err != nil {
			_ = rows.Close()
			return OntologyReadinessCheckpoint{}, err
		}
		pending[p] = OntologyReadinessPendingEntry{
			WasProjectable:      wasProj != 0,
			PriorAssessmentJSON: priorJSON,
		}
		if len(pending) > maxCheckpointPendingPaths {
			_ = rows.Close()
			return OntologyReadinessCheckpoint{}, nil
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return OntologyReadinessCheckpoint{}, err
	}
	_ = rows.Close()
	if computeReadinessPendingDigest(pending) != cpPendingDigest {
		return OntologyReadinessCheckpoint{}, nil
	}

	cp = OntologyReadinessCheckpoint{
		Valid:       true,
		SchemaState: curSchema,
		MetadataState: NoteMetadataState{
			NotesHash:    cpNotesHash,
			RawNotesHash: cpRawNotesHash,
			LoadedAt:     cpMetaLoadedAt,
			Ready:        true,
		},
		ProviderHash:             cpProvider,
		ProjectableCount:         cpProjCount,
		ReconciliationGeneration: cpReconGen,
		Pending:                  pending,
	}
	return cp, nil
}

func clearOntologyReadinessCheckpointTx(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM ontology_readiness_checkpoint`); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM ontology_readiness_pending`)
	return err
}

func recordPendingPriorStateTx(ctx context.Context, tx *sql.Tx, cp *OntologyReadinessCheckpoint, paths []string) error {
	if cp == nil || !cp.Valid {
		return nil
	}
	if cp.Pending == nil {
		cp.Pending = map[string]OntologyReadinessPendingEntry{}
	}
	normalized := normalizeNonEmptyStrings(paths)
	missing := make([]string, 0, len(normalized))
	for _, p := range normalized {
		if _, exists := cp.Pending[p]; !exists {
			missing = append(missing, p)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	if len(cp.Pending)+len(missing) > maxCheckpointPendingPaths {
		*cp = OntologyReadinessCheckpoint{}
		return clearOntologyReadinessCheckpointTx(ctx, tx)
	}
	for _, p := range missing {
		cp.Pending[p] = OntologyReadinessPendingEntry{}
	}
	if err := queryPathBatches(ctx, tx, missing, `SELECT note_path FROM ontology_note_state WHERE note_path IN (%s)`, func(rows *sql.Rows) error {
		var p string
		if err := rows.Scan(&p); err != nil {
			return err
		}
		entry := cp.Pending[p]
		entry.WasProjectable = true
		cp.Pending[p] = entry
		return nil
	}); err != nil {
		return err
	}
	return queryPathBatches(ctx, tx, missing, `SELECT note_path, assessment_json FROM ontology_note_assessments WHERE has_issues != 0 AND note_path IN (%s)`, func(rows *sql.Rows) error {
		var p, raw string
		if err := rows.Scan(&p, &raw); err != nil {
			return err
		}
		entry := cp.Pending[p]
		entry.PriorAssessmentJSON = raw
		cp.Pending[p] = entry
		return nil
	})
}

func writeOntologyReadinessCheckpointTx(ctx context.Context, tx *sql.Tx, cp OntologyReadinessCheckpoint) error {
	if !cp.Valid {
		return nil
	}
	if len(cp.Pending) > maxCheckpointPendingPaths {
		return clearOntologyReadinessCheckpointTx(ctx, tx)
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO ontology_readiness_checkpoint (
		id, schema_hash, notes_hash, raw_notes_hash, metadata_loaded_at,
		materialization_version, ontology_loaded_at, provider_hash, error_json_hash,
		projectable_count, reconciliation_generation, pending_digest
	) VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		cp.SchemaState.SchemaHash,
		cp.MetadataState.NotesHash,
		cp.MetadataState.RawNotesHash,
		cp.MetadataState.LoadedAt,
		cp.SchemaState.MaterializationVersion,
		cp.SchemaState.LoadedAt,
		cp.ProviderHash,
		hashReadinessText(cp.SchemaState.ErrorJSON),
		cp.ProjectableCount,
		cp.ReconciliationGeneration,
		computeReadinessPendingDigest(cp.Pending),
	); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM ontology_readiness_pending`); err != nil {
		return err
	}
	if len(cp.Pending) == 0 {
		return nil
	}
	paths := cp.PendingPaths()
	values := make([][]any, 0, len(paths))
	for _, p := range paths {
		entry := cp.Pending[p]
		values = append(values, []any{p, boolToInt(entry.WasProjectable), entry.PriorAssessmentJSON})
	}
	return execValuesBatch(ctx, tx,
		`INSERT OR REPLACE INTO ontology_readiness_pending (note_path, was_projectable, prior_assessment_json) VALUES `,
		values, 3, "",
	)
}

func changedGraphDocEdgeTargetsTx(ctx context.Context, tx *sql.Tx, touchedPaths []string, newEdges []GraphDocEdgeRow) ([]string, error) {
	touchedSet := make(map[string]struct{}, len(touchedPaths))
	for _, p := range touchedPaths {
		touchedSet[p] = struct{}{}
	}
	type pair struct{ src, dst string }
	oldPairs := map[pair]struct{}{}
	if len(touchedPaths) > 0 {
		if err := queryPathBatches(ctx, tx, touchedPaths, `
			SELECT src_path, dst_path FROM graph_doc_edges
			WHERE (kind = 'wikilink' OR kind = 'mdlink' OR kind GLOB 'note_link:*') AND src_path IN (%s)
		`, func(rows *sql.Rows) error {
			var src, dst string
			if err := rows.Scan(&src, &dst); err != nil {
				return err
			}
			oldPairs[pair{src, dst}] = struct{}{}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	newPairs := map[pair]struct{}{}
	var out []string
	for _, e := range newEdges {
		src := strings.TrimSpace(e.SrcPath)
		dst := strings.TrimSpace(e.DstPath)
		if _, ok := touchedSet[src]; ok {
			newPairs[pair{src, dst}] = struct{}{}
		} else {
			if src != "" {
				out = append(out, src)
			}
			if dst != "" {
				out = append(out, dst)
			}
		}
	}
	for p := range oldPairs {
		if _, ok := newPairs[p]; !ok && p.dst != "" {
			out = append(out, p.dst)
		}
	}
	for p := range newPairs {
		if _, ok := oldPairs[p]; !ok && p.dst != "" {
			out = append(out, p.dst)
		}
	}
	return normalizeNonEmptyStrings(out), nil
}

func incomingEdgeSourcesForDeletedPathsTx(ctx context.Context, tx *sql.Tx, deletedPaths []string) ([]string, error) {
	deletedPaths = normalizeNonEmptyStrings(deletedPaths)
	if len(deletedPaths) == 0 {
		return nil, nil
	}
	var out []string
	for _, query := range []string{
		`SELECT DISTINCT src_path FROM graph_doc_edges WHERE (kind = 'wikilink' OR kind = 'mdlink' OR kind GLOB 'note_link:*') AND dst_path IN (%s)`,
		`SELECT DISTINCT src_path FROM ontology_edges WHERE dst_path IN (%s)`,
	} {
		if err := queryPathBatches(ctx, tx, deletedPaths, query, func(rows *sql.Rows) error {
			var src string
			if err := rows.Scan(&src); err != nil {
				return err
			}
			out = append(out, src)
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return normalizeNonEmptyStrings(out), nil
}
