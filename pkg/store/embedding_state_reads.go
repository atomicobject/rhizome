package store

import (
	"context"
	"database/sql"
)

// IntelChunkEmbeddingStates returns chunk hashes for anchors that have embeddings, keyed by owner ID.
func (s *Store) IntelChunkEmbeddingStates(ctx context.Context, ownerIDs []string) (map[string]map[int]string, error) {
	out := make(map[string]map[int]string, len(ownerIDs))
	ids := normalizeNonEmptyStrings(ownerIDs)
	if len(ids) == 0 {
		return out, nil
	}
	err := queryPathBatches(ctx, s.db, ids, `
		SELECT c.owner_id, c.ord, c.content_hash
		FROM intel_chunks c
		JOIN intel_embeddings e ON e.chunk_row_id = c.id
		WHERE c.owner_type = 'anchor' AND c.owner_id IN (%s)
		ORDER BY c.owner_id, c.ord
	`, func(rows *sql.Rows) error {
		var ownerID, hash string
		var ord int
		if err := rows.Scan(&ownerID, &ord, &hash); err != nil {
			return err
		}
		if out[ownerID] == nil {
			out[ownerID] = make(map[int]string)
		}
		if _, ok := out[ownerID][ord]; !ok {
			out[ownerID][ord] = hash
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
