package bootstrap

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/atomicobject/rhizome/pkg/vault/watchhub"
)

// subscribeWatchHub connects the live semantic watcher to watchhub events and
// stale notifications. Stale notifications wake the watcher immediately because
// lane submits already coalesce.
func (w *unifiedSemanticWatcher) subscribeWatchHub() {
	w.stopWatchHub = func() {}
	if w.watchHub == nil {
		return
	}
	w.stopWatchHub = w.watchHub.Subscribe("semantic", watchhub.Filter{IncludeFiles: true, IncludeDirs: true, IncludeHidden: true, IncludeIgnored: true}, w.retainHubEvents, func(_ context.Context, event watchhub.StaleEvent) {
		w.retainWatchBatch(nil, nil, nil, true, map[string]int64{"stale_" + watchStaleReason(event.Reason): 1, "source_" + watchSource(event.Source): 1})
	})
}

func (w *unifiedSemanticWatcher) retainHubEvents(_ context.Context, events []watchhub.WatchEvent) {
	dirty := make(map[string]watchDirtyKind, len(events))
	var validationOnly map[string]struct{}
	var atomicParentDirs map[string]struct{}
	reasons := make(map[string]int64)
	resync := false
	for _, event := range events {
		rel := filepath.ToSlash(strings.TrimSpace(event.RelPath))
		if rel == "" {
			continue
		}
		if w.shouldDropVaultRelPath(rel) {
			continue
		}
		if event.Ignored {
			// Ignored events never enter structural indexing and never trigger
			// resync (even on rename or directory events). Validation-relevant
			// files and removed/renamed ignored directories enter the
			// validation-only invalidation set.
			if w.isValidationOnlyEligiblePath(rel) {
				if validationOnly == nil {
					validationOnly = make(map[string]struct{})
				}
				validationOnly[rel] = struct{}{}
				reasons["validation_only_ignored"]++
			}
			continue
		}
		effect := classifyInternalChange(rel)
		if !effect.any() && watchhub.HasHiddenSegment(rel) && !w.hiddenPathExplicitlyIncluded(rel, event.IsDir) {
			// On macOS kqueue, atomic saves (notes/.main.md.tmp -> notes/main.md)
			// emit only OpRename on the hidden temp path. Record its visible
			// parent directory so the next batch checks visible children against
			// SQLite without turning hidden swap renames into churn.
			if !event.IsDir && event.Op.Has(watchhub.OpRename) {
				if parent, ok := atomicSaveParentDir(rel, w.hiddenPathExplicitlyIncluded); ok {
					if atomicParentDirs == nil {
						atomicParentDirs = make(map[string]struct{})
					}
					atomicParentDirs[parent] = struct{}{}
					reasons["atomic_rename_candidate"]++
				}
			}
			if w.isValidationOnlyEligiblePath(rel) {
				if validationOnly == nil {
					validationOnly = make(map[string]struct{})
				}
				validationOnly[rel] = struct{}{}
				reasons["validation_only_hidden"]++
			}
			continue
		}
		if event.IsDir {
			// On Windows, ReadDirectoryChangesW emits OpWrite on parent directories
			// when child files change; only structural directory mutations
			// (create/remove/rename) require a resync.
			if event.Op.Has(watchhub.OpCreate) || event.Op.Has(watchhub.OpRemove) || event.Op.Has(watchhub.OpRename) {
				resync = true
				reasons["directory_event"]++
				if event.Op.Has(watchhub.OpRename) {
					reasons["directory_rename"]++
				}
				if event.Op.Has(watchhub.OpCreate) {
					reasons["directory_create"]++
				}
				// A generic resync loses the schema, recipe, and capability invalidation reason.
				if effect.refreshOntology || effect.invalidateQueryRecipes {
					dirty[rel] = watchDirtyModified
				}
			}
			continue
		}
		kind := watchDirtyModified
		if event.Op.Has(watchhub.OpRename) {
			resync = true
			reasons["file_rename"]++
		}
		switch {
		case event.Op.Has(watchhub.OpRemove) && event.Op.Has(watchhub.OpCreate):
			kind = watchDirtyRecreated
		case event.Op.Has(watchhub.OpRename):
			kind = watchDirtyRenamed
		case event.Op.Has(watchhub.OpRemove):
			kind = watchDirtyRemoved
		case event.Op.Has(watchhub.OpCreate):
			kind = watchDirtyCreated
		}
		dirty[rel] = kind
		reasons["file_"+string(kind)]++
	}
	if len(dirty) == 0 && len(validationOnly) == 0 && len(atomicParentDirs) == 0 && !resync {
		return
	}
	w.retainWatchBatch(dirty, validationOnly, atomicParentDirs, resync, reasons)
}

func (w *unifiedSemanticWatcher) retainWatchEvents(dirty map[string]watchDirtyKind, resync bool) {
	var reasons map[string]int64
	if resync {
		reasons = map[string]int64{"unspecified_resync": 1}
	}
	w.retainWatchInputs(dirty, resync, reasons)
}

func (w *unifiedSemanticWatcher) retainWatchInputs(dirty map[string]watchDirtyKind, resync bool, reasons map[string]int64) {
	w.retainWatchBatch(dirty, nil, nil, resync, reasons)
}

func (w *unifiedSemanticWatcher) retainWatchBatch(dirty map[string]watchDirtyKind, validationOnly, atomicParentDirs map[string]struct{}, resync bool, reasons map[string]int64) {
	w.retainInputsWithValidationOnly(dirty, validationOnly, atomicParentDirs, resync, reasons)
	if w.ownershipWake != nil {
		select {
		case w.ownershipWake <- struct{}{}:
		default:
		}
	}
}

func (w *unifiedSemanticWatcher) retainInputs(dirty map[string]watchDirtyKind, resync bool, reasons map[string]int64) {
	w.retainInputsWithValidationOnly(dirty, nil, nil, resync, reasons)
}

func (w *unifiedSemanticWatcher) retainInputsWithValidationOnly(dirty map[string]watchDirtyKind, validationOnly, atomicParentDirs map[string]struct{}, resync bool, reasons map[string]int64) {
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	if len(dirty) > 0 || len(validationOnly) > 0 || len(atomicParentDirs) > 0 || resync {
		w.inputVersion.Add(1)
	}
	if w.pendingByRel == nil && len(dirty) > 0 {
		w.pendingByRel = make(map[string]watchDirtyKind, len(dirty))
	}
	if w.eventCount == nil && len(dirty) > 0 {
		w.eventCount = make(map[string]uint64, len(dirty))
	}
	for path, kind := range dirty {
		w.pendingByRel[path] = kind
		w.eventCount[path]++
	}
	if len(validationOnly) > 0 {
		if w.pendingValidationOnly == nil {
			w.pendingValidationOnly = make(map[string]struct{}, len(validationOnly))
		}
		for path := range validationOnly {
			w.pendingValidationOnly[path] = struct{}{}
		}
	}
	if len(atomicParentDirs) > 0 {
		if w.pendingAtomicParentDirs == nil {
			w.pendingAtomicParentDirs = make(map[string]struct{}, len(atomicParentDirs))
		}
		for dir := range atomicParentDirs {
			w.pendingAtomicParentDirs[dir] = struct{}{}
		}
	}
	w.pendingResync = w.pendingResync || resync
	w.mergeWatchReasonsLocked(reasons)
}

// pruneEvents drops event counts for paths outside keep. A dropped path that
// returns starts counting again with no remembered stat to trust.
func (w *unifiedSemanticWatcher) pruneEvents(keep map[string]struct{}) {
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	for rel := range w.eventCount {
		if _, ok := keep[rel]; !ok {
			delete(w.eventCount, rel)
		}
	}
}

// events reports how many filesystem events the watcher has received for rel.
func (w *unifiedSemanticWatcher) events(rel string) uint64 {
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	return w.eventCount[rel]
}

// requestStartupReconcile schedules one startup full discovery on the next
// periodic tick (not via immediate ownershipWake) so startup callers opening
// against the ready runtime do not hit immediate index-lock contention, while
// SyncWatcher still reconciles immediately when needed.
func (w *unifiedSemanticWatcher) requestStartupReconcile() {
	if w == nil {
		return
	}
	w.pendingMu.Lock()
	w.pendingStartupReconcile = true
	w.inputVersion.Add(1)
	w.mergeWatchReasonsLocked(map[string]int64{"startup": 1})
	w.pendingMu.Unlock()
}

// beginBootCatchUp marks that boot catch-up is taking ownership of startup
// discovery. While in flight, periodic ticks do not admit a duplicate startup
// reconcile batch, while SyncWatcher and real watch events remain active.
func (w *unifiedSemanticWatcher) beginBootCatchUp() {
	if w == nil {
		return
	}
	w.pendingMu.Lock()
	w.pendingStartupReconcile = true
	w.bootCatchUpInFlight = true
	w.inputVersion.Add(1)
	w.mergeWatchReasonsLocked(map[string]int64{"startup": 1})
	w.pendingMu.Unlock()
}

// finishBootCatchUp records the outcome of boot catch-up. When it completed a
// full index after watch subscription, startup reconcile is cleared so startup
// performs one full read-and-hash discovery instead of two; otherwise startup
// reconcile stays pending for the next periodic tick.
func (w *unifiedSemanticWatcher) finishBootCatchUp(completedFullIndex bool) {
	if w == nil {
		return
	}
	w.pendingMu.Lock()
	w.bootCatchUpInFlight = false
	if completedFullIndex {
		w.pendingStartupReconcile = false
	}
	w.pendingMu.Unlock()
}

func (w *unifiedSemanticWatcher) takePendingWatchEvents() (map[string]watchDirtyKind, bool) {
	dirty, _, _, resync, _, _ := w.takePendingWatchBatch()
	return dirty, resync
}

func (w *unifiedSemanticWatcher) takePendingWatchInputs() (map[string]watchDirtyKind, bool, map[string]int64) {
	dirty, _, _, resync, _, reasons := w.takePendingWatchBatch()
	return dirty, resync, reasons
}

func (w *unifiedSemanticWatcher) takePendingWatchBatch() (map[string]watchDirtyKind, map[string]struct{}, map[string]struct{}, bool, bool, map[string]int64) {
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	dirty, validationOnly, atomicDirs, resync, reasons := w.pendingByRel, w.pendingValidationOnly, w.pendingAtomicParentDirs, w.pendingResync, w.pendingReasons
	startup := false
	if !w.bootCatchUpInFlight {
		startup = w.pendingStartupReconcile
		w.pendingStartupReconcile = false
	}
	w.pendingByRel = nil
	w.pendingValidationOnly = nil
	w.pendingAtomicParentDirs = nil
	w.pendingResync = false
	w.pendingReasons = nil
	return dirty, validationOnly, atomicDirs, resync, startup, reasons
}

// Retry old work without overwriting events received while it was running.
func (w *unifiedSemanticWatcher) restoreWatchEvents(dirty map[string]watchDirtyKind, resync bool) {
	w.restoreWatchInputs(dirty, resync, nil)
}

func (w *unifiedSemanticWatcher) restoreWatchInputs(dirty map[string]watchDirtyKind, resync bool, reasons map[string]int64) {
	w.restoreWatchBatch(dirty, nil, nil, resync, false, reasons)
}

func (w *unifiedSemanticWatcher) restoreWatchBatch(dirty map[string]watchDirtyKind, validationOnly, atomicParentDirs map[string]struct{}, resync, startup bool, reasons map[string]int64) {
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	if w.pendingByRel == nil && len(dirty) > 0 {
		w.pendingByRel = make(map[string]watchDirtyKind, len(dirty))
	}
	for path, kind := range dirty {
		if _, newer := w.pendingByRel[path]; !newer {
			w.pendingByRel[path] = kind
		}
	}
	if len(validationOnly) > 0 {
		if w.pendingValidationOnly == nil {
			w.pendingValidationOnly = make(map[string]struct{}, len(validationOnly))
		}
		for path := range validationOnly {
			w.pendingValidationOnly[path] = struct{}{}
		}
	}
	if len(atomicParentDirs) > 0 {
		if w.pendingAtomicParentDirs == nil {
			w.pendingAtomicParentDirs = make(map[string]struct{}, len(atomicParentDirs))
		}
		for dir := range atomicParentDirs {
			w.pendingAtomicParentDirs[dir] = struct{}{}
		}
	}
	w.pendingResync = w.pendingResync || resync
	w.pendingStartupReconcile = w.pendingStartupReconcile || startup
	w.mergeWatchReasonsLocked(reasons)
}

func (w *unifiedSemanticWatcher) mergeWatchReasonsLocked(reasons map[string]int64) {
	if w.pendingReasons == nil {
		w.pendingReasons = make(map[string]int64)
	}
	for reason, count := range reasons {
		w.pendingReasons[reason] += count
	}
}

func watchStaleReason(reason watchhub.StaleReason) string {
	switch reason {
	case watchhub.StaleWatcherError, watchhub.StaleOverflow, watchhub.StaleIgnoreChanged, watchhub.StaleDirRenamed, watchhub.StaleDirCreated, watchhub.StaleHintResync:
		return string(reason)
	default:
		return "unknown"
	}
}

func watchSource(source watchhub.Source) string {
	switch source {
	case watchhub.SourceFSNotify, watchhub.SourceHint:
		return string(source)
	default:
		return "unknown"
	}
}
