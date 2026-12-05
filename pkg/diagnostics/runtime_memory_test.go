package diagnostics

import (
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

const mib = uint64(1 << 20)

func TestReadRuntimeMemoryReadsLiveRuntimeMetrics(t *testing.T) {
	before := ReadRuntimeMemory()
	// Allocate enough heap memory to be observable in /gc/heap/allocs:bytes.
	buf := make([]byte, 2<<20)
	buf[0] = 1
	buf[len(buf)-1] = 2
	after := ReadRuntimeMemory()
	runtime.KeepAlive(buf)

	delta := RuntimeMemoryDelta(before, after)
	require.GreaterOrEqual(t, delta.AllocBytes, uint64(2<<20), "delta should reflect heap allocations during the span")
	require.Greater(t, after.TotalAllocBytes, uint64(0), "cumulative heap allocs should be readable")
}

func TestRuntimeMemoryChangedMaterially(t *testing.T) {
	base := RuntimeMemorySample{
		TotalAllocBytes:   100 * mib,
		HeapLiveBytes:     50 * mib,
		HeapReleasedBytes: 20 * mib,
	}
	tests := []struct {
		name string
		prev RuntimeMemorySample
		curr RuntimeMemorySample
		want bool
	}{
		{
			name: "unchanged",
			prev: base,
			curr: base,
			want: false,
		},
		{
			name: "below 10 percent and below 32 MiB on all fields",
			prev: base,
			curr: RuntimeMemorySample{
				TotalAllocBytes:   109 * mib,
				HeapLiveBytes:     54 * mib,
				HeapReleasedBytes: 21 * mib,
			},
			want: false,
		},
		{
			name: "exact 10 percent increase in live heap",
			prev: base,
			curr: RuntimeMemorySample{
				TotalAllocBytes:   base.TotalAllocBytes,
				HeapLiveBytes:     55 * mib,
				HeapReleasedBytes: base.HeapReleasedBytes,
			},
			want: true,
		},
		{
			name: "exact 10 percent drop in live heap",
			prev: base,
			curr: RuntimeMemorySample{
				TotalAllocBytes:   base.TotalAllocBytes,
				HeapLiveBytes:     45 * mib,
				HeapReleasedBytes: base.HeapReleasedBytes,
			},
			want: true,
		},
		{
			name: "exact 10 percent increase in released heap",
			prev: base,
			curr: RuntimeMemorySample{
				TotalAllocBytes:   base.TotalAllocBytes,
				HeapLiveBytes:     base.HeapLiveBytes,
				HeapReleasedBytes: 22 * mib,
			},
			want: true,
		},
		{
			name: "allocation-only 10 percent increase does not trigger",
			prev: base,
			curr: RuntimeMemorySample{
				TotalAllocBytes:   110 * mib,
				HeapLiveBytes:     base.HeapLiveBytes,
				HeapReleasedBytes: base.HeapReleasedBytes,
			},
			want: false,
		},
		{
			name: "allocation-only 64 MiB jump does not trigger",
			prev: base,
			curr: RuntimeMemorySample{
				TotalAllocBytes:   base.TotalAllocBytes + 64*mib,
				HeapLiveBytes:     base.HeapLiveBytes,
				HeapReleasedBytes: base.HeapReleasedBytes,
			},
			want: false,
		},
		{
			name: "31 MiB on 500 MiB baseline stays below both thresholds",
			prev: RuntimeMemorySample{TotalAllocBytes: 500 * mib, HeapLiveBytes: 500 * mib, HeapReleasedBytes: 500 * mib},
			curr: RuntimeMemorySample{TotalAllocBytes: 600 * mib, HeapLiveBytes: 531 * mib, HeapReleasedBytes: 531 * mib},
			want: false,
		},
		{
			name: "32 MiB live heap jump on 500 MiB baseline crosses absolute threshold",
			prev: RuntimeMemorySample{TotalAllocBytes: 500 * mib, HeapLiveBytes: 500 * mib, HeapReleasedBytes: 500 * mib},
			curr: RuntimeMemorySample{TotalAllocBytes: 500 * mib, HeapLiveBytes: 532 * mib, HeapReleasedBytes: 500 * mib},
			want: true,
		},
		{
			name: "32 MiB released heap jump on 500 MiB baseline crosses absolute threshold",
			prev: RuntimeMemorySample{TotalAllocBytes: 500 * mib, HeapLiveBytes: 500 * mib, HeapReleasedBytes: 500 * mib},
			curr: RuntimeMemorySample{TotalAllocBytes: 500 * mib, HeapLiveBytes: 500 * mib, HeapReleasedBytes: 532 * mib},
			want: true,
		},
		{
			name: "zero to tiny noise does not trigger",
			prev: RuntimeMemorySample{TotalAllocBytes: 100 * mib, HeapLiveBytes: 50 * mib, HeapReleasedBytes: 0},
			curr: RuntimeMemorySample{TotalAllocBytes: 100 * mib, HeapLiveBytes: 50 * mib, HeapReleasedBytes: 4096},
			want: false,
		},
		{
			name: "zero to 32 MiB triggers",
			prev: RuntimeMemorySample{TotalAllocBytes: 100 * mib, HeapLiveBytes: 50 * mib, HeapReleasedBytes: 0},
			curr: RuntimeMemorySample{TotalAllocBytes: 100 * mib, HeapLiveBytes: 50 * mib, HeapReleasedBytes: 32 * mib},
			want: true,
		},
		{
			name: "max uint64 does not overflow",
			prev: RuntimeMemorySample{TotalAllocBytes: math.MaxUint64, HeapLiveBytes: math.MaxUint64, HeapReleasedBytes: 20 * mib},
			curr: RuntimeMemorySample{TotalAllocBytes: math.MaxUint64, HeapLiveBytes: math.MaxUint64 - 1, HeapReleasedBytes: 20 * mib},
			want: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, RuntimeMemoryChangedMaterially(tc.prev, tc.curr))
		})
	}
}

func TestRecorderRecordRuntimeMemoryThresholdAndGuards(t *testing.T) {
	root := t.TempDir()
	r := openTestRecorder(t, root, Options{})

	// Empty all-zero sample records nothing.
	require.False(t, r.RecordRuntimeMemory(t.Context(), RuntimeMemorySample{}))

	// First non-zero sample establishes baseline.
	s1 := RuntimeMemorySample{TotalAllocBytes: 100 * mib, HeapLiveBytes: 50 * mib, HeapReleasedBytes: 10 * mib}
	require.True(t, r.RecordRuntimeMemory(t.Context(), s1, slog.String("source", "boot")))

	// Identical or immaterially changed samples emit nothing.
	require.False(t, r.RecordRuntimeMemory(t.Context(), s1))
	require.False(t, r.RecordRuntimeMemory(t.Context(), RuntimeMemorySample{
		TotalAllocBytes: 105 * mib, HeapLiveBytes: 52 * mib, HeapReleasedBytes: 10*mib + 512*1024,
	}))

	// Material live-heap jump (+12%) emits an event with delta since s1.
	s2 := RuntimeMemorySample{TotalAllocBytes: 106 * mib, HeapLiveBytes: 56 * mib, HeapReleasedBytes: 10 * mib}
	require.True(t, r.RecordRuntimeMemory(t.Context(), s2, slog.String("source", "job-2")))

	// Allocation-only jump (+64 MiB with unchanged live/released heap) does NOT emit.
	s3 := RuntimeMemorySample{TotalAllocBytes: 170 * mib, HeapLiveBytes: 56 * mib, HeapReleasedBytes: 10 * mib}
	require.False(t, r.RecordRuntimeMemory(t.Context(), s3, slog.String("source", "job-3")))

	// Material released-heap jump (+20%) emits an event carrying accumulated allocs since s2.
	s4 := RuntimeMemorySample{TotalAllocBytes: 174 * mib, HeapLiveBytes: 56 * mib, HeapReleasedBytes: 12 * mib}
	require.True(t, r.RecordRuntimeMemory(t.Context(), s4, slog.String("source", "job-4")))

	result, err := ReadEvents(root, Filter{Subsystem: "runtime"})
	require.NoError(t, err)
	require.Len(t, result.Events, 3)

	var m0, m1, m2 RuntimeMemoryMetrics
	require.Equal(t, RuntimeMemoryEventName, result.Events[0].Name)
	require.NoError(t, json.Unmarshal(result.Events[0].Metrics, &m0))
	require.Equal(t, RuntimeMemoryMetrics{AllocBytes: 100 * mib, HeapLiveBytes: 50 * mib, HeapReleasedBytes: 10 * mib}, m0)

	require.Equal(t, RuntimeMemoryEventName, result.Events[1].Name)
	require.NoError(t, json.Unmarshal(result.Events[1].Metrics, &m1))
	require.Equal(t, RuntimeMemoryMetrics{AllocBytes: 6 * mib, HeapLiveBytes: 56 * mib, HeapReleasedBytes: 10 * mib}, m1)

	require.Equal(t, RuntimeMemoryEventName, result.Events[2].Name)
	require.NoError(t, json.Unmarshal(result.Events[2].Metrics, &m2))
	require.Equal(t, RuntimeMemoryMetrics{AllocBytes: 68 * mib, HeapLiveBytes: 56 * mib, HeapReleasedBytes: 12 * mib}, m2)

	// Warn-only or disabled recorders do not emit runtime.memory events.
	warnRoot := t.TempDir()
	warnRec, err := Open(warnRoot, Options{Stderr: io.Discard, Level: slog.LevelWarn})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, warnRec.Close()) })
	require.False(t, warnRec.RecordRuntimeMemory(t.Context(), s1))
}
