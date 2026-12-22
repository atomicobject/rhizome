package indexcore

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/app/indexwriter"
	"github.com/atomicobject/rhizome/pkg/app/noteownership"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/paths"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// Publish owns the actual structural operations shared by both adapters. It
// preserves the existing code semantic submitter carried in ctx, including
// bounded pre-persistence preparation overlap. It invokes no embedding provider.
func Publish(ctx context.Context, lease *indexlock.Lease, request Request, d Discovery, service *anchors.Service, store *sqlite.Store, writer Writer, options PublishOptions) (result Result, resultErr error) {
	done := indexingperf.StartSpan(ctx, "structural_publication")
	defer func() { done(resultErr) }()
	if err := lease.Validate(request.VaultDefinition.BasePath()); err != nil {
		return result, fmt.Errorf("structural publication lease: %w", err)
	}
	result = Result{FullDiscovery: d.FullDiscovery}
	if d.noop {
		return result, nil
	}
	if service == nil || store == nil || writer == nil {
		return result, fmt.Errorf("structural service, store, and writer are required")
	}
	if err := d.captureBaseline(ctx, request, store); err != nil {
		return result, err
	}
	var (
		reparseCode           = anchors.IsForceReindex(ctx)
		stamps                fullDiscoveryStamps
		currentOntologyResult *ontology.SyncResult
	)
	if d.FullDiscovery {
		var err error
		stamps, err = inspectFullDiscoveryStamps(ctx, request, store, d.hasPersistedCode)
		if err != nil {
			return result, err
		}
		reparseCode = reparseCode || stamps.parserConfigChanged || stamps.codeVersionUpgrade
	}
	request.NoteMetadata = request.NoteMetadata.WithSourceScope()
	runtime, err := request.NoteMetadata.FormatRuntime()
	if err != nil {
		return result, err
	}
	vp, err := paths.NewVaultPaths(request.VaultDefinition.BasePath())
	if err != nil {
		return result, err
	}

	hasRecoveryDebt := d.Recovery
	hasReadyDerivedDebt := d.FullDiscovery && (d.GraphRecovery || d.CodeRecovery || d.NotesRecovery || d.OntologyRecovery)
	forceFullScope := hasRecoveryDebt || request.ForceFullScope || request.ForceMetadata || request.ForceOntology || reparseCode || stamps.scopeConfigChanged
	ontologyCurrent := false
	var extraTouches []sqlite.NoteSourceTouch
	var directSavedPaths []string
	if d.FullDiscovery && !forceFullScope {
		baselineEligible := d.baseline.Eligible() && d.baseline.State().LoadedAt > 0
		if !baselineEligible {
			forceFullScope = true
		} else {
			var providerChanged bool
			var err error
			ontologyCurrent, providerChanged, currentOntologyResult, err = checkOntologyCurrent(ctx, request.VaultDefinition, store, runtime, d.baseline.State())
			if err != nil {
				return result, fmt.Errorf("check structural ontology freshness: %w", err)
			}
			if providerChanged {
				forceFullScope = true
			}
		}
	}
	if d.FullDiscovery && !forceFullScope {
		scan, err := detectChangedPaths(ctx, d.Snapshot, d.baseline, runtime, store, d.affected)
		if err != nil {
			return result, err
		}
		for _, p := range scan.changedPaths {
			d.affected[p] = struct{}{}
		}
		directSavedPaths = scan.directSavedPaths
		extraTouches = scan.sourceTouches
		if len(d.affected) == 0 && ontologyCurrent {
			return publishHashFirstNoop(ctx, request, d, store, writer, options, stamps, scan, currentOntologyResult, hasReadyDerivedDebt)
		}
	}
	var plan noteownership.TransitionPlan
	var upgrades projectionUpgrades
	var preparation notemeta.PublishedMetadataPreparation
	var metadata *notemeta.MetadataDelta
	var inPlacePaths []string
	prepareMetadata := func() error {
		sources := sealedSources(d.Snapshot, plan)
		err := indexingperf.RunPhase(ctx, "prepare_note_metadata", func(ctx context.Context) error {
			var err error
			preparation, err = request.NoteMetadata.PreparePublishedMetadata(ctx, d.CompleteNotePaths(), sources)
			return err
		})
		if err != nil {
			return fmt.Errorf("prepare sealed structural metadata: %w", err)
		}
		return nil
	}
	marked := map[string]struct{}{}
	markedGlobal := false
	markedNoteGlobal := false
	markedOntologyGlobal := false
	anchorLinks := newAnchorDocLinkTracker()
	tickets := map[anchors.DerivedScope]anchors.DerivedWork{}
	mark := func() error {
		if markedGlobal {
			return nil
		}
		var newPaths []string
		for _, p := range sortedSet(d.affected) {
			if _, ok := marked[p]; !ok {
				newPaths = append(newPaths, p)
				marked[p] = struct{}{}
			}
		}
		needOntologyGlobal := d.FullDiscovery && !forceFullScope && !ontologyCurrent && !markedOntologyGlobal
		if len(newPaths) == 0 && len(tickets) > 0 && !needOntologyGlobal {
			return nil
		}
		fullScope := forceFullScope || request.ForceOntology
		if fullScope {
			markedGlobal = true
			markedNoteGlobal = true
			markedOntologyGlobal = true
		}
		var scopes []anchors.DerivedScope
		if fullScope {
			scopes = dirtyScopes(nil, true)
		} else {
			matchedPaths, matchedCandidates := matchedSnapshotCandidates(d.Snapshot, newPaths)
			if len(matchedPaths) > 0 {
				if err := anchorLinks.captureBefore(ctx, store, matchedPaths); err != nil {
					return err
				}
			}
			if needOntologyGlobal {
				markedNoteGlobal = true
				markedOntologyGlobal = true
				scopes = append(scopes, dirtyNoteGlobalScopes()...)
			}
			if len(matchedPaths) > 0 {
				scopes = append(scopes, dirtyScopesForMatched(matchedPaths, matchedCandidates, markedNoteGlobal, markedOntologyGlobal)...)
			}
		}
		if len(scopes) == 0 {
			return nil
		}
		work, err := writer.SubmitDerivedDirty(ctx, scopes)
		if err != nil {
			return fmt.Errorf("mark structural derived obligations: %w", err)
		}
		for _, w := range work {
			tickets[w.DerivedScope] = w
		}

		return nil
	}
	for first := true; ; first = false {
		indexingperf.AddCount(ctx, indexingperf.OwnershipTransitionPasses, 1)
		plan, err = noteownership.BuildTransitionPlan(ctx, noteownership.TransitionInput{VaultPaths: vp, Snapshot: d.Snapshot, Runtime: runtime, ObservedAt: time.Now().Unix(), AffectedPaths: d.observationPaths(forceFullScope)})
		if err != nil {
			return result, fmt.Errorf("build structural ownership transitions: %w", err)
		}
		transitions := plan.Transitions()
		if first {
			upgrades, err = d.projectionUpgrades(ctx, store, plan, transitions, forceFullScope)
			if err != nil {
				return result, err
			}
			for path := range upgrades {
				d.affected[path] = struct{}{}
			}
		}
		transitions = upgrades.observations(transitions)
		preparedThisPass := false
		if first {
			if candidates := d.inPlaceCandidates(request, plan); len(candidates) > 0 {
				if err := prepareMetadata(); err != nil {
					return result, err
				}
				preparedThisPass = true
				delta, refreshTransitions, err := prepareInPlaceNoteRefreshBatch(ctx, request, store, d.baseline, preparation, candidates)
				if err != nil {
					return result, err
				}
				if delta != nil && len(refreshTransitions) > 0 {
					transitions = refreshTransitions
					metadata, inPlacePaths = delta, candidates
				}
			}
		}
		if err := d.captureTransitionEdges(ctx, store, transitions, forceFullScope); err != nil {
			return result, err
		}
		if err := mark(); err != nil {
			return result, err
		}
		committed, err := writer.SubmitOwnershipTransitions(ctx, transitions)
		if err != nil {
			return result, err
		}
		expanded, err := d.observe(committed)
		if err != nil {
			return result, err
		}
		if expanded {
			d.Snapshot, err = d.rediscover(ctx)
			if err != nil {
				return result, err
			}
			continue
		}
		if len(inPlacePaths) == 0 {
			if !preparedThisPass {
				if err := prepareMetadata(); err != nil {
					return result, err
				}
			}
			preparedTransitions, err := preparation.OwnershipTransitions(time.Now().Unix())
			if err != nil {
				return result, err
			}
			preparedTransitions = upgrades.prepared(preparedTransitions)
			if err := d.captureTransitionEdges(ctx, store, preparedTransitions, forceFullScope); err != nil {
				return result, err
			}
			committed, err = writer.SubmitOwnershipTransitions(ctx, preparedTransitions)
			if err != nil {
				return result, err
			}
			expanded, err = d.observe(committed)
			if err != nil {
				return result, err
			}
		}
		if options.AfterPreparedOwnershipCommit != nil {
			if err := options.AfterPreparedOwnershipCommit(ctx); err != nil {
				return result, err
			}
		}
		if !expanded {
			break
		}
		d.Snapshot, err = d.rediscover(ctx)
		if err != nil {
			return result, err
		}
	}
	deletedNotes, retiredCode := retiredPaths(d.Snapshot)
	fatal := fatalPaths(plan, preparation)
	retiredFatal, err := retireDirectSavedFatalArtifacts(ctx, &d, writer, fatal)
	if err != nil {
		return result, err
	}
	fullMetadata := forceFullScope || request.ForceMetadata || retiredFatal
	for path := range fatal {
		if _, ok := plan.Source(paths.NotePath(path)); !ok {
			fullMetadata = true
		}
	}
	if !fullMetadata && metadata == nil {
		var needsFull bool
		metadata, needsFull, err = request.NoteMetadata.BuildPublishedPathMetadataDeltaFromPreparation(ctx, request.VaultDefinition, store, d.baseline, preparation, deletedNotes)
		if err != nil {
			return result, err
		}
		fullMetadata = needsFull
	}
	if fullMetadata && !markedNoteGlobal {
		work, err := writer.SubmitDerivedDirty(ctx, dirtyNoteGlobalScopes())
		if err != nil {
			return result, err
		}
		for _, w := range work {
			tickets[w.DerivedScope] = w
		}
		markedNoteGlobal = true
		markedOntologyGlobal = true
	}
	if fullMetadata {
		indexingperf.AddCount(ctx, indexingperf.MetadataPublicationComplete, 1)
		metadata, err = request.NoteMetadata.BuildPublishedMetadataDeltaFromPreparation(ctx, request.VaultDefinition, &obsidian.Note{}, store, preparation)
		if err != nil {
			return result, fmt.Errorf("build complete structural metadata: %w", err)
		}
	}
	if !fullMetadata {
		indexingperf.AddCount(ctx, indexingperf.MetadataPublicationScoped, 1)
	}
	metadata = mergeSourceTouches(metadata, d.baseline, extraTouches)
	// Ownership transitions (including code-only retirements) clear
	// note_metadata_state as a read barrier. When no note metadata row changed
	// and the captured baseline remains eligible, republish that exact baseline
	// state so downstream ontology sync sees ready metadata without re-projecting
	// untouched notes.
	if metadata == nil && d.Reconciliation.Required() && d.baseline.Eligible() {
		state := d.baseline.State()
		metadata = &notemeta.MetadataDelta{State: state}
	}
	onlyAffectedIngest := d.FullDiscovery && !forceFullScope && !reparseCode
	candidateSet := ingestCandidates(d.Snapshot, plan, d.affected, fatal, upgrades, onlyAffectedIngest)
	codeCandidates, noteCandidates, sources := candidateSet.code, candidateSet.notes, candidateSet.sources
	if reparseCode {
		for i := range codeCandidates {
			codeCandidates[i].ForceRead = true
		}
	}
	indexingperf.AddCount(ctx, indexingperf.StructuralCodeCandidates, int64(len(codeCandidates)))
	indexingperf.AddCount(ctx, indexingperf.StructuralNoteCandidates, int64(len(noteCandidates)))
	codeService := service
	if len(codeCandidates) > 0 {
		codeService, err = buildBatchCodeService(ctx, vp, request, d, runtime, store, service, metadata)
		if err != nil {
			return result, err
		}
	}
	var progressCallbacks = options.BeforeIngest
	var progress *codeintel.ProgressCallbacks
	if progressCallbacks != nil {
		progress = progressCallbacks(len(codeCandidates), len(noteCandidates))
	}
	indexCode := func() error {
		err := indexingperf.RunPhase(ctx, "index_code", func(ctx context.Context) error {
			var err error
			result.Code, err = codeintel.IndexCandidates(ctx, codeService, writer, vp.Root(), codeCandidates, progress)
			return err
		})
		if err != nil {
			return err
		}
		result.Code.Unchanged += candidateSet.unchangedCode
		return writer.FlushAndWait(ctx)
	}
	// Notes and the ontology publish before code, which is usually the longest
	// phase, so typed reads stop waiting as early as possible. A failure in
	// either still lets code indexing finish before it is reported.
	err = indexingperf.RunPhase(ctx, "ingest_notes", func(ctx context.Context) error {
		var err error
		result.Notes, err = codeintel.IngestMarkdownCandidatesWithSources(ctx, service, writer, request.NoteMetadata, vp.Root(), noteCandidates, sources, progress)
		return err
	})
	if err != nil {
		return result, err
	}
	result.Notes.Unchanged += candidateSet.unchangedNotes
	ingestedNotes := result.Notes.ChangedPaths
	if len(result.Notes.BuildErrors) > 0 {
		if err := indexCode(); err != nil {
			return result, err
		}
		first := result.Notes.BuildErrors[0]
		return result, fmt.Errorf("note indexing failed for %d source(s); first failure: %s: %s", len(result.Notes.BuildErrors), first.Path, first.Error)
	}
	if err := writer.FlushAndWait(ctx); err != nil {
		return result, err
	}
	var metadataChanges, metadataDeletes []string
	if metadata != nil {
		if err := narrowMetadataLinkRebuild(ctx, request, d, runtime, store, metadata, retiredFatal, fatal); err != nil {
			return result, err
		}
		for _, row := range metadata.Notes {
			metadataChanges = append(metadataChanges, row.Path)
		}
		metadataDeletes = metadata.DeletedPaths
		if err := indexingperf.RunPhase(ctx, "sync_note_metadata", func(ctx context.Context) error {
			if err := writer.SubmitNoteMetadataDelta(ctx, *metadata); err != nil {
				return err
			}
			return writer.FlushAndWait(ctx)
		}); err != nil {
			return result, err
		}
	}
	if stampPaths := publishedNoteStampPaths(d, fullMetadata); len(stampPaths) > 0 {
		if err := writer.SubmitMaintenance(ctx, func(ctx context.Context) error {
			return store.StampNoteIndexerVersion(ctx, stampPaths, anchors.NoteIndexerVersion)
		}); err != nil {
			return result, fmt.Errorf("stamp note indexer version: %w", err)
		}
		if err := writer.FlushAndWait(ctx); err != nil {
			return result, err
		}
	}
	var directSavedPresent []string
	for _, p := range directSavedPaths {
		if _, isFatal := fatal[p]; !isFatal {
			directSavedPresent = append(directSavedPresent, p)
		}
	}
	result.Notes.ChangedPaths = mergePaths(result.Notes.ChangedPaths, metadataChanges, directSavedPresent)
	result.Notes.DeletedPaths = mergePaths(result.Notes.DeletedPaths, metadataDeletes, deletedNotes, sortedSet(fatal))
	result.Notes.Deleted = len(result.Notes.DeletedPaths)
	ontologyChanged := result.Notes.ChangedPaths
	if request.ForceOntology {
		ontologyChanged = noteStrings(d.CompleteNotePaths())
	}
	ontologyQueue := newOntologyDeltaDirtyMarker(store, writer, request, result.Notes.ChangedPaths, result.Notes.DeletedPaths, tickets, &markedOntologyGlobal)
	err = indexingperf.RunPhase(ctx, "sync_ontology", func(ctx context.Context) error {
		var err error
		if len(inPlacePaths) > 0 && slices.Equal(ontologyChanged, inPlacePaths) && len(result.Notes.DeletedPaths) == 0 {
			result.Ontology, err = ontology.SyncPublishedNoteEdits(ctx, request.NoteMetadata, request.VaultDefinition, &obsidian.Note{}, store, ontologyQueue, inPlacePaths)
		} else {
			result.Ontology, err = ontology.SyncPublishedPathsWithOptions(ctx, request.NoteMetadata, request.VaultDefinition, &obsidian.Note{}, store, ontologyQueue, ontologyChanged, result.Notes.DeletedPaths, ontology.SyncOptions{
				RetiredRoots: d.retiredOntologyRoots(),
				ForceRebind:  d.Recovery,
			})
		}
		return err
	})
	var ontologyErr error
	if err != nil {
		ontologyErr = fmt.Errorf("sync structural ontology: %w", err)
	} else if err := writer.FlushAndWait(ctx); err != nil {
		return result, err
	}
	if err := indexCode(); err != nil {
		return result, errors.Join(ontologyErr, err)
	}
	if result.Code.Indexed > 0 || d.Recovery {
		if err := refreshNoteMentions(ctx, service, store, writer, mentionRefreshCandidates(noteCandidates, ingestedNotes, d.Recovery), sources); err != nil {
			return result, err
		}
	}
	if err := syncCodeNoteRefsAfterMetadata(ctx, codeRefSyncInput{
		vp: vp, request: request, discovery: d, runtime: runtime, store: store, writer: writer,
		metadata: metadata, freshCodePaths: result.Code.IndexedPaths, retiredCode: retiredCode,
		deletedNotes: mergePaths(deletedNotes, metadataDeletes), tickets: tickets, forceRescan: anchors.IsForceReindex(ctx),
	}); err != nil {
		return result, err
	}
	extraCodePlan, err := extraDerivedCodeScopes(ctx, service, store, anchorLinks, result.Code, retiredCode, result.Notes.ChangedPaths, result.Notes.DeletedPaths, tickets, markedGlobal, d.Recovery)
	if err != nil {
		return result, err
	}
	result.ImpactedCodeContextPaths = extraCodePlan.impactedCodePaths
	result.CodeContextGlobalFallback = extraCodePlan.globalFallback
	if len(extraCodePlan.scopes) > 0 {
		work, err := writer.SubmitDerivedDirty(ctx, extraCodePlan.scopes)
		if err != nil {
			return result, err
		}
		for _, w := range work {
			tickets[w.DerivedScope] = w
		}
	}
	if err := writer.SubmitStructuralFinalize(ctx, indexwriter.StructuralFinalize{ChangedCodePaths: mergePaths(result.Code.IndexedPaths, retiredCode), ChangedCallerPaths: result.Code.ChangedCallerPaths, DefDeltas: result.Code.DefDeltas, PlannedCallEdgePaths: extraCodePlan.plannedCallEdgePaths, HasPlannedCallEdgePaths: extraCodePlan.hasPlannedCallEdgePaths, AffectedAnchorIDs: d.Reconciliation.AffectedAnchorIDs(), Complete: d.FullDiscovery, RecomputeScopes: result.Code.Indexed > 0 || len(result.Notes.ChangedPaths) > 0 || len(result.Notes.DeletedPaths) > 0 || d.Recovery}); err != nil {
		return result, err
	}
	if ontologyErr != nil {
		return result, ontologyErr
	}
	ontologyQueue.applyChangedPaths(&result)
	if err := writer.FlushAndWait(ctx); err != nil {
		return result, err
	}
	for _, w := range tickets {
		if w.Path != "" {
			if _, global := tickets[anchors.DerivedScope{Kind: w.Kind}]; global {
				continue
			}
		}
		result.DerivedWork = append(result.DerivedWork, w)
	}
	sortDerived(result.DerivedWork)
	if err := writer.SubmitActivateDerived(ctx, result.DerivedWork); err != nil {
		return result, err
	}
	if hasReadyDerivedDebt {
		if err := writer.FlushAndWait(ctx); err != nil {
			return result, err
		}
		result.DerivedWork, err = mergeReadyDerivedWork(ctx, store, result.DerivedWork, request.DueDerivedWorkOnly, time.Now())
		if err != nil {
			return result, err
		}
	}
	result.Snapshot = d.Snapshot
	result.Reconciliation = d.Reconciliation
	result.CodeRetirements = retiredCode
	result.StructuralGeneration = d.Reconciliation.AcknowledgementGeneration()
	if result.Reconciliation.Required() {
		if err := writer.AcknowledgeOwnershipReconciliation(ctx, result.StructuralGeneration); err != nil {
			return result, fmt.Errorf("acknowledge structural ownership: %w", err)
		}
	}
	if d.FullDiscovery && (request.ParserConfigHash != "" || request.ScopeConfigHash != "") {
		if err := writer.SubmitMaintenance(ctx, func(ctx context.Context) error {
			if request.ParserConfigHash != "" {
				if err := store.SetMetadata(ctx, sqlite.MetaKeyParserConfigHash, request.ParserConfigHash); err != nil {
					return err
				}
			}
			if request.ScopeConfigHash != "" {
				return store.SetScopeConfigHash(ctx, request.ScopeConfigHash)
			}
			return nil
		}); err != nil {
			return result, fmt.Errorf("stamp structural configuration hashes: %w", err)
		}
	}
	return result, nil
}
