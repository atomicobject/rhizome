package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	anchorsqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/watchhub"
	"github.com/stretchr/testify/require"
)

// countingLane counts admitted watcher batches.
type countingLane struct {
	lane.Lane
	batches atomic.Int32
}

func (l *countingLane) Submit(ctx context.Context, req lane.Request) (lane.Handle, bool, error) {
	if req.Kind == lane.KindWatcherBatch {
		l.batches.Add(1)
	}
	return l.Lane.Submit(ctx, req)
}

// tickingWatcher runs the watcher loop on a test-owned ticker. Each send on
// tick returns once the loop took it; a second send proves the first was
// handled, including waiting for any batch it admitted.
func tickingWatcher(t *testing.T, w *unifiedSemanticWatcher) (*countingLane, func()) {
	t.Helper()
	counted := &countingLane{Lane: w.lane}
	w.lane = counted
	tick := make(chan time.Time)
	w.opts.Tick = tick
	ctx, cancel := context.WithCancel(context.Background())
	w.runCtx = ctx
	w.ownershipWake = make(chan struct{}, 1)
	w.watcherDone = make(chan struct{})
	go w.run()
	t.Cleanup(func() {
		cancel()
		<-w.watcherDone
	})
	return counted, func() {
		for range 2 {
			select {
			case tick <- time.Now():
			case <-time.After(30 * time.Second):
				t.Fatal("watcher loop did not take the tick")
			}
		}
	}
}

func TestWatcherIdleTicksAdmitNoBatch(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "note.md"), []byte("# Note\n"), 0o644))
	w, store := newLiveOwnershipTestWatcher(t, root, obsidian.VaultDefinition{Path: root})
	t.Cleanup(func() { _ = store.Close() })
	counted, tick := tickingWatcher(t, w)

	for range 5 {
		tick()
	}
	require.Zero(t, counted.batches.Load(), "idle ticks must not admit lane jobs")
}

func TestWatcherTickSubmitsForEachPendingTrigger(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	triggers := map[string]func(t *testing.T, w *unifiedSemanticWatcher, store *anchorsqlite.Store){
		"pending dirty": func(_ *testing.T, w *unifiedSemanticWatcher, _ *anchorsqlite.Store) {
			w.retainInputs(map[string]watchDirtyKind{"note.md": watchDirtyModified}, false, nil)
		},
		"pending resync": func(_ *testing.T, w *unifiedSemanticWatcher, _ *anchorsqlite.Store) {
			w.retainInputs(nil, true, map[string]int64{"stale_overflow": 1})
		},
		"pending atomic parent dir": func(_ *testing.T, w *unifiedSemanticWatcher, _ *anchorsqlite.Store) {
			w.retainInputsWithValidationOnly(nil, nil, map[string]struct{}{"": {}}, false, map[string]int64{"atomic_rename_candidate": 1})
		},
		"restored inputs": func(_ *testing.T, w *unifiedSemanticWatcher, _ *anchorsqlite.Store) {
			w.restoreWatchInputs(map[string]watchDirtyKind{"note.md": watchDirtyModified}, false, nil)
		},
		"restored resync": func(_ *testing.T, w *unifiedSemanticWatcher, _ *anchorsqlite.Store) {
			w.restoreWatchInputs(nil, true, nil)
		},
		"pending reconciliation": func(t *testing.T, _ *unifiedSemanticWatcher, store *anchorsqlite.Store) {
			_, err := store.ApplyOwnershipTransitions(ctx, []anchorsqlite.OwnershipTransition{{
				Path: "gone.md", Target: anchorsqlite.OwnershipTargetNote,
				Note: &anchorsqlite.NoteSourceState{Title: "Gone", FormatID: "markdown", ContentHash: "before", Mtime: 1, Size: 1,
					ProviderVersion: "builtin-markdown-v1", ProjectionVersion: "builtin-markdown-v1", Status: anchorsqlite.NoteProjectionStatusCurrent, ObservedAt: 1},
			}})
			require.NoError(t, err)
			_, err = store.ApplyOwnershipTransitions(ctx, []anchorsqlite.OwnershipTransition{{Path: "gone.md", Target: anchorsqlite.OwnershipTargetUnowned}})
			require.NoError(t, err)
			_, pending, err := store.PendingOwnershipReconciliation(ctx)
			require.NoError(t, err)
			require.True(t, pending)
		},
		"unready derived work": func(t *testing.T, _ *unifiedSemanticWatcher, store *anchorsqlite.Store) {
			_, err := store.MarkDerivedDirty(ctx, []codeanchor.DerivedScope{{Kind: codeanchor.DerivedNotes}})
			require.NoError(t, err)
		},
	}
	for name, trigger := range triggers {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(root, "note.md"), []byte("# Note\n"), 0o644))
			w, store := newLiveOwnershipTestWatcher(t, root, obsidian.VaultDefinition{Path: root})
			t.Cleanup(func() { _ = store.Close() })
			counted, tick := tickingWatcher(t, w)
			tick()
			require.Zero(t, counted.batches.Load())

			trigger(t, w, store)
			tick()
			require.Positive(t, counted.batches.Load(), "a tick with pending work must admit a batch")
		})
	}
}

// settle runs batches until a tick would admit none.
func settle(t *testing.T, w *unifiedSemanticWatcher) {
	t.Helper()
	require.Eventually(t, func() bool {
		if !w.hasPendingWork() {
			return true
		}
		runOwnershipBatch(t, w)
		return false
	}, 30*time.Second, 10*time.Millisecond)
}

func TestWatcherStaleEventWakesImmediatelyAndRunsFullDiscovery(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "first.md"), []byte("# First\n"), 0o644))
	w, store := newLiveOwnershipTestWatcher(t, root, obsidian.VaultDefinition{Path: root})
	t.Cleanup(func() { _ = store.Close() })
	var resyncs atomic.Int32
	w.publishEvent = func(kind string, data any) {
		if fields, ok := data.(map[string]any); ok && kind == appruntime.GlobalEventIndexInvalidated && fields["reason"] == "resync" {
			resyncs.Add(1)
		}
	}
	hub, err := watchhub.NewHub(root, watchhub.Options{DisableFSNotify: true, Debounce: time.Millisecond})
	require.NoError(t, err)
	hubCtx, hubCancel := context.WithCancel(context.Background())
	t.Cleanup(func() { hubCancel(); _ = hub.Close() })
	hub.Start(hubCtx)
	w.watchHub = hub
	_, _ = tickingWatcher(t, w)
	w.subscribeWatchHub()
	t.Cleanup(w.stopWatchHub)

	// Stale hint resync must wake the watcher immediately without waiting for a tick.
	hub.EmitHintResync()
	require.Eventually(t, func() bool {
		paths, readErr := store.NotePaths(context.Background())
		return readErr == nil && len(paths) == 1 && paths[0] == "first.md" && resyncs.Load() == 1
	}, 10*time.Second, 10*time.Millisecond)
}

func TestWatcherCanceledBatchIsRediscovered(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "note.md"), []byte("# Note\n"), 0o644))
	w, store := newLiveOwnershipTestWatcher(t, root, obsidian.VaultDefinition{Path: root})
	t.Cleanup(func() { _ = store.Close() })

	// A batch canceled after taking its pending inputs (SPEC-0104 US3).
	w.retainInputs(map[string]watchDirtyKind{"note.md": watchDirtyModified}, false, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.Error(t, w.reconcileBatchUnderLease(ctx, nil))
	require.True(t, w.hasPendingWork(), "a canceled batch leaves work for the next tick")

	settle(t, w)
	paths, err := store.NotePaths(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{"note.md"}, paths)
}
