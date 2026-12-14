package store

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"slices"
	"strings"
)

func staleOntologyNodeIDs(rows *sql.Rows, keep map[string]struct{}) ([]string, error) {
	defer rows.Close()
	var staleIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if _, ok := keep[id]; !ok {
			staleIDs = append(staleIDs, id)
		}
	}
	return staleIDs, rows.Err()
}

func deleteStaleOntologyNodesFullTx(ctx context.Context, tx *sql.Tx, nodes []readmodel.NodeRow) error {
	keep := make(map[string]struct{}, len(nodes))
	for _, node := range nodes {
		// Match the rows insertOntologyNodesTx will actually publish.
		if strings.TrimSpace(node.NotePath) == "" || strings.TrimSpace(node.NodeRefJSON) == "" {
			continue
		}
		if id := strings.TrimSpace(node.NodeID); id != "" {
			keep[id] = struct{}{}
		}
	}
	if len(keep) == 0 {
		_, err := tx.ExecContext(ctx, `DELETE FROM ontology_nodes`)
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT node_id FROM ontology_nodes`)
	if err != nil {
		return err
	}
	stale, err := staleOntologyNodeIDs(rows, keep)
	if err != nil || len(stale) == 0 {
		return err
	}
	for batch := range slices.Chunk(stale, 400) {
		holders, args := placeholders(batch)
		if _, err := tx.ExecContext(ctx, `DELETE FROM ontology_nodes WHERE node_id IN (`+holders+`)`, args...); err != nil {
			return err
		}
	}
	return nil
}

// The final catalog is the indexed keep set. Validation can leave chunks
// without a node, or a returning node with a different integer row ID.
func reconcileOntologyChunkOwnersTx(ctx context.Context, tx *sql.Tx) error {
	if err := deleteIntelVecRowsQueryTx(ctx, tx, `
		SELECT e.dimensions, e.chunk_row_id
		FROM intel_chunks c
		JOIN intel_embeddings e ON e.chunk_row_id = c.id
		WHERE c.owner_type = 'ontology_node'
		  AND (c.owner_id NOT IN (SELECT node_id FROM ontology_nodes)
		       OR c.chunk_id IN (SELECT chunk_id FROM ontology_node_embedding_state
		           WHERE node_id NOT IN (SELECT node_id FROM ontology_nodes)))
	`); err != nil {
		return err
	}
	for _, stmt := range []string{
		`DELETE FROM intel_chunks WHERE owner_type = 'ontology_node'
			AND (owner_id NOT IN (SELECT node_id FROM ontology_nodes)
				OR chunk_id IN (SELECT chunk_id FROM ontology_node_embedding_state
					WHERE node_id NOT IN (SELECT node_id FROM ontology_nodes)))`,
		`DELETE FROM ontology_node_embedding_state WHERE node_id NOT IN (SELECT node_id FROM ontology_nodes)`,
		`UPDATE intel_chunks AS c SET owner_row_id = n.id FROM ontology_nodes AS n
			WHERE c.owner_type = 'ontology_node' AND c.owner_id = n.node_id AND c.owner_row_id IS NOT n.id`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

func deleteStaleOntologyNodesForPathsTx(ctx context.Context, tx *sql.Tx, notePaths []string, nodes []readmodel.NodeRow, preserveSemantic bool) error {
	notePaths = normalizeNonEmptyStrings(notePaths)
	if len(notePaths) == 0 {
		return nil
	}
	keep := make(map[string]struct{}, len(nodes))
	for _, node := range nodes {
		if id := strings.TrimSpace(node.NodeID); id != "" {
			keep[id] = struct{}{}
		}
	}
	for batch := range slices.Chunk(notePaths, 400) {
		holders, args := placeholders(batch)
		rows, err := tx.QueryContext(ctx, fmt.Sprintf(
			`SELECT node_id FROM ontology_nodes WHERE note_path IN (%s)`,
			holders,
		), args...)
		if err != nil {
			return err
		}
		staleIDs, err := staleOntologyNodeIDs(rows, keep)
		if err != nil {
			return err
		}
		for idBatch := range slices.Chunk(staleIDs, 400) {
			idHolders, idArgs := placeholders(idBatch)
			if !preserveSemantic {
				if err := deleteIntelVecRowsQueryTx(ctx, tx, fmt.Sprintf(`
					SELECT e.dimensions, e.chunk_row_id
					FROM intel_chunks c
					JOIN intel_embeddings e ON e.chunk_row_id = c.id
					WHERE c.owner_type = 'ontology_node'
					  AND c.owner_id IN (%s)
				`, idHolders), idArgs...); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, fmt.Sprintf(
					`DELETE FROM ontology_node_embedding_state
					 WHERE node_id IN (%s)`,
					idHolders,
				), idArgs...); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, fmt.Sprintf(
					`DELETE FROM intel_chunks
					 WHERE owner_type = 'ontology_node'
					   AND owner_id IN (%s)`,
					idHolders,
				), idArgs...); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, fmt.Sprintf(
				`DELETE FROM ontology_nodes WHERE node_id IN (%s)`,
				idHolders,
			), idArgs...); err != nil {
				return err
			}
		}
		if preserveSemantic {
			continue
		}
		// Semantic-preserving direct saves (e.g. validation projection) delete
		// ontology_nodes while keeping ontology_node_embedding_state and
		// intel_chunks. Retire any remaining orphaned semantic rows for these
		// note paths directly by chunk_id so they cannot survive node deletion.
		if err := deleteOrphanOntologyEmbeddingStatesForPathsTx(ctx, tx, holders, args, keep); err != nil {
			return err
		}
	}
	return nil
}

func deleteOrphanOntologyEmbeddingStatesForPathsTx(ctx context.Context, tx *sql.Tx, holders string, args []any, keep map[string]struct{}) error {
	rows, err := tx.QueryContext(ctx, fmt.Sprintf(
		`SELECT chunk_id, node_id FROM ontology_node_embedding_state WHERE note_path IN (%s)`,
		holders,
	), args...)
	if err != nil {
		return err
	}
	var staleChunkIDs []string
	for rows.Next() {
		var chunkID, nodeID string
		if err := rows.Scan(&chunkID, &nodeID); err != nil {
			rows.Close()
			return err
		}
		if _, ok := keep[nodeID]; !ok {
			staleChunkIDs = append(staleChunkIDs, chunkID)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for chunkBatch := range slices.Chunk(staleChunkIDs, 400) {
		chunkHolders, chunkArgs := placeholders(chunkBatch)
		if err := deleteIntelVecRowsQueryTx(ctx, tx, fmt.Sprintf(`
			SELECT e.dimensions, e.chunk_row_id
			FROM intel_chunks c
			JOIN intel_embeddings e ON e.chunk_row_id = c.id
			WHERE c.owner_type = 'ontology_node'
			  AND c.chunk_id IN (%s)
		`, chunkHolders), chunkArgs...); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(
			`DELETE FROM ontology_node_embedding_state WHERE chunk_id IN (%s)`,
			chunkHolders,
		), chunkArgs...); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(
			`DELETE FROM intel_chunks WHERE owner_type = 'ontology_node' AND chunk_id IN (%s)`,
			chunkHolders,
		), chunkArgs...); err != nil {
			return err
		}
	}
	return nil
}
