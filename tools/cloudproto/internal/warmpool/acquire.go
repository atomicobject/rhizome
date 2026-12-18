package warmpool

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func (p *Pool) Acquire(ctx context.Context, vault string, replacing bool) (hosted.Claim, error) {
	return p.AcquireWithOptions(ctx, vault, AcquireOptions{Replacing: replacing})
}

func (p *Pool) AcquireWithOptions(ctx context.Context, vault string, opts AcquireOptions) (*Claim, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(vault) == "" {
		return nil, fmt.Errorf("%w: vault must be a non-empty string", ErrInvalidConfig)
	}
	releaseID := normalizeReleaseID(opts.ReleaseID)
	effectiveTimeout := p.cfg.AcquireTimeout
	if opts.Timeout != nil {
		if *opts.Timeout < 0 {
			return nil, fmt.Errorf("%w: timeout must be >= 0, got %v", ErrInvalidConfig, *opts.Timeout)
		}
		effectiveTimeout = *opts.Timeout
	}
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			p.mu.Lock()
			p.acquireTimeouts++
			p.mu.Unlock()
		}
		return nil, err
	}

	fakeDeadline := p.now().Add(effectiveTimeout)
	wallDeadline := time.Now().Add(effectiveTimeout)
	fixed := p.cfg.FixedHosts && p.lister != nil
	// Include inventory, synchronous launches and boots in the same budget.
	// Fixed inventory always needs fresh I/O, even for a ready spare.
	if fixed || effectiveTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, wallDeadline)
		defer cancel()
	}

	var excluded map[string]struct{}
	if len(opts.ExcludeHosts) > 0 {
		excluded = make(map[string]struct{}, len(opts.ExcludeHosts))
		for _, id := range opts.ExcludeHosts {
			excluded[id] = struct{}{}
		}
	}

	w := &waiter{
		vault:        vault,
		replacing:    opts.Replacing,
		excludeHosts: excluded,
	}
	registeredWaiter := false
	defer func() {
		if !registeredWaiter {
			return
		}
		p.mu.Lock()
		if p.removeWaiterLocked(w) {
			p.refreshSurplusLocked(p.now())
			p.notifyLocked()
		}
		p.mu.Unlock()
	}()

	type loopAction uint8
	const (
		actClaimed loopAction = iota
		actBootClaim
		actWait
		actDispatchThenWait
		actSyncLaunch
	)

	checkInventory := fixed
	// Fast-reject paused/backed-off releases or quota-exhausted teams before
	// performing host inventory I/O or touching pool waiters/scale-out.
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, ErrClosed
	}
	if err := p.checkCrashPolicyLocked(vault, releaseID, p.now()); err != nil {
		p.mu.Unlock()
		return nil, err
	}
	if err := p.checkTeamQuotaLocked(vault, opts.Replacing, false); err != nil {
		p.mu.Unlock()
		return nil, err
	}
	p.mu.Unlock()

	for {
		recheck := fixed && !checkInventory
		if checkInventory {
			p.mu.Lock()
			closed := p.closed
			p.mu.Unlock()
			if closed {
				return nil, ErrClosed
			}
			if err := p.reconcileHostsForAcquire(ctx); err != nil {
				if cerr := ctx.Err(); cerr != nil {
					if errors.Is(cerr, context.DeadlineExceeded) {
						p.mu.Lock()
						p.acquireTimeouts++
						p.mu.Unlock()
					}
					return nil, cerr
				}
				return nil, fmt.Errorf("%w: %w", ErrCapacity, err)
			}
			checkInventory = false
		}
		p.discardStaleSpares()

		var (
			action       loopAction
			claimResult  *Claim
			targetHostID string
			targetSlot   int
			launchToken  string
			launchSnap   launchSnapshot
			bgTasks      []bgTask
			waitCh       chan struct{}
			waitSlice    time.Duration
		)

		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, ErrClosed
		}
		if err := ctx.Err(); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				p.acquireTimeouts++
			}
			p.mu.Unlock()
			return nil, err
		}
		now := p.now()
		if err := p.checkCrashPolicyLocked(vault, releaseID, now); err != nil {
			if registeredWaiter {
				p.removeWaiterLocked(w)
				registeredWaiter = false
				w.waitingOnBootingSpare = false
			}
			p.refreshSurplusLocked(now)
			p.notifyLocked()
			p.mu.Unlock()
			return nil, err
		}
		if err := p.checkTeamQuotaLocked(vault, opts.Replacing, false); err != nil {
			if registeredWaiter {
				p.removeWaiterLocked(w)
				registeredWaiter = false
				w.waitingOnBootingSpare = false
			}
			p.refreshSurplusLocked(now)
			p.notifyLocked()
			p.mu.Unlock()
			return nil, err
		}
		p.maybeCancelDrainForDemandLocked(vault, opts.Replacing, excluded)

		if registeredWaiter {
			p.removeWaiterLocked(w)
			registeredWaiter = false
			w.waitingOnBootingSpare = false
		}
		outcome := p.tryAdmitLocked(vault, releaseID, opts.Replacing, excluded, now, recheck)

		switch outcome.kind {
		case admitRejected:
			p.refreshSurplusLocked(now)
			p.notifyLocked()
			p.mu.Unlock()
			return nil, outcome.err
		case admitRecheck:
			// Keep the waiter counted while refreshing inventory. Only
			// recheck when capacity opens, never on unrelated wakeups.
			p.waiters = append(p.waiters, w)
			registeredWaiter, checkInventory = true, true
			p.mu.Unlock()
			continue
		case admitClaimed:
			action = actClaimed
			claimResult = outcome.claim
			p.refreshSurplusLocked(now)
			if p.cfg.Background {
				bgTasks = p.planBackgroundWorkLocked(now)
			}
		case admitBootClaim:
			if effectiveTimeout == 0 {
				s := &p.hosts[outcome.hostID].slots[outcome.slotIdx]
				s.state, s.vault, s.replacing = slotFree, "", false
				p.acquireTimeouts++
				p.mu.Unlock()
				return nil, context.DeadlineExceeded
			}
			action = actBootClaim
			targetHostID = outcome.hostID
			targetSlot = outcome.slotIdx
			p.refreshSurplusLocked(now)
			if p.cfg.Background {
				bgTasks = p.planBackgroundWorkLocked(now)
			}
		case admitWait:
			if !outcome.waitingOnBootingSpare {
				if err := p.checkTeamPendingStartQuotaLocked(vault); err != nil {
					p.refreshSurplusLocked(now)
					p.notifyLocked()
					p.mu.Unlock()
					return nil, err
				}
			}
			if effectiveTimeout == 0 {
				p.acquireTimeouts++
				p.mu.Unlock()
				return nil, context.DeadlineExceeded
			}
			action = actWait
			if p.cfg.FixedHosts &&
				len(p.readyHostsLocked()) == 0 &&
				len(p.launchingHostsLocked()) == 0 {
				p.mu.Unlock()
				return nil, fmt.Errorf("%w: no ready hosts available", ErrCapacity)
			}
			if p.lastLaunchRefusal != nil &&
				len(p.readyHostsLocked()) == 0 &&
				len(p.inFlightLaunches) == 0 &&
				len(p.launchingHostsLocked()) == 0 {
				exc := p.lastLaunchRefusal
				p.lastLaunchRefusal = nil
				p.mu.Unlock()
				return nil, fmt.Errorf("%w: host launch refused: %w", ErrCapacity, exc)
			}
			if err := p.checkQueueCapacityLocked(opts.Replacing); err != nil {
				p.mu.Unlock()
				return nil, err
			}
			w.waitingOnBootingSpare = outcome.waitingOnBootingSpare
			p.waiters = append(p.waiters, w)
			registeredWaiter = true
			p.refreshSurplusLocked(now)

			if p.needsHostLaunchLocked() {
				if p.cfg.Background {
					bgTasks = p.planBackgroundWorkLocked(now)
				} else if tok, snap, ok := p.prepareLaunchLocked(now); ok {
					launchToken = tok
					launchSnap = snap
					action = actSyncLaunch
				}
			}

			if action == actWait {
				remFake := fakeDeadline.Sub(p.now())
				remWall := time.Until(wallDeadline)
				if remFake <= 0 || remWall <= 0 {
					p.acquireTimeouts++
					p.mu.Unlock()
					return nil, fmt.Errorf("%w: timed out acquiring guest for vault %q", context.DeadlineExceeded, vault)
				}
				if len(bgTasks) > 0 {
					// Re-check after submitting background work so a fast completion cannot be missed.
					action = actDispatchThenWait
				} else {
					waitCh = p.notifyCh
					waitSlice = min(remWall, remFake)
					if p.customClock && waitSlice > 20*time.Millisecond {
						waitSlice = 20 * time.Millisecond
					}
					if waitSlice < 0 {
						waitSlice = 0
					}
				}
			}
		}
		p.mu.Unlock()

		if len(bgTasks) > 0 {
			p.submitBG(bgTasks)
		}

		switch action {
		case actClaimed:
			return claimResult, nil
		case actDispatchThenWait:
			continue
		case actSyncLaunch:
			_, err := p.executeHostLaunch(ctx, launchToken, launchSnap)
			if errors.Is(err, ErrHostLaunchRefused) {
				return nil, fmt.Errorf("%w: host launch refused: %w", ErrCapacity, err)
			}
			if cerr := ctx.Err(); cerr != nil {
				if errors.Is(cerr, context.DeadlineExceeded) {
					p.mu.Lock()
					p.acquireTimeouts++
					p.mu.Unlock()
				}
				return nil, cerr
			}
			continue
		case actBootClaim:
			claim, err := p.executeBootClaim(ctx, vault, releaseID, opts.Replacing, targetHostID, targetSlot)
			if err != nil {
				return nil, err
			}
			if claim != nil {
				return claim, nil
			}
			checkInventory = fixed
			if cerr := ctx.Err(); cerr != nil {
				if errors.Is(cerr, context.DeadlineExceeded) {
					p.mu.Lock()
					p.acquireTimeouts++
					p.mu.Unlock()
				}
				return nil, cerr
			}
			continue
		case actWait:
			timer := time.NewTimer(waitSlice)
			select {
			case <-waitCh:
				timer.Stop()
			case <-ctx.Done():
				timer.Stop()
				err := ctx.Err()
				if errors.Is(err, context.DeadlineExceeded) {
					p.mu.Lock()
					p.acquireTimeouts++
					p.mu.Unlock()
				}
				return nil, err
			case <-timer.C:
			}
		}
	}
}

func (p *Pool) removeWaiterLocked(target *waiter) bool {
	for i, w := range p.waiters {
		if w == target {
			p.waiters = append(p.waiters[:i], p.waiters[i+1:]...)
			return true
		}
	}
	return false
}

func (p *Pool) checkQueueCapacityLocked(replacing bool) error {
	if !replacing {
		normalQueued := 0
		for _, w := range p.waiters {
			if !w.replacing {
				normalQueued++
			}
		}
		if normalQueued >= p.cfg.MaxQueue {
			p.backpressureRejections++
			return fmt.Errorf("%w: open queue full (%d)", ErrCapacity, p.cfg.MaxQueue)
		}
		return nil
	}
	replLimit := max(p.cfg.MaxQueue, p.cfg.MaxHosts*p.cfg.SlotsPerHost)
	replQueued := 0
	for _, w := range p.waiters {
		if w.replacing {
			replQueued++
		}
	}
	if replQueued >= replLimit {
		p.backpressureRejections++
		return fmt.Errorf("%w: replacement queue full (%d)", ErrCapacity, replLimit)
	}
	return nil
}
