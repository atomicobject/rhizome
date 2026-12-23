package bootstrap

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	"github.com/atomicobject/rhizome/pkg/indexprogress"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/notemeta"

	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/atomicobject/rhizome/pkg/vault/watchhub"

	"github.com/atomicobject/rhizome/pkg/embedindex"
)

// watchDirtyKind classifies why a path entered a live watcher batch. Its
// string values are serialized into LiveEpoch JSON.
type watchDirtyKind string

const (
	watchDirtyUnknown   watchDirtyKind = "unknown"
	watchDirtyCreated   watchDirtyKind = "created"
	watchDirtyModified  watchDirtyKind = "modified"
	watchDirtyRemoved   watchDirtyKind = "removed"
	watchDirtyRenamed   watchDirtyKind = "renamed"
	watchDirtyRecreated watchDirtyKind = "recreated"
)

func watchDirtyKindFromString(raw string) watchDirtyKind {
	switch raw {
	case string(watchDirtyCreated):
		return watchDirtyCreated
	case string(watchDirtyRemoved):
		return watchDirtyRemoved
	case string(watchDirtyRenamed):
		return watchDirtyRenamed
	case string(watchDirtyRecreated):
		return watchDirtyRecreated
	case string(watchDirtyUnknown):
		return watchDirtyUnknown
	default:
		return watchDirtyModified
	}
}

const (
	defaultWatcherTickInterval  = 3 * time.Second
	throughputWatcherBurstCount = 32
)

// unifiedSemanticWatcher coordinates ownership batches, embedding sync, and
// graph scores from file system changes. It decides *what* work is needed and
// debounces it; the runtime's indexing lane decides *when* that work runs and
// owns .rhizome/index.lock (SPEC-0104 US3).
type unifiedSemanticWatcher struct {
	// runCtx is the watcher's lifetime. Work submitted to the lane runs under
	// the lane's own job context instead, so an explicit index or an external
	// priority request can cancel it.
	runCtx              context.Context
	vaultPath           string
	vaultDef            obsidian.VaultDefinition
	noteRuntime         noteformat.Runtime
	codeCfg             codeanchor.Config
	noteMetadataIndexer notemeta.Indexer
	watchHub            *watchhub.Hub
	noteSvc             *codeanchor.Service
	intelStore          *semdb.Store
	syncerMu            sync.RWMutex
	noteSyncer          *embedindex.NoteSyncer
	nodeSyncer          *embedindex.OntologyNodeSyncer
	codeSyncer          *embedindex.Syncer
	lane                lane.Lane
	health              *liveHealthTracker
	progress            *indexprogress.Tracker
	debug               bool
	opts                UnifiedSemanticWatcherOptions

	noteSemanticStore bool
	codeSemanticStore bool

	pendingMu               sync.Mutex
	pendingByRel            map[string]watchDirtyKind
	pendingValidationOnly   map[string]struct{}
	pendingAtomicParentDirs map[string]struct{}
	// eventCount numbers filesystem events per path, so a verified source
	// stat stays trusted only until the next event for it (live_sync.go).
	eventCount              map[string]uint64
	inputVersion            atomic.Uint64
	pendingResync           bool
	pendingStartupReconcile bool
	bootCatchUpInFlight     bool
	pendingReasons          map[string]int64
	// indexPathExclusions and noteIncludes hold lock-free snapshots of the
	// current vault-local index DB exclusions and notes.includes patterns for
	// retainHubEvents (called on the watchhub dispatch goroutine).
	indexPathExclusions atomic.Pointer[map[string]struct{}]
	noteIncludes        atomic.Pointer[[]string]
	batchesCompleted    atomic.Int64
	fullDiscoveries     atomic.Int64
	ownershipWake       chan struct{}
	watcherDone         chan struct{}
	derived             *derivedScheduler
	stopWatchHub        func()

	validationMu       sync.Mutex
	validationTimer    *time.Timer
	validationDeadline time.Time

	// selectionIgnoreDigest is the ignore digest of the last published selection.
	selectionIgnoreDigest string

	onConfigurationChanged func(obsidian.VaultDefinition, repoconfig.Resolved, noteSelectionPolicy) (*codeanchor.Service, error)
	configuration          *repoconfig.Resolved
	internalMu             sync.Mutex
	internalSnapshot       *internalWatchSnapshot
	onProcessedPath        func(rel string)
	publishEvent           func(kind string, data any)
	// Test-only seams: production leaves these nil.
	beforeReconcile              func(context.Context) error
	afterPreparedOwnershipCommit func(context.Context) error
	beforeSelectionCompile       func()
}

type internalChangeEffect struct {
	reloadVaultDef         bool
	refreshMeta            bool
	refreshOntology        bool
	invalidateQueryRecipes bool
	invalidateCapabilities bool
}

// WatcherDeps holds dependencies for starting the unified semantic watcher.
type WatcherDeps struct {
	VaultDef            obsidian.VaultDefinition
	NoteRuntime         noteformat.Runtime
	CodeConfig          codeanchor.Config
	NoteMetadataIndexer notemeta.Indexer
	WatchHub            *watchhub.Hub
	NoteSvc             *codeanchor.Service
	IntelStore          *semdb.Store
	NoteSyncer          *embedindex.NoteSyncer
	NodeSyncer          *embedindex.OntologyNodeSyncer
	CodeSyncer          *embedindex.Syncer
	// SemanticStore flags mean the semantic domain is configured enabled. A nil
	// syncer retains recovery debt even if opening the destination store failed.
	NoteSemanticStore bool
	CodeSemanticStore bool
	// Lane serializes every indexing job and owns the index lock. Without one
	// the watcher observes changes but performs no indexing work.
	Lane         lane.Lane
	Health       *liveHealthTracker
	Progress     *indexprogress.Tracker
	Options      *UnifiedSemanticWatcherOptions
	PublishEvent func(kind string, data any)
	// OnConfigurationChanged publishes one validated ownership/configuration replacement.
	OnConfigurationChanged func(obsidian.VaultDefinition, repoconfig.Resolved, noteSelectionPolicy) (*codeanchor.Service, error)
	Configuration          *repoconfig.Resolved
}

// UnifiedSemanticWatcherOptions controls watcher loop timing.
// Primarily intended for deterministic tests; production uses defaults.
type UnifiedSemanticWatcherOptions struct {
	TickInterval time.Duration
	Now          func() time.Time
	Tick         <-chan time.Time
}

func (o UnifiedSemanticWatcherOptions) normalize() UnifiedSemanticWatcherOptions {
	out := o
	if out.TickInterval <= 0 {
		out.TickInterval = defaultWatcherTickInterval
	}
	if out.Now == nil {
		out.Now = time.Now
	}
	return out
}

// StartUnifiedSemanticWatcher starts the background watcher for semantic indexing.
// It coordinates embedding sync and graph score computation based on file changes.
func StartUnifiedSemanticWatcher(ctx context.Context, vaultPath string, deps WatcherDeps, debug bool) *unifiedSemanticWatcher {
	opts := UnifiedSemanticWatcherOptions{}
	if deps.Options != nil {
		opts = *deps.Options
	}
	opts = opts.normalize()

	w := &unifiedSemanticWatcher{
		runCtx:                 ctx,
		vaultPath:              vaultPath,
		vaultDef:               deps.VaultDef,
		noteRuntime:            deps.NoteRuntime,
		codeCfg:                deps.CodeConfig,
		noteMetadataIndexer:    deps.NoteMetadataIndexer,
		watchHub:               deps.WatchHub,
		noteSvc:                deps.NoteSvc,
		intelStore:             deps.IntelStore,
		noteSyncer:             deps.NoteSyncer,
		nodeSyncer:             deps.NodeSyncer,
		codeSyncer:             deps.CodeSyncer,
		lane:                   deps.Lane,
		health:                 deps.Health,
		progress:               deps.Progress,
		debug:                  debug,
		opts:                   opts,
		publishEvent:           deps.PublishEvent,
		ownershipWake:          make(chan struct{}, 1),
		watcherDone:            make(chan struct{}),
		onConfigurationChanged: deps.OnConfigurationChanged,
		configuration:          deps.Configuration,
		internalSnapshot:       captureInternalWatchSnapshot(vaultPath, deps.VaultDef),
	}
	w.noteSemanticStore = deps.NoteSemanticStore
	w.codeSemanticStore = deps.CodeSemanticStore
	w.setWatcherPathPolicy(deps.VaultDef, deps.Configuration)

	if w.intelStore != nil && w.lane != nil {
		w.derived = newDerivedScheduler(w)
	}
	w.subscribeWatchHub()
	go w.run()
	return w
}

// schedulerHealth reports active derived work and writer contention.
func (w *unifiedSemanticWatcher) schedulerHealth() LiveSchedulerHealth {
	if w == nil || w.lane == nil {
		return LiveSchedulerHealth{}
	}
	status := w.lane.Status()
	if w.derived == nil {
		return LiveSchedulerHealth{GraphLockContention: status.Held != ""}
	}
	w.derived.mu.Lock()
	running := w.derived.running
	w.derived.mu.Unlock()
	return LiveSchedulerHealth{EmbeddingRunning: running != "" && running != codeanchor.DerivedGraph, GraphRunning: running == codeanchor.DerivedGraph, GraphPending: status.Queued > 0, GraphLockContention: status.Held != ""}
}

func (w *unifiedSemanticWatcher) stopValidationTimer() {
	if w == nil {
		return
	}
	w.validationMu.Lock()
	defer w.validationMu.Unlock()
	if w.validationTimer != nil {
		w.validationTimer.Stop()
		w.validationTimer = nil
	}
	w.validationDeadline = time.Time{}
}

func (w *unifiedSemanticWatcher) setDerivedSyncers(noteSyncer *embedindex.NoteSyncer, nodeSyncer *embedindex.OntologyNodeSyncer, codeSyncer *embedindex.Syncer) {
	if w == nil {
		return
	}
	w.syncerMu.Lock()
	if noteSyncer != nil {
		w.noteSyncer = noteSyncer
	}
	if nodeSyncer != nil {
		w.nodeSyncer = nodeSyncer
	}
	if codeSyncer != nil {
		w.codeSyncer = codeSyncer
	}
	w.syncerMu.Unlock()
}

func (w *unifiedSemanticWatcher) derivedSyncers() (*embedindex.NoteSyncer, *embedindex.OntologyNodeSyncer, *embedindex.Syncer, bool, bool) {
	if w == nil {
		return nil, nil, nil, false, false
	}
	w.syncerMu.RLock()
	defer w.syncerMu.RUnlock()
	return w.noteSyncer, w.nodeSyncer, w.codeSyncer, w.noteSemanticStore, w.codeSemanticStore
}

func (w *unifiedSemanticWatcher) pendingDirtyCount() int {
	if w == nil {
		return 0
	}
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	return len(w.pendingByRel) + len(w.pendingAtomicParentDirs)
}

func epochID(epoch *LiveEpoch) int64 {
	if epoch == nil {
		return 0
	}
	return epoch.ID
}
