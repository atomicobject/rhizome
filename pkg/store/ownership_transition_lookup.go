package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

type ownershipBatch struct {
	transitionedPaths []string
	retirePaths       []string
	codePaths         []string
	notePaths         []string
	sources           []NoteMetadataRow
	upgrades          []NoteMetadataRow
}

// Classify against the same snapshot that will be retired. In particular,
// a stale or co-owned row must never qualify for a version-only upgrade.
func ownershipEffectiveTransitionsTx(ctx context.Context, tx *sql.Tx, transitions []OwnershipTransition) (ownershipBatch, error) {
	states, err := ownershipCurrentStatesTx(ctx, tx, transitions)
	if err != nil {
		return ownershipBatch{}, err
	}
	var batch ownershipBatch
	for _, transition := range transitions {
		path := transition.Path
		current := states[path]
		row := current.note
		if transition.UpgradeProjectionInPlace {
			source := transition.Note
			if !current.canRefreshNote(source.FormatID) || row.ContentHash != source.ContentHash {
				return ownershipBatch{}, fmt.Errorf("current note owner changed before projection upgrade of %q", path)
			}
			if row.Projection.ProviderVersion == source.ProviderVersion && row.Projection.ProjectionVersion == source.ProjectionVersion {
				continue
			}
			row.Projection.ProviderVersion = source.ProviderVersion
			row.Projection.ProjectionVersion = source.ProjectionVersion
			row.Projection.Status = NoteProjectionStatusStale
			row.Projection.UpdatedAt = source.ObservedAt
			batch.upgrades = append(batch.upgrades, row)
			batch.transitionedPaths = append(batch.transitionedPaths, path)
			continue
		}
		if transition.Target == OwnershipTargetNote {
			source := *transition.Note
			if current.hasIndexedNoteOnly() && (ownershipSourceStateMatchesRow(source, row) ||
				ownershipSourceObservationMatchesRow(source, row) || ownershipPreparedCurrentMatchesRow(source, row)) {
				continue
			}
			batch.sources = append(batch.sources, ownershipNoteSourceRow(path, source))
		}
		batch.transitionedPaths = append(batch.transitionedPaths, path)
		batch.retirePaths = append(batch.retirePaths, path)
		if current.codeOwned {
			batch.codePaths = append(batch.codePaths, normalizeCodeLookupPath(path))
		}
		if current.noteFound {
			batch.notePaths = append(batch.notePaths, path)
		}
	}
	return batch, nil
}

type ownershipCurrentState struct {
	note      NoteMetadataRow
	noteFound bool
	codeOwned bool
}

// Unindexed placeholders still need retirement, but cannot establish
// ownership for a no-op, a scoped refresh or a version upgrade.
func (state ownershipCurrentState) hasIndexedNoteOnly() bool {
	return state.noteFound && state.note.IndexedAt > 0 && !state.codeOwned
}

func (state ownershipCurrentState) canRefreshNote(formatID string) bool {
	row := state.note
	return state.hasIndexedNoteOnly() && row.Projection.Status == NoteProjectionStatusCurrent &&
		row.FormatID == formatID && row.ContentHash != "" && row.ContentHash == row.Projection.SourceContentHash
}

func ownershipCurrentStatesTx(ctx context.Context, tx *sql.Tx, transitions []OwnershipTransition) (map[string]ownershipCurrentState, error) {
	states := make(map[string]ownershipCurrentState, len(transitions))
	for batch := range slices.Chunk(transitions, 400) {
		args := make([]any, 0, len(batch)*2)
		for _, transition := range batch {
			args = append(args, transition.Path, normalizeCodeLookupPath(transition.Path))
		}
		rows, err := tx.QueryContext(ctx, ownershipCurrentStatesSQL(len(batch)), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var path string
			var codeOwned, noteFound bool
			var note NoteMetadataRow
			if err := rows.Scan(
				&path, &codeOwned, &noteFound,
				&note.NoteID, &note.Path, &note.Title, &note.ContentHash, &note.IndexerVersion,
				&note.Mtime, &note.Size, &note.IndexedAt, &note.FormatID,
				&note.Projection.ProviderVersion, &note.Projection.ProjectionVersion, &note.Projection.SourceContentHash,
				&note.Projection.Status, &note.Projection.DiagnosticCode, &note.Projection.DiagnosticDetail, &note.Projection.UpdatedAt,
			); err != nil {
				_ = rows.Close()
				return nil, err
			}
			states[path] = ownershipCurrentState{note: note, noteFound: noteFound, codeOwned: codeOwned}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return states, nil
}

// ownershipCurrentStatesSQL reads n requested paths. LEFT JOIN keeps the
// requested rows as the outer loop, so each path seeks notes by path.
func ownershipCurrentStatesSQL(n int) string {
	return fmt.Sprintf(`
			WITH requested(path, code_path) AS (VALUES %s)
			SELECT requested.path,
				EXISTS(SELECT 1 FROM files WHERE files.path = requested.code_path) OR EXISTS(SELECT 1 FROM code_ref_files WHERE code_ref_files.path = requested.code_path),
				n.id IS NOT NULL,
				COALESCE(n.id, 0), requested.path, COALESCE(n.title, ''), COALESCE(n.content_hash, ''), COALESCE(n.indexer_version, ''),
				COALESCE(n.mtime, 0), COALESCE(n.size, 0), COALESCE(n.indexed_at, 0), COALESCE(n.format_id, 'markdown'),
				COALESCE(p.provider_version, ''), COALESCE(p.projection_version, ''), COALESCE(p.source_content_hash, ''),
				COALESCE(p.status, 'stale'), COALESCE(p.diagnostic_code, ''), COALESCE(p.diagnostic_detail, ''), COALESCE(p.updated_at, 0)
			FROM requested
			LEFT JOIN notes n ON n.path = requested.path
			LEFT JOIN note_projection_state p ON p.note_id = n.id
		`, strings.TrimSuffix(strings.Repeat("(?, ?),", n), ","))
}
