package store

import (
	"context"
	"database/sql"
	"errors"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"sort"
)

// EmbeddingsByChunkIDs returns embeddings keyed by chunk ID.
func (s *Store) EmbeddingsByChunkIDs(ctx context.Context, chunkIDs []string) (map[string]embeddings.Embedding, error) {
	ids := normalizeNonEmptyStrings(chunkIDs)
	if len(ids) == 0 {
		return map[string]embeddings.Embedding{}, nil
	}
	if err := s.requireIntelVecPrimary(ctx); err != nil {
		return nil, err
	}

	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	out := make(map[string]embeddings.Embedding, len(ids))

	type chunkMeta struct {
		rowID int64
		dims  int
	}
	metaByID := make(map[string]chunkMeta, len(ids))
	err = queryPathBatches(ctx, tx, ids, `
		SELECT chunk_id, chunk_row_id, dimensions
		FROM intel_embeddings
		WHERE chunk_id IN (%s)
	`, func(rows *sql.Rows) error {
		var id string
		var meta chunkMeta
		if err := rows.Scan(&id, &meta.rowID, &meta.dims); err != nil {
			return err
		}
		if meta.dims > 0 {
			metaByID[id] = meta
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	grouped := make(map[int]map[int64]string)
	for id, meta := range metaByID {
		if grouped[meta.dims] == nil {
			grouped[meta.dims] = make(map[int64]string)
		}
		grouped[meta.dims][meta.rowID] = id
	}

	dimsList := make([]int, 0, len(grouped))
	for dims := range grouped {
		dimsList = append(dimsList, dims)
	}
	sort.Ints(dimsList)

	for _, dims := range dimsList {
		groupedIDs := grouped[dims]
		table := intelVecTableName(dims)
		exists, err := tableExistsQuery(ctx, tx, table)
		if err != nil {
			return nil, err
		}
		if !exists {
			continue
		}
		rowIDs := make([]int64, 0, len(groupedIDs))
		for rowID := range groupedIDs {
			rowIDs = append(rowIDs, rowID)
		}
		sort.Slice(rowIDs, func(i, j int) bool { return rowIDs[i] < rowIDs[j] })

		// sqlite-vec v0.1.6 falls back to a full shadow-table scan for
		// `WHERE chunk_id IN (...)`; use scalar point lookups inside one read tx.
		stmt, err := tx.PrepareContext(ctx, `SELECT embedding FROM `+table+` WHERE chunk_id = ?`)
		if err != nil {
			return nil, err
		}
		for _, rowID := range rowIDs {
			var blob []byte
			err := stmt.QueryRowContext(ctx, rowID).Scan(&blob)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				_ = stmt.Close()
				return nil, err
			}
			if len(blob) == 0 {
				continue
			}
			out[groupedIDs[rowID]] = bytesToEmbed(blob)
		}
		if err := stmt.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}
