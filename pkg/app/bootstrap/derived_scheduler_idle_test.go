package bootstrap

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	"github.com/atomicobject/rhizome/pkg/app/indexing"
	"github.com/atomicobject/rhizome/pkg/diagnostics"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/embedindex"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/cache"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func TestDerivedSchedulerParksUnavailableProviderWithoutWritesOrDiagnosticsAndWakesWhenAvailable(t *testing.T) {
	root := t.TempDir()
	writeWatcherSchema(t, root, "type Project @node(paths: [\"notes/*.md\"]) {\n name: String!\n}\n")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "a.md"), []byte("---\ntype: Project\nname: Alpha\n---\n# Alpha\nBody.\n"), 0o600))

	w, cacheSvc, store := newLiveOwnershipTestWatcher(t, root, obsidian.VaultDefinition{Path: root})
	t.Cleanup(func() { _ = cacheSvc.Close(); _ = store.Close() })

	var stderr bytes.Buffer
	recorder, err := diagnostics.Open(root, diagnostics.Options{Stderr: &stderr})
	require.NoError(t, err)
	t.Cleanup(func() { _ = recorder.Close() })
	parent := diagnostics.NewOperation("runtime", "serve")
	w.runCtx = diagnostics.WithOperation(diagnostics.WithRecorder(t.Context(), recorder), parent)

	// Configure embeddings enabled with NO available provider (syncers nil).
	w.noteSemanticStore = true
	w.nodeSyncer = nil
	w.noteSyncer = nil

	cacheSvc.MarkDirty("notes/a.md", cache.DirtyModified)
	batch := w.processOwnershipBatch()
	watcherJobTerminal(t, batch)
	require.NoError(t, batch.Err())

	// Ack graph/code tickets so only the unavailable ontology/notes tickets remain.
	pending, err := store.PendingDerivedWork(t.Context(), time.Now().Add(time.Hour), 32)
	require.NoError(t, err)
	for _, ticket := range pending {
		if ticket.Kind == codeanchor.DerivedGraph || ticket.Kind == codeanchor.DerivedCode || ticket.Kind == codeanchor.DerivedNotes {
			require.NoError(t, store.AckDerivedWork(t.Context(), []codeanchor.DerivedWork{ticket}))
		}
	}

	counted := &publicationLane{Lane: w.lane}
	w.lane = counted
	d := newDerivedScheduler(w)
	t.Cleanup(d.close)
	d.notify()

	// Give the scheduler plenty of time; an unavailable provider must stay parked
	// with zero lane submits, zero SQLite retry updates, and zero diagnostics reports.
	time.Sleep(450 * time.Millisecond)

	require.Zero(t, counted.submits.Load(), "unavailable provider must not submit retry jobs on the lane")
	var attempt int
	var retryAt int64
	require.NoError(t, store.DB().QueryRowContext(t.Context(), `SELECT attempt, retry_at FROM derived_work WHERE kind='ontology'`).Scan(&attempt, &retryAt))
	require.Zero(t, attempt, "parked ticket must keep attempt=0")
	require.Zero(t, retryAt, "parked ticket must keep retry_at=0")

	reports, err := diagnostics.ReadReports(root, diagnostics.Filter{Kind: "derived-work"})
	require.NoError(t, err)
	require.Empty(t, reports.Reports, "parked unavailable provider must write zero derived-work diagnostics reports")

	// When the provider becomes available and we notify the scheduler, the parked ticket drains.
	provider := embeddings.NewDeterministicProvider(embeddings.ProviderConfig{Provider: "test", Model: "test", Dimensions: 8})
	w.setDerivedSyncers(nil, &embedindex.OntologyNodeSyncer{
		Store:        store,
		Provider:     provider,
		ProviderInfo: embeddings.ProviderConfig{Provider: "test", Model: "test", Dimensions: 8},
	}, nil)
	d.notify()

	require.Eventually(t, func() bool {
		has, err := store.HasDerivedWork(t.Context(), codeanchor.DerivedOntology)
		return err == nil && !has
	}, 5*time.Second, 10*time.Millisecond, "parked ontology ticket must drain once provider becomes available")
}

func TestDerivedSchedulerIdleServerDoesNotPollEvery250ms(t *testing.T) {
	root := t.TempDir()
	w, cacheSvc, store := newLiveOwnershipTestWatcher(t, root, obsidian.VaultDefinition{Path: root})
	t.Cleanup(func() { _ = cacheSvc.Close(); _ = store.Close() })

	d := newDerivedScheduler(w)
	t.Cleanup(d.close)

	// Wait 750ms while completely idle: previously 250ms ticker ran 3-4 sweeps (12-16 SQL queries).
	// Event-driven wake must do at most the initial startup sweep (1) while idle.
	time.Sleep(750 * time.Millisecond)
	require.LessOrEqual(t, d.sweeps.Load(), int64(1), "idle scheduler must not poll continuously")

	// Explicit notify still wakes immediately.
	d.notify()
	require.Eventually(t, func() bool {
		return d.sweeps.Load() >= 2
	}, 2*time.Second, 10*time.Millisecond, "notify must wake idle scheduler immediately")

	// A completed validation refresh job on the lane also wakes the scheduler.
	before := d.sweeps.Load()
	h, _, err := w.lane.Submit(t.Context(), lane.Request{Kind: lane.KindValidationRefresh})
	require.NoError(t, err)
	watcherJobTerminal(t, h)
	require.Eventually(t, func() bool {
		return d.sweeps.Load() > before
	}, 2*time.Second, 10*time.Millisecond, "lane validation refresh completion must wake derived scheduler")
}

func TestDerivedSchedulerWakesAndDrainsAfterFailingJobs(t *testing.T) {
	for _, kind := range []lane.Kind{lane.KindExplicitIndex, lane.KindValidationRefresh, lane.KindWatcherBatch} {
		t.Run(string(kind), func(t *testing.T) {
			root := t.TempDir()
			writeWatcherSchema(t, root, "type Project @node(paths: [\"notes/*.md\"]) {\n name: String!\n}\n")
			require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "a.md"), []byte("---\ntype: Project\nname: Alpha\n---\n# Alpha\nBody.\n"), 0o600))

			w, cacheSvc, store := newLiveOwnershipTestWatcher(t, root, obsidian.VaultDefinition{Path: root})
			t.Cleanup(func() { _ = cacheSvc.Close(); _ = store.Close() })
			provider := embeddings.NewDeterministicProvider(embeddings.ProviderConfig{Provider: "test", Model: "test", Dimensions: 8})
			w.noteSemanticStore = true
			w.nodeSyncer = &embedindex.OntologyNodeSyncer{
				Store:        store,
				Provider:     provider,
				ProviderInfo: embeddings.ProviderConfig{Provider: "test", Model: "test", Dimensions: 8},
			}

			cacheSvc.MarkDirty("notes/a.md", cache.DirtyModified)
			batch := w.processOwnershipBatch()
			watcherJobTerminal(t, batch)
			require.NoError(t, batch.Err())
			pending, err := store.PendingDerivedWork(t.Context(), time.Now().Add(time.Hour), 32)
			require.NoError(t, err)
			require.NoError(t, store.AckDerivedWork(t.Context(), pending))

			d := newDerivedScheduler(w)
			t.Cleanup(d.close)
			require.Eventually(t, func() bool { return d.sweeps.Load() >= 1 }, 2*time.Second, 5*time.Millisecond)

			// Submit a failing lane job that activates a ready=1 ontology ticket before returning an error.
			h, _, err := w.lane.Submit(t.Context(), lane.Request{
				Kind: kind,
				Run: func(ctx context.Context, _ *indexlock.Lease, _ lane.Reporter) error {
					tickets, markErr := store.MarkDerivedDirty(ctx, []codeanchor.DerivedScope{{Kind: codeanchor.DerivedOntology, Path: "notes/a.md"}})
					if markErr != nil {
						return markErr
					}
					if actErr := store.ActivateDerivedWork(ctx, tickets); actErr != nil {
						return actErr
					}
					return errors.New("simulated failure after ticket activation")
				},
			})
			require.NoError(t, err)
			watcherJobTerminal(t, h)
			require.Error(t, h.Err())

			require.Eventually(t, func() bool {
				has, checkErr := store.HasDerivedWork(t.Context(), codeanchor.DerivedOntology)
				return checkErr == nil && !has
			}, 2*time.Second, 10*time.Millisecond, "ready=1 ticket activated before %s failure must still wake scheduler and drain", kind)
		})
	}
}

func TestDerivedSchedulerRetriesAfterTransientReadErrorWithoutParkingForever(t *testing.T) {
	root := t.TempDir()
	writeWatcherSchema(t, root, "type Project @node(paths: [\"notes/*.md\"]) {\n name: String!\n}\n")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "a.md"), []byte("---\ntype: Project\nname: Alpha\n---\n# Alpha\nBody.\n"), 0o600))

	w, cacheSvc, store := newLiveOwnershipTestWatcher(t, root, obsidian.VaultDefinition{Path: root})
	t.Cleanup(func() { _ = cacheSvc.Close(); _ = store.Close() })
	provider := embeddings.NewDeterministicProvider(embeddings.ProviderConfig{Provider: "test", Model: "test", Dimensions: 8})
	w.noteSemanticStore = true
	w.nodeSyncer = &embedindex.OntologyNodeSyncer{
		Store:        store,
		Provider:     provider,
		ProviderInfo: embeddings.ProviderConfig{Provider: "test", Model: "test", Dimensions: 8},
	}

	cacheSvc.MarkDirty("notes/a.md", cache.DirtyModified)
	batch := w.processOwnershipBatch()
	watcherJobTerminal(t, batch)
	require.NoError(t, batch.Err())

	// Ack everything except the ontology ticket so it is ready=1 when the scheduler starts.
	pending, err := store.PendingDerivedWork(t.Context(), time.Now().Add(time.Hour), 32)
	require.NoError(t, err)
	for _, ticket := range pending {
		if ticket.Kind != codeanchor.DerivedOntology {
			require.NoError(t, store.AckDerivedWork(t.Context(), []codeanchor.DerivedWork{ticket}))
		}
	}

	var busyFailures atomic.Int64
	d := makeDerivedScheduler(w)
	d.readBackoffInit = 15 * time.Millisecond
	d.readBackoffMax = 60 * time.Millisecond
	d.pendingForKind = func(ctx context.Context, kind codeanchor.DerivedKind, now time.Time, limit int) ([]codeanchor.DerivedWork, error) {
		if kind == codeanchor.DerivedOntology && busyFailures.Add(1) <= 2 {
			return nil, errors.New("database is locked (SQLITE_BUSY)")
		}
		return store.PendingDerivedWorkForKind(ctx, kind, now, limit)
	}
	d.retryDelayQuery = func(kinds []codeanchor.DerivedKind) (time.Duration, bool, error) {
		if busyFailures.Load() <= 2 {
			return 0, false, errors.New("database is locked (SQLITE_BUSY)")
		}
		return 0, false, nil
	}
	d.start()
	t.Cleanup(d.close)

	// Without any external notify(), bounded error backoff must retry and drain the ticket.
	require.Eventually(t, func() bool {
		has, checkErr := store.HasDerivedWork(t.Context(), codeanchor.DerivedOntology)
		return checkErr == nil && !has
	}, 2*time.Second, 10*time.Millisecond, "transient SQLITE_BUSY must back off and drain instead of parking forever")
	require.GreaterOrEqual(t, busyFailures.Load(), int64(3))
}

func TestLiveRestartBackgroundIndexerBootCatchUpPreservesDelayedReadyTicketBackoff(t *testing.T) {
	for _, tc := range []struct {
		name         string
		providerFail bool
	}{
		{name: "failing_provider_preserves_backoff", providerFail: true},
		{name: "working_provider_does_not_retry_or_ack_before_deadline", providerFail: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var fail atomic.Bool
			var providerCalls atomic.Int64
			srv := startFakeOpenAIEmbeddingsServer(t, &fail, &providerCalls)
			root, _ := createIndexedEmbeddingsRestartFixtureVault(t, srv.URL)

			// Seed an active ready=1 ontology path ticket with a 1-hour retry deadline (attempt=2).
			fail.Store(tc.providerFail)
			cfg, err := repoconfig.Load(root)
			require.NoError(t, err)
			store, err := semdb.Open(cfg.Code.IndexPath)
			require.NoError(t, err)
			_, err = store.DB().ExecContext(t.Context(), `DELETE FROM ontology_node_embedding_state WHERE note_path = 'notes/alpha.md'`)
			require.NoError(t, err)
			_, err = store.DB().ExecContext(t.Context(), `DELETE FROM intel_embedding_cache`)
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

			bootDone := make(chan error, 1)
			var rtPtr atomic.Pointer[LiveRuntime]
			rt, err := NewLiveRuntime(t.Context(), LiveOptions{
				VaultName:           root,
				DisableWatchHub:     true,
				DisableSessionStore: true,
				BackgroundIndexer: func(ctx context.Context, noteMeta notemeta.Indexer, vaultPath string, vaultDef obsidian.VaultDefinition, _ bool) error {
					var runtime *LiveRuntime
					for runtime == nil {
						runtime = rtPtr.Load()
						if runtime == nil {
							time.Sleep(5 * time.Millisecond)
						}
					}
					runCfg := runtime.Configuration()
					h, _, submitErr := runtime.Lane().Submit(ctx, lane.Request{
						Kind: lane.KindBootCatchUp,
						Run: func(jobCtx context.Context, lease *indexlock.Lease, _ lane.Reporter) error {
							return indexing.RunUnifiedCore(jobCtx, lease, indexing.UnifiedOptions{
								VaultPath:             vaultPath,
								VaultDef:              vaultDef,
								Config:                &runCfg,
								NoteMetadata:          noteMeta,
								SkipConfigPersistence: true,
								AutomaticBootCatchUp:  true,
							})
						},
					})
					if submitErr != nil {
						bootDone <- submitErr
						return submitErr
					}
					<-h.Done()
					bootDone <- h.Err()
					return h.Err()
				},
			})
			require.NoError(t, err)
			rtPtr.Store(rt)
			defer func() { require.NoError(t, rt.Close()) }()

			select {
			case bootErr := <-bootDone:
				require.NoError(t, bootErr, "boot catch-up must succeed without hammering delayed ticket")
			case <-time.After(20 * time.Second):
				t.Fatal("boot catch-up did not finish")
			}

			require.Zero(t, metaProjections.count(), "unchanged boot catch-up with delayed ticket must perform zero note re-projections")
			require.Zero(t, providerCalls.Load(), "boot catch-up must not call embedding provider for a ticket whose retry_at is 1 hour in the future")

			var gotPath string
			var gotGen, gotAttempt, gotRetryAt, gotReady int64
			require.NoError(t, rt.IntelStore().DB().QueryRowContext(t.Context(),
				`SELECT path, generation, attempt, retry_at, ready FROM derived_work WHERE kind = ?`,
				codeanchor.DerivedOntology,
			).Scan(&gotPath, &gotGen, &gotAttempt, &gotRetryAt, &gotReady))
			require.Equal(t, "notes/alpha.md", gotPath)
			require.Equal(t, marked[0].Generation, gotGen)
			require.Equal(t, int64(2), gotAttempt, "boot catch-up must preserve attempt count")
			require.Equal(t, retryAt.UnixMilli(), gotRetryAt, "boot catch-up must preserve retry_at deadline")
			require.Equal(t, int64(1), gotReady)
		})
	}
}
