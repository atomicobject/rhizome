package warmpool

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

var _ hosted.Pool = (*Pool)(nil)

type Pool struct {
	cfg                 Config
	defaultHostCapacity HostCapacity
	provider            HostProvider
	lister              HostLister
	store               *LaunchTokenStore
	clock               func() time.Time
	customClock         bool
	submitBG            func([]bgTask)

	reconcileGate     chan struct{}
	nextInventory     time.Time
	inventoryOK       bool
	inventoryStarted  atomic.Uint64
	inventoryPassed   uint64 // protected by reconcileGate
	mu                sync.Mutex
	notifyCh          chan struct{}
	closed            bool
	bgWG              sync.WaitGroup
	guestSeq          uint64
	hostSeq           int
	hosts             map[string]*host
	launchSeq         int
	snapshotVersion   uint64
	launches          map[string]LaunchTokenRecord
	inFlightLaunches  map[string]bool
	claims            map[string]*Claim
	waiters           []*waiter
	hasSurplus        bool
	surplusSince      time.Time
	lastLaunchRefusal error
	lastError         error

	crashStates                map[releaseKey]*ReleaseCrashState
	teamCosts                  map[string]TeamCostRecord
	completedHostMemMiBSeconds float64
	completedHostVCPUSeconds   float64

	acquiresTotal           int
	spareHits               int
	coldBoots               int
	replacementsTotal       int
	releasesTotal           int
	idleExpirations         int
	bootFailures            int
	destroyFailures         int
	hostLaunchesStarted     int
	hostLaunchesConfirmed   int
	hostLaunchesReconciled  int
	hostLaunchesFailed      int
	hostTerminations        int
	drainsStarted           int
	drainsCancelled         int
	backpressureRejections  int
	quotaRejections         int
	crashBackoffRejections  int
	pausedReleaseRejections int
	acquireTimeouts         int
}

func New(config Config) (*Pool, error) {
	cfg, defaultCap, err := validateAndNormalizeConfig(config)
	if err != nil {
		return nil, err
	}

	var provider HostProvider
	var lister HostLister
	if cfg.Provider != nil {
		provider = cfg.Provider
		lister, _ = cfg.Provider.(HostLister)
	} else {
		provider = NewLocalHostProvider(&defaultCap, "host")
	}

	store := NewLaunchTokenStore(cfg.StatePath)
	loadedSeq, loadedLaunches, err := store.Load()
	if err != nil {
		return nil, err
	}

	clock := cfg.Clock
	customClock := clock != nil
	if clock == nil {
		clock = time.Now
	}

	p := &Pool{
		cfg:                 cfg,
		defaultHostCapacity: defaultCap,
		provider:            provider,
		lister:              lister,
		store:               store,
		clock:               clock,
		customClock:         customClock,
		notifyCh:            make(chan struct{}),
		reconcileGate:       make(chan struct{}, 1),
		hosts:               make(map[string]*host),
		launchSeq:           loadedSeq,
		launches:            loadedLaunches,
		inFlightLaunches:    make(map[string]bool),
		claims:              make(map[string]*Claim),
		crashStates:         make(map[releaseKey]*ReleaseCrashState),
		teamCosts:           make(map[string]TeamCostRecord),
	}
	p.submitBG = p.submitBGTasks
	return p, nil
}

func (p *Pool) now() time.Time {
	return p.clock()
}

func (p *Pool) nextGuestSeqLocked() uint64 {
	p.guestSeq++
	return p.guestSeq
}

func (p *Pool) notifyLocked() {
	close(p.notifyCh)
	p.notifyCh = make(chan struct{})
}

func (p *Pool) Maintain(ctx context.Context) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		return nil, nil
	}

	reconcileOK := true
	if p.lister != nil {
		reconcileOK = p.reconcileHosts(ctx)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}

	p.retryFailedDestroys()
	p.discardStaleSpares()

	if p.cfg.IdleTimeout > 0 {
		p.expireIdleClaims()
	}

	p.retryTerminations(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	p.reconcileDrains(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if reconcileOK {
		p.ensureHostsSync(ctx)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}

	p.topUpSparesSync(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, nil
	}
	p.refreshSurplusLocked(p.now())
	return p.computeRelocationsLocked(), nil
}

func (p *Pool) MarkHostUnhealthy(hostID string) {
	var sparesToDestroy []detachedGuest
	var bgTasks []bgTask

	p.mu.Lock()
	h := p.hosts[hostID]
	if h == nil || h.state == HostStateTerminating {
		p.mu.Unlock()
		return
	}
	now := p.now()
	p.stopHostCapacityLocked(h, now)
	h.state = HostStateUnhealthy
	sparesToDestroy = p.detachLostHostLocked(h, now)
	p.maybeCancelDrainForDemandLocked("", false, nil)
	p.refreshSurplusLocked(now)
	if p.cfg.Background && !p.closed {
		bgTasks = p.planBackgroundWorkLocked(now)
	}
	p.notifyLocked()
	p.mu.Unlock()

	for _, dg := range sparesToDestroy {
		p.discardGuest(dg.hostID, dg.slotIdx, dg.guest)
	}
	if len(bgTasks) > 0 {
		p.submitBG(bgTasks)
	}
}

func (p *Pool) Close() error {
	return p.CloseWithOptions(context.Background(), CloseOptions{
		DestroyActive:  true,
		TerminateHosts: false,
	})
}

func (p *Pool) CloseWithOptions(ctx context.Context, opts CloseOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}

	p.mu.Lock()
	alreadyClosed := p.closed
	p.closed = true
	p.notifyLocked()
	p.mu.Unlock()

	p.bgWG.Wait()

	var toDestroy []detachedGuest
	p.mu.Lock()
	closeNow := p.now()
	for _, h := range p.hosts {
		for i := range h.slots {
			s := &h.slots[i]
			switch {
			case s.state == slotReadySpare || s.state == slotDestroyFailed:
				guest := s.guest
				s.guest = nil
				s.guestSeq = 0
				s.state = slotDestroying
				toDestroy = append(toDestroy, detachedGuest{hostID: h.id, slotIdx: s.index, guest: guest})
			case opts.DestroyActive && s.state == slotClaimed:
				c := s.claim
				guest := s.guest
				s.claim = nil
				s.guest = nil
				s.guestSeq = 0
				s.vault = ""
				s.replacing = false
				s.state = slotDestroying
				if c != nil {
					p.settleClaimCostLocked(c, closeNow)
					c.released.Store(true)
					delete(p.claims, c.id)
				}
				toDestroy = append(toDestroy, detachedGuest{hostID: h.id, slotIdx: s.index, guest: guest})
			}
		}
	}
	if opts.DestroyActive && len(p.claims) > 0 {
		for id, c := range p.claims {
			p.settleClaimCostLocked(c, closeNow)
			c.released.Store(true)
			delete(p.claims, id)
			toDestroy = append(toDestroy, detachedGuest{hostID: c.hostID, slotIdx: c.slot, guest: c.guest})
		}
	}
	p.notifyLocked()
	p.mu.Unlock()

	var errs []error
	for _, dg := range toDestroy {
		if err := p.destroySlotGuest(dg.hostID, dg.slotIdx, dg.guest, true); err != nil {
			errs = append(errs, err)
		}
	}

	if opts.TerminateHosts && !p.cfg.FixedHosts {
		var hostIDs []string
		p.mu.Lock()
		termNow := p.now()
		for _, h := range p.hosts {
			if h.allFree() && !h.terminatingInFlight {
				p.stopHostCapacityLocked(h, termNow)
				h.state = HostStateTerminating
				h.terminatingInFlight = true
				hostIDs = append(hostIDs, h.id)
			}
		}
		p.mu.Unlock()

		for _, hid := range hostIDs {
			if err := p.executeTerminateHost(ctx, hid); err != nil {
				errs = append(errs, err)
			}
		}
	}

	if !alreadyClosed && len(errs) > 0 {
		p.mu.Lock()
		p.lastError = errs[0]
		p.mu.Unlock()
	}
	return errors.Join(errs...)
}
