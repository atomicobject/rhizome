package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
)

type intelAnchorMeta struct {
	rowID       int64
	startByte   int64
	endByte     int64
	fingerprint string
}

type movedAnchorSpan struct {
	rowID    int64
	oldStart int64
	oldEnd   int64
	newStart int64
	newEnd   int64
}

func (s *Store) selectIntelAnchorMetaByPathTx(ctx context.Context, tx *sql.Tx, path string) (map[string]intelAnchorMeta, error) {
	rows, err := tx.QueryContext(ctx, `SELECT anchor_id, id, start_byte, end_byte, fingerprint FROM intel_code_anchors WHERE path = ?`, path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]intelAnchorMeta)
	for rows.Next() {
		var anchorID string
		var meta intelAnchorMeta
		if err := rows.Scan(&anchorID, &meta.rowID, &meta.startByte, &meta.endByte, &meta.fingerprint); err != nil {
			return nil, err
		}
		out[anchorID] = meta
	}
	return out, rows.Err()
}

// withdrawIntelAnchorEmbeddingsByRowIDsTx removes current intel_embeddings and
// physical vec0 rows for surviving code anchors whose fingerprint changed, so
// stale vectors cannot remain searchable when the embedding provider is offline.
func withdrawIntelAnchorEmbeddingsByRowIDsTx(ctx context.Context, tx *sql.Tx, changedByID map[string]int64) error {
	if len(changedByID) == 0 {
		return nil
	}
	rowIDs := make([]int64, 0, len(changedByID))
	for _, rowID := range changedByID {
		if rowID > 0 {
			rowIDs = append(rowIDs, rowID)
		}
	}
	if len(rowIDs) == 0 {
		return nil
	}
	slices.Sort(rowIDs)
	rowIDs = slices.Compact(rowIDs)
	for batch := range slices.Chunk(rowIDs, 400) {
		holders := make([]string, len(batch))
		args := make([]any, len(batch))
		for i, id := range batch {
			holders[i] = "?"
			args[i] = id
		}
		inClause := ""
		for i, h := range holders {
			if i > 0 {
				inClause += ","
			}
			inClause += h
		}
		if err := deleteIntelVecRowsQueryTx(ctx, tx, fmt.Sprintf(`
			SELECT e.dimensions, e.chunk_row_id
			FROM intel_embeddings e
			JOIN intel_chunks c ON c.id = e.chunk_row_id
			WHERE c.owner_type = 'anchor' AND c.owner_row_id IN (%s)
		`, inClause), args...); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`
			DELETE FROM intel_embeddings
			WHERE chunk_row_id IN (
				SELECT id FROM intel_chunks
				WHERE owner_type = 'anchor' AND owner_row_id IN (%s)
			)
		`, inClause), args...); err != nil {
			return err
		}
	}
	return nil
}

func syncMovedAnchorChunkSpansTx(ctx context.Context, tx *sql.Tx, movedByID map[string]movedAnchorSpan) error {
	if len(movedByID) == 0 {
		return nil
	}
	moved := make([]movedAnchorSpan, 0, len(movedByID))
	for _, m := range movedByID {
		moved = append(moved, m)
	}
	slices.SortFunc(moved, func(a, b movedAnchorSpan) int {
		if a.rowID < b.rowID {
			return -1
		}
		if a.rowID > b.rowID {
			return 1
		}
		return 0
	})
	var shiftStmt, exactStmt *sql.Stmt
	defer func() {
		if shiftStmt != nil {
			_ = shiftStmt.Close()
		}
		if exactStmt != nil {
			_ = exactStmt.Close()
		}
	}()
	for _, m := range moved {
		if m.rowID <= 0 || m.newStart < 0 || m.newEnd < m.newStart {
			continue
		}
		if (m.newEnd - m.newStart) == (m.oldEnd - m.oldStart) {
			if shiftStmt == nil {
				var err error
				shiftStmt, err = tx.PrepareContext(ctx, `
					UPDATE intel_chunks
					SET start_byte = CASE WHEN start_byte + ? >= 0 THEN start_byte + ? ELSE 0 END,
					    end_byte = CASE WHEN start_byte + ? >= 0 THEN end_byte + ? ELSE end_byte - start_byte END
					WHERE owner_type = 'anchor' AND owner_row_id = ?
				`)
				if err != nil {
					return err
				}
			}
			delta := m.newStart - m.oldStart
			if _, err := shiftStmt.ExecContext(ctx, delta, delta, delta, delta, m.rowID); err != nil {
				return err
			}
			continue
		}
		if exactStmt == nil {
			var err error
			exactStmt, err = tx.PrepareContext(ctx, `
				UPDATE intel_chunks
				SET start_byte = ?, end_byte = ?
				WHERE owner_type = 'anchor' AND owner_row_id = ? AND start_byte = ? AND end_byte = ?
			`)
			if err != nil {
				return err
			}
		}
		if _, err := exactStmt.ExecContext(ctx, m.newStart, m.newEnd, m.rowID, m.oldStart, m.oldEnd); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) selectIntelAnchorIDsByPathTx(ctx context.Context, tx *sql.Tx, path string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT anchor_id FROM intel_code_anchors WHERE path = ?`, path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) selectIntelAnchorRowIDsByPathTx(ctx context.Context, tx *sql.Tx, path string) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM intel_code_anchors WHERE path = ?`, path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func lookupIntelAnchorRowIDTx(ctx context.Context, tx *sql.Tx, anchorID string) (int64, error) {
	var rowID int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM intel_code_anchors WHERE anchor_id = ?`, anchorID).Scan(&rowID)
	return rowID, err
}

func selectIntelAnchorRowIDsByAnchorIDsTx(ctx context.Context, tx *sql.Tx, anchorIDs []string) (map[string]int64, error) {
	anchorIDs = dedupeNonEmptyStrings(anchorIDs)
	if len(anchorIDs) == 0 {
		return map[string]int64{}, nil
	}
	out := make(map[string]int64, len(anchorIDs))
	const batchSize = 400
	for batch := range slices.Chunk(anchorIDs, batchSize) {
		holders, args := placeholders(batch)
		rows, err := tx.QueryContext(ctx, fmt.Sprintf(
			`SELECT anchor_id, id FROM intel_code_anchors WHERE anchor_id IN (%s)`,
			holders,
		), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var anchorID string
			var rowID int64
			if err := rows.Scan(&anchorID, &rowID); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[anchorID] = rowID
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

func lookupIntelSectionRowIDTx(ctx context.Context, tx *sql.Tx, sectionID string) (int64, error) {
	var rowID int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM intel_doc_sections WHERE section_id = ?`, sectionID).Scan(&rowID)
	return rowID, err
}

func lookupOntologyNodeRowIDTx(ctx context.Context, tx *sql.Tx, nodeID string) (int64, error) {
	var rowID int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM ontology_nodes WHERE node_id = ?`, nodeID).Scan(&rowID)
	return rowID, err
}

type intelOwnerRef struct {
	rowID     int64
	ownerType string
}

func lookupIntelOwnerRefTx(ctx context.Context, tx *sql.Tx, ownerID string) (intelOwnerRef, error) {
	if rowID, err := lookupIntelAnchorRowIDTx(ctx, tx, ownerID); err == nil {
		return intelOwnerRef{rowID: rowID, ownerType: "anchor"}, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return intelOwnerRef{}, err
	}
	if rowID, err := lookupIntelSectionRowIDTx(ctx, tx, ownerID); err == nil {
		return intelOwnerRef{rowID: rowID, ownerType: "doc_section"}, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return intelOwnerRef{}, err
	}
	rowID, err := lookupOntologyNodeRowIDTx(ctx, tx, ownerID)
	if err != nil {
		return intelOwnerRef{}, err
	}
	return intelOwnerRef{rowID: rowID, ownerType: "ontology_node"}, nil
}

type intelChunkEmbeddingMeta struct {
	rowID        int64
	existingDims int
}

// Resolve one bounded embedding publication batch inside its write transaction,
// including any previously published embedding dimension for superseded vec0 cleanup.
func lookupIntelChunkEmbeddingMetaTx(ctx context.Context, tx *sql.Tx, chunkIDs []string) (map[string]intelChunkEmbeddingMeta, error) {
	holders, args := placeholders(chunkIDs)
	rows, err := tx.QueryContext(ctx, `
		SELECT c.chunk_id, c.id, COALESCE(e.dimensions, 0)
		FROM intel_chunks c
		LEFT JOIN intel_embeddings e ON e.chunk_row_id = c.id
		WHERE c.chunk_id IN (`+holders+`)
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	meta := make(map[string]intelChunkEmbeddingMeta, len(chunkIDs))
	for rows.Next() {
		var chunkID string
		var rowID int64
		var existingDims int
		if err := rows.Scan(&chunkID, &rowID, &existingDims); err != nil {
			return nil, err
		}
		meta[chunkID] = intelChunkEmbeddingMeta{
			rowID:        rowID,
			existingDims: existingDims,
		}
	}
	return meta, rows.Err()
}
