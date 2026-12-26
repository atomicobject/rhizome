package serve

import (
	"context"
	"errors"
	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/bootstrap"
	"github.com/atomicobject/rhizome/pkg/app/runtimeview"
	"github.com/atomicobject/rhizome/pkg/app/web"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/sqliteutil/migration"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestReadinessCoordinatorWaitsForLivePublicationAndOpensGates(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	indexStarted := make(chan struct{})
	coordinator := NewReadinessCoordinator(func(context.Context, *indexlock.Lease, notemeta.Indexer, string, runtimeview.Snapshot, bool) error {
		close(indexStarted)
		return nil
	})
	indexDone := make(chan error, 1)
	go func() {
		indexDone <- coordinator.BackgroundIndexer(ctx, notemeta.Indexer{}, t.TempDir(), obsidian.VaultDefinition{}, false)
	}()

	requireChannelOpen(t, coordinator.livePublished)
	runtime := coordinator.BindLive(ctx, &bootstrap.LiveRuntime{})
	<-indexStarted
	require.NoError(t, <-indexDone)
	require.True(t, runtime.NoteReadReady())
	require.True(t, runtime.IndexReady())
}

// A page that read "initializing" waits for an event, so every way the gate
// opens must publish one that finds the index ready.
func TestReadinessCoordinatorAnnouncesTheOpenGate(t *testing.T) {
	for _, test := range []struct {
		name     string
		count    func(indexing bool) int64
		indexErr error
		during   bool
	}{
		{name: "existing model, before the catch-up index ends", count: func(bool) int64 { return 1 }, during: true},
		{name: "first index", count: func(bool) int64 { return 0 }},
		{name: "another process's index", count: func(indexing bool) int64 {
			if indexing {
				return 0
			}
			return 1
		}, indexErr: errors.New("index deferred")},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			var announced, indexing atomic.Bool
			indexing.Store(true)
			releaseIndex := make(chan struct{})
			coordinator := NewReadinessCoordinator(func(context.Context, *indexlock.Lease, notemeta.Indexer, string, runtimeview.Snapshot, bool) error {
				select {
				case <-releaseIndex:
				case <-ctx.Done():
				}
				indexing.Store(false)
				return test.indexErr
			})
			coordinator.validation = &recordingValidationRefresher{}
			coordinator.completeModelCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) {
				return test.count(indexing.Load()), nil
			}
			coordinator.server.Store(&web.Server{})
			live := &bootstrap.LiveRuntime{}
			runtime := coordinator.BindLive(ctx, live)
			live.SetGlobalEventSink(func(kind string, _ any) {
				if kind == appruntime.GlobalEventIndexChanged && runtime.IndexReady() {
					announced.Store(true)
				}
			})

			indexed := make(chan error, 1)
			go func() {
				indexed <- coordinator.BackgroundIndexer(ctx, notemeta.Indexer{}, t.TempDir(), obsidian.VaultDefinition{}, false)
			}()
			if test.during {
				require.Eventually(t, announced.Load, time.Second, time.Millisecond)
			}
			close(releaseIndex)
			require.ErrorIs(t, <-indexed, test.indexErr)
			require.Eventually(t, announced.Load, time.Second, time.Millisecond)
		})
	}
}

// Open notes keep their old type and fields until a schema event, and a schema
// edited while the server was down reaches the index during the catch-up.
func TestReadinessCoordinatorAnnouncesASchemaTheCatchUpPublished(t *testing.T) {
	for _, test := range []struct {
		name     string
		after    string
		indexErr error
		want     []string
	}{
		{name: "same schema", after: "old", want: []string{appruntime.GlobalEventIndexChanged}},
		{name: "new schema", after: "new", want: []string{appruntime.GlobalEventSchemaInvalidated, appruntime.GlobalEventIndexChanged}},
		{name: "new schema, then a later stage failed", after: "new", indexErr: errors.New("code index failed"),
			want: []string{appruntime.GlobalEventSchemaInvalidated, appruntime.GlobalEventIndexChanged}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			schema := "old"
			coordinator := NewReadinessCoordinator(func(context.Context, *indexlock.Lease, notemeta.Indexer, string, runtimeview.Snapshot, bool) error {
				schema = test.after
				return test.indexErr
			})
			coordinator.validation = &recordingValidationRefresher{}
			coordinator.publishedSchema = func(context.Context, *bootstrap.LiveRuntime) semdb.OntologySchemaIdentity {
				return semdb.OntologySchemaIdentity{SchemaHash: schema}
			}
			coordinator.server.Store(&web.Server{})
			live := &bootstrap.LiveRuntime{}
			coordinator.BindLive(ctx, live)
			var mu sync.Mutex
			var kinds []string
			live.SetGlobalEventSink(func(kind string, data any) {
				if fields, ok := data.(map[string]string); ok && fields["source"] == "background" {
					mu.Lock()
					defer mu.Unlock()
					kinds = append(kinds, kind)
				}
			})
			require.ErrorIs(t, coordinator.BackgroundIndexer(ctx, notemeta.Indexer{}, t.TempDir(), obsidian.VaultDefinition{}, false), test.indexErr)
			mu.Lock()
			defer mu.Unlock()
			require.Equal(t, test.want, kinds)
		})
	}
}

func TestReadinessCoordinatorRefreshesValidationAfterSuccessfulBackgroundIndex(t *testing.T) {
	ctx := t.Context()
	coordinator := NewReadinessCoordinator(func(context.Context, *indexlock.Lease, notemeta.Indexer, string, runtimeview.Snapshot, bool) error {
		return nil
	})
	coordinator.BindLive(ctx, &bootstrap.LiveRuntime{})
	refresher := &recordingValidationRefresher{}
	coordinator.validation = refresher

	require.NoError(t, coordinator.BackgroundIndexer(ctx, notemeta.Indexer{}, t.TempDir(), obsidian.VaultDefinition{}, false))
	require.Equal(t, int32(1), refresher.calls.Load())
}

func TestReadinessCoordinatorDoesNotRefreshValidationAfterFailedBackgroundIndex(t *testing.T) {
	ctx := t.Context()
	coordinator := NewReadinessCoordinator(func(context.Context, *indexlock.Lease, notemeta.Indexer, string, runtimeview.Snapshot, bool) error {
		return errors.New("index failed")
	})
	coordinator.BindLive(ctx, &bootstrap.LiveRuntime{})
	refresher := &recordingValidationRefresher{}
	coordinator.validation = refresher

	require.Error(t, coordinator.BackgroundIndexer(ctx, notemeta.Indexer{}, t.TempDir(), obsidian.VaultDefinition{}, false))
	require.Zero(t, refresher.calls.Load())
}

func TestReadinessCoordinatorCoalescesManualSaveAndWatcherRefresh(t *testing.T) {
	coordinator, timers := validationTestCoordinator(t)
	refresher := &recordingValidationRefresher{}
	coordinator.validation = refresher
	coordinator.RequestValidationRefresh()
	timer := timers.next(t)
	coordinator.GlobalEventSink()(appruntime.GlobalEventValidationInvalidated, nil)
	timer.awaitReset(t)
	require.Zero(t, refresher.calls.Load())
	timer.fire(t)
	require.Eventually(t, func() bool { return !coordinator.ValidationRefreshPending() }, time.Second, time.Millisecond)
	require.Equal(t, int32(1), refresher.calls.Load())
	// A later save is a separate refresh, rather than being lost with the burst.
	coordinator.RequestValidationRefresh()
	timers.next(t).fire(t)
	require.Eventually(t, func() bool { return !coordinator.ValidationRefreshPending() }, time.Second, time.Millisecond)
	require.Equal(t, int32(2), refresher.calls.Load())
}

func TestReadinessCoordinatorGlobalEventSinkDebouncesValidationInvalidated(t *testing.T) {
	coordinator, timers := validationTestCoordinator(t)
	refresher := &recordingValidationRefresher{}
	coordinator.validation = refresher
	sink := coordinator.GlobalEventSink()
	sink(appruntime.GlobalEventValidationInvalidated, nil)
	timer := timers.next(t)
	sink(appruntime.GlobalEventValidationInvalidated, nil)
	timer.awaitReset(t)
	require.Zero(t, refresher.calls.Load())
	timer.fire(t)
	require.Eventually(t, func() bool { return !coordinator.ValidationRefreshPending() }, time.Second, time.Millisecond)
	require.Equal(t, int32(1), refresher.calls.Load())
}

func TestReadinessCoordinatorGlobalEventSinkKeepsValidationStaleAfterFailedReconcile(t *testing.T) {
	coordinator, _ := validationTestCoordinator(t)
	refresher := &recordingValidationRefresher{}
	coordinator.validation = refresher
	coordinator.GlobalEventSink()(appruntime.GlobalEventValidationInvalidated, map[string]any{
		"source": "watcher", "reason": appruntime.GlobalEventReasonReconcileFailed,
	})
	require.False(t, coordinator.ValidationRefreshPending(), "failed reconciliation must not admit a replacement")
	require.Zero(t, refresher.calls.Load())
}

func TestReadinessCoordinatorGlobalEventSinkIgnoresOtherKinds(t *testing.T) {
	coordinator, _ := validationTestCoordinator(t)
	refresher := &recordingValidationRefresher{}
	coordinator.validation = refresher
	coordinator.GlobalEventSink()(appruntime.GlobalEventIndexChanged, nil)
	require.False(t, coordinator.ValidationRefreshPending(), "unrelated events must not admit validation work")
	require.Zero(t, refresher.calls.Load())
}

type recordingValidationRefresher struct {
	calls atomic.Int32
	err   error
}

func (r *recordingValidationRefresher) Refresh(context.Context) error {
	r.calls.Add(1)
	return r.err
}

func TestReadinessCoordinatorObservesExternalModelAfterIndexFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	coordinator := NewReadinessCoordinator(func(context.Context, *indexlock.Lease, notemeta.Indexer, string, runtimeview.Snapshot, bool) error {
		return errors.New("index deferred")
	})
	var countCalls atomic.Int32
	coordinator.completeModelCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) {
		if countCalls.Add(1) < 3 {
			return 0, nil
		}
		return 1, nil
	}
	runtime := coordinator.BindLive(ctx, &bootstrap.LiveRuntime{})

	require.Error(t, coordinator.BackgroundIndexer(ctx, notemeta.Indexer{}, t.TempDir(), obsidian.VaultDefinition{}, false))
	require.Eventually(t, runtime.IndexReady, time.Second, time.Millisecond)
	require.GreaterOrEqual(t, countCalls.Load(), int32(3))
}

func TestReadinessCoordinatorOpensNoteGateBeforeSearchReady(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	coordinator := NewReadinessCoordinator(nil)
	coordinator.indexAttemptDoneOnce.Do(func() { close(coordinator.indexAttemptDone) })
	var countCalls atomic.Int32
	coordinator.usableNoteCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) {
		if countCalls.Add(1) < 3 {
			return 0, nil
		}
		return 1, nil
	}
	var completeCountCalls atomic.Int32
	coordinator.completeModelCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) {
		completeCountCalls.Add(1)
		return 0, nil
	}
	runtime := coordinator.BindLive(ctx, &bootstrap.LiveRuntime{})
	go coordinator.Bridge(ctx)

	require.Eventually(t, runtime.NoteReadReady, time.Second, time.Millisecond)
	require.False(t, runtime.IndexReady())
	require.Eventually(t, func() bool { return completeCountCalls.Load() > 0 }, time.Second, time.Millisecond)
}

func TestReadinessCoordinatorOpensCompleteGateBeforeSearchReady(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	coordinator := NewReadinessCoordinator(nil)
	coordinator.indexAttemptDoneOnce.Do(func() { close(coordinator.indexAttemptDone) })
	coordinator.usableNoteCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) {
		return 0, nil
	}
	var completeCountCalls atomic.Int32
	coordinator.completeModelCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) {
		if completeCountCalls.Add(1) < 3 {
			return 0, nil
		}
		return 1, nil
	}
	runtime := coordinator.BindLive(ctx, &bootstrap.LiveRuntime{})
	go coordinator.Bridge(ctx)

	require.Eventually(t, runtime.IndexReady, time.Second, time.Millisecond)
	require.True(t, runtime.NoteReadReady())
	require.GreaterOrEqual(t, completeCountCalls.Load(), int32(3))
}

func requireChannelOpen(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
		t.Fatal("channel closed before live runtime publication")
	default:
	}
}

func TestWaitForUsableIndexModelOpensAfterExternalIndexerCompletes(t *testing.T) {
	runtime := &web.Runtime{}
	runtime.EnableIndexGate()
	var calls atomic.Int32

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	ready := waitForUsableIndexModel(ctx, runtime, time.Millisecond, func(context.Context) (int64, error) {
		if calls.Add(1) < 3 {
			return 0, nil
		}
		return 1, nil
	})

	require.True(t, ready)
	require.True(t, runtime.IndexReady())
	require.GreaterOrEqual(t, calls.Load(), int32(3))
}

func TestWaitForUsableIndexModelSurvivesTransientCountFailure(t *testing.T) {
	runtime := &web.Runtime{}
	runtime.EnableIndexGate()
	var calls atomic.Int32

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	ready := waitForUsableIndexModel(ctx, runtime, time.Millisecond, func(context.Context) (int64, error) {
		if calls.Add(1) == 1 {
			return 0, errors.New("database busy")
		}
		return 2, nil
	})

	require.True(t, ready)
	require.True(t, runtime.IndexReady())
}

func TestWaitForUsableIndexModelStopsOnCancellation(t *testing.T) {
	runtime := &web.Runtime{}
	runtime.EnableIndexGate()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	ready := waitForUsableIndexModel(ctx, runtime, time.Millisecond, func(context.Context) (int64, error) {
		return 0, nil
	})

	require.False(t, ready)
	require.False(t, runtime.IndexReady())
}

func TestMarkUsableNoteModelOpensOnlyTheNoteReadGate(t *testing.T) {
	runtime := &web.Runtime{}
	runtime.EnableIndexGate()

	ready := markUsableNoteModel(context.Background(), runtime, func(context.Context) (int64, error) {
		return 3, nil
	})

	require.True(t, ready)
	require.True(t, runtime.NoteReadReady())
	require.False(t, runtime.IndexReady())
}

func TestMarkUsableNoteModelKeepsColdOrUnreadableStoresGated(t *testing.T) {
	for _, testCase := range []struct {
		name  string
		count modelCountFunc
	}{
		{
			name: "cold",
			count: func(context.Context) (int64, error) {
				return 0, nil
			},
		},
		{
			name: "read failure",
			count: func(context.Context) (int64, error) {
				return 0, errors.New("database busy")
			},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			runtime := &web.Runtime{}
			runtime.EnableIndexGate()

			require.False(t, markUsableNoteModel(context.Background(), runtime, testCase.count))
			require.False(t, runtime.NoteReadReady())
			require.False(t, runtime.IndexReady())
		})
	}
}

func TestNoteModelPollOpensBeforeCompleteIndex(t *testing.T) {
	runtime := &web.Runtime{}
	runtime.EnableIndexGate()
	var calls atomic.Int32

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	ready := waitForUsableNoteModel(ctx, runtime, time.Millisecond, func(context.Context) (int64, error) {
		if calls.Add(1) < 3 {
			return 0, nil
		}
		return 1, nil
	})

	require.True(t, ready)
	require.True(t, runtime.NoteReadReady())
	require.False(t, runtime.IndexReady())
	require.GreaterOrEqual(t, calls.Load(), int32(3))
}

func TestNoteModelPollStopsOnCancellation(t *testing.T) {
	runtime := &web.Runtime{}
	runtime.EnableIndexGate()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	ready := waitForUsableNoteModel(ctx, runtime, time.Millisecond, func(context.Context) (int64, error) {
		return 0, nil
	})

	require.False(t, ready)
	require.False(t, runtime.NoteReadReady())
}

func TestNoteModelPollBacksOffRepeatedMetadataScans(t *testing.T) {
	runtime := &web.Runtime{}
	runtime.EnableIndexGate()
	// The timeout is a watchdog; normal completion cancels after five scans.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var scans []time.Time

	ready := waitForUsableNoteModel(ctx, runtime, 5*time.Millisecond, func(context.Context) (int64, error) {
		scans = append(scans, time.Now())
		if len(scans) == 5 {
			cancel()
		}
		return 0, nil
	})

	require.False(t, ready)
	require.False(t, runtime.NoteReadReady())
	require.Len(t, scans, 5)
	// Scheduling can delay a scan, so assert minimum backoff between observed
	// scans instead of requiring a scan count within a wall-clock deadline.
	for i, minimum := range []time.Duration{5, 10, 20, 40} {
		require.GreaterOrEqual(t, scans[i+1].Sub(scans[i]), minimum*time.Millisecond,
			"polling should back off between scans %d and %d", i+1, i+2)
	}
}

func TestQueuedValidationWaitsForBootIndexAttempt(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	started := make(chan struct{})
	finish := make(chan struct{})
	coordinator := NewReadinessCoordinator(func(ctx context.Context, _ *indexlock.Lease, _ notemeta.Indexer, _ string, _ runtimeview.Snapshot, _ bool) error {
		close(started)
		select {
		case <-finish:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	timers := newControlledValidationTimers(coordinator)
	refresher := &recordingValidationRefresher{}
	coordinator.validation = refresher
	coordinator.BindLive(ctx, &bootstrap.LiveRuntime{})
	indexed := make(chan error, 1)
	go func() {
		indexed <- coordinator.BackgroundIndexer(ctx, notemeta.Indexer{}, t.TempDir(), obsidian.VaultDefinition{}, false)
	}()
	<-started
	coordinator.RequestValidationRefresh()
	timers.next(t).fire(t)
	require.True(t, coordinator.ValidationRefreshPending(), "expired debounce must retain the refresh while boot indexing is held")
	require.Zero(t, refresher.calls.Load())
	close(finish)
	require.NoError(t, <-indexed)
	require.Eventually(t, func() bool { return refresher.calls.Load() >= 1 }, time.Second, time.Millisecond)
}

// An index this build cannot read never opens the gate, so status must carry
// the failure instead of reporting "Preparing index…" forever.
func TestReadinessCoordinatorReportsUnreadableIndex(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	future := &migration.ErrFutureSchema{Domain: migration.DomainIntel, Current: 80, Supported: 78}
	c := NewReadinessCoordinator(func(context.Context, *indexlock.Lease, notemeta.Indexer, string, runtimeview.Snapshot, bool) error {
		return future
	})
	c.usableNoteCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 0, future }
	c.completeModelCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 0, future }
	r := c.BindLive(ctx, &bootstrap.LiveRuntime{})
	require.ErrorIs(t, c.BackgroundIndexer(ctx, notemeta.Indexer{}, t.TempDir(), obsidian.VaultDefinition{}, false), future)
	require.False(t, r.IndexReady())
	require.Contains(t, r.IndexFailure(), "intel schema 80; this build reads up to 78")

	r.MarkIndexReady()
	require.Empty(t, r.IndexFailure(), "a later successful index supersedes the failure")
	cancel()
	c.Drain()
}
