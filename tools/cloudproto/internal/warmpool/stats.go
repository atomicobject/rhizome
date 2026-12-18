package warmpool

import (
	"slices"
	"time"
)

func (p *Pool) LaunchRecords() map[string]LaunchTokenRecord {
	p.mu.Lock()
	defer p.mu.Unlock()

	cp := make(map[string]LaunchTokenRecord, len(p.launches))
	for k, v := range p.launches {
		cp[k] = v
	}
	return cp
}

func (p *Pool) LastError() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastError
}

func (p *Pool) Stats() PoolStats {
	p.mu.Lock()
	defer p.mu.Unlock()

	var (
		ready            []*host
		launchingCount   int
		draining         []*host
		terminatingCount int
		unhealthyCount   int
		bootingClaims    int
		destroyingSlots  int
		destroyFailed    int
		reserved         int
	)
	for _, h := range p.hosts {
		switch h.state {
		case HostStateReady:
			ready = append(ready, h)
		case HostStateLaunching:
			launchingCount++
		case HostStateDraining:
			draining = append(draining, h)
		case HostStateTerminating:
			terminatingCount++
		case HostStateUnhealthy:
			unhealthyCount++
		}
		bootingClaims += h.countState(slotBootingClaim)
		destroyingSlots += h.countState(slotDestroying)
		destroyFailed += h.countState(slotDestroyFailed)
		reserved += h.countState(slotReserved)
	}

	unresolvedTokens := p.unresolvedLaunchTokensLocked()
	inFlightUnconfirmed := 0
	for tok := range p.inFlightLaunches {
		if rec, ok := p.launches[tok]; ok && rec.HostID == "" {
			inFlightUnconfirmed++
		}
	}
	unresolvedOnly := 0
	for _, tok := range unresolvedTokens {
		if !p.inFlightLaunches[tok] {
			unresolvedOnly++
		}
	}

	eligibleTotal := 0
	eligibleFree := 0
	readySpares := 0
	bootingSpares := 0
	for _, h := range ready {
		eligibleTotal += h.effectiveSlots
		eligibleFree += h.countState(slotFree)
		readySpares += h.countState(slotReadySpare)
		bootingSpares += h.countState(slotBootingSpare)
	}
	uncommitted := eligibleFree + readySpares + bootingSpares

	queuedOpens := 0
	queuedReplacements := 0
	for _, w := range p.waiters {
		if w.replacing {
			queuedReplacements++
		} else {
			queuedOpens++
		}
	}
	usable := max(0, uncommitted-(queuedOpens+queuedReplacements))

	atCap := p.atHostCapLocked()
	lastReserved := atCap && uncommitted <= 1
	usableForNormal := max(0, uncommitted-queuedReplacements)
	if atCap {
		usableForNormal = max(0, uncommitted-queuedReplacements-1)
	}

	activeOnDraining := 0
	drainingIDs := make([]string, 0, len(draining))
	for _, h := range draining {
		activeOnDraining += h.countState(slotClaimed)
		drainingIDs = append(drainingIDs, h.id)
	}
	slices.Sort(drainingIDs)

	readyIDs := make([]string, 0, len(ready))
	for _, h := range ready {
		readyIDs = append(readyIDs, h.id)
	}
	slices.Sort(readyIDs)

	var surplusSince *time.Time
	if p.hasSurplus {
		ts := p.surplusSince
		surplusSince = &ts
	}

	return PoolStats{
		ReadyHosts:              len(ready),
		LaunchingHosts:          launchingCount + inFlightUnconfirmed,
		DrainingHosts:           len(draining),
		TerminatingHosts:        terminatingCount,
		UnhealthyHosts:          unhealthyCount,
		UnresolvedLaunches:      unresolvedOnly,
		CapHosts:                p.capHostCountLocked(),
		MaxHosts:                p.cfg.MaxHosts,
		Floor:                   p.cfg.Floor,
		EligibleTotalSlots:      eligibleTotal,
		EligibleFreeSlots:       eligibleFree,
		ReadySpares:             readySpares,
		BootingSpares:           bootingSpares,
		UsableSlots:             usable,
		UsableForNormal:         usableForNormal,
		ActiveClaims:            len(p.claims),
		ActiveClaimsOnDraining:  activeOnDraining,
		BootingClaims:           bootingClaims,
		DestroyingSlots:         destroyingSlots,
		DestroyFailedSlots:      destroyFailed,
		ReservedSlots:           reserved,
		QueuedOpens:             queuedOpens,
		QueuedReplacements:      queuedReplacements,
		AtHostCap:               atCap,
		LastSlotReserved:        lastReserved,
		SurplusSince:            surplusSince,
		DrainingHostIDs:         drainingIDs,
		ReadyHostIDs:            readyIDs,
		PendingRelocations:      p.computeRelocationsLocked(),
		AcquiresTotal:           p.acquiresTotal,
		SpareHits:               p.spareHits,
		ColdBoots:               p.coldBoots,
		ReplacementsTotal:       p.replacementsTotal,
		ReleasesTotal:           p.releasesTotal,
		IdleExpirations:         p.idleExpirations,
		BootFailures:            p.bootFailures,
		DestroyFailures:         p.destroyFailures,
		HostLaunchesStarted:     p.hostLaunchesStarted,
		HostLaunchesConfirmed:   p.hostLaunchesConfirmed,
		HostLaunchesReconciled:  p.hostLaunchesReconciled,
		HostLaunchesFailed:      p.hostLaunchesFailed,
		HostTerminations:        p.hostTerminations,
		DrainsStarted:           p.drainsStarted,
		DrainsCancelled:         p.drainsCancelled,
		BackpressureRejections:  p.backpressureRejections,
		QuotaRejections:         p.quotaRejections,
		CrashBackoffRejections:  p.crashBackoffRejections,
		PausedReleaseRejections: p.pausedReleaseRejections,
		AcquireTimeouts:         p.acquireTimeouts,
		Closed:                  p.closed,
	}
}
