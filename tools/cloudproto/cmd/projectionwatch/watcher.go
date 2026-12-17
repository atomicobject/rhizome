package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/indexstore"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/noteformat/builtin"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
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
	pause                   chan chan struct{}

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
		pause:         make(chan chan struct{}),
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
