package lane

import (
	"context"
	"encoding/json"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/diagnostics"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/stretchr/testify/require"
)

const laneMiB = uint64(1 << 20)

func TestDiagnosticLaneJobReportIncludesRuntimeMemory(t *testing.T) {
	var mu sync.Mutex
	current := diagnostics.RuntimeMemorySample{
		TotalAllocBytes:   100 * laneMiB,
		HeapLiveBytes:     40 * laneMiB,
		HeapReleasedBytes: 8 * laneMiB,
	}
	readSample := func() diagnostics.RuntimeMemorySample {
		mu.Lock()
		defer mu.Unlock()
		return current
	}
	executor, ctx, root := diagnosticLane(t, func(opts *Options) {
		opts.readMemory = readSample
	})

	handle, _, err := executor.Submit(ctx, Request{
		Kind:    KindExplicitIndex,
		Trigger: "memory-test",
		Run: func(context.Context, *indexlock.Lease, Reporter) error {
			mu.Lock()
			current = diagnostics.RuntimeMemorySample{
				TotalAllocBytes:   112 * laneMiB,
				HeapLiveBytes:     46 * laneMiB,
				HeapReleasedBytes: 10 * laneMiB,
			}
			mu.Unlock()
			return nil
		},
	})
	require.NoError(t, err)
	<-handle.Done()
	require.NoError(t, handle.Err())

	reports := diagnosticReports(t, root)
	report := diagnosticReportFor(t, reports, handle)
	require.NotNil(t, report.Memory)
	require.Equal(t, diagnostics.RuntimeMemoryMetrics{
		AllocBytes:        12 * laneMiB,
		HeapLiveBytes:     46 * laneMiB,
		HeapReleasedBytes: 10 * laneMiB,
	}, *report.Memory)

	var snapshot indexingperf.Snapshot
	require.NoError(t, json.Unmarshal(report.Metrics, &snapshot))
	require.Equal(t, int64(12*laneMiB), counterTotal(t, snapshot, indexingperf.LaneMemoryAllocBytes))
	require.Equal(t, int64(46*laneMiB), gaugeCurrent(t, snapshot, indexingperf.LaneMemoryHeapLiveBytes))
	require.Equal(t, int64(10*laneMiB), gaugeCurrent(t, snapshot, indexingperf.LaneMemoryHeapReleasedBytes))
}

func TestDiagnosticLaneJobReportLiveRuntimeMetrics(t *testing.T) {
	executor, ctx, root := diagnosticLane(t, nil)
	handle, _, err := executor.Submit(ctx, Request{
		Kind:    KindBootCatchUp,
		Trigger: "live-memory",
		Run: func(context.Context, *indexlock.Lease, Reporter) error {
			buf := make([]byte, 4<<20)
			buf[0] = 7
			buf[len(buf)-1] = 9
			runtime.KeepAlive(buf)
			return nil
		},
	})
	require.NoError(t, err)
	<-handle.Done()
	require.NoError(t, handle.Err())

	report := diagnosticReportFor(t, diagnosticReports(t, root), handle)
	require.NotNil(t, report.Memory)
	require.GreaterOrEqual(t, report.Memory.AllocBytes, uint64(4<<20))

	var snapshot indexingperf.Snapshot
	require.NoError(t, json.Unmarshal(report.Metrics, &snapshot))
	require.Equal(t, int64(report.Memory.AllocBytes), counterTotal(t, snapshot, indexingperf.LaneMemoryAllocBytes))
	require.Equal(t, int64(report.Memory.HeapLiveBytes), gaugeCurrent(t, snapshot, indexingperf.LaneMemoryHeapLiveBytes))
	require.Equal(t, int64(report.Memory.HeapReleasedBytes), gaugeCurrent(t, snapshot, indexingperf.LaneMemoryHeapReleasedBytes))
}

func TestDiagnosticLaneRuntimeMemoryEventThreshold(t *testing.T) {
	var mu sync.Mutex
	current := diagnostics.RuntimeMemorySample{
		TotalAllocBytes:   100 * laneMiB,
		HeapLiveBytes:     50 * laneMiB,
		HeapReleasedBytes: 10 * laneMiB,
	}
	executor, ctx, root := diagnosticLane(t, func(opts *Options) {
		opts.readMemory = func() diagnostics.RuntimeMemorySample {
			mu.Lock()
			defer mu.Unlock()
			return current
		}
	})

	runStep := func(next diagnostics.RuntimeMemorySample) {
		h, _, err := executor.Submit(ctx, Request{
			Kind:    KindExplicitIndex,
			Trigger: "step",
			Run: func(context.Context, *indexlock.Lease, Reporter) error {
				mu.Lock()
				current = next
				mu.Unlock()
				return nil
			},
		})
		require.NoError(t, err)
		<-h.Done()
		require.NoError(t, h.Err())
	}

	// Job 1 establishes baseline -> emits runtime.memory event #1.
	runStep(diagnostics.RuntimeMemorySample{TotalAllocBytes: 100 * laneMiB, HeapLiveBytes: 50 * laneMiB, HeapReleasedBytes: 10 * laneMiB})
	// Job 2 changes <10% and <32 MiB -> no new runtime.memory event.
	runStep(diagnostics.RuntimeMemorySample{TotalAllocBytes: 102 * laneMiB, HeapLiveBytes: 51 * laneMiB, HeapReleasedBytes: 10 * laneMiB})
	// Job 3 has a large allocation-only jump (+64 MiB) with unchanged live/released heap ->
	// job report still carries per-job AllocBytes, but no runtime.memory event is emitted.
	allocOnlyHandle, _, err := executor.Submit(ctx, Request{
		Kind:    KindExplicitIndex,
		Trigger: "alloc-only",
		Run: func(context.Context, *indexlock.Lease, Reporter) error {
			mu.Lock()
			current = diagnostics.RuntimeMemorySample{TotalAllocBytes: 166 * laneMiB, HeapLiveBytes: 51 * laneMiB, HeapReleasedBytes: 10 * laneMiB}
			mu.Unlock()
			return nil
		},
	})
	require.NoError(t, err)
	<-allocOnlyHandle.Done()
	require.NoError(t, allocOnlyHandle.Err())
	allocReport := diagnosticReportFor(t, diagnosticReports(t, root), allocOnlyHandle)
	require.NotNil(t, allocReport.Memory)
	require.Equal(t, 64*laneMiB, allocReport.Memory.AllocBytes)
	// Job 4 jumps live heap by +12% (50 -> 56 MiB) -> emits runtime.memory event #2.
	runStep(diagnostics.RuntimeMemorySample{TotalAllocBytes: 167 * laneMiB, HeapLiveBytes: 56 * laneMiB, HeapReleasedBytes: 10 * laneMiB})
	// Job 5 is unchanged -> no new runtime.memory event.
	runStep(diagnostics.RuntimeMemorySample{TotalAllocBytes: 167 * laneMiB, HeapLiveBytes: 56 * laneMiB, HeapReleasedBytes: 10 * laneMiB})

	events, err := diagnostics.ReadEvents(root, diagnostics.Filter{Subsystem: "runtime", Limit: 100})
	require.NoError(t, err)
	var memEvents []diagnostics.Event
	for _, event := range events.Events {
		if event.Name == diagnostics.RuntimeMemoryEventName {
			memEvents = append(memEvents, event)
		}
	}
	require.Len(t, memEvents, 2)

	var first, second diagnostics.RuntimeMemoryMetrics
	require.NoError(t, json.Unmarshal(memEvents[0].Metrics, &first))
	require.NoError(t, json.Unmarshal(memEvents[1].Metrics, &second))
	require.Equal(t, diagnostics.RuntimeMemoryMetrics{AllocBytes: 100 * laneMiB, HeapLiveBytes: 50 * laneMiB, HeapReleasedBytes: 10 * laneMiB}, first)
	require.Equal(t, diagnostics.RuntimeMemoryMetrics{AllocBytes: 67 * laneMiB, HeapLiveBytes: 56 * laneMiB, HeapReleasedBytes: 10 * laneMiB}, second)
}

func TestDiagnosticLaneQueuedCanceledJobHasZeroAllocDeltaAndNoMemoryEvent(t *testing.T) {
	var mu sync.Mutex
	var reads atomic.Int64
	current := diagnostics.RuntimeMemorySample{
		TotalAllocBytes:   200 * laneMiB,
		HeapLiveBytes:     60 * laneMiB,
		HeapReleasedBytes: 12 * laneMiB,
	}
	executor, ctx, root := diagnosticLane(t, func(opts *Options) {
		opts.checkPriority = func() bool { return true }
		opts.readMemory = func() diagnostics.RuntimeMemorySample {
			reads.Add(1)
			mu.Lock()
			defer mu.Unlock()
			return current
		}
	})

	handle, _, err := executor.Submit(ctx, Request{Kind: KindWatcherBatch})
	require.NoError(t, err)
	require.Zero(t, reads.Load(), "queue admission must not sample runtime memory before the job starts")
	// Simulate unrelated process allocations while the job was waiting in queue.
	mu.Lock()
	current.TotalAllocBytes = 250 * laneMiB
	mu.Unlock()
	handle.Cancel()
	select {
	case <-handle.Done():
	case <-time.After(time.Second):
		t.Fatal("queued cancel did not complete")
	}

	require.EqualValues(t, 1, reads.Load(), "canceled queued job should sample memory only once when publishing its report")
	report := diagnosticReportFor(t, diagnosticReports(t, root), handle)
	require.NotNil(t, report.Memory)
	require.Zero(t, report.Memory.AllocBytes, "a job that never ran must not attribute queue-wait allocations to itself")
	require.Equal(t, 60*laneMiB, report.Memory.HeapLiveBytes)
	require.Equal(t, 12*laneMiB, report.Memory.HeapReleasedBytes)

	events, err := diagnostics.ReadEvents(root, diagnostics.Filter{Subsystem: "runtime", Limit: 100})
	require.NoError(t, err)
	require.Empty(t, events.Events, "a job that never ran must not emit runtime.memory")
}

func counterTotal(t *testing.T, snapshot indexingperf.Snapshot, name indexingperf.MetricName) int64 {
	t.Helper()
	for _, counter := range snapshot.Counters {
		if counter.Name == string(name) {
			return counter.Total
		}
	}
	t.Fatalf("counter %q not found in snapshot", name)
	return 0
}

func gaugeCurrent(t *testing.T, snapshot indexingperf.Snapshot, name indexingperf.MetricName) int64 {
	t.Helper()
	for _, gauge := range snapshot.Gauges {
		if gauge.Name == string(name) {
			return gauge.Current
		}
	}
	t.Fatalf("gauge %q not found in snapshot", name)
	return 0
}
