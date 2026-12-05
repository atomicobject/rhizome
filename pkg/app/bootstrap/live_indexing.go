package bootstrap

import (
	"context"
	"errors"
	"log"
	"os"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	"github.com/atomicobject/rhizome/pkg/embeddings"

	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/cache"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/atomicobject/rhizome/pkg/vault/watchhub"

	"github.com/atomicobject/rhizome/pkg/embedindex"
)

// startLeaderIndexing starts every indexing actor the vault owner runs. It
// first installs the serialized indexing lane: from here on, boot catch-up,
// watcher batches, and explicit index jobs are lane jobs, and the lane is the
// only component in this process that acquires .rhizome/index.lock
// (SPEC-0104 US3).
func (rt *LiveRuntime) startLeaderIndexing(
	vaultDef obsidian.VaultDefinition,
	codeCfg *codeanchor.Config,
	cacheService *cache.Service,
	noteSvc *codeanchor.Service,
	intelStore *semdb.Store,
	hub *watchhub.Hub,
	unifiedWatcherAvailable bool,
	subscriberReady <-chan struct{},
) {
	// The leader/follower hint log is deleted by SPEC-0104; the parameter stays
	// until the serve lane drops it from the call.

	indexLane := rt.Lane()
	if indexLane == nil {
		indexLane = lane.New(lane.Options{LockPath: repoconfig.IndexLockPath(rt.VaultPath), Debug: rt.debug})
		rt.SetLane(indexLane)
		rt.addCloser(indexLane.Close)
	}

	// Ensure Ollama is ready only on the leader before embedding work begins.
	embCfg := rt.embCfg.Load()
	codeEmbCfg := rt.codeEmbCfg.Load()
	if embCfg != nil {
		if err := embeddings.EnsureOllamaForConfig(rt.ctx, *embCfg, os.Stderr); err != nil {
			log.Printf("semantic: %v", err)
		}
	}
	if codeEmbCfg != nil {
		if err := embeddings.EnsureOllamaForConfig(rt.ctx, *codeEmbCfg, os.Stderr); err != nil {
			log.Printf("code embeddings: %v", err)
		}
	}

	var watcher *unifiedSemanticWatcher
	if unifiedWatcherAvailable {
		if rt.beforeWatcherSubscribe != nil {
			rt.beforeWatcherSubscribe(rt)
		}
		noteSyncer := rt.noteSyncer.Load()
		var nodeSyncer *embedindex.OntologyNodeSyncer
		if noteSyncer != nil && noteSyncer.Provider != nil {
			nodeSyncer = &embedindex.OntologyNodeSyncer{
				Store:         intelStore,
				Provider:      noteSyncer.Provider,
				ProviderInfo:  noteSyncer.ProviderInfo,
				BatchSize:     noteSyncer.BatchSize,
				MaxConcurrent: noteSyncer.MaxConcurrent,
				EmbedGate:     noteSyncer.EmbedGate,
				EmbeddingNode: noteSyncer.EmbeddingNode,
			}
		}
		var watcherOpts *UnifiedSemanticWatcherOptions
		if rt.watcherTickInterval > 0 {
			watcherOpts = &UnifiedSemanticWatcherOptions{TickInterval: rt.watcherTickInterval}
		}
		configuration := rt.Configuration()
		effectiveCodeEmbCfg, _ := configuration.CodeEmbeddingsFor(configuration.NoteEmbeddings)
		noteSemanticStore := (embCfg != nil && embCfg.Enabled) ||
			(rt.requirements.Includes(RuntimeCapabilitySemantic) && configuration.NoteEmbeddings.Enabled)
		codeSemanticStore := (codeEmbCfg != nil && codeEmbCfg.Enabled) ||
			(rt.requirements.Includes(RuntimeCapabilityCodeEmbeddings) && effectiveCodeEmbCfg.Enabled)
		// Subscribe the semantic watcher to watchHub BEFORE starting boot
		// catch-up so edits during startup cannot fall through the gap between
		// boot scan and watch subscription.
		watcher = StartUnifiedSemanticWatcher(rt.ctx, rt.VaultPath, WatcherDeps{
			VaultDef:               vaultDef,
			NoteRuntime:            rt.noteFormats,
			CodeConfig:             *codeCfg,
			NoteMetadataIndexer:    rt.noteMetadataIndexer,
			CacheService:           cacheService,
			WatchHub:               hub,
			NoteSvc:                noteSvc,
			IntelStore:             intelStore,
			NoteSyncer:             noteSyncer,
			NodeSyncer:             nodeSyncer,
			CodeSyncer:             rt.codeSyncer.Load(),
			NoteSemanticStore:      noteSemanticStore,
			CodeSemanticStore:      codeSemanticStore,
			Lane:                   indexLane,
			Health:                 rt.liveHealth,
			Options:                watcherOpts,
			PublishEvent:           rt.PublishGlobalEvent,
			OnConfigurationChanged: rt.publishOwnershipConfiguration,
			Configuration:          &configuration,
		}, rt.debug)
		if rt.backgroundIndexer == nil {
			watcher.requestStartupReconcile()
		} else {
			watcher.beginBootCatchUp()
		}
		rt.liveWatcher.Store(watcher)
		rt.addCloser(watcher.closeDerived)
		rt.addCloser(watcher.stopValidationTimer)
		rt.addCloser(watcher.stopWatchHub)
	}

	// Boot catch-up runs after watcher subscription and watch-root installation
	// so startup performs one full read-and-hash discovery without losing edits
	// in the watch-subscription window.
	if rt.backgroundIndexer != nil {
		rt.startWorker(func() { rt.runBootCatchUp(vaultDef, subscriberReady, watcher, intelStore, cacheService) })
	}
}

type fullIndexCompletionCounter interface {
	CompletedFullIndexCount() int64
}

func completedFullIndexJobs(l lane.Lane) int64 {
	if c, ok := l.(fullIndexCompletionCounter); ok {
		return c.CompletedFullIndexCount()
	}
	return 0
}

func loadNoteContentHashes(ctx context.Context, store *semdb.Store) map[string]string {
	if store == nil {
		return nil
	}
	rows, err := store.CurrentNoteMetadataRows(ctx)
	if err != nil {
		return nil
	}
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		out[row.Path] = row.ContentHash
	}
	return out
}

func refreshCacheFromNoteHashDiff(ctx context.Context, cacheService *cache.Service, before, after map[string]string) {
	if cacheService == nil || before == nil || after == nil {
		return
	}
	changed := 0
	for p, hash := range after {
		if prev, ok := before[p]; !ok || prev != hash {
			cacheService.MarkDirty(p, cache.DirtyModified)
			changed++
		}
	}
	for p := range before {
		if _, ok := after[p]; !ok {
			cacheService.MarkDirty(p, cache.DirtyRemoved)
			changed++
		}
	}
	if changed > 0 {
		_ = cacheService.Refresh(ctx)
	}
}

// runBootCatchUp runs the boot catch-up through the configured indexer. The
// indexer (the serve readiness coordinator) submits the index itself as a
// KindBootCatchUp lane job; its pre-checks and post-index validation refresh
// run outside the job because the refresh takes .rhizome/index.lock, which the
// job holds.
func (rt *LiveRuntime) runBootCatchUp(
	vaultDef obsidian.VaultDefinition,
	subscriberReady <-chan struct{},
	watcher *unifiedSemanticWatcher,
	intelStore *semdb.Store,
	cacheService *cache.Service,
) {
	if subscriberReady != nil {
		select {
		case <-rt.ctx.Done():
			watcher.finishBootCatchUp(false)
			return
		case <-subscriberReady:
		}
	}
	beforeFull := completedFullIndexJobs(rt.Lane())
	var beforeHashes map[string]string
	if cacheService != nil && intelStore != nil {
		beforeHashes = loadNoteContentHashes(rt.ctx, intelStore)
	}
	err := rt.backgroundIndexer(rt.ctx, rt.noteMetadataIndexer, rt.VaultPath, vaultDef, rt.debug)
	if err != nil && rt.debug && !errors.Is(err, context.Canceled) {
		log.Printf("live: boot catch-up index: %v", err)
	}
	completedFull := err == nil && completedFullIndexJobs(rt.Lane()) > beforeFull
	if completedFull && beforeHashes != nil {
		refreshCacheFromNoteHashDiff(rt.ctx, cacheService, beforeHashes, loadNoteContentHashes(rt.ctx, intelStore))
	}
	watcher.finishBootCatchUp(completedFull)
}
