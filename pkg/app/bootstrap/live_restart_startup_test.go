package bootstrap

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	"github.com/atomicobject/rhizome/pkg/app/indexing"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func TestRequestStartupReconcileWaitsForTickWithoutImmediateLockContention(t *testing.T) {
	root := t.TempDir()
	writeWatcherConfig(t, root, "both")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "a.md"), []byte("# A\n"), 0o600))

	tickCh := make(chan time.Time, 1)
	ctx, cancel := context.WithCancel(t.Context())
	w, cacheSvc, store := newLiveOwnershipTestWatcher(t, root, obsidian.VaultDefinition{Path: root, Includes: []string{"notes/*.md"}, Links: obsidian.LinkTypeBoth})
	t.Cleanup(func() { _ = cacheSvc.Close(); _ = store.Close() })
	w.runCtx = ctx
	w.opts.Tick = tickCh
	w.ownershipWake = make(chan struct{}, 1)
	w.watcherDone = make(chan struct{})
	go w.run()
	t.Cleanup(func() {
		cancel()
		w.closeDerived()
	})

	w.requestStartupReconcile()
	// Give the run goroutine a chance to act if requestStartupReconcile had woken it.
	time.Sleep(100 * time.Millisecond)

	require.Zero(t, w.batchesCompleted.Load(), "requestStartupReconcile must wait for the periodic tick instead of waking immediately")
	lease, acquired, err := indexlock.TryAcquireLease(root, indexlock.AcquireOptions{Role: "test/startup-lock-check"})
	require.NoError(t, err)
	require.True(t, acquired, "index lock must remain uncontended immediately after requestStartupReconcile")
	require.NoError(t, lease.Release())

	// Once the periodic tick fires, startup reconcile runs and clears pendingStartupReconcile.
	tickCh <- time.Now()
	require.Eventually(t, func() bool {
		return w.batchesCompleted.Load() >= 1 && !w.hasPendingWork()
	}, 5*time.Second, 10*time.Millisecond, "startup reconcile must execute when the tick arrives")
}

func startFakeOpenAIEmbeddingsServer(t *testing.T, fail *atomic.Bool, calls *atomic.Int64) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls != nil {
			calls.Add(1)
		}
		if fail != nil && fail.Load() {
			http.Error(w, `{"error":{"message":"provider unavailable"}}`, http.StatusInternalServerError)
			return
		}
		var req struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		type item struct {
			Object    string    `json:"object"`
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		data := make([]item, len(req.Input))
		for i := range req.Input {
			data[i] = item{
				Object:    "embedding",
				Index:     i,
				Embedding: []float32{0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8},
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data":   data,
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func createIndexedEmbeddingsRestartFixtureVault(t *testing.T, endpoint string) (string, int) {
	t.Helper()
	t.Setenv("RHIZOME_OPENAI_API_KEY", "fake-test-api-key")
	root := t.TempDir()
	files := map[string]string{
		".rhizome/config.yml": `notes:
  includes:
    - "notes/**/*.md"
  links: both
code:
  enabled: true
  goRoots:
    - src
noteEmbeddings:
  enabled: true
  provider: openai
  model: text-embedding-3-small
  endpoint: ` + endpoint + `
  dimensions: 8
  maxConcurrency: 2
codeEmbeddings:
  enabled: true
  provider: openai
  model: text-embedding-3-small
  endpoint: ` + endpoint + `
  dimensions: 8
  maxConcurrency: 2
`,
		".rhizome/ontology/schema.graphql": `type Project @node(paths: ["notes/*.md"]) {
  name: String!
}
`,
		"notes/alpha.md": "---\ntype: Project\nname: Alpha\n---\n# Alpha\nBody for alpha.\n",
		"notes/beta.md":  "---\ntype: Project\nname: Beta\n---\n# Beta\nBody for beta.\n",
		"src/app.go":     "package app\n\n// Run starts the service.\nfunc Run() int { return 1 }\n",
	}
	for rel, content := range files {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(content), 0o600))
	}
	runUnifiedIndexOnFixture(t, root)
	return root, 2
}

func TestLiveRestartUnchangedVaultWithEmbeddingsEnabledDoesZeroRework(t *testing.T) {
	var fail atomic.Bool
	var providerCalls atomic.Int64
	srv := startFakeOpenAIEmbeddingsServer(t, &fail, &providerCalls)
	root, _ := createIndexedEmbeddingsRestartFixtureVault(t, srv.URL)
	require.Positive(t, providerCalls.Load(), "initial indexing must call the fake embedding provider")

	cfg, err := repoconfig.Load(root)
	require.NoError(t, err)
	fullSeqBefore, totalSeqBefore := derivedSequenceTotals(t, cfg.Code.IndexPath)
	_, metaProjections := installCountingLiveNoteRuntime(t)
	providerCalls.Store(0)

	rt, err := NewLiveRuntime(t.Context(), LiveOptions{
		VaultName:           root,
		DisableWatchHub:     true,
		DisableSessionStore: true,
	})
	require.NoError(t, err)
	defer func() { require.NoError(t, rt.Close()) }()

	waitForRestartRuntimeIdle(t, rt, 1)

	fullSeqAfter, totalSeqAfter := derivedSequenceTotalsFromStore(t, rt.IntelStore())
	require.Zero(t, metaProjections.count(), "unchanged restart with embeddings enabled must do zero note re-projections")
	require.Zero(t, fullSeqAfter-fullSeqBefore, "unchanged restart with embeddings enabled must activate zero full-scope derived tickets")
	require.Zero(t, totalSeqAfter-totalSeqBefore, "unchanged restart with embeddings enabled must activate zero derived tickets")
	require.Zero(t, providerCalls.Load(), "unchanged restart with embeddings enabled must make zero embedding provider calls")
}

func TestLiveRestartWithFailingFakeProviderPreservesReadyTicketBackoffAndDoesZeroReprojection(t *testing.T) {
	var fail atomic.Bool
	var providerCalls atomic.Int64
	srv := startFakeOpenAIEmbeddingsServer(t, &fail, &providerCalls)
	root, _ := createIndexedEmbeddingsRestartFixtureVault(t, srv.URL)

	// Flip the fake provider to failing and seed an active ready=1 path ticket
	// with retry backoff in the future (attempt=2, retry_at=now+1h).
	fail.Store(true)
	cfg, err := repoconfig.Load(root)
	require.NoError(t, err)
	store, err := semdb.Open(cfg.Code.IndexPath)
	require.NoError(t, err)
	marked, err := store.MarkDerivedDirty(t.Context(), []codeanchor.DerivedScope{{Kind: codeanchor.DerivedOntology, Path: "notes/alpha.md"}})
	require.NoError(t, err)
	require.Len(t, marked, 1)
	require.NoError(t, store.ActivateDerivedWork(t.Context(), marked))
	retryAt := time.Now().Add(time.Hour).Truncate(time.Millisecond)
	require.NoError(t, store.RetryDerivedWork(t.Context(), marked[0], retryAt, true))
	require.NoError(t, store.RetryDerivedWork(t.Context(), marked[0], retryAt, true))
	require.NoError(t, store.Close())

	_, metaProjections := installCountingLiveNoteRuntime(t)
	providerCalls.Store(0)

	rt, err := NewLiveRuntime(t.Context(), LiveOptions{
		VaultName:           root,
		DisableWatchHub:     true,
		DisableSessionStore: true,
	})
	require.NoError(t, err)
	defer func() { require.NoError(t, rt.Close()) }()

	require.NoError(t, rt.WaitForSearch(t.Context()))
	require.NoError(t, rt.WaitForCodeIndex(t.Context()))
	require.NoError(t, rt.Cache().EnsureReady(t.Context()))
	var w *unifiedSemanticWatcher
	require.Eventually(t, func() bool {
		w = rt.liveWatcher.Load()
		return w != nil && w.batchesCompleted.Load() >= 1 && !w.hasPendingWork()
	}, 15*time.Second, 20*time.Millisecond, "startup reconcile must finish")

	require.Zero(t, metaProjections.count(), "unchanged restart with ready ticket and failing provider must do zero note re-projections")
	require.Zero(t, providerCalls.Load(), "delayed ready ticket must not hammer the failing provider before retry_at")

	var gotPath string
	var gotGen, gotAttempt, gotRetryAt, gotReady int64
	require.NoError(t, rt.IntelStore().DB().QueryRowContext(t.Context(),
		`SELECT path, generation, attempt, retry_at, ready FROM derived_work WHERE kind = ?`,
		codeanchor.DerivedOntology,
	).Scan(&gotPath, &gotGen, &gotAttempt, &gotRetryAt, &gotReady))
	require.Equal(t, "notes/alpha.md", gotPath, "path-scoped ready ticket must not be replaced by a global ticket")
	require.Equal(t, marked[0].Generation, gotGen)
	require.Equal(t, int64(2), gotAttempt, "ticket attempt count must be preserved")
	require.Equal(t, retryAt.UnixMilli(), gotRetryAt, "ticket retry_at deadline must be preserved")
	require.Equal(t, int64(1), gotReady)
}

func TestServeStyleBootCatchUpRunsSingleFullDiscoveryAndCatchesGapEdit(t *testing.T) {
	t.Run("unchanged_startup_runs_one_discovery", func(t *testing.T) {
		root, _ := createIndexedRestartFixtureVault(t)
		_, metaProjections := installCountingLiveNoteRuntime(t)

		bootDone := make(chan struct{})
		var rtPtr atomic.Pointer[LiveRuntime]
		rt, err := NewLiveRuntime(t.Context(), LiveOptions{
			VaultName:           root,
			ForceFSNotify:       true,
			DisableSessionStore: true,
			watcherTickInterval: 40 * time.Millisecond,
			BackgroundIndexer: func(ctx context.Context, noteMeta notemeta.Indexer, vaultPath string, vaultDef obsidian.VaultDefinition, _ bool) error {
				defer close(bootDone)
				var runtime *LiveRuntime
				for runtime == nil {
					runtime = rtPtr.Load()
					if runtime == nil {
						time.Sleep(5 * time.Millisecond)
					}
				}
				cfg := runtime.Configuration()
				h, _, err := runtime.Lane().Submit(ctx, lane.Request{
					Kind: lane.KindBootCatchUp,
					Run: func(jobCtx context.Context, lease *indexlock.Lease, _ lane.Reporter) error {
						return indexing.RunUnifiedCore(jobCtx, lease, indexing.UnifiedOptions{
							VaultPath:             vaultPath,
							VaultDef:              vaultDef,
							Config:                &cfg,
							NoteMetadata:          noteMeta,
							SkipConfigPersistence: true,
						})
					},
				})
				if err != nil {
					return err
				}
				<-h.Done()
				return h.Err()
			},
		})
		require.NoError(t, err)
		rtPtr.Store(rt)
		defer func() { require.NoError(t, rt.Close()) }()

		select {
		case <-bootDone:
		case <-time.After(20 * time.Second):
			t.Fatal("boot catch-up did not finish")
		}
		// Wait several watcher ticks after boot catch-up finishes: startup reconcile
		// must have been cleared, so the watcher runs zero redundant full discoveries.
		time.Sleep(250 * time.Millisecond)
		w := rt.liveWatcher.Load()
		require.NotNil(t, w)
		require.False(t, w.hasPendingWork(), "watcher must have no pending startup reconcile after boot catch-up succeeds")
		require.Zero(t, w.batchesCompleted.Load(), "serve-style startup must not run a second full discovery in the watcher")
		require.Zero(t, metaProjections.count(), "unchanged boot catch-up must perform zero note re-projections")
	})

	t.Run("gap_edit_before_watch_subscribe_converges_in_single_discovery", func(t *testing.T) {
		root, _ := createIndexedRestartFixtureVault(t)
		bootDone := make(chan struct{})
		var rtPtr atomic.Pointer[LiveRuntime]
		rt, err := NewLiveRuntime(t.Context(), LiveOptions{
			VaultName:           root,
			ForceFSNotify:       true,
			DisableSessionStore: true,
			watcherTickInterval: 40 * time.Millisecond,
			beforeWatcherSubscribe: func(rt *LiveRuntime) {
				require.NoError(t, rt.Cache().EnsureReady(t.Context()))
				require.NoError(t, os.WriteFile(filepath.Join(root, "notes/untyped.md"), []byte("---\ntags: [BootGapEdit]\n---\n# Untyped Reference\n\nEdited before watch subscribe.\n"), 0o600))
			},
			BackgroundIndexer: func(ctx context.Context, noteMeta notemeta.Indexer, vaultPath string, vaultDef obsidian.VaultDefinition, _ bool) error {
				defer close(bootDone)
				var runtime *LiveRuntime
				for runtime == nil {
					runtime = rtPtr.Load()
					if runtime == nil {
						time.Sleep(5 * time.Millisecond)
					}
				}
				cfg := runtime.Configuration()
				h, _, err := runtime.Lane().Submit(ctx, lane.Request{
					Kind: lane.KindBootCatchUp,
					Run: func(jobCtx context.Context, lease *indexlock.Lease, _ lane.Reporter) error {
						return indexing.RunUnifiedCore(jobCtx, lease, indexing.UnifiedOptions{
							VaultPath:             vaultPath,
							VaultDef:              vaultDef,
							Config:                &cfg,
							NoteMetadata:          noteMeta,
							SkipConfigPersistence: true,
						})
					},
				})
				if err != nil {
					return err
				}
				<-h.Done()
				return h.Err()
			},
		})
		require.NoError(t, err)
		rtPtr.Store(rt)
		defer func() { require.NoError(t, rt.Close()) }()

		select {
		case <-bootDone:
		case <-time.After(20 * time.Second):
			t.Fatal("boot catch-up did not finish")
		}
		require.Eventually(t, func() bool {
			w := rt.liveWatcher.Load()
			if w == nil || w.hasPendingWork() {
				return false
			}
			_, waitingStartup := w.waitingInput()
			return !waitingStartup
		}, 10*time.Second, 20*time.Millisecond)

		var tag string
		require.NoError(t, rt.IntelStore().DB().QueryRowContext(t.Context(), `SELECT t.tag_norm FROM note_tags t JOIN notes n ON n.id=t.note_id WHERE n.path='notes/untyped.md'`).Scan(&tag))
		require.Equal(t, "bootgapedit", tag, "boot catch-up must converge edits in the boot-scan to watch-subscribe gap")
		entry, ok := rt.Cache().Entry("notes/untyped.md")
		require.True(t, ok)
		require.Contains(t, entry.Content, "Edited before watch subscribe.", "note cache must refresh changed notes from boot catch-up")
		time.Sleep(200 * time.Millisecond)
		require.Zero(t, rt.liveWatcher.Load().fullDiscoveries.Load(), "watcher must not run a duplicate full discovery after boot catch-up converged the gap edit")
	})
}
