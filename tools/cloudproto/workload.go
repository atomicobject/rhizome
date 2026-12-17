package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

type sample struct {
	Total, Queue, Decision time.Duration
}

type series struct {
	Op, Path string
	Clients  int
	Values   []sample
}

type trial struct {
	Revision                                    string
	Run, Notes, Bytes                           int
	First, Startup, Queue, Decision, FirstQuery time.Duration
	Restore                                     restoreTimes
	PeakRSSBytes                                int64
	Gets, Decisions                             int64
	Series                                      []series
}

type probe struct {
	query, id string
	hits      []string
	body      []byte
}

func probes(ctx context.Context, v *vault, n int) ([]probe, error) {
	// Prepare the oracle outside measured warm requests. Include short and long notes.
	out := make([]probe, min(32, n))
	for i := range out {
		query, body := snapshot.Fixture(v.current.Vault, v.current.Revision, i*(n-1)/(len(out)-1))
		ids, err := v.index.Search(ctx, query)
		if err != nil || len(ids) != 1 {
			return nil, errors.New("expected unique fixture hit")
		}
		got, err := v.index.Note(ids[0])
		if err != nil || !bytes.Equal(got, body) {
			return nil, errors.New("fixture note mismatch")
		}
		out[i] = probe{query: query, id: ids[0], body: body, hits: ids}
	}
	// Keep the note mix fixed. Replace every fourth search with a multi-hit query.
	for j, term := range []string{"revision", "synthetic", "topic", "note", "verification", "architecture", "indexing", "storage"} {
		i := 4*j + 3
		if i >= len(out) {
			break
		}
		ids, err := v.index.Search(ctx, term)
		if err != nil || len(ids) < 2 {
			return nil, errors.New("expected multiple fixture hits")
		}
		for _, id := range ids {
			body, err := v.index.Note(id)
			if err != nil || !bytes.Contains(bytes.ToLower(body), []byte(term)) {
				return nil, errors.New("unexpected broad query hit")
			}
		}
		out[i].query, out[i].hits = term, ids
	}
	return out, nil
}

func (r *loopback) ok(ctx context.Context, token, op string, req request) (response, error) {
	out, status, err := r.call(ctx, token, op, req)
	if err != nil {
		return response{}, err
	}
	if status != 200 {
		return response{}, fmt.Errorf("%s returned HTTP %d", op, status)
	}
	return out, nil
}

type workload struct {
	v      *vault
	client *loopback
	token  string
	mix    []probe
}

func (w workload) measure(ctx context.Context, op, path string, i int) (sample, error) {
	p := w.mix[i%len(w.mix)]
	r := request{Vault: w.v.current.Vault}
	if op == "read" {
		r.Revision = w.v.current.Revision
		r.ID = p.id
	} else {
		r.Query = p.query
	}
	var out response
	var err error
	start := time.Now()
	if path == "loopback" {
		out, err = w.client.ok(ctx, w.token, op, r)
	} else {
		out.Revision = w.v.current.Revision
		if op == "read" {
			out.Body, err = w.v.index.Note(r.ID)
		} else {
			out.IDs, err = w.v.index.Search(ctx, r.Query)
		}
	}
	timing := sample{time.Since(start), out.Queue, out.Decision}
	if err != nil {
		return sample{}, err
	}
	if out.Revision != w.v.current.Revision || op == "read" && !bytes.Equal(out.Body, p.body) ||
		op == "search" && !slices.Equal(out.IDs, p.hits) {
		return sample{}, errors.New("incorrect timed response")
	}
	return timing, nil
}

const warmup = 8
const measured = 100

func (w workload) batch(ctx context.Context, op, path string, clients, n int) ([]sample, error) {
	results := make([]sample, n)
	errs := make([]error, clients)
	var wg sync.WaitGroup
	for c := range clients {
		wg.Go(func() {
			for i := c; i < n; i += clients {
				results[i], errs[c] = w.measure(ctx, op, path, i)
				if errs[c] != nil {
					return
				}
			}
		})
	}
	wg.Wait()
	return results, errors.Join(errs...)
}

func (w workload) warm(ctx context.Context, t *trial, s *service) error {
	paths := []string{"direct", "loopback"}
	if t.Run%2 == 0 {
		slices.Reverse(paths)
	}
	for _, c := range []int{1, 4} {
		for _, op := range []string{"search", "read"} {
			for _, path := range paths {
				before := s.decisions.Load()
				if _, err := w.batch(ctx, op, path, c, warmup); err != nil {
					return err
				}
				samples, err := w.batch(ctx, op, path, c, measured)
				if err != nil {
					return err
				}
				delta := s.decisions.Load() - before
				if path == "loopback" && delta != warmup+measured || path == "direct" && delta != 0 {
					return errors.New("decision count mismatch")
				}
				t.Series = append(t.Series, series{op, path, c, samples})
			}
		}
	}
	t.Decisions = s.decisions.Load()
	return nil
}
