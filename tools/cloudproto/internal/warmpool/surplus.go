package warmpool

import (
	"slices"
	"time"
)

func (p *Pool) steadyStateDemandLocked(incomingVault string, incomingReplacing bool) int {
	nonReplacing := make(map[string]int)
	seen := make(map[string]struct{})

	record := func(vault string, replacing bool) {
		seen[vault] = struct{}{}
		if !replacing {
			nonReplacing[vault]++
		}
	}
	for _, c := range p.claims {
		record(c.vault, c.replacing)
	}
	for _, h := range p.hosts {
		for i := range h.slots {
			s := &h.slots[i]
			if s.state == slotBootingClaim && s.vault != "" {
				record(s.vault, s.replacing)
			}
		}
	}
	for _, w := range p.waiters {
		record(w.vault, w.replacing)
	}
	if incomingVault != "" {
		record(incomingVault, incomingReplacing)
	}
	total := 0
	for v := range seen {
		total += max(1, nonReplacing[v])
	}
	return total
}

func (p *Pool) isIdleLocked() bool {
	if len(p.claims) > 0 || len(p.waiters) > 0 {
		return false
	}
	for _, h := range p.hosts {
		if h.countState(slotBootingClaim) > 0 {
			return false
		}
	}
	return true
}

func (p *Pool) selectDrainCandidateLocked(ready []*host) *host {
	if len(ready) == 0 {
		return nil
	}
	best := ready[0]
	bestActive := best.activeClaimCount()
	bestNonFree := best.effectiveSlots - best.countState(slotFree)
	for _, h := range ready[1:] {
		active := h.activeClaimCount()
		nonFree := h.effectiveSlots - h.countState(slotFree)
		// Drain the least-full host first; prefer newer hosts on ties to keep older hosts packed.
		if active < bestActive ||
			(active == bestActive && nonFree < bestNonFree) ||
			(active == bestActive && nonFree == bestNonFree && h.createdSeq > best.createdSeq) {
			best = h
			bestActive = active
			bestNonFree = nonFree
		}
	}
	return best
}

func (p *Pool) isInSurplusLocked() bool {
	if p.closed || p.cfg.FixedHosts || p.activeLaunchingCountLocked() > 0 || len(p.waiters) > 0 {
		return false
	}
	for _, h := range p.hosts {
		if h.state == HostStateDraining || h.state == HostStateTerminating {
			return false
		}
	}
	ready := p.readyHostsLocked()
	if len(ready) <= p.cfg.Floor {
		return false
	}
	candidate := p.selectDrainCandidateLocked(ready)
	if candidate == nil {
		return false
	}
	remainingCap := 0
	remainingCount := 0
	for _, h := range ready {
		if h.id != candidate.id {
			remainingCap += h.effectiveSlots
			remainingCount++
		}
	}
	steadyDemand := p.steadyStateDemandLocked("", false)
	if remainingCount == 0 {
		return steadyDemand == 0
	}
	return remainingCap-steadyDemand >= p.cfg.DrainHeadroom
}

func (p *Pool) refreshSurplusLocked(now time.Time) {
	if p.isInSurplusLocked() {
		if !p.hasSurplus {
			p.hasSurplus = true
			p.surplusSince = now
		}
		return
	}
	p.hasSurplus = false
	p.surplusSince = time.Time{}
}

func (p *Pool) maybeCancelDrainForDemandLocked(incomingVault string, incomingReplacing bool, incomingExclude map[string]struct{}) bool {
	draining := p.drainingHostsLocked()
	if len(draining) == 0 {
		return false
	}
	slices.SortFunc(draining, func(a, b *host) int {
		if ca, cb := a.activeClaimCount(), b.activeClaimCount(); ca != cb {
			return cb - ca
		}
		return a.createdSeq - b.createdSeq
	})

	cancelledAny := false
	for _, h := range draining {
		ready := p.readyHostsLocked()
		steadyDemand := p.steadyStateDemandLocked(incomingVault, incomingReplacing)
		needCancel := false
		if len(ready) < p.cfg.Floor || (len(ready) == 0 && steadyDemand > 0) {
			needCancel = true
		} else if len(ready) > 0 {
			readyCap := 0
			for _, rh := range ready {
				readyCap += rh.effectiveSlots
			}
			_, excluded := incomingExclude[h.id]
			if readyCap-steadyDemand < p.cfg.DrainHeadroom ||
				(incomingVault != "" && !excluded && p.uncommittedEligibleSlotsLocked(incomingExclude) == 0) {
				needCancel = true
			}
		}
		if needCancel {
			h.state = HostStateReady
			p.startHostCapacityLocked(h, p.now())
			p.drainsCancelled++
			p.hasSurplus = false
			p.surplusSince = time.Time{}
			cancelledAny = true
		}
	}
	if cancelledAny {
		p.notifyLocked()
	}
	return cancelledAny
}

func (p *Pool) needsHostLaunchLocked() bool {
	if p.closed || p.cfg.FixedHosts {
		return false
	}
	ready := p.readyHostsLocked()
	activeLaunching := p.activeLaunchingCountLocked()
	draining := p.drainingHostsLocked()
	needForFloor := len(ready)+activeLaunching < p.cfg.Floor

	idle := p.isIdleLocked()
	needForDemand := false
	if !(p.cfg.Floor == 0 && idle) {
		uncommitted := p.uncommittedEligibleSlotsLocked(nil)
		usable := uncommitted - len(p.waiters)
		waiterBlocked := false
		for _, w := range p.waiters {
			if p.uncommittedEligibleSlotsLocked(w.excludeHosts) == 0 {
				waiterBlocked = true
				break
			}
		}
		needForDemand = activeLaunching == 0 &&
			((len(ready) == 0 && !idle) ||
				(len(draining) == 0 && usable <= p.cfg.ScaleOutThreshold) ||
				waiterBlocked)
	}
	if !(needForFloor || needForDemand) {
		return false
	}
	for _, tok := range p.unresolvedLaunchTokensLocked() {
		if !p.inFlightLaunches[tok] {
			return true
		}
	}
	return p.capHostCountLocked() < p.cfg.MaxHosts
}

func (p *Pool) computeRelocationsLocked() []string {
	readyVaults := make(map[string]struct{})
	for _, h := range p.hosts {
		if h.state != HostStateReady {
			continue
		}
		for i := range h.slots {
			s := &h.slots[i]
			if (s.state == slotClaimed || s.state == slotBootingClaim) && s.vault != "" {
				readyVaults[s.vault] = struct{}{}
			}
		}
	}

	uncommitted := p.uncommittedEligibleSlotsLocked(nil)
	var relocations []string
	seen := make(map[string]struct{})

	collect := func(state HostState, budget int) {
		var hosts []*host
		for _, h := range p.hosts {
			if h.state == state {
				hosts = append(hosts, h)
			}
		}
		slices.SortFunc(hosts, func(a, b *host) int { return a.createdSeq - b.createdSeq })
		for _, h := range hosts {
			for i := range h.slots {
				s := &h.slots[i]
				if s.state != slotClaimed || s.vault == "" {
					continue
				}
				if _, ok := readyVaults[s.vault]; ok {
					continue
				}
				if _, ok := seen[s.vault]; ok {
					continue
				}
				if budget >= 1 {
					relocations = append(relocations, s.vault)
					seen[s.vault] = struct{}{}
					budget--
				}
			}
		}
	}

	collect(HostStateUnhealthy, uncommitted)
	collect(HostStateDraining, uncommitted-len(relocations)-p.cfg.DrainHeadroom)
	return relocations
}
