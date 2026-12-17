package trials

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

type fleetLease struct {
	mailbox    chan struct{}
	generation int64
	state      LeaseState
	handle     string
	hasHandle  bool
	reader     FleetReader
	lastUse    time.Time
}

func newFleetLease() *fleetLease {
	return &fleetLease{
		mailbox: make(chan struct{}, 1),
		state:   LeaseAbsent,
	}
}

func (l *fleetLease) tryAcquire() bool {
	select {
	case l.mailbox <- struct{}{}:
		return true
	default:
		return false
	}
}

func (l *fleetLease) acquire(ctx context.Context, timeout time.Duration) error {
	if ctx == nil {
		ctx = context.Background()
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case l.mailbox <- struct{}{}:
		return nil
	case <-ctx.Done():
		return deadlineErr("reader queue")
	case <-timer.C:
		return deadlineErr("reader queue")
	}
}

func (l *fleetLease) release() {
	<-l.mailbox
}

// Fleet provides single-driver ownership, authorization fencing, idle expiry,
// and loss recovery across a bounded set of temporary vault readers.
type Fleet struct {
	backend     FleetBackend
	identity    Authorizer
	connect     ConnectFunc
	beforeStart BeforeStartFunc
	emit        EventFunc
	clock       func() time.Time
	timeout     time.Duration
	idle        time.Duration

	vaultOrder []string
	leases     map[string]*fleetLease

	// Lock hierarchy: lease.mailbox -> placement -> fence.
	placement sync.Mutex
	fence     sync.Mutex
	revoked   map[string]struct{}
}

func NewFleet(cfg FleetConfig) (*Fleet, error) {
	if cfg.Backend == nil {
		return nil, fmt.Errorf("%w: fleet backend is required", ErrInvalidInput)
	}
	if cfg.Identity == nil {
		return nil, fmt.Errorf("%w: fleet identity authorizer is required", ErrInvalidInput)
	}
	if cfg.Connect == nil {
		return nil, fmt.Errorf("%w: fleet connect function is required", ErrInvalidInput)
	}
	if len(cfg.Vaults) == 0 {
		return nil, fmt.Errorf("%w: fleet requires at least one vault", ErrInvalidInput)
	}
	clock := cfg.Clock
	if clock == nil {
		clock = time.Now
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultFleetTimeout
	}
	idle := cfg.Idle
	if idle <= 0 {
		idle = DefaultFleetIdle
	}

	leases := make(map[string]*fleetLease, len(cfg.Vaults))
	order := make([]string, 0, len(cfg.Vaults))
	for _, v := range cfg.Vaults {
		if v == "" {
			return nil, fmt.Errorf("%w: empty vault name", ErrInvalidInput)
		}
		if _, dup := leases[v]; dup {
			return nil, fmt.Errorf("%w: duplicate vault %q", ErrInvalidInput, v)
		}
		leases[v] = newFleetLease()
		order = append(order, v)
	}

	return &Fleet{
		backend:     cfg.Backend,
		identity:    cfg.Identity,
		connect:     cfg.Connect,
		beforeStart: cfg.BeforeStart,
		emit:        cfg.Emit,
		clock:       clock,
		timeout:     timeout,
		idle:        idle,
		vaultOrder:  order,
		leases:      leases,
		revoked:     make(map[string]struct{}),
	}, nil
}

func (f *Fleet) Backend() FleetBackend {
	return f.backend
}

func (f *Fleet) LeaseSnapshot(vault string) (LeaseInfo, bool) {
	lease, ok := f.leases[vault]
	if !ok {
		return LeaseInfo{}, false
	}
	f.fence.Lock()
	info := LeaseInfo{State: lease.state, Generation: lease.generation}
	f.fence.Unlock()
	return info, true
}

func (f *Fleet) Revoke(ctx context.Context, subject string) error {
	f.fence.Lock()
	f.revoked[subject] = struct{}{}
	f.fence.Unlock()
	return f.identity.Revoke(ctx, subject)
}

// Invalidate fences in-flight operations without waiting on the vault mailbox lock.
func (f *Fleet) Invalidate(vault string) {
	lease, ok := f.leases[vault]
	if !ok {
		return
	}
	f.fence.Lock()
	lease.generation++
	lease.state = LeaseDraining
	f.fence.Unlock()
}

func (f *Fleet) stopLocked(ctx context.Context, lease *fleetLease) error {
	f.fence.Lock()
	lease.generation++
	lease.state = LeaseDraining
	lease.reader = nil
	handle := lease.handle
	hasHandle := lease.hasHandle
	f.fence.Unlock()

	if hasHandle {
		f.placement.Lock()
		err := f.backend.Stop(ctx, handle)
		f.placement.Unlock()
		if err != nil {
			return err
		}
		f.fence.Lock()
		lease.handle = ""
		lease.hasHandle = false
		f.fence.Unlock()
	}

	f.fence.Lock()
	lease.state = LeaseAbsent
	f.fence.Unlock()
	return nil
}

func (f *Fleet) InjectLoss(ctx context.Context, vault string, direct bool) error {
	lease, ok := f.leases[vault]
	if !ok {
		return fmt.Errorf("%w: unknown vault %q", ErrInvalidInput, vault)
	}
	if err := lease.acquire(ctx, f.timeout); err != nil {
		return err
	}
	defer lease.release()

	f.placement.Lock()
	defer f.placement.Unlock()

	f.fence.Lock()
	handle := lease.handle
	hasHandle := lease.hasHandle
	f.fence.Unlock()

	f.Invalidate(vault)
	if !hasHandle {
		return errors.New("no active reader handle for loss injection")
	}
	if direct {
		if err := f.backend.Lose(ctx, handle); err != nil {
			return err
		}
	} else {
		if err := f.backend.Stop(ctx, handle); err != nil {
			return err
		}
	}
	healthy, err := f.backend.Healthy(ctx, handle)
	if err != nil {
		return err
	}
	if healthy {
		return errors.New("old reader still healthy after loss")
	}

	f.fence.Lock()
	lease.handle = ""
	lease.hasHandle = false
	lease.reader = nil
	lease.state = LeaseAbsent
	f.fence.Unlock()
	return nil
}

func (f *Fleet) Drain(ctx context.Context, vault string) error {
	lease, ok := f.leases[vault]
	if !ok {
		return fmt.Errorf("%w: unknown vault %q", ErrInvalidInput, vault)
	}
	f.Invalidate(vault)
	if err := lease.acquire(ctx, f.timeout); err != nil {
		return err
	}
	defer lease.release()
	return f.stopLocked(ctx, lease)
}

func (f *Fleet) Expire(ctx context.Context) error {
	for _, vault := range f.vaultOrder {
		lease := f.leases[vault]
		if !lease.tryAcquire() {
			continue
		}
		f.fence.Lock()
		shouldStop := lease.state == LeaseDraining ||
			(lease.state == LeaseReady && f.clock().Sub(lease.lastUse) >= f.idle)
		f.fence.Unlock()

		var err error
		if shouldStop {
			err = f.stopLocked(ctx, lease)
		}
		lease.release()
		if err != nil {
			return err
		}
	}
	return nil
}

// Maintain reclaims idle and draining readers in the background until stop is called.
func (f *Fleet) Maintain(ctx context.Context, interval time.Duration) func() error {
	if ctx == nil {
		ctx = context.Background()
	}
	if interval <= 0 {
		interval = DefaultMaintainInterval
	}
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	var errMu sync.Mutex
	var sweepErr error

	go func() {
		defer close(doneCh)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := f.Expire(ctx); err != nil {
					errMu.Lock()
					sweepErr = err
					errMu.Unlock()
					for _, vault := range slices.Clone(f.vaultOrder) {
						f.Invalidate(vault)
					}
					return
				}
			}
		}
	}()

	var once sync.Once
	return func() error {
		once.Do(func() { close(stopCh) })
		<-doneCh
		errMu.Lock()
		err := sweepErr
		errMu.Unlock()
		if err != nil {
			return fmt.Errorf("idle reader cleanup failed: %w", err)
		}
		return nil
	}
}
