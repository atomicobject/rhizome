package bootstrap

import (
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/atomicobject/rhizome/pkg/diagnostics"
	"github.com/atomicobject/rhizome/pkg/embedindex"
	"github.com/atomicobject/rhizome/pkg/vault/watchhub"
)

// Phase 1: Basic search capability (selection policy + warm read store + watchhub)
func (rt *LiveRuntime) initPhase1Search() {
	defer rt.observeCapabilityPhase("search")()
	watchRootsScheduled := false
	defer func() {
		if !watchRootsScheduled {
			rt.markWatchRootsReady()
		}
	}()
	defer func() {
		if r := recover(); r != nil {
			err := fmt.Errorf("search init panic: %v", r)
			rt.searchErr.Store(&err)
			close(rt.searchReady)
			// Continue to next phases so WaitFor* methods don't hang forever
			rt.startWorker(rt.initPhase2Semantic)
		}
	}()

	if !rt.requirements.Includes(RuntimeCapabilitySearch) {
		err := capabilityNotRequested(RuntimeCapabilitySearch)
		rt.searchErr.Store(&err)
		close(rt.searchReady)
		rt.startWorker(rt.initPhase2Semantic)
		return
	}

	// Compile the immutable ownership selector and publish a warm read-only
	// SQLite handle if an existing index is available.
	codeCfg := rt.Configuration().Code
	rt.codeCfg.Store(&codeCfg)
	selectionPolicy, err := compileNoteSelectionPolicy(rt.VaultDef, rt.noteFormats, codeCfg)
	if err != nil {
		err = fmt.Errorf("compile ownership selection: %w", err)
		rt.searchErr.Store(&err)
		close(rt.searchReady)
		rt.startWorker(rt.initPhase2Semantic)
		return
	}
	rt.setNoteSelectionPolicy(selectionPolicy)
	rt.publishWarmIntelStoreForRead(codeCfg)
	var watchRoots []string
	if rt.VaultDef.IsCollection() {
		watchRoots = rt.VaultDef.WatchRoots()
	}

	if !rt.disableWatchHub {
		// Initialize watchhub
		watchPolicy := embedindex.PolicyFor(embedindex.IndexRequest{
			Source:       embedindex.IndexSourceWatcher,
			LatencyClass: embedindex.LatencyAuto,
		})
		hubOpts := watchhub.Options{
			UserExcludes:  rt.VaultDef.Excludes,
			IndexPaths:    liveIndexPaths(rt.Configuration()),
			Debug:         rt.debug,
			Debounce:      watchPolicy.Debounce,
			ForceFSNotify: rt.forceFSNotify,
		}
		hub, err := watchhub.NewHub(rt.VaultPath, hubOpts)
		if err != nil {
			if diagnostics.FromContext(rt.ctx) != nil {
				rt.recordDiagnostic(slog.LevelWarn, "watchhub.unavailable", err)
			}
		} else {
			rt.hub.Store(hub)
			hub.Start(rt.ctx)
			rt.addCloser(func() {
				if err := hub.Close(); err != nil {
					rt.recordDiagnostic(slog.LevelWarn, "watchhub.close_failed", err)
				}
			})

			_ = hub.AddRoot(rt.VaultPath, watchhub.RootOptions{Kind: watchhub.RootNotes, WatchForIgnore: true})
			_ = hub.AddRoot(filepath.Join(rt.VaultPath, ".rhizome"), watchhub.RootOptions{Kind: watchhub.RootNotes, IncludeHidden: true})
			for _, root := range watchRoots {
				_ = hub.AddRoot(root, watchhub.RootOptions{Kind: watchhub.RootNotes})
			}

			watchRootsScheduled = true
			rt.startWorker(func() {
				defer rt.markWatchRootsReady()
				if rt.beforeAddWatchRoots != nil {
					rt.beforeAddWatchRoots()
				}
				hub.AddWatchRoots()
			})
		}
	}

	// Search capability is ready
	close(rt.searchReady)

	// Continue to phase 2
	rt.startWorker(rt.initPhase2Semantic)
}

func (rt *LiveRuntime) markWatchRootsReady() {
	if rt == nil || rt.watchRootsReady == nil {
		return
	}
	rt.watchRootsReadyOnce.Do(func() {
		close(rt.watchRootsReady)
	})
}
