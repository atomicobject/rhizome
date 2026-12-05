package diagnostics

import (
	"context"
	"encoding/json"
	"log/slog"
	"runtime/metrics"
)

const (
	// RuntimeMemoryEventName is the bounded event emitted when Go runtime memory
	// measures change materially (SPEC-0116).
	RuntimeMemoryEventName = "runtime.memory"

	runtimeMemoryMetricAllocs       = "/gc/heap/allocs:bytes"
	runtimeMemoryMetricHeapLive     = "/gc/heap/live:bytes"
	runtimeMemoryMetricHeapReleased = "/memory/classes/heap/released:bytes"

	// RuntimeMemoryMinChangePercent and RuntimeMemoryMinChangeBytes define the
	// material-change threshold for emitting runtime.memory events.
	RuntimeMemoryMinChangePercent = 10
	RuntimeMemoryMinChangeBytes   = 32 << 20 // 32 MiB
)

// RuntimeMemorySample captures raw Go runtime/metrics readings at one instant.
type RuntimeMemorySample struct {
	TotalAllocBytes   uint64
	HeapLiveBytes     uint64
	HeapReleasedBytes uint64
}

// RuntimeMemoryMetrics is the bounded Go runtime memory payload recorded on
// lane job reports and runtime.memory diagnostic events (SPEC-0116).
type RuntimeMemoryMetrics struct {
	AllocBytes        uint64 `json:"alloc_bytes"`
	HeapLiveBytes     uint64 `json:"heap_live_bytes"`
	HeapReleasedBytes uint64 `json:"heap_released_bytes"`
}

// ReadRuntimeMemory reads Go runtime/metrics counters for heap allocations,
// live heap, and heap memory released to the OS.
func ReadRuntimeMemory() RuntimeMemorySample {
	samples := [3]metrics.Sample{
		{Name: runtimeMemoryMetricAllocs},
		{Name: runtimeMemoryMetricHeapLive},
		{Name: runtimeMemoryMetricHeapReleased},
	}
	metrics.Read(samples[:])
	return RuntimeMemorySample{
		TotalAllocBytes:   uint64Metric(samples[0]),
		HeapLiveBytes:     uint64Metric(samples[1]),
		HeapReleasedBytes: uint64Metric(samples[2]),
	}
}

func uint64Metric(sample metrics.Sample) uint64 {
	if sample.Value.Kind() != metrics.KindUint64 {
		return 0
	}
	return sample.Value.Uint64()
}

// RuntimeMemoryDelta builds bounded job memory evidence from start and end
// runtime/metrics samples: allocated bytes during the span, plus live heap and
// heap released to the OS at its end.
func RuntimeMemoryDelta(start, end RuntimeMemorySample) RuntimeMemoryMetrics {
	var alloc uint64
	if end.TotalAllocBytes >= start.TotalAllocBytes {
		alloc = end.TotalAllocBytes - start.TotalAllocBytes
	}
	return RuntimeMemoryMetrics{
		AllocBytes:        alloc,
		HeapLiveBytes:     end.HeapLiveBytes,
		HeapReleasedBytes: end.HeapReleasedBytes,
	}
}

// RuntimeMemoryChangedMaterially reports whether HeapLiveBytes or
// HeapReleasedBytes moved by at least RuntimeMemoryMinChangePercent (>=10%) or
// RuntimeMemoryMinChangeBytes (>=32 MiB) relative to prev. Cumulative
// TotalAllocBytes is intentionally excluded so routine allocation churn does
// not emit runtime.memory on every job; per-job allocations remain on lane job
// reports.
func RuntimeMemoryChangedMaterially(prev, curr RuntimeMemorySample) bool {
	return materialUint64Change(prev.HeapLiveBytes, curr.HeapLiveBytes) ||
		materialUint64Change(prev.HeapReleasedBytes, curr.HeapReleasedBytes)
}

func materialUint64Change(prev, curr uint64) bool {
	var diff uint64
	if curr >= prev {
		diff = curr - prev
	} else {
		diff = prev - curr
	}
	if diff == 0 {
		return false
	}
	if diff >= RuntimeMemoryMinChangeBytes {
		return true
	}
	if prev == 0 {
		return false
	}
	const divisor = 100 / RuntimeMemoryMinChangePercent
	threshold := prev / divisor
	if prev%divisor != 0 {
		threshold++
	}
	return diff >= threshold
}

// RecordRuntimeMemory records a bounded runtime.memory event only when sample
// establishes a non-zero initial reading or changes materially from the last
// recorded reading. Callers invoke this after real work, never on idle ticks.
// Returns true when an event was emitted.
func (r *Recorder) RecordRuntimeMemory(ctx context.Context, sample RuntimeMemorySample, attrs ...slog.Attr) bool {
	if r == nil || !r.Retains(slog.LevelInfo) || r.isClosed() {
		return false
	}
	r.memoryMu.Lock()
	if !r.hasLastMemory {
		if sample == (RuntimeMemorySample{}) {
			r.memoryMu.Unlock()
			return false
		}
	} else if !RuntimeMemoryChangedMaterially(r.lastMemory, sample) {
		r.memoryMu.Unlock()
		return false
	}
	delta := RuntimeMemoryDelta(r.lastMemory, sample)
	r.lastMemory = sample
	r.hasLastMemory = true
	r.memoryMu.Unlock()

	payload, err := json.Marshal(delta)
	if err != nil {
		return false
	}
	r.EventMetrics(ctx, slog.LevelInfo, "runtime", RuntimeMemoryEventName, "", payload, attrs...)
	return true
}

func (r *Recorder) isClosed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed
}
