package trials

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func (r *Runner) Warm(ctx context.Context, vault string, clients, samples int) error {
	if clients < 1 {
		return fmt.Errorf("%w: clients must be >= 1", ErrInvalidInput)
	}
	if samples <= 0 {
		samples = DefaultWarmSamples
	}
	probes, ok := r.probes[vault]
	if !ok || len(probes) == 0 {
		return fmt.Errorf("%w: unknown vault %q", ErrInvalidInput, vault)
	}

	var indices []int
	if len(probes) <= 12 {
		indices = make([]int, len(probes))
		for i := range probes {
			indices[i] = i
		}
	} else {
		indices = make([]int, 12)
		for n := range 12 {
			indices[n] = n * (len(probes) - 1) / 11
		}
	}

	type queryExpect struct {
		query    string
		expected []string
	}
	unique := make([]queryExpect, len(indices))
	for i, noteIdx := range indices {
		pair, err := r.Pair(ctx, vault, noteIdx, "u1")
		if err != nil {
			return err
		}
		unique[i] = queryExpect{query: probes[noteIdx].Query, expected: []string{pair.Handle}}
	}

	oracle := make(map[string]struct{}, len(probes))
	for _, p := range probes {
		oracle[string(p.Body)] = struct{}{}
	}
	broad := make([]queryExpect, 0, len(BroadTerms))
	for _, term := range BroadTerms {
		reply, err := r.fleet.Request(ctx, "u1", vault, "search", term)
		if err != nil {
			return err
		}
		seen := make(map[string]struct{}, len(reply.Handles))
		for _, id := range reply.Handles {
			seen[id] = struct{}{}
		}
		if len(seen) != len(reply.Handles) || len(reply.Handles) < 2 {
			return fmt.Errorf("%w: expected multiple distinct matches", ErrVerification)
		}
		termBytes := []byte(term)
		for _, id := range reply.Handles {
			readReply, err := r.fleet.Request(ctx, "u1", vault, "read", id)
			if err != nil {
				return err
			}
			if _, ok := oracle[string(readReply.Body)]; !ok || !bytes.Contains(bytes.ToLower(readReply.Body), termBytes) {
				return fmt.Errorf("%w: unexpected broad match", ErrVerification)
			}
		}
		broad = append(broad, queryExpect{query: term, expected: slices.Clone(reply.Handles)})
	}

	measure := func(i int) (float64, float64, error) {
		if err := r.check(); err != nil {
			return 0, 0, err
		}
		idx := i % len(unique)
		target := unique[idx]
		if i%4 == 3 && len(broad) > 0 {
			target = broad[(i/4)%len(broad)]
		}
		start := r.clock()
		sReply, err := r.fleet.Request(ctx, "u1", vault, "search", target.query)
		if err != nil {
			return 0, 0, err
		}
		if !slices.Equal(sReply.Handles, target.expected) {
			return 0, 0, fmt.Errorf("%w: unexpected ordered matches", ErrVerification)
		}
		searched := elapsedMS(start, r.clock())

		start = r.clock()
		rReply, err := r.fleet.Request(ctx, "u1", vault, "read", unique[idx].expected[0])
		if err != nil {
			return 0, 0, err
		}
		if !bytes.Equal(rReply.Body, probes[indices[idx]].Body) {
			return 0, 0, fmt.Errorf("%w: unexpected warm body", ErrVerification)
		}
		return searched, elapsedMS(start, r.clock()), nil
	}

	if _, _, err := runParallelSamples(clients, runnerWarmupCount, measure); err != nil {
		return err
	}
	searchTimes, readTimes, err := runParallelSamples(clients, samples, measure)
	if err != nil {
		return err
	}

	for _, item := range []struct {
		op    string
		times []float64
	}{
		{op: "search", times: searchTimes},
		{op: "read", times: readTimes},
	} {
		sorted := finiteSorted(item.times)
		r.emit("warm", map[string]any{
			"operation": item.op,
			"notes":     len(probes),
			"clients":   clients,
			"n":         len(item.times),
			"median_ms": round3(medianSorted(sorted)),
			"p95_ms":    round3(percentileSorted(sorted, 0.95)),
			"ms":        item.times,
		})
	}
	return nil
}

func runParallelSamples(clients, total int, fn func(int) (float64, float64, error)) ([]float64, []float64, error) {
	searchTimes := make([]float64, total)
	readTimes := make([]float64, total)
	jobs := make(chan int, total)
	for i := range total {
		jobs <- i
	}
	close(jobs)

	var errMu sync.Mutex
	var firstErr error
	var wg sync.WaitGroup
	workers := min(clients, total)
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for idx := range jobs {
				errMu.Lock()
				failed := firstErr != nil
				errMu.Unlock()
				if failed {
					return
				}
				s, rd, err := fn(idx)
				if err != nil {
					errMu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					errMu.Unlock()
					return
				}
				searchTimes[idx] = s
				readTimes[idx] = rd
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return nil, nil, firstErr
	}
	return searchTimes, readTimes, nil
}

func (r *Runner) Isolation(ctx context.Context) error {
	if len(r.vaultOrder) < 2 {
		return fmt.Errorf("%w: isolation requires at least two vaults", ErrInvalidInput)
	}
	a, b := r.vaultOrder[0], r.vaultOrder[1]
	if _, err := r.Pair(ctx, b, 0, "u2"); !errors.Is(err, hosted.ErrDenied) {
		if err != nil {
			return err
		}
		return fmt.Errorf("%w: unauthorized activation", ErrVerification)
	}

	users := []string{"u1", "u2", "u1", "u2"}
	handles := make([]string, len(users))
	errs := make([]error, len(users))
	var wg sync.WaitGroup
	wg.Add(len(users))
	for i, u := range users {
		go func(idx int, user string) {
			defer wg.Done()
			res, err := r.Pair(ctx, a, 0, user)
			handles[idx] = res.Handle
			errs[idx] = err
		}(i, u)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	for _, h := range handles[1:] {
		if h != handles[0] {
			return fmt.Errorf("%w: duplicate active readers", ErrVerification)
		}
	}

	start := r.clock()
	if err := r.fleet.Revoke(ctx, "u2"); err != nil {
		return err
	}
	if _, err := r.fleet.Request(ctx, "u2", a, "read", handles[0]); !errors.Is(err, hosted.ErrDenied) {
		if err != nil {
			return err
		}
		return fmt.Errorf("%w: revoked access", ErrVerification)
	}
	r.emit("driver_revocation", map[string]any{
		"denied_after_ms": elapsedMS(start, r.clock()),
	})
	if _, err := r.Pair(ctx, a, 0, "u1"); err != nil {
		return err
	}
	return r.fleet.Drain(ctx, a)
}

func (r *Runner) Scaling(ctx context.Context, direct bool) error {
	if err := r.SetFloor(ctx, 1); err != nil {
		return err
	}
	var active []string
	var hosts []string
	for _, vault := range r.vaultOrder {
		if _, err := r.Pair(ctx, vault, 0, "u1"); err != nil {
			return err
		}
		active = append(active, vault)
		var err error
		hosts, err = r.backend.Hosts(ctx)
		if err != nil {
			return err
		}
		if len(hosts) > MaxFleetHosts {
			return errors.New("unexpected extra host")
		}
		if len(hosts) == MaxFleetHosts {
			break
		}
	}
	if len(hosts) != MaxFleetHosts {
		return errors.New("burst never exercised scale-out")
	}
	r.emit("expanded", map[string]any{
		"readers": len(active),
		"hosts":   len(hosts),
	})

	keep := active[0]
	for _, other := range active[1:] {
		if err := r.fleet.Drain(ctx, other); err != nil {
			return err
		}
		if _, err := r.Pair(ctx, keep, 0, "u1"); err != nil {
			return err
		}
	}
	if err := r.WaitHosts(ctx, 1); err != nil {
		return err
	}
	oldPair, err := r.Pair(ctx, keep, 0, "u1")
	if err != nil {
		return err
	}
	oldLease, _ := r.fleet.LeaseSnapshot(keep)
	if err := r.fleet.InjectLoss(ctx, keep, direct); err != nil {
		return err
	}
	if _, err := r.fleet.Request(ctx, "u1", keep, "read", oldPair.Handle); !errors.Is(err, ErrStaleHandle) {
		if err != nil {
			return err
		}
		return fmt.Errorf("%w: lost reader accepted stale handle", ErrVerification)
	}
	newPair, err := r.Pair(ctx, keep, 0, "u1")
	if err != nil {
		return err
	}
	newLease, _ := r.fleet.LeaseSnapshot(keep)
	if newLease.Generation <= oldLease.Generation || oldPair.Handle == newPair.Handle {
		return fmt.Errorf("%w: reader did not rotate after loss", ErrVerification)
	}
	lossKind := "task"
	if direct {
		lossKind = "host"
	}
	r.emit("recovery", map[string]any{
		"loss":        lossKind,
		"recovery_ms": newPair.VerifiedPairMS,
	})
	if err := r.fleet.Drain(ctx, keep); err != nil {
		return err
	}
	return r.WaitHosts(ctx, 1)
}
