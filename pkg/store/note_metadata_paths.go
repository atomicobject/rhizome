package store

import (
	"context"
	"database/sql"
	"fmt"
)

// NoteFolderSnapshot is an atomic read-only snapshot of indexed note paths and
// the metadata readiness and ownership-reconciliation markers governing them.
type NoteFolderSnapshot struct {
	Ready                 bool
	MetadataLoaded        bool
	PendingReconciliation bool
	HasNotesRows          bool
	WriteGeneration       int64
	LoadedAt              int64
	Paths                 []string
}

// NoteFolderPathsSnapshot reads metadata readiness, ownership reconciliation
// state, note-table presence, and (when ready and reconciled) canonical indexed
// note paths inside one read-only SQLite transaction.
func (s *Store) NoteFolderPathsSnapshot(ctx context.Context) (NoteFolderSnapshot, error) {
	if s == nil || s.db == nil {
		return NoteFolderSnapshot{}, fmt.Errorf("store is required")
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return NoteFolderSnapshot{}, err
	}
	defer tx.Rollback()

	state, err := currentNoteMetadataStateTx(ctx, tx)
	if err != nil {
		return NoteFolderSnapshot{}, err
	}
	generation, acknowledged, err := ownershipReconciliationMetadataSnapshot(ctx, tx)
	if err != nil {
		return NoteFolderSnapshot{}, err
	}
	var writeGen int64
	if err := tx.QueryRowContext(ctx, `SELECT value FROM write_generation WHERE id = 1`).Scan(&writeGen); err != nil && err != sql.ErrNoRows {
		return NoteFolderSnapshot{}, err
	}
	snap := NoteFolderSnapshot{
		MetadataLoaded:        state.LoadedAt > 0,
		PendingReconciliation: generation > acknowledged,
		WriteGeneration:       writeGen,
		LoadedAt:              state.LoadedAt,
	}
	if state.Ready && state.LoadedAt > 0 && !snap.PendingReconciliation {
		rows, err := tx.QueryContext(ctx, `
			SELECT path
			FROM notes
			WHERE indexed_at > 0
			ORDER BY path
		`)
		if err != nil {
			return NoteFolderSnapshot{}, err
		}
		var paths []string
		for rows.Next() {
			var path string
			if err := rows.Scan(&path); err != nil {
				_ = rows.Close()
				return NoteFolderSnapshot{}, err
			}
			paths = append(paths, path)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return NoteFolderSnapshot{}, err
		}
		if err := rows.Close(); err != nil {
			return NoteFolderSnapshot{}, err
		}
		snap.Ready = true
		snap.Paths = paths
		if len(paths) > 0 {
			snap.HasNotesRows = true
			return snap, nil
		}
	}

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM notes)`).Scan(&exists); err != nil {
		return NoteFolderSnapshot{}, err
	}
	snap.HasNotesRows = exists != 0
	return snap, nil
}

func (s *Store) CurrentNoteMetadataPaths(ctx context.Context) ([]string, error) {
	state, err := s.GetNoteMetadataState(ctx)
	if err != nil || !state.Ready || state.LoadedAt == 0 {
		return nil, err
	}
	return s.AllNoteMetadataPaths(ctx)
}

// AllNoteMetadataPaths returns materialized note rows without treating metadata
// readiness as a read barrier. Bootstrap replacement uses it to tombstone stale
// rows left behind by an interrupted or outdated derivation.
func (s *Store) AllNoteMetadataPaths(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT path
		FROM notes
		WHERE indexed_at > 0
		ORDER BY path
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		out = append(out, path)
	}
	return out, rows.Err()
}

func (s *Store) CurrentNoteMetadataRowsByPaths(ctx context.Context, paths []string) (map[string]NoteMetadataRow, error) {
	state, err := s.GetNoteMetadataState(ctx)
	if err != nil || !state.Ready || state.LoadedAt == 0 {
		return map[string]NoteMetadataRow{}, err
	}
	paths = normalizeNonEmptyStrings(paths)
	return noteMetadataRowsByPaths(ctx, s.db, paths)
}

// DurableNoteMetadataRowsByPaths returns exactly the requested materialized
// source rows without treating global metadata readiness as a read barrier.
// It is for reconciliation that must rebuild state after ownership transitions
// invalidate readiness; callers must not use it as a derived-fact read API.
func (s *Store) DurableNoteMetadataRowsByPaths(ctx context.Context, paths []string) (map[string]NoteMetadataRow, error) {
	canonical, err := canonicalNoteMetadataPaths(paths)
	if err != nil {
		return nil, err
	}
	return noteMetadataRowsByPaths(ctx, s.db, canonical)
}
