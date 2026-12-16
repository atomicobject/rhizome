package main

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func TestPooledLatencyUsesNearestRank(t *testing.T) {
	var samples []sample
	for i := 500; i > 0; i-- {
		samples = append(samples, sample{Total: time.Duration(i) * time.Millisecond})
	}
	p50, p95 := percentiles(samples, func(s sample) time.Duration { return s.Total })
	if p50 != 250 || p95 != 475 {
		t.Fatal(p50, p95)
	}
}

func TestInvalidTimedResultFailsTheBatch(t *testing.T) {
	s, token, _ := testService(t)
	l, err := listen(s)
	if err != nil {
		t.Fatal(err)
	}
	defer l.close()
	w := workload{s.vaults["alpha"], l, token, []probe{{query: "term", id: "one", body: []byte("r1"), hits: []string{"one"}}}}
	for _, path := range []string{"loopback", "direct"} {
		for _, op := range []string{"search", "read"} {
			if _, err := w.batch(t.Context(), op, path, 4, 8); err != nil {
				t.Fatal(err)
			}
			bad := w
			bad.mix = []probe{{query: "term", id: "wrong", body: []byte("wrong"), hits: []string{"wrong"}}}
			if _, err := bad.batch(t.Context(), op, path, 4, 8); err == nil {
				t.Fatal("incorrect result accepted")
			}
		}
	}
}

func TestStalledFetchReleasesLease(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	src := &pipeSource{in: r, out: io.Discard, object: "only", size: 100}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := src.Get(ctx, "only"); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for canceled fetch")
	}
}
