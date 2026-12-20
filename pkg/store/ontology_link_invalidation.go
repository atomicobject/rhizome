package store

import (
	"context"
	"database/sql"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
)

// ontologyLinkDependentsForMetadataDeltaTx returns inbound link dependents
// whose link resolution can change due to delta: deleted paths, newly created
// paths, unmaterialized paths, paths changing projection status or format, and
// paths whose frontmatter aliases changed. Existing materialized current notes
// with identical path, format, and aliases preserve link resolution, so their
// inbound @link dependents retain their ontology_note_state witness unless
// ontology detects a type or inverse-relation change.
func ontologyLinkDependentsForMetadataDeltaTx(ctx context.Context, tx *sql.Tx, delta NoteMetadataDelta, changedPaths, deletedPaths []string) ([]string, error) {
	changedPaths = normalizeNonEmptyStrings(changedPaths)
	deletedPaths = normalizeNonEmptyStrings(deletedPaths)
	if len(changedPaths) == 0 && len(deletedPaths) == 0 {
		return nil, nil
	}
	type existingNoteMeta struct {
		status           NoteProjectionStatus
		formatID         string
		hasOntologyState bool
	}
	existing := make(map[string]existingNoteMeta, len(changedPaths))
	if len(changedPaths) > 0 {
		if err := queryPathBatches(ctx, tx, changedPaths, `
			SELECT n.path, COALESCE(p.status, 'stale'), n.format_id, ons.note_path IS NOT NULL
			FROM notes n
			LEFT JOIN note_projection_state p ON p.note_id = n.id
			LEFT JOIN ontology_note_state ons ON ons.note_path = n.path
			WHERE n.indexed_at > 0 AND n.path IN (%s)
		`, func(rows *sql.Rows) error {
			var p, status, formatID string
			var hasState bool
			if err := rows.Scan(&p, &status, &formatID, &hasState); err != nil {
				return err
			}
			existing[p] = existingNoteMeta{
				status:           NoteProjectionStatus(status),
				formatID:         normalizeNoteFormatID(formatID),
				hasOntologyState: hasState,
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	oldAliases := make(map[string][]string, len(changedPaths))
	if len(changedPaths) > 0 {
		oldAliasesRows, err := notePropertyValues(ctx, tx, changedPaths, []string{"aliases"}, NotePropertySourceFrontmatter)
		if err != nil {
			return nil, err
		}
		for _, row := range oldAliasesRows {
			if val := strings.TrimSpace(row.ValueText); val != "" {
				oldAliases[row.NotePath] = append(oldAliases[row.NotePath], val)
			}
		}
	}
	newAliases := make(map[string][]string, len(changedPaths))
	for _, row := range delta.PropertyValues {
		if row.Source != NotePropertySourceFrontmatter || !strings.EqualFold(strings.TrimSpace(row.PropertyName), "aliases") {
			continue
		}
		if val := strings.TrimSpace(row.ValueText); val != "" {
			newAliases[row.NotePath] = append(newAliases[row.NotePath], val)
		}
	}
	type incomingNoteMeta struct {
		status   NoteProjectionStatus
		formatID string
	}
	incoming := make(map[string]incomingNoteMeta, len(delta.Notes))
	for _, note := range delta.Notes {
		if p := strings.TrimSpace(note.Path); p != "" {
			incoming[p] = incomingNoteMeta{
				status:   note.Projection.Status,
				formatID: normalizeNoteFormatID(note.FormatID),
			}
		}
	}
	targets := append([]string(nil), deletedPaths...)
	var extraKeys []string
	for _, p := range changedPaths {
		prev, existed := existing[p]
		cur := incoming[p]
		// beginOwnershipNoteRefreshTx temporarily marks an in-place refreshed
		// note's projection status stale while keeping its ontology_note_state
		// row intact until ApplyNoteMetadataDelta restores status=current.
		survivedInPlace := existed &&
			prev.hasOntologyState &&
			(prev.status == NoteProjectionStatusCurrent || prev.status == NoteProjectionStatusStale) &&
			cur.status == NoteProjectionStatusCurrent &&
			prev.formatID == cur.formatID
		oldSet := normalizeNonEmptyStrings(oldAliases[p])
		newSet := normalizeNonEmptyStrings(newAliases[p])
		if !survivedInPlace || !slices.Equal(oldSet, newSet) {
			targets = append(targets, p)
			for _, a := range newSet {
				extraKeys = append(extraKeys, readmodel.LinkDependencyKey(a))
			}
		}
	}
	targets = normalizeNonEmptyStrings(targets)
	if len(targets) == 0 {
		return nil, nil
	}
	aliases, err := notePropertyValues(ctx, tx, targets, []string{"aliases"}, NotePropertySourceFrontmatter)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, 3*len(targets)+len(aliases)+len(extraKeys))
	for _, target := range targets {
		keys = append(keys, readmodel.LinkDependencyKey(target), readmodel.LinkDependencyKey(strings.TrimSuffix(target, path.Ext(target))), readmodel.LinkDependencyKey(strings.TrimSuffix(path.Base(target), path.Ext(target))))
	}
	for _, alias := range aliases {
		keys = append(keys, readmodel.LinkDependencyKey(alias.ValueText))
	}
	keys = append(keys, extraKeys...)
	return ontologyNodeLinkDependencySources(ctx, tx, targets, keys)
}

// Resolve dependencies before replacing their old target aliases. An unresolved
// or ambiguous reference has no resolved target path to invalidate afterward.
func ontologyLinkDependentsBeforeTargetsChangeTx(ctx context.Context, tx *sql.Tx, targets []string) ([]string, error) {
	targets = normalizeNonEmptyStrings(targets)
	if len(targets) == 0 {
		return nil, nil
	}
	aliases, err := notePropertyValues(ctx, tx, targets, []string{"aliases"}, NotePropertySourceFrontmatter)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, 3*len(targets)+len(aliases))
	for _, target := range targets {
		keys = append(keys, readmodel.LinkDependencyKey(target), readmodel.LinkDependencyKey(strings.TrimSuffix(target, path.Ext(target))), readmodel.LinkDependencyKey(strings.TrimSuffix(path.Base(target), path.Ext(target))))
	}
	for _, alias := range aliases {
		keys = append(keys, readmodel.LinkDependencyKey(alias.ValueText))
	}
	return ontologyNodeLinkDependencySources(ctx, tx, targets, keys)
}

// Retire only the completeness witness. The catalog and dependencies remain
// available for planning, while published reads cannot claim current authority.
func invalidateOntologyNoteStatesTx(ctx context.Context, tx *sql.Tx, sources []string) error {
	for batch := range slices.Chunk(normalizeNonEmptyStrings(sources), 400) {
		holders, args := placeholders(batch)
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`DELETE FROM ontology_note_state WHERE note_path IN (%s)`, holders), args...); err != nil {
			return err
		}
	}
	return nil
}
