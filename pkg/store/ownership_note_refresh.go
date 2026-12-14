package store

import (
	"context"
	"database/sql"
	"fmt"
)

func beginOwnershipNoteRefreshTx(ctx context.Context, tx *sql.Tx, transition OwnershipTransition) (OwnershipTransitionResult, error) {
	states, err := ownershipCurrentStatesTx(ctx, tx, []OwnershipTransition{transition})
	if err != nil {
		return OwnershipTransitionResult{}, err
	}
	current := states[transition.Path]
	source := transition.Note
	row := current.note
	if !current.canRefreshNote(source.FormatID) || row.Projection.ProviderVersion != source.ProviderVersion ||
		row.Projection.ProjectionVersion != source.ProjectionVersion {
		return OwnershipTransitionResult{}, fmt.Errorf("current note owner changed before in-place refresh of %q", transition.Path)
	}
	if ownershipPreparedCurrentMatchesRow(*source, row) {
		return OwnershipTransitionResult{}, nil
	}
	// Exact reads also check the path's projection. Withdraw its old facts
	// and vectors while retaining the link topology needed for publication.
	if _, err := tx.ExecContext(ctx, "UPDATE note_projection_state SET status = ? WHERE note_id = ?", NoteProjectionStatusStale, row.NoteID); err != nil {
		return OwnershipTransitionResult{}, err
	}
	if err := deleteIntelVecRowsQueryTx(ctx, tx, `
		SELECT e.dimensions, e.chunk_row_id
		FROM intel_chunks c
		JOIN intel_embeddings e ON e.chunk_row_id = c.id
		WHERE c.owner_type = 'ontology_node'
		  AND (c.owner_id IN (SELECT node_id FROM ontology_nodes WHERE note_path = ?)
		       OR c.chunk_id IN (SELECT chunk_id FROM ontology_node_embedding_state WHERE note_path = ?))
	`, transition.Path, transition.Path); err != nil {
		return OwnershipTransitionResult{}, err
	}
	for _, stmt := range []string{
		`DELETE FROM intel_chunks WHERE owner_type = 'ontology_node' AND (owner_id IN (SELECT node_id FROM ontology_nodes WHERE note_path = ?) OR chunk_id IN (SELECT chunk_id FROM ontology_node_embedding_state WHERE note_path = ?))`,
		`DELETE FROM ontology_node_embedding_state WHERE note_path = ? OR node_id IN (SELECT node_id FROM ontology_nodes WHERE note_path = ?)`,
	} {
		if _, err := tx.ExecContext(ctx, stmt, transition.Path, transition.Path); err != nil {
			return OwnershipTransitionResult{}, err
		}
	}
	if err := invalidateOwnershipMetadataStateTx(ctx, tx); err != nil {
		return OwnershipTransitionResult{}, err
	}
	generation, err := advanceOwnershipReconciliationGenerationTx(ctx, tx)
	if err != nil {
		return OwnershipTransitionResult{}, err
	}
	return OwnershipTransitionResult{
		TransitionedPaths:        []string{transition.Path},
		ReconciliationGeneration: generation,
	}, nil
}
