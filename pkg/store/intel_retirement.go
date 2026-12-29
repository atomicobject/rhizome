package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

func (s *Store) deleteIntelCodeByPathTx(ctx context.Context, tx *sql.Tx, path string) error {
	anchorIDs, anchorRowIDs, err := intelOwnerIDsByPathsTx(ctx, tx, []string{path}, `SELECT anchor_id, id FROM intel_code_anchors WHERE path IN (%s)`)
	if err != nil {
		return err
	}
	if err := s.deleteIntelOwnerArtifactsTx(ctx, tx, "anchor", anchorIDs, anchorRowIDs); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM intel_code_anchors WHERE path = ?`, path); err != nil {
		return err
	}
	return nil
}

func intelOwnerIDsByPathsTx(ctx context.Context, tx *sql.Tx, paths []string, query string) ([]string, []int64, error) {
	var ids []string
	var rowIDs []int64
	err := queryPathBatches(ctx, tx, paths, query, func(rows *sql.Rows) error {
		var id string
		var rowID int64
		if err := rows.Scan(&id, &rowID); err != nil {
			return err
		}
		ids = append(ids, id)
		rowIDs = append(rowIDs, rowID)
		return nil
	})
	return ids, rowIDs, err
}

func (s *Store) deleteIntelDocSectionsByPathsTx(ctx context.Context, tx *sql.Tx, paths []string) error {
	ids, rowIDs, err := intelOwnerIDsByPathsTx(ctx, tx, paths, `SELECT section_id, id FROM intel_doc_sections WHERE path IN (%s)`)
	if err != nil {
		return err
	}
	if err := s.deleteIntelOwnerArtifactsTx(ctx, tx, "doc_section", ids, rowIDs); err != nil {
		return err
	}
	return deleteOwnershipRowsByTextIDsTx(ctx, tx, "intel_doc_sections", "path", "", paths)
}

func (s *Store) deleteIntelOwnerArtifactsTx(ctx context.Context, tx *sql.Tx, kind string, ids []string, rowIDs []int64) error {
	if err := s.deleteIntelChunksByOwnerRowIDsTx(ctx, tx, kind, rowIDs); err != nil {
		return err
	}
	if err := s.deleteIntelEdgesByRowIDsTx(ctx, tx, kind, rowIDs); err != nil {
		return err
	}
	return s.deleteIntelFTSByIDsTx(ctx, tx, kind, ids)
}

func (s *Store) deleteIntelChunksByOwnerRowIDsTx(ctx context.Context, tx *sql.Tx, ownerType string, ownerRowIDs []int64) error {
	for batch := range slices.Chunk(ownerRowIDs, 400) {
		holders := make([]string, len(batch))
		args := make([]any, 0, len(batch)+1)
		args = append(args, ownerType)
		for i, id := range batch {
			holders[i] = "?"
			args = append(args, id)
		}
		inList := strings.Join(holders, ",")
		if err := deleteIntelVecRowsQueryTx(ctx, tx, fmt.Sprintf(`
			SELECT e.dimensions, e.chunk_row_id
			FROM intel_chunks c
			JOIN intel_embeddings e ON e.chunk_row_id = c.id
			WHERE c.owner_type = ? AND c.owner_row_id IN (%s)
		`, inList), args...); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(
			`DELETE FROM intel_chunks WHERE owner_type = ? AND owner_row_id IN (%s)`,
			inList,
		), args...); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) deleteIntelEdgesByRowIDsTx(ctx context.Context, tx *sql.Tx, nodeType string, nodeRowIDs []int64) error {
	if len(nodeRowIDs) == 0 {
		return nil
	}
	if err := deleteIntelEdgesByEndpointTx(ctx, tx, "src", nodeType, nodeRowIDs); err != nil {
		return err
	}
	return deleteIntelEdgesByEndpointTx(ctx, tx, "dst", nodeType, nodeRowIDs)
}

func deleteIntelEdgesByEndpointTx(ctx context.Context, tx *sql.Tx, endpoint, nodeType string, nodeRowIDs []int64) error {
	for batch := range slices.Chunk(nodeRowIDs, 400) {
		args := make([]any, 0, len(batch)+1)
		args = append(args, nodeType)
		for _, id := range batch {
			args = append(args, id)
		}
		stmt := fmt.Sprintf(`DELETE FROM intel_edges WHERE %s_type = ? AND %s_row_id IN (%s)`,
			endpoint, endpoint, sqlPlaceholderList(len(batch)))
		if _, err := tx.ExecContext(ctx, stmt, args...); err != nil {
			return err
		}
	}
	return nil
}
