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
		  AND +n.indexed_at > 0
	`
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
	var propertyID int64
	err = s.db.QueryRowContext(ctx, `SELECT property_id FROM property_keys WHERE property_name = 'aliases'`).Scan(&propertyID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	candidates := make(map[string]struct{})
	const batchLimit = sqliteValuesBatchMaxParams - 2
	for start := 0; start < len(keys); start += batchLimit {
		batch := keys[start:min(start+batchLimit, len(keys))]
		args := make([]any, 0, len(batch)+2)
		args = append(args, sliceAny(batch)...)
		args = append(args, propertyID, int(NotePropertySourceFrontmatter))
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
