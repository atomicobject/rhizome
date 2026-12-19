package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// NoteSourceTouch refreshes the persisted filesystem freshness evidence of a
// note whose content identity is unchanged. It deliberately writes no derived
// row, so the graph revision stays put (the notes UPDATE trigger is narrowed
// to path/title).
type NoteSourceTouch struct {
	Path  string
	Mtime int64
	Size  int64
}

// applyNoteSourceTouches updates mtime/size in place for content-identical
// notes and returns the total number of rows modified. A touch for a path the
// same delta rewrites or deletes is a contract violation; a touch for a path
// with no row is a benign race with deletion.
func applyNoteSourceTouches(ctx context.Context, tx *sql.Tx, touches []NoteSourceTouch, changedPaths, deletedPaths []string) (int64, error) {
	if len(touches) == 0 {
		return 0, nil
	}
	rewritten := make(map[string]struct{}, len(changedPaths)+len(deletedPaths))
	for _, path := range changedPaths {
		rewritten[path] = struct{}{}
	}
	for _, path := range deletedPaths {
		rewritten[path] = struct{}{}
	}
	stmt, err := tx.PrepareContext(ctx, `
		UPDATE notes SET mtime = ?, size = ?
		WHERE path = ? AND (mtime != ? OR size != ?)
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	var updated int64
	for _, touch := range touches {
		path := strings.TrimSpace(touch.Path)
		if path == "" {
			continue
		}
		if _, conflict := rewritten[path]; conflict {
			return 0, fmt.Errorf("note source touch for %q conflicts with a rewritten or deleted path in the same delta", path)
		}
		res, err := stmt.ExecContext(ctx, touch.Mtime, touch.Size, path, touch.Mtime, touch.Size)
		if err != nil {
			return 0, err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		updated += affected
	}
	return updated, nil
}

// isPureSourceTouchDelta reports whether delta refreshes only persisted
// filesystem freshness columns (notes.mtime/size) against an identical ready
// metadata state without modifying notes, derived metadata, graph edges, code
// link rescans, or the published metadata witness.
func isPureSourceTouchDelta(delta NoteMetadataDelta, state NoteMetadataState) bool {
	if !state.Ready || state.LoadedAt <= 0 || strings.TrimSpace(state.NotesHash) == "" {
		return false
	}
	if delta.State != state {
		return false
	}
	if len(delta.Notes) != 0 ||
		len(delta.PropertyValues) != 0 ||
		len(delta.Tags) != 0 ||
		len(delta.FragmentTargets) != 0 ||
		len(delta.ProjectionDiagnostics) != 0 ||
		len(delta.SearchRegions) != 0 ||
		len(delta.LinkInputs) != 0 ||
		len(delta.ProjectionPayloads) != 0 ||
		len(delta.WikilinkEdges) != 0 ||
		len(delta.DeletedPaths) != 0 ||
		len(delta.AffectedLinkKeys) != 0 ||
		delta.FullLinkRebuild {
		return false
	}
	for _, touch := range delta.SourceTouches {
		if strings.TrimSpace(touch.Path) != "" {
			return true
		}
	}
	return false
}

// applyPureSourceTouchDeltaTx updates notes.mtime/size in place and restores a
// pre-existing valid ontology_readiness proof within the same write transaction
// when no ownership reconciliation or unready structural debt is pending.
// Returns handled=false to fall back to the full delta path (which clears
// ontology_readiness via triggers) whenever any precondition is not met.
func applyPureSourceTouchDeltaTx(ctx context.Context, tx *sql.Tx, delta NoteMetadataDelta, state NoteMetadataState) (bool, error) {
	generation, acknowledged, err := ownershipReconciliationMetadataSnapshot(ctx, tx)
	if err != nil {
		return false, err
	}
	if generation > acknowledged {
		return false, nil
	}
	unreadyDerived, err := hasUnreadyDerivedWork(ctx, tx)
	if err != nil {
		return false, err
	}
	if unreadyDerived {
		return false, nil
	}
	proof, provider, err := currentTouchReadiness(ctx, tx)
	if err != nil {
		return false, err
	}
	if !proof.Ready || proof.MetadataState != state {
		return false, nil
	}
	updated, err := applyNoteSourceTouches(ctx, tx, delta.SourceTouches, nil, nil)
	if err != nil {
		return false, err
	}
	if updated > 0 {
		if err := writeOntologyReadinessTx(ctx, tx, proof, provider, false); err != nil {
			return false, err
		}
	}
	return true, nil
}
