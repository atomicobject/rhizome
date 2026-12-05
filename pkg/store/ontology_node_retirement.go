package store

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"slices"
	"strings"
)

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
		var staleIDs []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			if _, ok := keep[id]; !ok {
				staleIDs = append(staleIDs, id)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for idBatch := range slices.Chunk(staleIDs, 400) {
			idHolders, idArgs := placeholders(idBatch)
			if !preserveSemantic {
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
