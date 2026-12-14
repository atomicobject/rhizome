package indexcore

import (
	"context"
	"fmt"
	"slices"
	"strings"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/app/noteownership"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
)

// matchedSnapshotCandidates resolves exact and directory-scoped affectedPaths
// against snapshot.Candidates() in canonical path order. Absent unowned paths
// (such as atomic-save temp files) match nothing.
func matchedSnapshotCandidates(snapshot noteownership.Snapshot, affectedPaths []string) ([]string, map[string]noteownership.Candidate) {
	if len(affectedPaths) == 0 {
		return nil, nil
	}
	candidates := snapshot.Candidates()
	byPath := make(map[string]noteownership.Candidate, len(candidates))
	for _, c := range candidates {
		byPath[c.Path.String()] = c
	}
	matched := make(map[string]noteownership.Candidate, len(affectedPaths))
	var dirPrefixes []string
	for _, p := range affectedPaths {
		if c, ok := byPath[p]; ok {
			matched[p] = c
			continue
		}
		if p != "" {
			dirPrefixes = append(dirPrefixes, p+"/")
		}
	}
	if len(dirPrefixes) > 0 {
		for _, c := range candidates {
			cp := c.Path.String()
			for _, prefix := range dirPrefixes {
				if strings.HasPrefix(cp, prefix) {
					matched[cp] = c
					break
				}
			}
		}
	}
	if len(matched) == 0 {
		return nil, nil
	}
	matchedPaths := make([]string, 0, len(matched))
	for p := range matched {
		matchedPaths = append(matchedPaths, p)
	}
	slices.Sort(matchedPaths)
	return matchedPaths, matched
}

// dirtyScopesForMatched derives write-ahead path-scoped obligations from each
// matched candidate's current and previous ownership so ordinary note edits do
// not mark bogus DerivedCode path tickets and code-only edits do not mark bogus
// note/ontology tickets.
func dirtyScopesForMatched(matchedPaths []string, matched map[string]noteownership.Candidate, skipNotesPath, skipOntologyPath bool) []anchors.DerivedScope {
	if len(matchedPaths) == 0 {
		return nil
	}
	var scopes []anchors.DerivedScope
	for _, p := range matchedPaths {
		c := matched[p]
		isNote := c.Owner == notediscovery.Note || c.PreviousOwner == notediscovery.Note
		isCode := c.Owner == notediscovery.Code || c.PreviousOwner == notediscovery.Code
		if isNote {
			if !skipNotesPath {
				scopes = append(scopes, anchors.DerivedScope{Kind: anchors.DerivedNotes, Path: p})
			}
			if !skipOntologyPath {
				scopes = append(scopes, anchors.DerivedScope{Kind: anchors.DerivedOntology, Path: p})
			}
		}
		if isCode {
			scopes = append(scopes, anchors.DerivedScope{Kind: anchors.DerivedCode, Path: p})
		}
	}
	if len(scopes) == 0 {
		return nil
	}
	return append([]anchors.DerivedScope{{Kind: anchors.DerivedGraph}}, scopes...)
}

// dirtyNoteGlobalScopes marks global graph, notes, and ontology obligations
// when note metadata promotes to a complete rebuild without touching code.
func dirtyNoteGlobalScopes() []anchors.DerivedScope {
	return []anchors.DerivedScope{
		{Kind: anchors.DerivedGraph},
		{Kind: anchors.DerivedNotes},
		{Kind: anchors.DerivedOntology},
	}
}

type anchorDocLinkEntry struct {
	srcType string
	srcPath string
	dstID   string
	dstPath string
	label   string
}

type anchorDocLinkSnapshot struct {
	bySrcAnchor      map[string]map[string][]anchorDocLinkEntry
	codePathByAnchor map[string]string
}

type anchorDocLinkTracker struct {
	captured          map[string]struct{}
	beforeBySrcAnchor map[string]map[string][]anchorDocLinkEntry
	beforeCodePath    map[string]string
}

func newAnchorDocLinkTracker() *anchorDocLinkTracker {
	return &anchorDocLinkTracker{
		captured:          map[string]struct{}{},
		beforeBySrcAnchor: map[string]map[string][]anchorDocLinkEntry{},
		beforeCodePath:    map[string]string{},
	}
}

// captureBefore records persisted anchor doc_links (dst_kind='anchor') for each
// newly affected source path before ownership transitions or note ingestion can
// delete or replace them.
func (t *anchorDocLinkTracker) captureBefore(ctx context.Context, store *sqlite.Store, paths []string) error {
	var unseen []string
	for _, p := range paths {
		if p == "" {
			continue
		}
		if _, ok := t.captured[p]; ok {
			continue
		}
		t.captured[p] = struct{}{}
		unseen = append(unseen, p)
	}
	if len(unseen) == 0 {
		return nil
	}
	snap, err := loadAnchorDocLinksForSources(ctx, store, unseen)
	if err != nil {
		return err
	}
	for src, byAnchor := range snap.bySrcAnchor {
		t.beforeBySrcAnchor[src] = byAnchor
	}
	for anchorID, codePath := range snap.codePathByAnchor {
		if codePath != "" {
			t.beforeCodePath[anchorID] = codePath
		}
	}
	return nil
}

// changedCodePaths compares pre-mutation and post-ingest anchor doc_links for
// affected source paths and returns the owning code paths whose related-doc
// labels changed. needGlobal is true only when a changed anchor link's dst_id
// cannot be mapped to a known code path in intel_code_anchors.
func (t *anchorDocLinkTracker) changedCodePaths(ctx context.Context, store *sqlite.Store, changedSources []string) (codePaths []string, needGlobal bool, err error) {
	allSources := mergePaths(sortedSet(t.captured), changedSources)
	if len(allSources) == 0 {
		return nil, false, nil
	}
	after, err := loadAnchorDocLinksForSources(ctx, store, allSources)
	if err != nil {
		return nil, false, err
	}
	if len(t.beforeBySrcAnchor) == 0 && len(after.bySrcAnchor) == 0 {
		return nil, false, nil
	}
	affectedCodePaths := map[string]struct{}{}
	for _, src := range allSources {
		beforeAnchors := t.beforeBySrcAnchor[src]
		afterAnchors := after.bySrcAnchor[src]
		if len(beforeAnchors) == 0 && len(afterAnchors) == 0 {
			continue
		}
		anchorIDs := make(map[string]struct{}, len(beforeAnchors)+len(afterAnchors))
		for id := range beforeAnchors {
			anchorIDs[id] = struct{}{}
		}
		for id := range afterAnchors {
			anchorIDs[id] = struct{}{}
		}
		for id := range anchorIDs {
			if slices.Equal(beforeAnchors[id], afterAnchors[id]) {
				continue
			}
			codePath := after.codePathByAnchor[id]
			if codePath == "" {
				codePath = t.beforeCodePath[id]
			}
			if codePath == "" {
				return nil, true, nil
			}
			affectedCodePaths[codePath] = struct{}{}
		}
	}
	return sortedSet(affectedCodePaths), false, nil
}

func loadAnchorDocLinksForSources(ctx context.Context, store *sqlite.Store, srcPaths []string) (anchorDocLinkSnapshot, error) {
	snap := anchorDocLinkSnapshot{
		bySrcAnchor:      map[string]map[string][]anchorDocLinkEntry{},
		codePathByAnchor: map[string]string{},
	}
	if len(srcPaths) == 0 {
		return snap, nil
	}
	for batch := range slices.Chunk(srcPaths, 400) {
		holders := strings.TrimSuffix(strings.Repeat("?,", len(batch)), ",")
		args := make([]any, len(batch))
		for i, p := range batch {
			args[i] = p
		}
		query := fmt.Sprintf(`
			SELECT dl.src_type, dl.src_path, COALESCE(dl.dst_id, ''), dl.dst_path, COALESCE(dl.label, ''), COALESCE(a.path, '')
			FROM doc_links dl
			LEFT JOIN intel_code_anchors a ON a.anchor_id = dl.dst_id
			WHERE dl.dst_kind = 'anchor' AND dl.src_path IN (%s)
			ORDER BY dl.src_path, COALESCE(dl.dst_id, ''), dl.src_type, dl.dst_path, COALESCE(dl.label, '')
		`, holders)
		rows, err := store.DB().QueryContext(ctx, query, args...)
		if err != nil {
			return snap, fmt.Errorf("load anchor doc links for code derived scope: %w", err)
		}
		for rows.Next() {
			var entry anchorDocLinkEntry
			var codePath string
			if err := rows.Scan(&entry.srcType, &entry.srcPath, &entry.dstID, &entry.dstPath, &entry.label, &codePath); err != nil {
				_ = rows.Close()
				return snap, fmt.Errorf("scan anchor doc link: %w", err)
			}
			byAnchor := snap.bySrcAnchor[entry.srcPath]
			if byAnchor == nil {
				byAnchor = map[string][]anchorDocLinkEntry{}
				snap.bySrcAnchor[entry.srcPath] = byAnchor
			}
			byAnchor[entry.dstID] = append(byAnchor[entry.dstID], entry)
			if codePath != "" {
				snap.codePathByAnchor[entry.dstID] = codePath
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return snap, fmt.Errorf("iterate anchor doc links: %w", err)
		}
		if err := rows.Close(); err != nil {
			return snap, fmt.Errorf("close anchor doc links: %w", err)
		}
	}
	return snap, nil
}

// extraCodeDerivedPlan captures the post-ingest DerivedCode scope decision and
// any precomputed call-edge rebuild plan so ApplyStructuralFinalize and final
// code context refresh share the exact impacted path set without rescanning
// unrelated code files.
type extraCodeDerivedPlan struct {
	scopes                  []anchors.DerivedScope
	impactedCodePaths       []string
	globalFallback          bool
	plannedCallEdgePaths    []string
	hasPlannedCallEdgePaths bool
}

// extraDerivedCodeScopes returns any additional DerivedCode obligations needed
// after code and note ingestion complete.
//
// Invariant: code embeddings (pkg/embedindex.Syncer) depend on:
//  1. Each code file's own content, intel_code_anchors, and rationale (covered
//     by path-scoped DerivedCode tickets for changed/retired code paths).
//  2. Cross-file outgoing call summaries (intel_edges kind='calls'), which can
//     change for callers outside the modified path when code definitions change
//     (DefDeltas.HasChanges()) or a code file retires (len(retiredCode) > 0).
//     When reverse-index backfill is complete and neither recovery nor
//     force-reindex is active, DefDeltas is narrowed to the exact caller paths
//     resolved by PlanCallEdgeRebuildForDefDeltas; incomplete backfill,
//     recovery, force-reindex, and code retirements fall back to global
//     DerivedCode.
//  3. Related doc labels from doc_links(dst_kind='anchor'), which attach to the
//     code path owning dst_id in intel_code_anchors — narrowed to path-scoped
//     DerivedCode tickets when the owning code path is known, falling back to
//     global DerivedCode only if a changed dst_id cannot be mapped to a path.
//
// Ordinary note edits (or note additions/deletions/alias changes) that neither
// alter anchor doc_links nor reparse code files queue no DerivedCode work.
func extraDerivedCodeScopes(
	ctx context.Context,
	service *anchors.Service,
	store *sqlite.Store,
	tracker *anchorDocLinkTracker,
	codeResult codeintel.IndexResult,
	retiredCode []string,
	changedNotes []string,
	deletedNotes []string,
	existing map[anchors.DerivedScope]anchors.DerivedWork,
	markedCodeGlobal bool,
	recovery bool,
) (extraCodeDerivedPlan, error) {
	if markedCodeGlobal {
		return extraCodeDerivedPlan{globalFallback: true}, nil
	}
	if len(retiredCode) > 0 {
		return extraCodeDerivedPlan{
			scopes:         []anchors.DerivedScope{{Kind: anchors.DerivedCode}},
			globalFallback: true,
		}, nil
	}
	var (
		impactedCallers         []string
		plannedCallEdgePaths    []string
		hasPlannedCallEdgePaths bool
	)
	if codeResult.DefDeltas.HasChanges() {
		canScope := !recovery && !anchors.IsForceReindex(ctx) && service != nil
		if canScope {
			complete, ok, err := store.ReverseIndexBackfillComplete(ctx)
			if err != nil {
				return extraCodeDerivedPlan{}, err
			}
			canScope = ok && complete
		}
		if !canScope {
			return extraCodeDerivedPlan{
				scopes:         []anchors.DerivedScope{{Kind: anchors.DerivedCode}},
				globalFallback: true,
			}, nil
		}
		plan, err := service.PlanCallEdgeRebuildForDefDeltas(ctx, codeResult.ChangedCallerPaths, codeResult.DefDeltas)
		if err != nil {
			return extraCodeDerivedPlan{}, err
		}
		impactedCallers = plan.Paths
		plannedCallEdgePaths = plan.Paths
		hasPlannedCallEdgePaths = true
	}
	changedSources := mergePaths(changedNotes, deletedNotes, codeResult.IndexedPaths, retiredCode)
	linkCodePaths, needGlobal, err := tracker.changedCodePaths(ctx, store, changedSources)
	if err != nil {
		return extraCodeDerivedPlan{}, err
	}
	if needGlobal {
		return extraCodeDerivedPlan{
			scopes:                  []anchors.DerivedScope{{Kind: anchors.DerivedCode}},
			globalFallback:          true,
			plannedCallEdgePaths:    plannedCallEdgePaths,
			hasPlannedCallEdgePaths: hasPlannedCallEdgePaths,
		}, nil
	}
	impacted := mergePaths(codeResult.IndexedPaths, impactedCallers, linkCodePaths)
	var scopes []anchors.DerivedScope
	for _, p := range impacted {
		scope := anchors.DerivedScope{Kind: anchors.DerivedCode, Path: p}
		if _, exists := existing[scope]; !exists {
			scopes = append(scopes, scope)
		}
	}
	return extraCodeDerivedPlan{
		scopes:                  scopes,
		impactedCodePaths:       impacted,
		plannedCallEdgePaths:    plannedCallEdgePaths,
		hasPlannedCallEdgePaths: hasPlannedCallEdgePaths,
	}, nil
}
