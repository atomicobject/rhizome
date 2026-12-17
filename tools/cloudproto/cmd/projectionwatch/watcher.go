package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/app/indexwriter"
	"github.com/atomicobject/rhizome/pkg/app/noteownership"
	"github.com/atomicobject/rhizome/pkg/indexstore"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/noteformat/builtin"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/assetroots"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/ignore"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/atomicobject/rhizome/pkg/vault/watchhub"
)

const (
	runtimeLockFilename       = "runtime.lock"
	defaultTickInterval       = 3 * time.Second
	defaultWatchDebounce      = 150 * time.Millisecond
	defaultOpenRecoveryWindow = 30 * time.Second
	defaultSyncRetryInterval  = 25 * time.Millisecond
	runtimeHeartbeatInterval  = 30 * time.Second
	maxBatchRetryDelay        = time.Minute
)

var (
	errNotRuntimeOwner = errors.New("another runtime owns this vault")
	errWatcherPending  = errors.New("vault runtime has unapplied filesystem changes")
)

type watcherConfig struct {
	vaultDef        obsidian.VaultDefinition
	resolved        repoconfig.Resolved
	noteSvc         *codeanchor.Service
	selector        noteownership.Selector
	indexExclusions map[string]struct{}
	noteIncludes    []string
	configHash      string
	ignoreDigest    string
}

func (c *watcherConfig) admitNote(p paths.NotePath, formats noteformat.Runtime, links *paths.SymlinkCache) bool {
	selection, err := c.selector.SelectCached(paths.RelPath(p), links)
	return err == nil && selection.Owner == notediscovery.Note && formats.CanProject(selection.Provider)
}

type sourceWitness struct {
	size   int64
	mtime  time.Time
	hash   string
	events uint64
}

type internalChangeEffect struct {
	reloadSelection bool
	refreshOntology bool
}

func (e internalChangeEffect) any() bool {
	return e.reloadSelection || e.refreshOntology
}

// projectionWatcher runs Rhizome's WatchHub and structural indexcore publisher
// for one private projection without loading server, embedding, action, or
// agent packages.
type projectionWatcher struct {
	ctx          context.Context
	cancel       context.CancelFunc
	vaultPath    string
	formats      noteformat.Runtime
	noteMetadata notemeta.Indexer
	store        *semdb.Store
	storeCleanup func()
	writeMu      sync.Mutex
	lane         *lane.Executor
	hub          *watchhub.Hub
	unsubHub     func()
	stopBeat     func()
	releaseLock  func() error

	cfg atomic.Pointer[watcherConfig]

	pendingMu               sync.Mutex
	pendingByRel            map[string]struct{}
	eventCount              map[string]uint64
	pendingResync           bool
	pendingStartupReconcile bool
	inputVersion            atomic.Uint64
	ownershipWake           chan struct{}

	sourcesMu       sync.Mutex
	verifiedSources map[string]sourceWitness

	workers   sync.WaitGroup
	closeOnce sync.Once
	closeErr  error
}

func openProjectionWatcher(parent context.Context, root string) (*projectionWatcher, error) {
	ctx := vaultconfig.WithEnv(parent, vaultconfig.FromContext(parent))
	formats, err := builtin.NewRuntime()
	if err != nil {
		return nil, fmt.Errorf("compose note formats: %w", err)
	}
	noteMetadata, err := notemeta.NewIndexer(formats)
	if err != nil {
		return nil, fmt.Errorf("compose note metadata indexer: %w", err)
	}
	vault := &repoconfig.Vault{Env: vaultconfig.FromContext(ctx), Name: root}
	vaultDef, resolved, err := vault.ResolveConfiguration(nil)
	if err != nil {
		return nil, err
	}
	vaultPath := vaultDef.BasePath()

	rtCtx, cancel := context.WithCancel(ctx)
	w := &projectionWatcher{
		ctx:           rtCtx,
		cancel:        cancel,
		vaultPath:     vaultPath,
		formats:       formats,
		noteMetadata:  noteMetadata,
		ownershipWake: make(chan struct{}, 1),
	}

	cleanup := true
	defer func() {
		if cleanup {
			_ = w.Close()
		}
	}()

	lockPath := filepath.Join(vaultPath, repoconfig.RhizomeDirName, runtimeLockFilename)
	releaseLock, acquired, err := indexlock.TryAcquireWithOptions(lockPath, indexlock.AcquireOptions{Role: "runtime/election"})
	if err != nil {
		return nil, err
	}
	if !acquired {
		return nil, errNotRuntimeOwner
	}
	w.releaseLock = releaseLock
	w.stopBeat = indexlock.StartHeartbeat(rtCtx, lockPath, runtimeHeartbeatInterval)

	codeCfg := resolved.Code
	store, storeCleanup, err := openIntelStoreWithRetry(ctx, defaultOpenRecoveryWindow, func() (*semdb.Store, func(), error) {
		return indexstore.Open(vaultPath, indexstore.Options{
			Access:  indexstore.ReadWrite,
			Config:  &codeCfg,
			Create:  true,
			Context: rtCtx,
			Pool: sqliteutil.Options{
				MaxOpenConns:    4,
				MaxIdleConns:    4,
				ConnMaxIdleTime: 5 * time.Minute,
			},
		})
	})
	if err != nil {
		return nil, fmt.Errorf("open index store: %w", err)
	}
	store.SetWriteMu(&w.writeMu)
	w.store = store
	w.storeCleanup = storeCleanup

	cfg, err := buildWatcherConfig(rtCtx, vaultPath, vaultDef, resolved, formats, store, nil)
	if err != nil {
		return nil, err
	}
	w.cfg.Store(cfg)
	w.lane = lane.New(lane.Options{LockPath: repoconfig.IndexLockPath(vaultPath)})

	hub, err := watchhub.NewHub(vaultPath, watchhub.Options{
		UserExcludes: vaultDef.Excludes,
		IndexPaths:   resolvedIndexPaths(resolved),
		Debounce:     defaultWatchDebounce,
		Logger:       log.New(io.Discard, "", 0),
	})
	if err != nil {
		return nil, fmt.Errorf("start watch hub: %w", err)
	}
	w.hub = hub
	hub.Start(rtCtx)

	_ = hub.AddRoot(vaultPath, watchhub.RootOptions{Kind: watchhub.RootNotes, WatchForIgnore: true})
	_ = hub.AddRoot(filepath.Join(vaultPath, repoconfig.RhizomeDirName), watchhub.RootOptions{Kind: watchhub.RootNotes, IncludeHidden: true})
	if vaultDef.IsCollection() {
		for _, watchRoot := range vaultDef.WatchRoots() {
			_ = hub.AddRoot(watchRoot, watchhub.RootOptions{Kind: watchhub.RootNotes})
		}
	}
	if codeCfg.Enabled {
		for _, codeRoot := range codeintel.ResolveRoots(vaultPath, codeCfg.CodeRoots()) {
			_ = hub.AddRoot(codeRoot, watchhub.RootOptions{Kind: watchhub.RootCode})
		}
	}

	// Subscribe before installing watches so edits in the startup window cannot
	// slip past the first reconciliation.
	w.unsubHub = hub.Subscribe(
		"projection",
		watchhub.Filter{IncludeFiles: true, IncludeDirs: true, IncludeHidden: true, IncludeIgnored: true},
		w.retainHubEvents,
		func(_ context.Context, _ watchhub.StaleEvent) {
			w.retainWatchBatch(nil, true)
		},
	)
	hub.AddWatchRoots()

	w.pendingMu.Lock()
	w.pendingStartupReconcile = true
	w.inputVersion.Add(1)
	w.pendingMu.Unlock()

	w.workers.Add(1)
	go w.loop()

	cleanup = false
	return w, nil
}

func (w *projectionWatcher) Close() error {
	w.closeOnce.Do(func() {
		w.cancel()
		if w.unsubHub != nil {
			w.unsubHub()
		}
		if w.hub != nil {
			w.closeErr = errors.Join(w.closeErr, w.hub.Close())
		}
		w.workers.Wait()
		if w.lane != nil {
			w.lane.Close()
		}
		if w.storeCleanup != nil {
			w.storeCleanup()
		}
		if w.stopBeat != nil {
			w.stopBeat()
		}
		if w.releaseLock != nil {
			w.closeErr = errors.Join(w.closeErr, w.releaseLock())
		}
	})
	return w.closeErr
}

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
	w.prepareSync(changed, needsFullSync)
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
		if watchhub.HasHiddenSegment(clean.String()) && !hiddenPathExplicitlyIncluded(cfg.noteIncludes, clean.String(), false) {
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

func (w *projectionWatcher) sourceChanges(ctx context.Context) (map[string]struct{}, bool, bool, error) {
	cfg := w.cfg.Load()
	vaultDef := cfg.vaultDef
	discovered, err := obsidian.DiscoverFiles(vaultDef)
	if err != nil {
		return nil, false, false, err
	}
	state, err := w.store.GetNoteMetadataState(ctx)
	if err != nil {
		return nil, false, false, err
	}
	_, pendingReconcile, err := w.store.PendingOwnershipReconciliation(ctx)
	if err != nil {
		return nil, false, false, err
	}
	unreadyDerived, err := w.store.HasUnreadyDerivedWork(ctx)
	if err != nil {
		return nil, false, false, err
	}
	rows, err := w.store.CurrentNoteMetadataRows(ctx)
	if err != nil {
		return nil, false, false, err
	}
	stored := make(map[string]semdb.NoteMetadataRow, len(rows))
	for _, row := range rows {
		stored[row.Path] = row
	}
	abs := func(rel string) string { return filepath.Join(vaultDef.BasePath(), filepath.FromSlash(rel)) }
	changed := map[string]struct{}{}
	pending, resync := w.waitingInput()
	unseen := make(map[string]struct{}, len(rows))
	selected := make(map[string]struct{}, len(discovered))
	for rel := range stored {
		unseen[rel] = struct{}{}
	}
	links := paths.NewSymlinkCache()
	for _, raw := range discovered {
		if err := ctx.Err(); err != nil {
			return nil, false, false, err
		}
		notePath, err := paths.CleanNotePath(raw)
		if err != nil {
			continue
		}
		rel := notePath.String()
		row, known := stored[rel]
		if !known && !cfg.admitNote(notePath, w.formats, links) {
			continue
		}
		delete(unseen, rel)
		selected[rel] = struct{}{}
		info, err := os.Stat(abs(rel))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if known {
				changed[rel] = struct{}{}
			}
		case err != nil:
			return nil, false, false, err
		case !known || info.Size() != row.Size || info.ModTime().Unix() != row.Mtime:
			changed[rel] = struct{}{}
		case w.sourceVerified(rel, info, row.ContentHash, w.events(rel)):
		default:
			differs, err := contentDiffers(abs(rel), row.ContentHash)
			if err != nil {
				return nil, false, false, err
			}
			if differs {
				changed[rel] = struct{}{}
			} else {
				w.rememberSource(rel, info, row.ContentHash, w.events(rel))
			}
		}
	}
	w.pruneEvents(selected)
	w.pruneSources(selected)
	needsFullSync := !state.Ready || state.LoadedAt <= 0
	waiting := needsFullSync || pendingReconcile || unreadyDerived || resync
	for rel := range unseen {
		if _, err := os.Stat(abs(rel)); errors.Is(err, fs.ErrNotExist) {
			changed[rel] = struct{}{}
		} else {
			needsFullSync = true
			waiting = true
		}
	}
	for _, rel := range pending {
		waiting = waiting || classifyInternalChange(rel).any()
	}
	return changed, needsFullSync, waiting, nil
}

func (w *projectionWatcher) retainHubEvents(_ context.Context, events []watchhub.WatchEvent) {
	cfg := w.cfg.Load()
	dirty := make(map[string]struct{}, len(events))
	resync := false
	for _, event := range events {
		rel := filepath.ToSlash(strings.TrimSpace(event.RelPath))
		if rel == "" || event.Ignored || w.shouldDropVaultRelPath(cfg, rel) {
			continue
		}
		effect := classifyInternalChange(rel)
		if !effect.any() && watchhub.HasHiddenSegment(rel) && !hiddenPathExplicitlyIncluded(cfg.noteIncludes, rel, event.IsDir) {
			// On macOS kqueue fallback, atomic saves (notes/.tmp -> notes/a.md)
			// emit only OpRename on the hidden temp path.
			if !event.IsDir && event.Op.Has(watchhub.OpRename) && strings.HasPrefix(path.Base(rel), ".") {
				resync = true
			}
			continue
		}
		if event.IsDir {
			if event.Op.Has(watchhub.OpCreate) || event.Op.Has(watchhub.OpRemove) || event.Op.Has(watchhub.OpRename) {
				resync = true
				if effect.refreshOntology {
					dirty[rel] = struct{}{}
				}
			}
			continue
		}
		if event.Op.Has(watchhub.OpRename) {
			resync = true
		}
		dirty[rel] = struct{}{}
	}
	if len(dirty) == 0 && !resync {
		return
	}
	w.retainWatchBatch(dirty, resync)
}

func (w *projectionWatcher) retainWatchBatch(dirty map[string]struct{}, resync bool) {
	w.pendingMu.Lock()
	if len(dirty) > 0 || resync {
		w.inputVersion.Add(1)
	}
	if len(dirty) > 0 {
		if w.pendingByRel == nil {
			w.pendingByRel = make(map[string]struct{}, len(dirty))
		}
		if w.eventCount == nil {
			w.eventCount = make(map[string]uint64, len(dirty))
		}
		for rel := range dirty {
			w.pendingByRel[rel] = struct{}{}
			w.eventCount[rel]++
		}
	}
	w.pendingResync = w.pendingResync || resync
	w.pendingMu.Unlock()

	select {
	case w.ownershipWake <- struct{}{}:
	default:
	}
}

func (w *projectionWatcher) prepareSync(changed map[string]struct{}, resync bool) {
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	if len(changed) > 0 {
		if w.pendingByRel == nil {
			w.pendingByRel = make(map[string]struct{}, len(changed))
		}
		for rel := range changed {
			w.pendingByRel[rel] = struct{}{}
		}
	}
	if resync {
		w.pendingResync = true
	}
}

func (w *projectionWatcher) waitingInput() ([]string, bool) {
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	out := make([]string, 0, len(w.pendingByRel))
	for rel := range w.pendingByRel {
		out = append(out, rel)
	}
	return out, w.pendingResync || w.pendingStartupReconcile
}

func (w *projectionWatcher) takePendingWatchBatch() (map[string]struct{}, bool, bool) {
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	dirty, resync, startup := w.pendingByRel, w.pendingResync, w.pendingStartupReconcile
	w.pendingByRel = nil
	w.pendingResync = false
	w.pendingStartupReconcile = false
	return dirty, resync, startup
}

func (w *projectionWatcher) restoreWatchBatch(dirty map[string]struct{}, resync, startup bool) {
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	if len(dirty) > 0 {
		if w.pendingByRel == nil {
			w.pendingByRel = make(map[string]struct{}, len(dirty))
		}
		for rel := range dirty {
			w.pendingByRel[rel] = struct{}{}
		}
	}
	w.pendingResync = w.pendingResync || resync
	w.pendingStartupReconcile = w.pendingStartupReconcile || startup
}

func (w *projectionWatcher) events(rel string) uint64 {
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	return w.eventCount[rel]
}

func (w *projectionWatcher) pruneEvents(keep map[string]struct{}) {
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	for rel := range w.eventCount {
		if _, ok := keep[rel]; !ok {
			delete(w.eventCount, rel)
		}
	}
}

func (w *projectionWatcher) sourceVerified(rel string, info fs.FileInfo, hash string, events uint64) bool {
	w.sourcesMu.Lock()
	defer w.sourcesMu.Unlock()
	seen, ok := w.verifiedSources[rel]
	return ok && seen.hash == hash && seen.events == events && seen.size == info.Size() && seen.mtime.Equal(info.ModTime())
}

func (w *projectionWatcher) rememberSource(rel string, info fs.FileInfo, hash string, events uint64) {
	w.sourcesMu.Lock()
	defer w.sourcesMu.Unlock()
	if w.verifiedSources == nil {
		w.verifiedSources = map[string]sourceWitness{}
	}
	w.verifiedSources[rel] = sourceWitness{size: info.Size(), mtime: info.ModTime(), hash: hash, events: events}
}

func (w *projectionWatcher) pruneSources(keep map[string]struct{}) {
	w.sourcesMu.Lock()
	defer w.sourcesMu.Unlock()
	for rel := range w.verifiedSources {
		if _, ok := keep[rel]; !ok {
			delete(w.verifiedSources, rel)
		}
	}
}

func (w *projectionWatcher) reloadSelection(current *watcherConfig) (*watcherConfig, error) {
	resolved, err := repoconfig.Load(w.vaultPath)
	if err != nil {
		return nil, fmt.Errorf("reload configuration: %w", err)
	}
	if err := resolved.ValidateFor(w.vaultPath); err != nil {
		return nil, err
	}
	if current.resolved.Code.IndexPath != resolved.Code.IndexPath {
		return nil, errors.New("indexPath changed; restart projection watcher")
	}
	updatedDef := definitionForConfiguration(w.vaultPath, current.vaultDef, resolved)
	nextCfg, err := buildWatcherConfig(w.ctx, w.vaultPath, updatedDef, resolved, w.formats, w.store, current)
	if err != nil {
		return nil, err
	}
	if w.hub != nil {
		w.hub.SetIndexPaths(resolvedIndexPaths(resolved))
		w.hub.ReplaceUserExcludes(updatedDef.Excludes)
	}
	w.cfg.Store(nextCfg)
	return nextCfg, nil
}

func (w *projectionWatcher) shouldDropVaultRelPath(cfg *watcherConfig, rel string) bool {
	if watchhub.ShouldDropVaultRelPath(rel) {
		return true
	}
	if w.hub != nil && w.hub.ShouldDropVaultRelPath(rel) {
		return true
	}
	return watchhub.MatchesExcludedRelPath(cfg.indexExclusions, rel)
}

func scopedOwnedPaths(d indexcore.Discovery) []paths.RelPath {
	var owned []paths.RelPath
	for _, c := range d.Snapshot.Candidates() {
		if c.Owner == notediscovery.Note || c.Owner == notediscovery.Code ||
			c.PreviousOwner == notediscovery.Note || c.PreviousOwner == notediscovery.Code {
			owned = append(owned, c.Path)
		}
	}
	sort.Slice(owned, func(i, j int) bool { return owned[i] < owned[j] })
	return owned
}

func buildWatcherConfig(
	ctx context.Context,
	vaultPath string,
	vaultDef obsidian.VaultDefinition,
	resolved repoconfig.Resolved,
	formats noteformat.Runtime,
	store *semdb.Store,
	previous *watcherConfig,
) (*watcherConfig, error) {
	codeCfg := resolved.Code
	roots, err := indexcore.ResolveCodeRoots(vaultPath, indexcore.CodeRoots(codeCfg))
	if err != nil {
		return nil, fmt.Errorf("resolve code roots: %w", err)
	}
	selector, err := noteownership.CompileSelector(noteownership.SelectorInput{
		VaultDefinition: vaultDef,
		Registry:        formats.Registry(),
		CodeRoots:       roots,
		CodeLanguage: func(ref paths.CodePathRef) codeanchor.Lang {
			lang, _ := codeanchor.LangForPath(ref.Abs.String())
			if codeCfg.AutomaticScope && codeCfg.LanguageDisabled(lang) {
				return ""
			}
			return lang
		},
	})
	if err != nil {
		return nil, fmt.Errorf("compile ownership selector: %w", err)
	}

	var noteSvc *codeanchor.Service
	if previous != nil && reflect.DeepEqual(previous.resolved.Code, codeCfg) {
		noteSvc = previous.noteSvc
	} else {
		var warmCtx context.Context
		if codeCfg.Enabled {
			warmCtx = ctx
		}
		noteSvc, _ = codeintel.NewCodeAnchorService(codeintel.CodeAnchorServiceConfig{
			VaultPath:        vaultPath,
			CodeCfg:          codeCfg,
			Store:            store,
			WarmCacheContext: warmCtx,
			IncludeIndexers:  codeCfg.Enabled,
			WriteAccess:      codeCfg.Enabled,
		})
	}

	var exclusions map[string]struct{}
	if vp, err := paths.NewVaultPaths(vaultPath); err == nil {
		exclusions = watchhub.BuildIndexPathExclusions(vp, resolvedIndexPaths(resolved))
	}
	return &watcherConfig{
		vaultDef:        vaultDef,
		resolved:        resolved,
		noteSvc:         noteSvc,
		selector:        selector,
		indexExclusions: exclusions,
		noteIncludes:    append([]string(nil), vaultDef.Includes...),
		configHash:      hashFile(filepath.Join(vaultPath, repoconfig.RhizomeDirName, repoconfig.RhizomeConfigFilename)),
		ignoreDigest:    ignore.SelectionIgnoreDigest(vaultDef.BasePath(), vaultDef.Excludes),
	}, nil
}

func openIntelStoreWithRetry(
	ctx context.Context,
	recoveryWindow time.Duration,
	open func() (*semdb.Store, func(), error),
) (*semdb.Store, func(), error) {
	deadline := time.Now().Add(recoveryWindow)
	delay := 100 * time.Millisecond
	var lastErr error
	for {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if lastErr != nil && !time.Now().Before(deadline) {
			return nil, nil, lastErr
		}
		store, cleanup, err := open()
		if err == nil {
			return store, cleanup, nil
		}
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if !sqliteutil.IsBusyOrLocked(err) {
			return nil, nil, err
		}
		lastErr = err
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, nil, lastErr
		}
		timer := time.NewTimer(min(delay, remaining))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, nil, ctx.Err()
		case <-timer.C:
		}
		delay = min(2*delay, time.Second)
	}
}

func resolvedIndexPaths(cfg repoconfig.Resolved) []string {
	raw := []string{
		cfg.Code.IndexPath,
		cfg.NoteEmbeddings.IndexPath,
		cfg.CodeEmbeddings.IndexPath,
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		clean := filepath.Clean(p)
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out
}

func definitionForConfiguration(vaultPath string, current obsidian.VaultDefinition, resolved repoconfig.Resolved) obsidian.VaultDefinition {
	if resolved.Local == nil {
		return current
	}
	updated := repoconfig.LocalConfigToDefinition(vaultPath, resolved.Local)
	if updated.Name == "" {
		updated.Name = current.Name
	}
	return updated
}

func contentDiffers(abs, wantHash string) (bool, error) {
	content, err := os.ReadFile(abs)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:]) != wantHash, nil
}

func hashFile(abs string) string {
	data, err := os.ReadFile(abs)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func classifyInternalChange(rel string) internalChangeEffect {
	rel = filepath.ToSlash(strings.TrimSpace(rel))
	switch {
	case rel == ".rhizome/config.yml", rel == ".rhizome/ignore", rel == ".obsidianignore":
		return internalChangeEffect{reloadSelection: true, refreshOntology: true}
	case assetroots.IsAssetRootOrAncestor(rel, assetroots.Ontology):
		return internalChangeEffect{refreshOntology: true}
	case assetroots.IsAssetPath(rel, assetroots.Ontology) && filepath.Ext(rel) == ".graphql":
		return internalChangeEffect{refreshOntology: true}
	default:
		return internalChangeEffect{}
	}
}

func hiddenPathExplicitlyIncluded(includes []string, rel string, isDir bool) bool {
	rel = strings.Trim(filepath.ToSlash(strings.TrimSpace(rel)), "/")
	if rel == "" || len(includes) == 0 {
		return false
	}
	parts := strings.Split(rel, "/")
	if !isDir && strings.HasPrefix(parts[len(parts)-1], ".") {
		return false
	}
	hiddenDir := ""
	for i, part := range parts {
		if strings.HasPrefix(part, ".") {
			hiddenDir = strings.Join(parts[:i+1], "/")
		}
	}
	if hiddenDir == "" {
		return false
	}
	prefix := strings.ToLower(hiddenDir) + "/"
	for _, raw := range includes {
		pat := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(raw)), "./")
		if strings.HasPrefix(strings.ToLower(pat), prefix) {
			return true
		}
	}
	return false
}
