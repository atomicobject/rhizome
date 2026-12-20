package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

type existingNoteStampState struct {
	contentHash       string
	formatID          string
	indexerVersion    string
	status            string
	providerVersion   string
	projectionVersion string
	sourceContentHash string
}

func loadExistingNoteStampStates(ctx context.Context, tx *sql.Tx, paths []string) (map[string]existingNoteStampState, error) {
	out := make(map[string]existingNoteStampState, len(paths))
	for start := 0; start < len(paths); start += sqliteValuesBatchMaxParams {
		end := min(start+sqliteValuesBatchMaxParams, len(paths))
		batch := paths[start:end]
		holders := strings.TrimSuffix(strings.Repeat("?,", len(batch)), ",")
		rows, err := tx.QueryContext(ctx, fmt.Sprintf(`
			SELECT n.path, n.content_hash, n.format_id, n.indexer_version,
			       ps.status, ps.provider_version, ps.projection_version, ps.source_content_hash
			FROM notes n
			JOIN note_projection_state ps ON ps.note_id = n.id
			WHERE n.path IN (%s)
		`, holders), sliceAny(batch)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var path string
			var st existingNoteStampState
			if err := rows.Scan(
				&path, &st.contentHash, &st.formatID, &st.indexerVersion,
				&st.status, &st.providerVersion, &st.projectionVersion, &st.sourceContentHash,
			); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[path] = st
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

func upsertMetadataNotes(ctx context.Context, tx *sql.Tx, notes []NoteMetadataRow, loadedAt int64) (map[string]int64, error) {
	noteIDs := make(map[string]int64, len(notes))
	if len(notes) == 0 {
		return noteIDs, nil
	}
	paths := make([]string, 0, len(notes))
	seen := make(map[string]struct{}, len(notes))
	for _, note := range notes {
		path := strings.TrimSpace(note.Path)
		if path == "" {
			continue
		}
		if _, ok := seen[path]; ok {
			continue
		}
		seen[path] = struct{}{}
		paths = append(paths, path)
	}
	existing, err := loadExistingNoteStampStates(ctx, tx, paths)
	if err != nil {
		return nil, err
	}
	values := make([][]any, 0, len(notes))
	for _, note := range notes {
		path := strings.TrimSpace(note.Path)
		if path == "" {
			continue
		}
		formatID := normalizeNoteFormatID(note.FormatID)
		state, err := normalizeNoteProjectionState(note.Projection, note.ContentHash, loadedAt)
		if err != nil {
			return nil, fmt.Errorf("note projection state for %s: %w", note.Path, err)
		}
		indexerVersion := ""
		if prev, ok := existing[path]; ok &&
			prev.contentHash == note.ContentHash &&
			prev.formatID == formatID &&
			prev.status == string(state.Status) &&
			prev.providerVersion == state.ProviderVersion &&
			prev.projectionVersion == state.ProjectionVersion &&
			prev.sourceContentHash == state.SourceContentHash {
			indexerVersion = prev.indexerVersion
		}
		fullKey, baseKey, pathLen := noteLookupKeys(path)
		values = append(values, []any{path, note.Title, note.ContentHash, indexerVersion, note.Mtime, note.Size, loadedAt, fullKey, baseKey, pathLen, firstSegmentNorm(path), formatID})
	}
	if err := execValuesBatch(ctx, tx, `
		INSERT INTO notes(path, title, content_hash, indexer_version, mtime, size, indexed_at, note_key_full, note_key_base, path_len, first_segment_norm, format_id)
		VALUES
	`, values, 12, `
		ON CONFLICT(path) DO UPDATE SET
			title = excluded.title,
			content_hash = excluded.content_hash,
			indexer_version = excluded.indexer_version,
			mtime = excluded.mtime,
			size = excluded.size,
			indexed_at = excluded.indexed_at,
			note_key_full = excluded.note_key_full,
			note_key_base = excluded.note_key_base,
			path_len = excluded.path_len,
			first_segment_norm = excluded.first_segment_norm,
			format_id = excluded.format_id
	`); err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return noteIDs, nil
	}
	return selectIDsByValues(ctx, tx, "notes", "id", "path", paths)
}

func upsertNoteProjectionStates(ctx context.Context, tx *sql.Tx, noteIDs map[string]int64, notes []NoteMetadataRow, loadedAt int64) error {
	values := make([][]any, 0, len(notes))
	for _, note := range notes {
		noteID, ok := noteIDs[strings.TrimSpace(note.Path)]
		if !ok {
			continue
		}
		state, err := normalizeNoteProjectionState(note.Projection, note.ContentHash, loadedAt)
		if err != nil {
			return fmt.Errorf("note projection state for %s: %w", note.Path, err)
		}
		values = append(values, []any{
			noteID,
			state.ProviderVersion,
			state.ProjectionVersion,
			state.SourceContentHash,
			string(state.Status),
			state.DiagnosticCode,
			state.DiagnosticDetail,
			state.UpdatedAt,
		})
	}
	return execValuesBatch(ctx, tx, `
		INSERT INTO note_projection_state(
			note_id, provider_version, projection_version, source_content_hash,
			status, diagnostic_code, diagnostic_detail, updated_at
		) VALUES
	`, values, 8, `
		ON CONFLICT(note_id) DO UPDATE SET
			provider_version = excluded.provider_version,
			projection_version = excluded.projection_version,
			source_content_hash = excluded.source_content_hash,
			status = excluded.status,
			diagnostic_code = excluded.diagnostic_code,
			diagnostic_detail = excluded.diagnostic_detail,
			updated_at = excluded.updated_at
	`)
}

func normalizeNoteFormatID(formatID string) string {
	if formatID = strings.TrimSpace(formatID); formatID != "" {
		return strings.ToLower(formatID)
	}
	return "markdown"
}

func normalizeNoteProjectionState(state NoteProjectionState, contentHash string, loadedAt int64) (NoteProjectionState, error) {
	if state.Status == "" {
		state.Status = NoteProjectionStatusStale
	}
	state.ProviderVersion = strings.TrimSpace(state.ProviderVersion)
	state.ProjectionVersion = strings.TrimSpace(state.ProjectionVersion)
	state.SourceContentHash = strings.TrimSpace(state.SourceContentHash)
	contentHash = strings.TrimSpace(contentHash)
	state.DiagnosticCode = strings.TrimSpace(state.DiagnosticCode)
	state.DiagnosticDetail = strings.TrimSpace(state.DiagnosticDetail)
	switch state.Status {
	case NoteProjectionStatusFatal:
		if state.DiagnosticCode == "" || state.DiagnosticDetail == "" {
			return NoteProjectionState{}, fmt.Errorf("fatal projections require non-empty diagnostic code and detail")
		}
		if state.ProviderVersion == "" || state.ProjectionVersion == "" {
			return NoteProjectionState{}, fmt.Errorf("fatal projections require non-empty provider and projection versions")
		}
		if state.SourceContentHash != contentHash {
			return NoteProjectionState{}, fmt.Errorf("fatal projection source hash must match the note content hash when source is available")
		}
	case NoteProjectionStatusCurrent:
		if state.DiagnosticCode != "" || state.DiagnosticDetail != "" {
			return NoteProjectionState{}, fmt.Errorf("%s projections must not retain a blocking diagnostic", state.Status)
		}
		if state.ProviderVersion == "" || state.ProjectionVersion == "" {
			return NoteProjectionState{}, fmt.Errorf("current projections require non-empty provider and projection versions")
		}
		if contentHash == "" || state.SourceContentHash != contentHash {
			return NoteProjectionState{}, fmt.Errorf("current projection source hash must match the note content hash")
		}
	case NoteProjectionStatusStale:
		if state.DiagnosticCode != "" || state.DiagnosticDetail != "" {
			return NoteProjectionState{}, fmt.Errorf("%s projections must not retain a blocking diagnostic", state.Status)
		}
	default:
		return NoteProjectionState{}, fmt.Errorf("unsupported status %q", state.Status)
	}
	if state.UpdatedAt == 0 {
		state.UpdatedAt = loadedAt
	}
	if state.UpdatedAt < 0 {
		return NoteProjectionState{}, fmt.Errorf("updated_at must not be negative")
	}
	return state, nil
}

// StampNoteIndexerVersion records version on every listed note path that does
// not already carry it. Structural publication invokes this before ontology
// readiness certification so non-Markdown and fatal notes carry the same
// publication marker as ingested Markdown notes.
func (s *Store) StampNoteIndexerVersion(ctx context.Context, paths []string, version string) error {
	paths = normalizeNonEmptyStrings(paths)
	if len(paths) == 0 || strings.TrimSpace(version) == "" {
		return nil
	}
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		cp, err := captureActiveCheckpointOnlyTx(ctx, tx, -1)
		if err != nil {
			return err
		}
		if cp.Valid {
			if err := recordPendingPriorStateTx(ctx, tx, &cp, paths); err != nil {
				return err
			}
		}
		// The notes trigger clears readiness even for a version-only stamp.
		// Restore the matching proof before commit so readers see no gap.
		proof, provider, err := currentTouchReadiness(ctx, tx)
		if err != nil {
			return err
		}
		var stamped int64
		const batchSize = 400
		for start := 0; start < len(paths); start += batchSize {
			end := min(start+batchSize, len(paths))
			batch := paths[start:end]
			holders := strings.TrimSuffix(strings.Repeat("?,", len(batch)), ",")
			args := make([]any, 0, len(batch)+2)
			args = append(args, version)
			for _, p := range batch {
				args = append(args, p)
			}
			args = append(args, version)
			result, err := tx.ExecContext(ctx, fmt.Sprintf(
				`UPDATE notes SET indexer_version = ? WHERE path IN (%s) AND indexer_version <> ?`,
				holders,
			), args...)
			if err != nil {
				return err
			}
			affected, err := result.RowsAffected()
			if err != nil {
				return err
			}
			stamped += affected
		}
		if cp.Valid {
			if err := writeOntologyReadinessCheckpointTx(ctx, tx, cp); err != nil {
				return err
			}
		}
		if proof.Ready && stamped > 0 {
			return writeOntologyReadinessTx(ctx, tx, proof, provider, false)
		}
		return nil
	})
}
