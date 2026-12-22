package indexcore

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"sort"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/app/noteownership"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/paths"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
)

// Discover validates the metadata indexer and discovers current ownership under
// the caller's lease. Full discovery captures pre-transition metadata inventory
// here; scoped discovery defers that capture until Publish so unowned/validation-only
// batches skip metadata reads. Publish must use the same request, store, and held lease.
func Discover(ctx context.Context, request Request, store *sqlite.Store) (result Discovery, resultErr error) {
	ctx = indexingperf.WithPhase(ctx, "ownership_discovery")
	done := indexingperf.StartSpan(ctx, "ownership_discovery")
	defer func() { done(resultErr) }()
	if err := request.NoteMetadata.Validate(); err != nil {
		return Discovery{}, err
	}
	if store == nil {
		return Discovery{}, fmt.Errorf("structural store is required")
	}
	d := Discovery{FullDiscovery: request.Paths == nil, affected: map[string]struct{}{}, codeDocLinkRescan: map[string]struct{}{}}
	if request.Paths != nil && len(request.Paths) == 0 {
		d.noop = true
		return d, nil
	}
	runtime, err := request.NoteMetadata.FormatRuntime()
	if err != nil {
		return d, err
	}
	vp, err := paths.NewVaultPaths(request.VaultDefinition.BasePath())
	if err != nil || vp.Root() == "" {
		return d, fmt.Errorf("structural vault root is required")
	}
	d.CodeRoots, err = ResolveCodeRoots(vp.Root(), CodeRoots(request.CodeConfig))
	if err != nil {
		return d, err
	}
	rawNotes, err := store.NotePaths(ctx)
	if err != nil {
		return d, err
	}
	if d.FullDiscovery {
		orphans, err := orphanedDirectSaveNotePaths(ctx, store)
		if err != nil {
			return d, err
		}
		if len(orphans) > 0 {
			rawNotes = mergePaths(rawNotes, orphans)
		}
	}
	d.persistedNotes, err = cleanNotePaths(rawNotes)
	if err != nil {
		return d, err
	}
	rawCode, err := store.IndexedFilePaths(ctx)
	if err != nil {
		return d, err
	}
	codePaths, err := cleanCodePaths(rawCode)
	if err != nil {
		return d, err
	}
	d.hasPersistedCode = len(codePaths) > 0
	generation, pending, err := store.PendingOwnershipReconciliation(ctx)
	if err != nil {
		return d, err
	}
	unready, err := store.HasUnreadyDerivedWork(ctx)
	if err != nil {
		return d, err
	}
	d.GraphRecovery, err = store.HasDerivedWork(ctx, anchors.DerivedGraph)
	if err != nil {
		return d, err
	}
	d.CodeRecovery, err = store.HasDerivedWork(ctx, anchors.DerivedCode)
	if err != nil {
		return d, err
	}
	d.NotesRecovery, err = store.HasDerivedWork(ctx, anchors.DerivedNotes)
	if err != nil {
		return d, err
	}
	d.OntologyRecovery, err = store.HasDerivedWork(ctx, anchors.DerivedOntology)
	if err != nil {
		return d, err
	}
	d.Reconciliation, err = noteownership.NewReconciliationTracker(generation, pending)
	if err != nil {
		return d, err
	}
	d.Recovery = pending || unready
	if d.Recovery && !request.ForceMetadata && !request.ForceFullScope && !anchors.IsForceReindex(ctx) {
		d.interrupted, d.scopedRecovery, err = store.InterruptedScope(ctx)
		if err != nil {
			return d, err
		}
	}
	if pending {
		indexingperf.AddCount(ctx, indexingperf.OwnershipPendingReconciliation, 1)
		event(ctx, "reconciliation.pending", "unfinished_structural_work", slog.Int64("generation", generation))
	}
	if unready {
		indexingperf.AddCount(ctx, indexingperf.DerivedRecoveryInactive, 1)
	}
	for kind, recovery := range map[string]bool{"graph": d.GraphRecovery, "code": d.CodeRecovery, "notes": d.NotesRecovery, "ontology": d.OntologyRecovery} {
		if recovery {
			indexingperf.AddCount(ctx, indexingperf.DerivedRecovery.Select(kind), 1)
		}
	}
	d.FullDiscovery = d.FullDiscovery || d.Recovery || request.ForceMetadata || request.ForceFullScope
	d.input = noteownership.DiscoveryInput{VaultDefinition: request.VaultDefinition, Registry: runtime.Registry(), CodeRoots: d.CodeRoots, CodeLanguage: func(ref paths.CodePathRef) anchors.Lang {
		lang, _ := anchors.LangForPath(ref.Abs.String())
		if request.CodeConfig.AutomaticScope && request.CodeConfig.LanguageDisabled(lang) {
			return ""
		}
		return lang
	}, PersistedNotePaths: d.persistedNotes, PersistedCodePaths: codePaths}
	for _, p := range request.Paths {
		clean, err := paths.CleanRelPath(p.String())
		if err != nil || clean == "" || clean != p {
			return d, fmt.Errorf("structural path is not canonical: %q", p)
		}
		d.affected[p.String()] = struct{}{}
	}
	d.Snapshot, err = d.rediscover(ctx)
	if err != nil {
		return d, err
	}
	indexingperf.AddCount(ctx, indexingperf.OwnershipCandidates, int64(len(d.Snapshot.Candidates())))
	if d.FullDiscovery {
		indexingperf.AddCount(ctx, indexingperf.OwnershipDiscoveryComplete, 1)
	} else {
		indexingperf.AddCount(ctx, indexingperf.OwnershipDiscoveryScoped, 1)
	}
	for _, c := range d.Snapshot.OwnershipChangeCandidates() {
		d.affected[c.Path.String()] = struct{}{}
	}
	if d.scopedRecovery {
		for _, path := range d.interrupted {
			d.affected[path] = struct{}{}
		}
	} else if d.Recovery {
		d.affectEveryCandidate()
	}
	if d.FullDiscovery {
		err = d.captureBaseline(ctx, request, store)
	}
	return d, err
}

func (d *Discovery) affectEveryCandidate() {
	for _, c := range d.Snapshot.Candidates() {
		if c.Present {
			d.affected[c.Path.String()] = struct{}{}
		}
	}
}

// affectChangedCode adds the code files the interrupted run did not cover: those
// edited since, and callers whose call edges it left stale. Recovery observes
// every note already.
func (d *Discovery) affectChangedCode(ctx context.Context, formats noteformat.Runtime, store *sqlite.Store) error {
	skip := maps.Clone(d.affected)
	for _, c := range d.Snapshot.PresentNoteCandidates() {
		skip[c.Path.String()] = struct{}{}
	}
	scan, err := detectChangedPaths(ctx, d.Snapshot, d.baseline, formats, store, skip)
	if err != nil {
		return err
	}
	for _, path := range scan.changedPaths {
		d.affected[path] = struct{}{}
	}
	return nil
}

func (d *Discovery) captureBaseline(ctx context.Context, request Request, store *sqlite.Store) error {
	if d.baselineCaptured {
		return nil
	}
	baseline, err := request.NoteMetadata.CapturePublishedBaselineInventory(ctx, request.VaultDefinition, store)
	if err != nil {
		return err
	}
	d.baseline = baseline
	d.baselineCaptured = true
	return nil
}

// Only transitions that retire an existing target can remove incoming links.
// Capture those links before each write, including paths added on rediscovery.
func (d *Discovery) captureTransitionEdges(ctx context.Context, store *sqlite.Store, transitions []sqlite.OwnershipTransition, fullScope bool) error {
	if fullScope || !d.baseline.Eligible() || len(transitions) == 0 {
		return nil
	}
	targets := make([]string, 0, len(transitions))
	for _, transition := range transitions {
		if !transition.RefreshInPlace && !transition.UpgradeProjectionInPlace {
			targets = append(targets, transition.Path)
		}
	}
	if err := d.baseline.CaptureIncidentEdgesForPaths(ctx, store, targets); err != nil {
		return fmt.Errorf("capture pre-transition note links: %w", err)
	}
	return nil
}

func (d Discovery) rediscover(ctx context.Context) (noteownership.Snapshot, error) {
	if d.FullDiscovery {
		return noteownership.Discover(ctx, d.input)
	}
	raw := sortedSet(d.affected)
	scopes := make([]paths.RelPath, len(raw))
	for i, p := range raw {
		scopes[i] = paths.RelPath(p)
	}
	return noteownership.DiscoverScoped(ctx, d.input, scopes)
}
func CodeRoots(c anchors.Config) []string {
	result := append([]string{}, c.PythonRoots...)
	result = append(result, c.GoRoots...)
	result = append(result, c.TSRoots...)
	result = append(result, c.CSharpRoots...)
	return append(result, c.PHPRoots...)
}
func ResolveCodeRoots(root string, configured []string) ([]paths.AbsPath, error) {
	seen := map[string]struct{}{}
	var result []paths.AbsPath
	for _, raw := range configured {
		if filepath.IsAbs(raw) {
			raw = paths.ResolveSymlinks(raw).String()
			if paths.NormalizeAbsPathForCompare(raw) == paths.NormalizeAbsPathForCompare(root) {
				raw = "."
			}
		}
		resolved, err := codeintel.ResolveRoot(root, raw)
		if err != nil {
			return nil, err
		}
		if resolved == "" {
			continue
		}
		resolved = paths.ResolveSymlinks(resolved).String()
		key := paths.NormalizeAbsPathForCompare(resolved)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, paths.AbsPath(resolved))
	}
	sort.Slice(result, func(i, j int) bool { return result[i] < result[j] })
	return result, nil
}
func cleanNotePaths(raw []string) ([]paths.NotePath, error) {
	result := make([]paths.NotePath, len(raw))
	for i, p := range raw {
		clean, err := paths.CleanNotePath(p)
		if err != nil || clean.String() != p {
			return nil, fmt.Errorf("persisted note path is not canonical: %q", p)
		}
		result[i] = clean
	}
	return result, nil
}
func cleanCodePaths(raw []string) ([]paths.CodePath, error) {
	result := make([]paths.CodePath, len(raw))
	for i, p := range raw {
		clean, err := paths.CleanRelPath(p)
		if err != nil || clean == "" || clean.String() != p {
			return nil, fmt.Errorf("persisted code path is not canonical: %q", p)
		}
		result[i] = paths.CodePath(clean)
	}
	return result, nil
}
func sortedSet(set map[string]struct{}) []string {
	result := make([]string, 0, len(set))
	for p := range set {
		result = append(result, p)
	}
	sort.Strings(result)
	return result
}
func mergePaths(groups ...[]string) []string {
	set := map[string]struct{}{}
	for _, group := range groups {
		for _, p := range group {
			if p != "" {
				set[p] = struct{}{}
			}
		}
	}
	return sortedSet(set)
}
