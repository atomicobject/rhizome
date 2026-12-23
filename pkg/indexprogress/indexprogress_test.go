package indexprogress

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

type published struct {
	at time.Time
	Snapshot
}

type recorder struct {
	mu   sync.Mutex
	sent []published
}

func (r *recorder) publish(snapshot Snapshot) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, published{time.Now(), snapshot})
}

func (r *recorder) all() []published {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]published(nil), r.sent...)
}

func settle() {
	time.Sleep(PublishInterval)
	synctest.Wait()
}

func TestTrackerPublishesAtMostFourTimesASecondAndAlwaysTheEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var got recorder
		tracker := NewTracker(got.publish)
		ctx, end := tracker.Begin(t.Context())
		rows := Count(ctx, StepRecords, 10_000)
		for range 10_000 {
			rows.Add(1)
			time.Sleep(time.Millisecond)
		}
		end(nil)
		settle()

		sent := got.all()
		require.GreaterOrEqual(t, len(sent), 30, "ten seconds of work publishes steadily")
		for i := 1; i < len(sent); i++ {
			require.GreaterOrEqual(t, sent[i].at.Sub(sent[i-1].at), PublishInterval)
			require.Greater(t, sent[i].Revision, sent[i-1].Revision)
		}
		require.Equal(t, StateIdle, sent[len(sent)-1].State)
		require.Equal(t, StateIdle, tracker.Snapshot().State)
	})
}

func TestTrackerNeverMovesBackWithinARun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tracker := NewTracker(nil)
		ctx, end := tracker.Begin(t.Context())
		defer end(nil)
		last := tracker.Snapshot()
		check := func() {
			t.Helper()
			now := tracker.Snapshot()
			require.GreaterOrEqual(t, now.Percent, last.Percent)
			require.GreaterOrEqual(t, stepIndex(now.Step), stepIndex(last.Step))
			if now.Step == last.Step {
				require.GreaterOrEqual(t, now.Done, last.Done)
			}
			if now.Total > 0 {
				require.LessOrEqual(t, now.Done, now.Total)
			}
			last = now
		}
		notes := Count(ctx, StepNotes, 3)
		for range 3 {
			notes.Add(1)
			check()
		}
		rows := Count(ctx, StepRecords, 100)
		rows.Add(60)
		check()
		require.EqualValues(t, 60, last.Done)
		// A busy database repeats the transaction from its first row.
		rows.Restart()
		rows.Add(20)
		check()
		require.EqualValues(t, 60, last.Done)
		rows.Add(50)
		check()
		require.EqualValues(t, 70, last.Done)
		rows.Finish()
		check()
		// A second write in the same step adds to it.
		more := Count(ctx, StepRecords, 100)
		check()
		require.EqualValues(t, 200, last.Total)
		more.Add(100)
		check()
		require.EqualValues(t, 200, last.Done)
		// An earlier step that finishes late changes nothing on screen.
		Enter(ctx, StepNotes)
		Count(ctx, StepNotes, 5).Add(5)
		check()
		require.Equal(t, StepRecords, last.Step)
		Enter(ctx, StepFinish)
		check()
		require.Equal(t, StepFinish, last.Step)
		require.Zero(t, last.Total)
	})
}

func TestTrackerEnds(t *testing.T) {
	failure := errors.New("disk full")
	for name, tc := range map[string]struct {
		cancel bool
		err    error
		want   Snapshot
	}{
		"success":                 {want: Snapshot{State: StateIdle}},
		"failure":                 {err: failure, want: Snapshot{State: StateFailed, Error: "disk full"}},
		"cancelled":               {cancel: true, err: context.Canceled, want: Snapshot{State: StateIdle}},
		"failed by cancellation":  {cancel: true, err: failure, want: Snapshot{State: StateIdle}},
		"yielded to another job":  {err: fmt.Errorf("preempted: %w", context.Canceled), want: Snapshot{State: StateIdle}},
		"succeeded once it ended": {cancel: true, want: Snapshot{State: StateIdle}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var got recorder
				tracker := NewTracker(got.publish)
				parent, cancel := context.WithCancel(t.Context())
				defer cancel()
				ctx, end := tracker.Begin(parent)
				rows := Count(ctx, StepRecords, 10)
				rows.Add(5)
				settle()
				if tc.cancel {
					cancel()
				}
				end(tc.err)
				ended := tracker.Snapshot()
				rows.Add(5) // a late writer cannot revive the record
				require.Equal(t, ended, tracker.Snapshot())
				tc.want.Revision = ended.Revision
				require.Equal(t, tc.want, ended)
				settle()
				sent := got.all()
				require.Equal(t, tc.want, sent[len(sent)-1].Snapshot)
			})
		})
	}
}

func TestTrackerStaysQuietForShortRunsButReportsTheirFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var got recorder
		tracker := NewTracker(got.publish)
		_, end := tracker.Begin(t.Context())
		time.Sleep(PublishInterval / 2)
		end(nil)
		settle()
		require.Empty(t, got.all())

		_, end = tracker.Begin(t.Context())
		end(errors.New("broken"))
		settle()
		sent := got.all()
		require.Len(t, sent, 1)
		require.Equal(t, StateFailed, sent[0].State)

		// The next run replaces the failure.
		_, end = tracker.Begin(t.Context())
		require.Empty(t, tracker.Snapshot().Error)
		end(nil)
		settle()
		sent = got.all()
		require.Equal(t, StateIdle, sent[len(sent)-1].State)
	})
}

func TestShortRunSeenThroughStatusPublishesItsEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent []Snapshot
		tracker := NewTracker(func(snapshot Snapshot) { sent = append(sent, snapshot) })
		_, end := tracker.Begin(t.Context())
		require.Equal(t, StateRunning, tracker.Snapshot().State)
		end(nil)
		time.Sleep(PublishInterval)
		synctest.Wait()
		require.Len(t, sent, 1)
		require.Equal(t, StateIdle, sent[0].State)
	})
}

func TestProgressWithoutARunDoesNothing(t *testing.T) {
	ctx := t.Context()
	require.False(t, Tracked(ctx))
	Enter(ctx, StepNotes)
	rows := Count(ctx, StepRecords, 10)
	require.Nil(t, rows)
	rows.Add(1)
	rows.Restart()
	rows.Finish()
	require.Equal(t, ctx, WithCounter(ctx, rows))
	require.Nil(t, CounterFrom(ctx))

	var tracker *Tracker
	same, end := tracker.Begin(ctx)
	require.Equal(t, ctx, same)
	end(errors.New("ignored"))
	require.Equal(t, StateIdle, tracker.Snapshot().State)
}

func TestCounterCountsConcurrentWork(t *testing.T) {
	tracker := NewTracker(nil)
	ctx, end := tracker.Begin(t.Context())
	defer end(nil)
	files := Count(ctx, StepNotes, 8000)
	var workers sync.WaitGroup
	for range 8 {
		workers.Go(func() {
			for range 1000 {
				files.Add(1)
			}
		})
	}
	workers.Wait()
	require.EqualValues(t, 8000, tracker.Snapshot().Done)
}

func BenchmarkCounterAdd(b *testing.B) {
	for name, ctx := range map[string]context.Context{
		"untracked": context.Background(),
		"tracked": func() context.Context {
			ctx, _ := NewTracker(func(Snapshot) {}).Begin(context.Background())
			return ctx
		}(),
	} {
		b.Run(name, func(b *testing.B) {
			rows := Count(ctx, StepRecords, 77_687)
			for b.Loop() {
				rows.Add(1)
			}
		})
	}
}
