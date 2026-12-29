package store

import (
	"context"
	"database/sql"
	"slices"
)

// NotePathsByAnchorIDs returns defining note paths for anchor IDs in one store
// read. Validation uses this to attach vault-relative source paths without a
// per-anchor query loop.
func (s *Store) NotePathsByAnchorIDs(ctx context.Context, anchorIDs []int64) (map[int64][]string, error) {
	result := make(map[int64][]string)
	if len(anchorIDs) == 0 {
		return result, nil
	}
	ids := slices.Clone(anchorIDs)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	err := queryInBatches(ctx, s.db, ids, sqliteValuesBatchMaxParams, func(holders string, batch []any) (string, []any) {
		return `
			SELECT na.anchor_id, n.path
			FROM note_anchors na
			JOIN notes n ON n.id = na.note_id
			WHERE na.anchor_id IN (` + holders + `)
			ORDER BY na.anchor_id, n.path
		`, batch
	}, func(rows *sql.Rows) error {
		var anchorID int64
		var path string
		if err := rows.Scan(&anchorID, &path); err != nil {
			return err
		}
		result[anchorID] = append(result[anchorID], path)
		return nil
	})
	if err != nil {
		return nil, err
	}
	for anchorID, paths := range result {
		slices.Sort(paths)
		result[anchorID] = slices.Compact(paths)
	}
	return result, nil
}
