package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"sort"
	"strings"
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

	const batchSize = 400
	out := make(map[string]embeddings.Embedding, len(ids))

	type chunkMeta struct {
		rowID int64
		dims  int
	}
	metaByID := make(map[string]chunkMeta, len(ids))
	for start := 0; start < len(ids); start += batchSize {
		end := start + batchSize
		if end > len(ids) {
			end = len(ids)
		}
		batch := ids[start:end]
		holders := strings.Repeat("?,", len(batch))
		holders = strings.TrimSuffix(holders, ",")
		query := fmt.Sprintf(`
			SELECT chunk_id, chunk_row_id, dimensions
			FROM intel_embeddings
			WHERE chunk_id IN (%s)
		`, holders)
		args := make([]any, 0, len(batch))
		for _, id := range batch {
			args = append(args, id)
		}
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			var rowID int64
			var dims int
			if err := rows.Scan(&id, &rowID, &dims); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if dims <= 0 {
				continue
			}
			metaByID[id] = chunkMeta{rowID: rowID, dims: dims}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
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
			if id, ok := groupedIDs[rowID]; ok {
				out[id] = bytesToEmbed(blob)
			}
		}
		if err := stmt.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}
