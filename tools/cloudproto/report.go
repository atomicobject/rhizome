package main

import (
	"fmt"
	"slices"
	"time"
)

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func percentiles(samples []sample, get func(sample) time.Duration) (float64, float64) {
	values := make([]time.Duration, len(samples))
	for i, v := range samples {
		values[i] = get(v)
	}
	slices.Sort(values)
	return ms(values[(len(values)-1)/2]), ms(values[(len(values)*95+99)/100-1])
}

func reportSeries(run string, s series) {
	p50, p95 := percentiles(s.Values, func(s sample) time.Duration { return s.Total })
	fmt.Printf("warm run=%s path=%s op=%s c=%d n=%d failures=0 p50_ms=%.4f p95_ms=%.4f", run, s.Path, s.Op, s.Clients, len(s.Values), p50, p95)
	if s.Path == "loopback" {
		q50, q95 := percentiles(s.Values, func(s sample) time.Duration { return s.Queue })
		a50, a95 := percentiles(s.Values, func(s sample) time.Duration { return s.Decision })
		fmt.Printf(" queue_p50_ms=%.4f queue_p95_ms=%.4f ipc_p50_ms=%.4f ipc_p95_ms=%.4f", q50, q95, a50, a95)
	}
	fmt.Println()
}
func report(t trial) {
	fmt.Printf("cold notes=%d run=%d payload_bytes=%d reader_peak_rss_bytes=%d first_ms=%.3f helper_start_ms=%.3f queue_ms=%.3f ipc_ms=%.3f fetch_ms=%.3f verify_ms=%.3f write_ms=%.3f open_ms=%.3f query_ms=%.3f gets=%d warm_gets=0 decisions=%d failures=0\n",
		t.Notes, t.Run, t.Bytes, t.PeakRSSBytes, ms(t.First), ms(t.Startup), ms(t.Queue), ms(t.Decision), ms(t.Restore.Fetch), ms(t.Restore.Verify), ms(t.Restore.Write), ms(t.Restore.Open), ms(t.FirstQuery), t.Gets, t.Decisions)
	for _, s := range t.Series {
		reportSeries(fmt.Sprint(t.Run), s)
	}
}
func aggregate(trials []trial) {
	var first []time.Duration
	var peak []int64
	for _, t := range trials {
		first = append(first, t.First)
		peak = append(peak, t.PeakRSSBytes)
	}
	slices.Sort(first)
	slices.Sort(peak)
	mid := len(first) / 2
	fmt.Printf("pooled notes=%d runs=%d first_ms_median=%.3f min_ms=%.3f max_ms=%.3f rss_bytes_median=%d rss_min=%d rss_max=%d warmup_per_series=%d\n",
		trials[0].Notes, len(first), ms(first[mid]), ms(first[0]), ms(first[len(first)-1]), peak[mid], peak[0], peak[len(peak)-1], warmup)
	for _, stage := range []struct {
		name  string
		value func(trial) time.Duration
	}{
		{"helper_start", func(t trial) time.Duration { return t.Startup }},
		{"queue", func(t trial) time.Duration { return t.Queue }},
		{"ipc", func(t trial) time.Duration { return t.Decision }},
		{"fetch", func(t trial) time.Duration { return t.Restore.Fetch }},
		{"verify", func(t trial) time.Duration { return t.Restore.Verify }},
		{"write", func(t trial) time.Duration { return t.Restore.Write }},
		{"open", func(t trial) time.Duration { return t.Restore.Open }},
		{"query", func(t trial) time.Duration { return t.FirstQuery }},
	} {
		times := make([]time.Duration, len(trials))
		for i, t := range trials {
			times[i] = stage.value(t)
		}
		slices.Sort(times)
		fmt.Printf("stage name=%s median_ms=%.4f min_ms=%.4f max_ms=%.4f\n", stage.name, ms(times[mid]), ms(times[0]), ms(times[len(times)-1]))
	}
	for _, clients := range []int{1, 4} {
		for _, op := range []string{"search", "read"} {
			for _, path := range []string{"direct", "loopback"} {
				pooled := series{Op: op, Path: path, Clients: clients}
				for _, t := range trials {
					for _, s := range t.Series {
						if s.Op == op && s.Path == path && s.Clients == clients {
							pooled.Values = append(pooled.Values, s.Values...)
						}
					}
				}
				reportSeries("all", pooled)
			}
		}
	}
}
