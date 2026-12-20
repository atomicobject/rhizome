package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
)

func validateRefreshInPlaceBatch(transitions []OwnershipTransition) error {
	anyRefresh := false
	allRefresh := true
	for _, transition := range transitions {
		if transition.RefreshInPlace {
			anyRefresh = true
		} else {
			allRefresh = false
		}
	}
	if anyRefresh && !allRefresh {
		return fmt.Errorf("in-place refresh requires all transitions in the batch to be prepared current notes")
	}
	return nil
}

func recordOwnershipRetirePendingTx(ctx context.Context, tx *sql.Tx, cp *OntologyReadinessCheckpoint, retirePaths, affectedSources []string) error {
	if cp == nil || !cp.Valid {
		return nil
	}
	pending := slices.Concat(retirePaths, affectedSources)
	// deleteOwnershipOntologyForPathsTx deletes ontology_edges where dst_path
	// is in retirePaths, and deleteOwnershipLinksTx deletes outgoing graph_doc_edges
	// where src_path is in retirePaths (affecting backlink targets). Record every
	// impacted path in cp.Pending before mutation so scoped readiness sees them.
	if err := queryPathBatches(ctx, tx, retirePaths, `SELECT DISTINCT src_path FROM ontology_edges WHERE dst_path IN (%s)`, func(rows *sql.Rows) error {
		var src string
		if err := rows.Scan(&src); err != nil {
			return err
		}
		pending = append(pending, src)
		return nil
	}); err != nil {
		return err
	}
	if err := queryPathBatches(ctx, tx, retirePaths, `SELECT DISTINCT dst_path FROM graph_doc_edges WHERE src_path IN (%s)`, func(rows *sql.Rows) error {
		var dst string
		if err := rows.Scan(&dst); err != nil {
			return err
		}
		pending = append(pending, dst)
		return nil
	}); err != nil {
		return err
	}
	return recordPendingPriorStateTx(ctx, tx, cp, pending)
}

func beginOwnershipNoteRefreshTx(ctx context.Context, tx *sql.Tx, transitions []OwnershipTransition) (OwnershipTransitionResult, error) {
	if len(transitions) == 0 {
		return OwnershipTransitionResult{}, nil
	}
	states, err := ownershipCurrentStatesTx(ctx, tx, transitions)
	if err != nil {
		return OwnershipTransitionResult{}, err
	}
	cp, err := captureReadinessCheckpointTx(ctx, tx)
	if err != nil {
		return OwnershipTransitionResult{}, err
	}
	var activePaths []string
	var activeNoteIDs []int64
	for _, transition := range transitions {
		current := states[transition.Path]
		source := transition.Note
		row := current.note
		if !current.canRefreshNote(source.FormatID) || row.Projection.ProviderVersion != source.ProviderVersion ||
			row.Projection.ProjectionVersion != source.ProjectionVersion {
			return OwnershipTransitionResult{}, fmt.Errorf("current note owner changed before in-place refresh of %q", transition.Path)
		}
		if ownershipPreparedCurrentMatchesRow(*source, row) {
			continue
		}
		activePaths = append(activePaths, transition.Path)
		activeNoteIDs = append(activeNoteIDs, row.NoteID)
	}
	if len(activePaths) == 0 {
		return OwnershipTransitionResult{}, nil
	}
	if err := recordPendingPriorStateTx(ctx, tx, &cp, activePaths); err != nil {
		return OwnershipTransitionResult{}, err
	}
	// Exact reads also check each path's projection. Withdraw old facts and
	// vectors while retaining the link topology needed for publication.
	for batch := range slices.Chunk(activeNoteIDs, 400) {
		args := make([]any, 0, len(batch)+1)
		args = append(args, NoteProjectionStatusStale)
		for _, id := range batch {
			args = append(args, id)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("UPDATE note_projection_state SET status = ? WHERE note_id IN (%s)", sqlPlaceholderList(len(batch))), args...); err != nil {
			return OwnershipTransitionResult{}, err
		}
	}
	for batch := range slices.Chunk(activePaths, 400) {
		holders, args := placeholders(batch)
		doubleArgs := slices.Concat(args, args)
		if err := deleteIntelVecRowsQueryTx(ctx, tx, fmt.Sprintf(`
			SELECT e.dimensions, e.chunk_row_id
			FROM intel_chunks c
			JOIN intel_embeddings e ON e.chunk_row_id = c.id
			WHERE c.owner_type = 'ontology_node'
			  AND (c.owner_id IN (SELECT node_id FROM ontology_nodes WHERE note_path IN (%s))
			       OR c.chunk_id IN (SELECT chunk_id FROM ontology_node_embedding_state WHERE note_path IN (%s)))
		`, holders, holders), doubleArgs...); err != nil {
			return OwnershipTransitionResult{}, err
		}
		for _, stmt := range []string{
			fmt.Sprintf(`DELETE FROM intel_chunks WHERE owner_type = 'ontology_node' AND (owner_id IN (SELECT node_id FROM ontology_nodes WHERE note_path IN (%s)) OR chunk_id IN (SELECT chunk_id FROM ontology_node_embedding_state WHERE note_path IN (%s)))`, holders, holders),
			fmt.Sprintf(`DELETE FROM ontology_node_embedding_state WHERE note_path IN (%s) OR node_id IN (SELECT node_id FROM ontology_nodes WHERE note_path IN (%s))`, holders, holders),
		} {
			if _, err := tx.ExecContext(ctx, stmt, doubleArgs...); err != nil {
				return OwnershipTransitionResult{}, err
			}
		}
	}
	if err := invalidateOwnershipMetadataStateTx(ctx, tx); err != nil {
		return OwnershipTransitionResult{}, err
	}
	generation, err := advanceOwnershipReconciliationGenerationTx(ctx, tx)
	if err != nil {
		return OwnershipTransitionResult{}, err
	}
	if cp.Valid {
		cp.ReconciliationGeneration = generation
		if err := writeOntologyReadinessCheckpointTx(ctx, tx, cp); err != nil {
			return OwnershipTransitionResult{}, err
		}
	}
	return OwnershipTransitionResult{
		TransitionedPaths:        activePaths,
		ReconciliationGeneration: generation,
	}, nil
}
