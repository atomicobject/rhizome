package trials

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"
)

const (
	DefaultHostPollInterval = 3 * time.Second
	DefaultHostTimeout      = 360 * time.Second
	MaxFleetHosts           = 2
	DefaultColdRepeats      = 3
	DefaultWarmSamples      = 100
	runnerWarmupCount       = 8
)

type RunnerConfig struct {
	Fleet        *Fleet
	Probes       map[string][]Probe
	VaultOrder   []string
	Emit         EventFunc
	Check        func() error
	HostCount    func(ctx context.Context) (int, error)
	PollInterval time.Duration
	HostTimeout  time.Duration
	Clock        func() time.Time
	Sleep        func(ctx context.Context, d time.Duration) error
}

type PairResult struct {
	Handle         string
	SearchMS       float64
	ReadMS         float64
	VerifiedPairMS float64
}

// Runner executes the original cold, warm, isolation, and scaling/loss trials
// shared across confidential reader cloud adapters.
type Runner struct {
	fleet        *Fleet
	backend      FleetBackend
	probes       map[string][]Probe
	vaultOrder   []string
	emit         EventFunc
	check        func() error
	hostCount    func(ctx context.Context) (int, error)
	pollInterval time.Duration
	hostTimeout  time.Duration
	clock        func() time.Time
	sleep        func(ctx context.Context, d time.Duration) error

	mu           sync.Mutex
	reservations []string
}

func NewRunner(cfg RunnerConfig) (*Runner, error) {
	if cfg.Fleet == nil {
		return nil, fmt.Errorf("%w: runner requires fleet", ErrInvalidInput)
	}
	if len(cfg.Probes) == 0 {
		return nil, fmt.Errorf("%w: runner requires at least one vault with probes", ErrInvalidInput)
	}
	probes := make(map[string][]Probe, len(cfg.Probes))
	for v, list := range cfg.Probes {
		if len(list) == 0 {
			return nil, fmt.Errorf("%w: vault %q has no probes", ErrInvalidInput, v)
		}
		probes[v] = slices.Clone(list)
	}

	var order []string
	if len(cfg.VaultOrder) > 0 {
		seen := make(map[string]struct{}, len(cfg.VaultOrder))
		for _, v := range cfg.VaultOrder {
			if _, ok := probes[v]; !ok {
				return nil, fmt.Errorf("%w: vault order references unknown vault %q", ErrInvalidInput, v)
			}
			if _, dup := seen[v]; dup {
				return nil, fmt.Errorf("%w: duplicate vault %q in order", ErrInvalidInput, v)
			}
			seen[v] = struct{}{}
			order = append(order, v)
		}
	} else {
		order = make([]string, 0, len(probes))
		for v := range probes {
			order = append(order, v)
		}
		sort.Strings(order)
	}

	pollInterval := cfg.PollInterval
	if pollInterval <= 0 {
		pollInterval = DefaultHostPollInterval
	}
	hostTimeout := cfg.HostTimeout
	if hostTimeout <= 0 {
		hostTimeout = DefaultHostTimeout
	}
	clock := cfg.Clock
	if clock == nil {
		clock = time.Now
	}
	sleepFn := cfg.Sleep
	if sleepFn == nil {
		sleepFn = sleepWithContext
	}
	emitFn := cfg.Emit
	if emitFn == nil {
		emitFn = func(string, map[string]any) {}
	}
	checkFn := cfg.Check
	if checkFn == nil {
		checkFn = func() error { return nil }
	}

	return &Runner{
		fleet:        cfg.Fleet,
		backend:      cfg.Fleet.Backend(),
		probes:       probes,
		vaultOrder:   order,
		emit:         emitFn,
		check:        checkFn,
		hostCount:    cfg.HostCount,
		pollInterval: pollInterval,
		hostTimeout:  hostTimeout,
		clock:        clock,
		sleep:        sleepFn,
	}, nil
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (r *Runner) Reservations() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.reservations)
}

func (r *Runner) ClearReservations() {
	r.mu.Lock()
	r.reservations = nil
	r.mu.Unlock()
}

func (r *Runner) SetFloor(ctx context.Context, count int) error {
	res, err := r.backend.Floor(ctx, count)
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.reservations = slices.Clone(res)
	r.mu.Unlock()
	return r.WaitHosts(ctx, count)
}

func (r *Runner) WaitHosts(ctx context.Context, expected int) error {
	start := r.clock()
	for {
		if err := r.check(); err != nil {
			return err
		}
		hosts, err := r.backend.Hosts(ctx)
		if err != nil {
			return err
		}
		count := len(hosts)
		if count > MaxFleetHosts {
			return errors.New("host limit exceeded")
		}
		physical := count
		if r.hostCount != nil {
			physical, err = r.hostCount(ctx)
			if err != nil {
				return err
			}
		}
		if physical > MaxFleetHosts {
			return errors.New("physical host limit exceeded")
		}
		ready := count == expected && physical == expected
		if ready {
			for _, task := range r.Reservations() {
				ok, err := r.backend.Healthy(ctx, task)
				if err != nil {
					return err
				}
				if !ok {
					ready = false
					break
				}
			}
		}
		if ready {
			r.emit("capacity", map[string]any{
				"hosts":   count,
				"wait_ms": elapsedMS(start, r.clock()),
			})
			return nil
		}
		if r.clock().Sub(start) >= r.hostTimeout {
			return deadlineErr("host transition")
		}
		if err := r.sleep(ctx, r.pollInterval); err != nil {
			return err
		}
	}
}

func (r *Runner) Pair(ctx context.Context, vault string, index int, user string) (PairResult, error) {
	if err := r.check(); err != nil {
		return PairResult{}, err
	}
	if user == "" {
		user = "u1"
	}
	probes, ok := r.probes[vault]
	if !ok || len(probes) == 0 {
		return PairResult{}, fmt.Errorf("%w: unknown vault %q", ErrInvalidInput, vault)
	}
	probe := probes[index%len(probes)]
	start := r.clock()
	searchReply, err := r.fleet.Request(ctx, user, vault, "search", probe.Query)
	if err != nil {
		return PairResult{}, err
	}
	if len(searchReply.Handles) != 1 || searchReply.Handles[0] == "" {
		return PairResult{}, fmt.Errorf("%w: expected unique match", ErrVerification)
	}
	searchMS := elapsedMS(start, r.clock())

	beforeRead := r.clock()
	readReply, err := r.fleet.Request(ctx, user, vault, "read", searchReply.Handles[0])
	if err != nil {
		return PairResult{}, err
	}
	if !bytes.Equal(readReply.Body, probe.Body) {
		return PairResult{}, fmt.Errorf("%w: wrong note content", ErrVerification)
	}
	now := r.clock()
	return PairResult{
		Handle:         searchReply.Handles[0],
		SearchMS:       searchMS,
		ReadMS:         elapsedMS(beforeRead, now),
		VerifiedPairMS: elapsedMS(start, now),
	}, nil
}

func (r *Runner) Cold(ctx context.Context, vault string, floor, repeats int) error {
	if repeats <= 0 {
		repeats = DefaultColdRepeats
	}
	if err := r.fleet.Drain(ctx, vault); err != nil {
		return err
	}
	if err := r.SetFloor(ctx, floor); err != nil {
		return err
	}
	for i := range repeats {
		if err := r.WaitHosts(ctx, floor); err != nil {
			return err
		}
		pair, err := r.Pair(ctx, vault, i, "u1")
		if err != nil {
			return err
		}
		r.emit("cold", map[string]any{
			"notes":            len(r.probes[vault]),
			"floor":            floor,
			"trial":            i,
			"search_ms":        pair.SearchMS,
			"read_ms":          pair.ReadMS,
			"verified_pair_ms": pair.VerifiedPairMS,
		})
		if err := r.fleet.Drain(ctx, vault); err != nil {
			return err
		}
	}
	return nil
}
