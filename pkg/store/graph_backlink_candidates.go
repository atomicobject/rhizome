package store

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
)

func valuesPlaceholders(count int) string {
	return strings.TrimSuffix(strings.Repeat("(?),", count), ",")
}

func existingIndexedNotePathsSQL(count int) string {
	// Drive from requested paths -> notes(path) UNIQUE so SQLite seeks
	// sqlite_autoindex_notes_1 rather than scanning idx_notes_indexed_at
	// after ANALYZE on large batches.
	return `
		WITH requested(p) AS (VALUES ` + valuesPlaceholders(count) + `)
		SELECT n.path
		FROM requested r
		CROSS JOIN notes n ON n.path = r.p
		WHERE +n.indexed_at > 0
	`
}

func notePathsByLinkKeysSQL(column string, count int) string {
	// Drive the join from requested VALUES with CROSS JOIN and +indexed_at so
	// SQLite seeks idx_notes_note_key_full / idx_notes_note_key_base at any
	// batch size, with or without ANALYZE.
	return `
		WITH requested(k) AS (VALUES ` + valuesPlaceholders(count) + `)
		SELECT DISTINCT n.path
		FROM requested r
		CROSS JOIN notes n ON n.` + column + ` = r.k
		WHERE +n.indexed_at > 0
	`
}

func noteAliasPathsByKeysSQL(count int) string {
	return `
		WITH requested(k) AS (VALUES ` + valuesPlaceholders(count) + `)
		SELECT DISTINCT n.path
		FROM requested r
		CROSS JOIN note_property_values pv
		  ON pv.property_id = ?
		 AND pv.value_norm = r.k
		JOIN notes n ON n.id = pv.note_id
		WHERE pv.source = ?
		  AND pv.value_kind = ?
		  AND +n.indexed_at > 0
	`
}

func noteAliasesByPathsSQL(count int) string {
	// Drive from requested paths -> notes(path) UNIQUE -> idx_note_property_values_note
	// so alias hydration never scans every alias row in the vault.
	return `
		WITH requested(p) AS (VALUES ` + valuesPlaceholders(count) + `)
		SELECT n.path, pv.value_text
		FROM requested r
		CROSS JOIN notes n ON n.path = r.p
		CROSS JOIN note_property_values pv
		  ON pv.note_id = n.id
		 AND pv.property_id = ?
		 AND pv.source = ?
		WHERE pv.value_kind = ?
		  AND +n.indexed_at > 0
		ORDER BY n.path, pv.list_ordinal, pv.value_text
	`
}

// ExistingIndexedNotePaths returns the subset of notePaths currently present as
// indexed rows in notes, seeking the UNIQUE path index at any batch size.
func (s *Store) ExistingIndexedNotePaths(ctx context.Context, notePaths []string) (map[string]struct{}, error) {
	state, err := s.GetNoteMetadataState(ctx)
	if err != nil || !state.Ready || state.LoadedAt == 0 {
		return map[string]struct{}{}, err
	}
	notePaths = normalizeNonEmptyStrings(notePaths)
	if len(notePaths) == 0 {
		return map[string]struct{}{}, nil
	}
	existing := make(map[string]struct{}, len(notePaths))
	for start := 0; start < len(notePaths); start += sqliteValuesBatchMaxParams {
		batch := notePaths[start:min(start+sqliteValuesBatchMaxParams, len(notePaths))]
		rows, err := s.db.QueryContext(ctx, existingIndexedNotePathsSQL(len(batch)), sliceAny(batch)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var notePath string
			if err := rows.Scan(&notePath); err != nil {
				_ = rows.Close()
				return nil, err
			}
			existing[notePath] = struct{}{}
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return existing, nil
}

// NotePathsByLinkKeys returns every indexed note whose normalized full key or
// base key matches one of the supplied LinkKey values. Each index is sought
// separately so SQLite keeps index seeks at any batch size and applies no cap.
func (s *Store) NotePathsByLinkKeys(ctx context.Context, keys []string) ([]string, error) {
	state, err := s.GetNoteMetadataState(ctx)
	if err != nil || !state.Ready || state.LoadedAt == 0 {
		return nil, err
	}
	keys = normalizeNonEmptyStrings(keys)
	if len(keys) == 0 {
		return nil, nil
	}
	candidates := make(map[string]struct{})
	for _, column := range []string{"note_key_full", "note_key_base"} {
		for start := 0; start < len(keys); start += sqliteValuesBatchMaxParams {
			batch := keys[start:min(start+sqliteValuesBatchMaxParams, len(keys))]
			rows, err := s.db.QueryContext(ctx, notePathsByLinkKeysSQL(column, len(batch)), sliceAny(batch)...)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				var notePath string
				if err := rows.Scan(&notePath); err != nil {
					_ = rows.Close()
					return nil, err
				}
				candidates[notePath] = struct{}{}
			}
			err = rows.Err()
			_ = rows.Close()
			if err != nil {
				return nil, err
			}
		}
	}
	out := make([]string, 0, len(candidates))
	for notePath := range candidates {
		out = append(out, notePath)
	}
	sort.Strings(out)
	return out, nil
}

// NoteAliasPathsByKeys returns every indexed note declaring a frontmatter
// alias whose normalized LinkKey matches one of the supplied keys.
func (s *Store) NoteAliasPathsByKeys(ctx context.Context, keys []string) ([]string, error) {
	state, err := s.GetNoteMetadataState(ctx)
	if err != nil || !state.Ready || state.LoadedAt == 0 {
		return nil, err
	}
	keys = normalizeNonEmptyStrings(keys)
	if len(keys) == 0 {
		return nil, nil
	}
	propertyID, ok, err := s.aliasPropertyID(ctx)
	if err != nil || !ok {
		return nil, err
	}

	candidates := make(map[string]struct{})
	const batchLimit = sqliteValuesBatchMaxParams - 3
	for start := 0; start < len(keys); start += batchLimit {
		batch := keys[start:min(start+batchLimit, len(keys))]
		args := make([]any, 0, len(batch)+3)
		args = append(args, sliceAny(batch)...)
		args = append(args, propertyID, int(NotePropertySourceFrontmatter), int(NotePropertyValueString))
		rows, err := s.db.QueryContext(ctx, noteAliasPathsByKeysSQL(len(batch)), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var notePath string
			if err := rows.Scan(&notePath); err != nil {
				_ = rows.Close()
				return nil, err
			}
			candidates[notePath] = struct{}{}
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, err
		}
	}
	out := make([]string, 0, len(candidates))
	for notePath := range candidates {
		out = append(out, notePath)
	}
	sort.Strings(out)
	return out, nil
}

// NoteAliasesByPaths returns frontmatter aliases keyed by path for only the
// requested indexed notes, driving from the requested paths to seek note_id.
func (s *Store) NoteAliasesByPaths(ctx context.Context, notePaths []string) (map[string][]string, error) {
	state, err := s.GetNoteMetadataState(ctx)
	if err != nil || !state.Ready || state.LoadedAt == 0 {
		return map[string][]string{}, err
	}
	notePaths = normalizeNonEmptyStrings(notePaths)
	if len(notePaths) == 0 {
		return map[string][]string{}, nil
	}
	propertyID, ok, err := s.aliasPropertyID(ctx)
	if err != nil || !ok {
		return map[string][]string{}, err
	}

	out := make(map[string][]string, len(notePaths))
	const batchLimit = sqliteValuesBatchMaxParams - 3
	for start := 0; start < len(notePaths); start += batchLimit {
		batch := notePaths[start:min(start+batchLimit, len(notePaths))]
		args := make([]any, 0, len(batch)+3)
		args = append(args, sliceAny(batch)...)
		args = append(args, propertyID, int(NotePropertySourceFrontmatter), int(NotePropertyValueString))
		rows, err := s.db.QueryContext(ctx, noteAliasesByPathsSQL(len(batch)), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var notePath, valueText string
			if err := rows.Scan(&notePath, &valueText); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if alias := strings.TrimSpace(valueText); alias != "" {
				out[notePath] = append(out[notePath], alias)
			}
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) aliasPropertyID(ctx context.Context) (int64, bool, error) {
	var propertyID int64
	err := s.db.QueryRowContext(ctx, `SELECT property_id FROM property_keys WHERE property_name = 'aliases'`).Scan(&propertyID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return propertyID, true, nil
}
