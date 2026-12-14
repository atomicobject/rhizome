package serve

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/bootstrap"
	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	"github.com/atomicobject/rhizome/pkg/app/runtimeview"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/stretchr/testify/require"
)

// catchUpHarness runs the coordinator's boot catch-up on a real lane and lets a
// test displace it with an explicit index while the catch-up is mid-run.
type catchUpHarness struct {
	live    *bootstrap.LiveRuntime
	lane    *lane.Executor
	runs    atomic.Int32
	started chan struct{}
	coord   *ReadinessCoordinator
}

func newCatchUpHarness(t *testing.T) *catchUpHarness {
	t.Helper()
	h := &catchUpHarness{started: make(chan struct{}, 8)}
	h.lane = lane.New(lane.Options{LockPath: filepath.Join(t.TempDir(), ".rhizome", "index.lock"), PriorityPoll: 10 * time.Millisecond})
	t.Cleanup(h.lane.Close)
	h.live = &bootstrap.LiveRuntime{}
	h.live.SetLane(h.lane)
	h.coord = NewReadinessCoordinator(func(ctx context.Context, _ *indexlock.Lease, _ notemeta.Indexer, _ string, _ runtimeview.Snapshot, _ bool) error {
		// The first run blocks until displaced; a resubmitted run completes.
		if h.runs.Add(1) == 1 {
			h.started <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	})
	return h
}

func (h *catchUpHarness) runCatchUp() <-chan error {
	done := make(chan error, 1)
	go func() {
		done <- h.coord.runIndexOnLane(context.Background(), h.live, notemeta.Indexer{}, "", false)
	}()
	return done
}

func (h *catchUpHarness) displaceWith(t *testing.T, explicitErr error) {
	t.Helper()
	<-h.started
	_, _, err := h.lane.Submit(context.Background(), lane.Request{Kind: lane.KindExplicitIndex, Coalesce: true, Run: func(context.Context, *indexlock.Lease, lane.Reporter) error {
		return explicitErr
	}})
	require.NoError(t, err)
}

func requireCatchUpResult(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("the boot catch-up never settled")
		return nil
	}
}

func TestCatchUpDisplacedByASuccessfulIndexIsDone(t *testing.T) {
	h := newCatchUpHarness(t)
	done := h.runCatchUp()
	h.displaceWith(t, nil)

	require.NoError(t, requireCatchUpResult(t, done))
	require.Equal(t, int32(1), h.runs.Load(), "the explicit index did the catch-up's work; re-running would only make indexed reads unavailable again")
}

func TestCatchUpDisplacedByAFailedIndexRunsAgain(t *testing.T) {
	h := newCatchUpHarness(t)
	done := h.runCatchUp()
	h.displaceWith(t, errors.New("explicit index failed"))

	require.NoError(t, requireCatchUpResult(t, done))
	require.Equal(t, int32(2), h.runs.Load(), "the vault still needs catching up after a failed explicit index")
}

func TestCatchUpRunsDirectlyWithoutALane(t *testing.T) {
	var ran atomic.Bool
	coord := NewReadinessCoordinator(func(context.Context, *indexlock.Lease, notemeta.Indexer, string, runtimeview.Snapshot, bool) error {
		ran.Store(true)
		return nil
	})

	require.NoError(t, coord.runIndexOnLane(context.Background(), &bootstrap.LiveRuntime{}, notemeta.Indexer{}, t.TempDir(), false))
	require.True(t, ran.Load())
}

// Once every attempt is displaced by an explicit index that fails, the boot
// catch-up stops, so it must report that failure rather than a preemption the
// status would treat as still pending.
func TestCatchUpReportsTheFailureWhenEveryAttemptIsDisplaced(t *testing.T) {
	h := newCatchUpHarness(t)
	h.coord.runIndex = func(ctx context.Context, _ *indexlock.Lease, _ notemeta.Indexer, _ string, _ runtimeview.Snapshot, _ bool) error {
		h.runs.Add(1)
		h.started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}
	done := h.runCatchUp()
	explicit := errors.New("explicit index failed")
	for range 3 {
		h.displaceWith(t, explicit)
	}
	require.ErrorIs(t, requireCatchUpResult(t, done), explicit)
}

func TestQueuedCatchUpSupersededBySuccessfulExplicitIndexDoesNotRun(t *testing.T) {
	h := newCatchUpHarness(t)
	embedStarted := make(chan struct{})
	embed, _, err := h.lane.Submit(context.Background(), lane.Request{Kind: lane.KindEmbedCycle, Run: func(ctx context.Context, _ *indexlock.Lease, _ lane.Reporter) error {
		close(embedStarted)
		<-ctx.Done()
		return ctx.Err()
	}})
	require.NoError(t, err)
	<-embedStarted

	done := h.runCatchUp()
	require.Eventually(t, func() bool {
		return h.lane.Status().Queued == 1
	}, 2*time.Second, 5*time.Millisecond)

	explicit, _, err := h.lane.Submit(context.Background(), lane.Request{Kind: lane.KindExplicitIndex, Coalesce: true, Run: func(context.Context, *indexlock.Lease, lane.Reporter) error {
		return nil
	}})
	require.NoError(t, err)

	require.NoError(t, requireCatchUpResult(t, done))
	<-embed.Done()
	<-explicit.Done()
	require.Equal(t, int32(0), h.runs.Load(), "explicit index satisfied the queued boot catch-up without running boot catch-up")
}

func TestQueuedCatchUpSupersededByFailedExplicitIndexRetries(t *testing.T) {
	h := newCatchUpHarness(t)
	h.coord.runIndex = func(context.Context, *indexlock.Lease, notemeta.Indexer, string, runtimeview.Snapshot, bool) error {
		h.runs.Add(1)
		return nil
	}
	embedStarted := make(chan struct{})
	embed, _, err := h.lane.Submit(context.Background(), lane.Request{Kind: lane.KindEmbedCycle, Run: func(ctx context.Context, _ *indexlock.Lease, _ lane.Reporter) error {
		close(embedStarted)
		<-ctx.Done()
		return ctx.Err()
	}})
	require.NoError(t, err)
	<-embedStarted

	done := h.runCatchUp()
	require.Eventually(t, func() bool {
		return h.lane.Status().Queued == 1
	}, 2*time.Second, 5*time.Millisecond)

	explicit, _, err := h.lane.Submit(context.Background(), lane.Request{Kind: lane.KindExplicitIndex, Coalesce: true, Run: func(context.Context, *indexlock.Lease, lane.Reporter) error {
		return errors.New("explicit index failed")
	}})
	require.NoError(t, err)

	require.NoError(t, requireCatchUpResult(t, done))
	<-embed.Done()
	<-explicit.Done()
	require.Equal(t, int32(1), h.runs.Load(), "boot catch-up must retry after the displacing explicit index fails")
}
