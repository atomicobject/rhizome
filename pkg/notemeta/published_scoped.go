package notemeta

import (
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"sort"
	"strings"

	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

type baselineEdgeKey struct {
	srcPath string
	dstPath string
	kind    string
}

// PublishedBaseline retains pre-transition metadata. Ownership controls can
// remove rows and invalidate the published state, so a scoped publication must
// capture this under the same indexing lease before any control is submitted.
// It contains database facts only; capturing it never reads authored files.
// Complete row coverage lets fixed-point dependency expansion reuse the same
// baseline even when a transition identifies another incident source.
type PublishedBaseline struct {
	state            semdb.NoteMetadataState
	paths            []string
	rows             map[string]semdb.NoteMetadataRow
	aliases          map[string][]string
	edges            []semdb.GraphDocEdgeRow
	edgeKeys         map[baselineEdgeKey]struct{}
	edgeCoveredPaths map[string]struct{}
	edgesLoadedAll   bool
	eligible         bool
}

// Eligible reports whether the captured baseline satisfies all readiness,
// derivation-hash, and provider-freshness invariants for incremental updates.
func (b PublishedBaseline) Eligible() bool { return b.eligible }

// State returns the captured note_metadata_state row.
func (b PublishedBaseline) State() semdb.NoteMetadataState { return b.state }

// Row returns the captured durable metadata row for a canonical note path.
func (b PublishedBaseline) Row(path string) (semdb.NoteMetadataRow, bool) {
	row, ok := b.rows[path]
	return row, ok
}

// Aliases returns a copy of the pre-transition aliases captured in baseline.
func (b PublishedBaseline) Aliases() map[string][]string {
	if len(b.aliases) == 0 {
		return nil
	}
	out := make(map[string][]string, len(b.aliases))
	for notePath, vals := range b.aliases {
		out[notePath] = append([]string(nil), vals...)
	}
	return out
}

// LinkTopologyChanges compares the pre-transition baseline paths and aliases
// against the post-commit note paths and aliases. When the baseline was
// ineligible (cold start, recovery, or invalidated metadata), fullRebuild is
// true. Otherwise affectedKeys lists only the normalized lookup keys for
// created, deleted, or alias-modified notes.
func (b PublishedBaseline) LinkTopologyChanges(currentPaths []string, currentAliases map[string][]string) (affectedKeys []string, fullRebuild bool) {
	if !b.eligible {
		return nil, true
	}
	oldSet := make(map[string]struct{}, len(b.paths))
	for _, p := range b.paths {
		oldSet[p] = struct{}{}
	}
	newSet := make(map[string]struct{}, len(currentPaths))
	for _, p := range currentPaths {
		newSet[p] = struct{}{}
	}
	var changedPaths []string
	for p := range newSet {
		if _, existed := oldSet[p]; !existed {
			changedPaths = append(changedPaths, p)
			continue
		}
		if !equalStringSets(b.aliases[p], currentAliases[p]) {
			changedPaths = append(changedPaths, p)
		}
	}
	for p := range oldSet {
		if _, exists := newSet[p]; !exists {
			changedPaths = append(changedPaths, p)
		}
	}
	if len(changedPaths) == 0 {
		return nil, false
	}
	return topologyLookupKeys(changedPaths, b.aliases, currentAliases), false
}

// CapturePublishedBaseline captures complete pre-transition metadata inventory
// and all incident note-link rows for every persisted note path. Direct callers
// receive a complete baseline ready for retire-and-restore link restoration.
func (i Indexer) CapturePublishedBaseline(ctx context.Context, vaultDef obsidian.VaultDefinition, store Store) (PublishedBaseline, error) {
	baseline, err := i.CapturePublishedBaselineInventory(ctx, vaultDef, store)
	if err != nil {
		return PublishedBaseline{}, err
	}
	if err := baseline.captureAllIncidentEdges(ctx, store); err != nil {
		return PublishedBaseline{}, err
	}
	return baseline, nil
}

// CapturePublishedBaselineInventory captures pre-transition metadata state,
// paths, rows, aliases, and eligibility without reading graph_doc_edges.
// Callers that may perform a non-in-place ownership transition must call
// CaptureIncidentEdgesForPaths before submitting destructive transitions so
// incoming links can be restored without rereading untouched authored sources.
func (i Indexer) CapturePublishedBaselineInventory(ctx context.Context, vaultDef obsidian.VaultDefinition, store Store) (PublishedBaseline, error) {
	if store == nil {
		return PublishedBaseline{}, fmt.Errorf("note metadata store is required")
	}
	state, err := store.GetNoteMetadataState(ctx)
	if err != nil {
		return PublishedBaseline{}, err
	}
	paths, err := store.CurrentNoteMetadataPaths(ctx)
	if err != nil {
		return PublishedBaseline{}, err
	}
	rows, err := store.CurrentNoteMetadataRowsByPaths(ctx, paths)
	if err != nil {
		return PublishedBaseline{}, err
	}
	aliases, err := store.CurrentNoteAliases(ctx)
	if err != nil {
		return PublishedBaseline{}, err
	}
	expected, err := metadataStateHashWithSelectedProviders(vaultDef, state.RawNotesHash, i.formats, paths)
	if err != nil {
		return PublishedBaseline{}, err
	}
	eligible := state.Ready && strings.TrimSpace(state.RawNotesHash) != "" && state.NotesHash == expected && len(rows) == len(paths)
	formats, err := i.runtime()
	if err != nil {
		return PublishedBaseline{}, err
	}
	for _, row := range rows {
		if !i.projectionCurrentForRow(row) && !settledFatalProjection(formats, row) && !descriptorOnlyStaleProjection(formats, row) {
			eligible = false
		}
	}
	return PublishedBaseline{state: state, paths: paths, rows: rows, aliases: aliases, eligible: eligible}, nil
}

// CaptureIncidentEdgesForPaths loads and retains pre-transition note-link rows
// incident to any durable baseline path in targetPaths not already captured.
// It is a no-op when the baseline is ineligible, already complete, or already
// covers every durable target path. Read failures leave the baseline unchanged.
func (b *PublishedBaseline) CaptureIncidentEdgesForPaths(ctx context.Context, store Store, targetPaths []string) error {
	if b == nil {
		return fmt.Errorf("published baseline is required")
	}
	if store == nil {
		return fmt.Errorf("note metadata store is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !b.eligible || b.edgesLoadedAll || len(targetPaths) == 0 {
		return nil
	}
	var missing []string
	seen := make(map[string]struct{}, len(targetPaths))
	for _, path := range targetPaths {
		if _, durable := b.rows[path]; !durable {
			continue
		}
		if _, covered := b.edgeCoveredPaths[path]; covered {
			continue
		}
		if _, dup := seen[path]; dup {
			continue
		}
		seen[path] = struct{}{}
		missing = append(missing, path)
	}
	if len(missing) == 0 {
		return nil
	}
	sort.Strings(missing)
	incident, err := store.GraphDocEdgesWithConfidenceForPaths(ctx, missing)
	if err != nil {
		return err
	}
	b.mergeIncidentEdges(incident)
	if b.edgeCoveredPaths == nil {
		b.edgeCoveredPaths = make(map[string]struct{}, len(missing))
	}
	for _, path := range missing {
		b.edgeCoveredPaths[path] = struct{}{}
	}
	return nil
}

func (b *PublishedBaseline) captureAllIncidentEdges(ctx context.Context, store Store) error {
	if store == nil {
		return fmt.Errorf("note metadata store is required")
	}
	// Retain incident note-link facts because ownership removes incoming edges
	// when it clears the edited target. Stable topology permits restoring these
	// facts without projecting or reading unchanged authored sources.
	incident, err := store.GraphDocEdgesWithConfidenceForPaths(ctx, b.paths)
	if err != nil {
		return err
	}
	b.mergeIncidentEdges(incident)
	b.edgesLoadedAll = true
	return nil
}

func (b *PublishedBaseline) mergeIncidentEdges(incident []semdb.GraphDocEdge) {
	if len(incident) == 0 {
		return
	}
	if b.edgeKeys == nil {
		b.edgeKeys = make(map[baselineEdgeKey]struct{}, len(incident))
	}
	added := false
	for _, edge := range incident {
		if !isNoteLinkGraphEdgeKind(edge.Kind) {
			continue
		}
		key := baselineEdgeKey{srcPath: edge.SrcPath, dstPath: edge.DstPath, kind: edge.Kind}
		if _, exists := b.edgeKeys[key]; exists {
			continue
		}
		b.edgeKeys[key] = struct{}{}
		b.edges = append(b.edges, semdb.GraphDocEdgeRow{
			SrcPath:         edge.SrcPath,
			DstPath:         edge.DstPath,
			Kind:            edge.Kind,
			Confidence:      edge.Confidence,
			ConfidenceScore: edge.ConfidenceScore,
			LinkText:        edge.LinkText,
		})
		added = true
	}
	if added {
		sortGraphEdges(b.edges)
	}
}

func isNoteLinkGraphEdgeKind(kind string) bool {
	return kind == semdb.GraphDocEdgeKindWikilink || kind == semdb.GraphDocEdgeKindMarkdownLink || strings.HasPrefix(kind, "note_link:")
}

func (b PublishedBaseline) hasIncidentEdgesFor(durable map[string]semdb.NoteMetadataRow) bool {
	if b.edgesLoadedAll {
		return true
	}
	for path := range durable {
		if _, covered := b.edgeCoveredPaths[path]; !covered {
			return false
		}
	}
	return true
}

// BuildPublishedPathMetadataDeltaFromPreparation publishes the sealed changed
// sources plus, when a note is created, deleted or re-aliased, the unchanged
// notes whose persisted link inputs name it. noteMgr reads only those
// dependents. The caller falls back to complete publication when needsFull is
// true.
func (i Indexer) BuildPublishedPathMetadataDeltaFromPreparation(ctx context.Context, vaultDef obsidian.VaultDefinition, noteMgr obsidian.NoteReader, store Store, baseline PublishedBaseline, preparation PublishedMetadataPreparation, deletedPaths []string) (delta *MetadataDelta, needsFull bool, err error) {
	return i.buildPublishedPathMetadataDeltaFromPreparation(ctx, vaultDef, noteMgr, store, baseline, preparation, deletedPaths, true)
}

// BuildPublishedInPlaceMetadataDeltaFromPreparation builds a scoped metadata
// delta for an in-place note refresh whose ownership transition preserves
// incoming graph_doc_edges in SQLite. It omits incoming-link restoration and
// requires no pre-transition incident edge capture.
func (i Indexer) BuildPublishedInPlaceMetadataDeltaFromPreparation(ctx context.Context, vaultDef obsidian.VaultDefinition, store Store, baseline PublishedBaseline, preparation PublishedMetadataPreparation) (delta *MetadataDelta, needsFull bool, err error) {
	return i.buildPublishedPathMetadataDeltaFromPreparation(ctx, vaultDef, nil, store, baseline, preparation, nil, false)
}

func (i Indexer) buildPublishedPathMetadataDeltaFromPreparation(ctx context.Context, vaultDef obsidian.VaultDefinition, noteMgr obsidian.NoteReader, store Store, baseline PublishedBaseline, preparation PublishedMetadataPreparation, deletedPaths []string, restoreIncomingEdges bool) (delta *MetadataDelta, needsFull bool, err error) {
	if store == nil {
		return nil, false, fmt.Errorf("note metadata store is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	formats, err := i.runtime()
	if err != nil {
		return nil, false, err
	}
	if err := validatePublishedMetadataPreparation(formats, preparation); err != nil {
		return nil, false, err
	}
	if !baseline.eligible {
		return nil, true, nil
	}
	entries := preparation.sealedEntries
	durable := make(map[string]semdb.NoteMetadataRow, len(entries))
	for _, entry := range entries {
		path := entry.Source.Path().String()
		if row, ok := baseline.rows[path]; ok {
			durable[path] = row
		}
	}
	prior := publishedBaselineStore{Store: store, baseline: baseline}
	namespaceChanges, aliases, err := projectionLinkTopologyChanges(ctx, prior, durable, entries, deletedPaths)
	if err != nil {
		return nil, false, err
	}
	changed, touches := partitionProjectedEntries(durable, entries)
	var affectedLinkKeys []string
	if len(namespaceChanges) > 0 {
		// Complete publication also accounts for blocked projections and for
		// sources that have no projector.
		if !restoreIncomingEdges || len(currentProjectedEntries(entries)) != len(entries) || len(preparation.projectable) != len(preparation.canonicalPaths) {
			return nil, true, nil
		}
		var dependentPaths []string
		affectedLinkKeys, dependentPaths, err = topologyDependentPaths(ctx, store, namespaceChanges, aliases, entries, deletedPaths)
		if err != nil {
			return nil, false, err
		}
		dependents, err := i.loadProjectedEntriesForPaths(ctx, vaultDef, noteMgr, dependentPaths)
		if err != nil {
			return nil, false, err
		}
		// A dependent that changed on disk is not part of this sealed batch.
		if stale, _ := partitionProjectedEntries(baseline.rows, dependents); len(stale) > 0 {
			return nil, true, nil
		}
		// Every sealed note resolves its links again, even with unchanged bytes.
		changed, touches = append(slices.Clone(entries), dependents...), nil
	}
	if len(changed) == 0 && len(deletedPaths) == 0 {
		if len(touches) == 0 {
			return nil, false, nil
		}
		return &MetadataDelta{State: baseline.state, SourceTouches: touches}, false, nil
	}
	if restoreIncomingEdges && !baseline.hasIncidentEdgesFor(durable) {
		return nil, false, fmt.Errorf("published baseline incident edges are required for scoped metadata restoration")
	}
	// The transition intentionally closes the global metadata read barrier,
	// including SQL link lookup. Resolve against the captured path/alias
	// inventory instead of treating that pending state as an empty target set.
	selected := selectedPathsAfterDelta(baseline.paths, changed, deletedPaths)
	// Only current notes are link targets, as in complete publication.
	blocked := func(path string) bool {
		row, existed := baseline.rows[path]
		return existed && row.Projection.Status != semdb.NoteProjectionStatusCurrent
	}
	linkTargets := slices.DeleteFunc(slices.Clone(selected), func(path string) bool {
		_, resealed := durable[path]
		return !resealed && blocked(path)
	})
	if len(namespaceChanges) > 0 && !maps.Equal(noteExtensions(slices.DeleteFunc(slices.Clone(baseline.paths), blocked)), noteExtensions(linkTargets)) {
		// URI links read a suffix as a file extension only while some note has
		// that extension, so the first or last such note can redirect any of them.
		return nil, true, nil
	}
	cache := obsidian.BuildNotePathCacheWithAliases(linkTargets, overlayProjectionAliasesForDelta(aliases, changed, deletedPaths))

	rawHash, err := incrementalProjectedNotesHash(ctx, prior, baseline.state.RawNotesHash, changed, deletedPaths)
	if err != nil {
		return nil, false, err
	}
	delta, err = i.buildDelta(vaultDef, cache, changed, deletedPaths, nextLoadedAt(baseline.state.LoadedAt), rawHash, selected)
	if delta != nil {
		delta.SourceTouches = touches
		delta.AffectedLinkKeys = affectedLinkKeys
		if restoreIncomingEdges {
			// Only unchanged sources that name no created, deleted or re-aliased
			// note keep their captured links. Every other source publishes its
			// newly resolved links instead.
			changedSources := make(map[string]bool, len(changed))
			for _, entry := range changed {
				changedSources[entry.Source.Path().String()] = true
			}
			for _, path := range deletedPaths {
				changedSources[path] = true
			}
			for _, edge := range baseline.edges {
				if _, touched := durable[edge.DstPath]; touched && !changedSources[edge.SrcPath] {
					delta.WikilinkEdges = append(delta.WikilinkEdges, edge)
				}
			}
		}
	}
	return delta, false, err
}

func noteExtensions(notePaths []string) map[string]bool {
	extensions := map[string]bool{}
	for _, notePath := range notePaths {
		extensions[strings.ToLower(path.Ext(notePath))] = true
	}
	return extensions
}

type publishedBaselineStore struct {
	Store
	baseline PublishedBaseline
}

func (s publishedBaselineStore) CurrentNoteAliases(context.Context) (map[string][]string, error) {
	return s.baseline.aliases, nil
}
func (s publishedBaselineStore) CurrentNoteMetadataPaths(context.Context) ([]string, error) {
	return s.baseline.paths, nil
}
func (s publishedBaselineStore) CurrentNoteMetadataRowsByPaths(_ context.Context, paths []string) (map[string]semdb.NoteMetadataRow, error) {
	rows := make(map[string]semdb.NoteMetadataRow, len(paths))
	for _, path := range paths {
		if row, ok := s.baseline.rows[path]; ok {
			rows[path] = row
		}
	}
	return rows, nil
}
