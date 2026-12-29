package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/app/indexwriter"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/ignore"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/atomicobject/rhizome/pkg/vault/watchhub"
)

func (w *projectionWatcher) Sync(ctx context.Context) error {
	for {
		err := w.syncOnce(ctx)
		if !errors.Is(err, errWatcherPending) && !errors.Is(err, lane.ErrPreempted) && !errors.Is(err, lane.ErrExternalPriority) {
			return err
		}
		timer := time.NewTimer(defaultSyncRetryInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (w *projectionWatcher) syncOnce(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	changed, needsFullSync, waiting, err := w.sourceChanges(ctx)
	if err != nil {
		return err
	}
	if len(changed) == 0 && !waiting {
		if w.lane.Status().Busy {
			return errWatcherPending
		}
		return nil
	}
	w.restoreWatchBatch(changed, needsFullSync, false)
	handle := w.submitBatch()
	if handle == nil {
		if w.ctx.Err() != nil {
			return w.ctx.Err()
		}
		return errWatcherPending
	}
	select {
	case <-handle.Done():
	case <-ctx.Done():
		handle.Cancel()
		return ctx.Err()
	}
	if err := handle.Err(); err != nil {
		return err
	}
	changed, _, waiting, err = w.sourceChanges(ctx)
	if err != nil {
		return err
	}
	if len(changed) > 0 || waiting || w.lane.Status().Busy {
		return errWatcherPending
	}
	return nil
}

func (w *projectionWatcher) loop() {
	defer w.workers.Done()
	ticker := time.NewTicker(defaultTickInterval)
	defer ticker.Stop()
	var retryAt time.Time
	var retryDelay time.Duration
	inputVersion := w.inputVersion.Load()
	for {
		select {
		case <-w.ctx.Done():
			return
		case resume := <-w.pause:
			// The unbuffered handoff acknowledges that the previous batch
			// finished. WatchHub continues recording events until sync.
			select {
			case <-w.ctx.Done():
				return
			case <-resume:
				continue
			}
		case <-ticker.C:
			if !w.hasPendingWork() {
				continue
			}
		case <-w.ownershipWake:
		}
		if current := w.inputVersion.Load(); current != inputVersion {
			inputVersion = current
			retryAt, retryDelay = time.Time{}, 0
		}
		if time.Now().Before(retryAt) {
			continue
		}
		if handle := w.submitBatch(); handle != nil {
			select {
			case <-w.ctx.Done():
				return
			case <-handle.Done():
			}
			retryDelay = min(max(2*retryDelay, defaultTickInterval), maxBatchRetryDelay)
			if err := handle.Err(); err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				retryDelay = 0
			}
			retryAt = time.Now().Add(retryDelay)
		}
	}
}

func (w *projectionWatcher) hasPendingWork() bool {
	w.pendingMu.Lock()
	inputs := len(w.pendingByRel) > 0 || w.pendingResync || w.pendingStartupReconcile
	w.pendingMu.Unlock()
	if inputs {
		return true
	}
	if _, pending, err := w.store.PendingOwnershipReconciliation(w.ctx); err != nil || pending {
		return true
	}
	unready, err := w.store.HasUnreadyDerivedWork(w.ctx)
	return err != nil || unready
}

func (w *projectionWatcher) submitBatch() lane.Handle {
	handle, _, err := w.lane.Submit(w.ctx, lane.Request{
		Kind:     lane.KindWatcherBatch,
		Coalesce: true,
		Run: func(ctx context.Context, lease *indexlock.Lease, _ lane.Reporter) error {
			err := w.reconcileBatchUnderLease(ctx, lease)
			if err != nil && !errors.Is(err, ctx.Err()) {
				w.restoreWatchBatch(nil, true, false)
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return err
		},
	})
	if err != nil {
		return nil
	}
	return handle
}

func (w *projectionWatcher) reconcileBatchUnderLease(ctx context.Context, lease *indexlock.Lease) error {
	dirty, pendingResync, startupReconcile := w.takePendingWatchBatch()
	completed := false
	defer func() {
		if !completed {
			w.restoreWatchBatch(dirty, pendingResync, startupReconcile)
		}
	}()

	if err := ctx.Err(); err != nil {
		return err
	}
	_, pending, err := w.store.PendingOwnershipReconciliation(ctx)
	if err != nil {
		return err
	}
	unready, err := w.store.HasUnreadyDerivedWork(ctx)
	if err != nil {
		return err
	}
	resynced := pendingResync || unready
	if len(dirty) == 0 && !resynced && !startupReconcile && !pending {
		completed = true
		return nil
	}
	if err := w.reconcileOwnershipBatch(ctx, lease, dirty, resynced, startupReconcile, pending); err != nil {
		return err
	}
	completed = true
	return nil
}

func (w *projectionWatcher) reconcileOwnershipBatch(
	ctx context.Context,
	lease *indexlock.Lease,
	dirty map[string]struct{},
	resynced, startupReconcile, pending bool,
) error {
	cfg := w.cfg.Load()
	fullDiscovery := resynced || startupReconcile || pending
	forceMetadata := false
	forceOntology := false
	selectionChanged := false
	affected := make(map[string]struct{}, len(dirty))

	for rel := range dirty {
		rel = filepath.ToSlash(strings.TrimSpace(rel))
		if rel == "" {
			continue
		}
		if effect := classifyInternalChange(rel); effect.any() {
			if effect.reloadSelection {
				selectionChanged = true
				forceMetadata = true
				forceOntology = true
				fullDiscovery = true
			}
			if effect.refreshOntology {
				forceOntology = true
			}
			continue
		}
		clean, err := paths.CleanRelPath(rel)
		if err != nil || clean.String() != rel {
			continue
		}
		if w.shouldDropVaultRelPath(cfg, clean.String()) {
			continue
		}
		if watchhub.HasHiddenSegment(clean.String()) && !watchhub.HiddenPathExplicitlyIncluded(cfg.noteIncludes, clean.String(), false) {
			continue
		}
		affected[clean.String()] = struct{}{}
	}

	if resynced && !selectionChanged {
		if hashFile(filepath.Join(w.vaultPath, repoconfig.RhizomeDirName, repoconfig.RhizomeConfigFilename)) != cfg.configHash ||
			ignore.SelectionIgnoreDigest(cfg.vaultDef.BasePath(), cfg.vaultDef.Excludes) != cfg.ignoreDigest {
			selectionChanged = true
			forceMetadata = true
			forceOntology = true
			fullDiscovery = true
		}
	}
	if selectionChanged || forceOntology {
		nextCfg, err := w.reloadSelection(cfg)
		if err != nil {
			return err
		}
		cfg = nextCfg
	}

	if !fullDiscovery && !forceMetadata && !forceOntology && len(affected) == 0 {
		return nil
	}

	codeCfg := cfg.resolved.Code
	request := indexcore.Request{
		VaultDefinition:  cfg.vaultDef,
		CodeConfig:       codeCfg,
		ParserConfigHash: codeCfg.ParserConfigHash(),
		NoteMetadata:     w.noteMetadata,
		ForceMetadata:    forceMetadata,
		ForceOntology:    forceOntology,
		ForceFullScope:   pending || selectionChanged || forceMetadata || forceOntology,
	}
	if cfg.resolved.Local != nil {
		request.ScopeConfigHash = cfg.resolved.Local.ScopeConfigHash()
	}
	if !fullDiscovery && !forceMetadata && !forceOntology {
		request.Paths = make([]paths.RelPath, 0, len(affected))
		for rel := range affected {
			request.Paths = append(request.Paths, paths.RelPath(rel))
		}
		sort.Slice(request.Paths, func(i, j int) bool { return request.Paths[i] < request.Paths[j] })
	}

	discovery, err := indexcore.Discover(ctx, request, w.store)
	if err != nil {
		return fmt.Errorf("discover structural work: %w", err)
	}
	if request.Paths != nil && !discovery.FullDiscovery && !discovery.Recovery && !forceMetadata && !forceOntology && !codeCfg.CodeRefsEnabled() {
		owned := scopedOwnedPaths(discovery)
		if len(owned) == 0 {
			return nil
		}
		if len(owned) < len(request.Paths) {
			request.Paths = owned
			discovery, err = indexcore.Discover(ctx, request, w.store)
			if err != nil {
				return fmt.Errorf("discover owned structural work: %w", err)
			}
		}
	}

	queue := indexwriter.New(ctx, indexcore.BindWriterHandlers(indexwriter.Handlers{}, cfg.noteSvc, w.store))
	defer func() { _ = queue.Close() }()
	if _, err := indexcore.Publish(ctx, lease, request, discovery, cfg.noteSvc, w.store, queue, indexcore.PublishOptions{}); err != nil {
		return fmt.Errorf("publish structural work: %w", err)
	}
	return queue.FlushAndWait(ctx)
}
