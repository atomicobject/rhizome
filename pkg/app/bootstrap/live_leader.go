package bootstrap

import (
	"log/slog"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/vault/watchhub"
)

// Phase 4: Leader work (runs continuously in background)
func (rt *LiveRuntime) initPhase4Leader() {
	defer rt.observeCapabilityPhase("leader")()
	if rt.disableLeaderWork {
		return
	}
	rt.startWorker(func() {
		select {
		case <-rt.ctx.Done():
			return
		case <-rt.leaderCh:
			rt.startLeaderWork()
		}
	})
}

func (rt *LiveRuntime) startLeaderWork() {
	defer rt.liveWatcherSettledOnce.Do(func() { close(rt.liveWatcherSettled) })
	noteSvc := rt.codeAnchorSvc.Load()
	intelStore := rt.intelStore.Load()
	hub := rt.hub.Load()
	configurationView := rt.Snapshot()
	vaultDef, leaderCodeCfg := configurationView.VaultDefinition, configurationView.Configuration.Code
	codeCfg := &leaderCodeCfg
	unifiedWatcherAvailable := noteSvc != nil && intelStore != nil

	// Wait for watch root registration before boot catch-up.
	subscriberReady := make(chan struct{})

	if codeCfg.Enabled && noteSvc != nil {
		// The unified watcher owns live note and code ingestion.
		noteRoots := []string{rt.VaultPath}

		rt.startWorker(func() {
			defer close(subscriberReady)
			if !rt.waitForWatchRootsReady() {
				return
			}
			if hub == nil {
				rt.recordDiagnostic(slog.LevelWarn, "watch_roots.skipped", nil, slog.String("reason_code", "watch_hub_unavailable"))
				return
			}
			for _, root := range noteRoots {
				_ = hub.AddRoot(root, watchhub.RootOptions{Kind: watchhub.RootNotes})
			}
			rt.ownershipConfigMu.Lock()
			err := rt.updateCodeWatchRoots(codeanchor.Config{}, rt.Configuration().Code)
			rt.ownershipConfigMu.Unlock()
			if err != nil {
				rt.recordDiagnostic(slog.LevelWarn, "watch_root.registration_failed", err)
			}
			rt.recordDiagnostic(slog.LevelInfo, "code_subscriber.skipped", nil, slog.String("reason_code", "unified_watcher_owns_ingest"))
			hub.AddWatchRoots()
		})
	} else {
		// Wait for Phase 1 watch-root installation to finish before allowing
		// boot catch-up to scan and clear startup reconcile on note-only vaults.
		rt.startWorker(func() {
			defer close(subscriberReady)
			if !rt.waitForWatchRootsReady() {
				return
			}
			if hub != nil {
				hub.AddWatchRoots()
			}
		})
	}

	rt.startLeaderIndexing(vaultDef, codeCfg, noteSvc, intelStore, hub, unifiedWatcherAvailable, subscriberReady)
}

func (rt *LiveRuntime) waitForWatchRootsReady() bool {
	if rt == nil || rt.watchRootsReady == nil {
		return true
	}
	select {
	case <-rt.ctx.Done():
		return false
	case <-rt.watchRootsReady:
		return true
	}
}
