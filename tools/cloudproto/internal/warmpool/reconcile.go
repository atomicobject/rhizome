package warmpool

import (
	"context"
	"time"
)

func (p *Pool) upsertHostFromInfoLocked(info HostInfo, reconciled bool, now time.Time) []detachedGuest {
	var sparesToDestroy []detachedGuest
	capVal := p.defaultHostCapacity
	if info.Capacity != nil {
		capVal = *info.Capacity
	}
	effSlots := capVal.EffectiveSlots(p.cfg.GuestSpec)
	state := normalizeProviderState(info.State)
	existing := p.hosts[info.HostID]

	if isTerminatedProviderState(state) {
		if existing != nil && !existing.terminatingInFlight {
			p.stopHostCapacityLocked(existing, now)
			sparesToDestroy = append(sparesToDestroy, p.detachLostHostLocked(existing, now)...)
			if existing.state == HostStateTerminating {
				p.hostTerminations++
			}
			delete(p.hosts, info.HostID)
		}
		return sparesToDestroy
	}

	if isTerminatingProviderState(state) {
		if existing != nil {
			if existing.state != HostStateTerminating {
				p.stopHostCapacityLocked(existing, now)
				sparesToDestroy = append(sparesToDestroy, p.detachLostHostLocked(existing, now)...)
				existing.state = HostStateTerminating
			}
			existing.terminateRequested = true
		} else {
			p.hostSeq++
			p.hosts[info.HostID] = newHost(info.HostID, p.hostSeq, HostStateTerminating, capVal, effSlots, info.ClientToken, true)
		}
		return sparesToDestroy
	}

	if state == string(HostStateUnhealthy) {
		if existing != nil {
			if existing.state != HostStateUnhealthy && existing.state != HostStateTerminating {
				p.stopHostCapacityLocked(existing, now)
				sparesToDestroy = append(sparesToDestroy, p.detachLostHostLocked(existing, now)...)
				existing.state = HostStateUnhealthy
			}
		} else {
			p.hostSeq++
			p.hosts[info.HostID] = newHost(info.HostID, p.hostSeq, HostStateUnhealthy, capVal, effSlots, info.ClientToken, false)
		}
		return sparesToDestroy
	}

	targetState := HostStateReady
	if isPendingProviderState(state) {
		targetState = HostStateLaunching
	}

	if existing == nil {
		p.hostSeq++
		h := newHost(info.HostID, p.hostSeq, targetState, capVal, effSlots, info.ClientToken, false)
		p.hosts[info.HostID] = h
		if targetState == HostStateReady {
			p.startHostCapacityLocked(h, now)
		}
		if reconciled {
			p.hostLaunchesReconciled++
		}
		return sparesToDestroy
	}

	if existing.state == HostStateTerminating || existing.state == HostStateUnhealthy {
		return sparesToDestroy
	}

	if existing.state == HostStateLaunching && targetState == HostStateReady {
		existing.state = HostStateReady
		existing.capacity = capVal
		existing.effectiveSlots = max(0, effSlots)
		existing.slots = makeSlots(existing.effectiveSlots)
		p.startHostCapacityLocked(existing, now)
	}
	return sparesToDestroy
}

func (p *Pool) detachLostHostLocked(h *host, now time.Time) []detachedGuest {
	var detached []detachedGuest
	for i := range h.slots {
		s := &h.slots[i]
		if s.state == slotReadySpare {
			guest := s.guest
			s.guest = nil
			s.guestSeq = 0
			s.state = slotDestroying
			detached = append(detached, detachedGuest{hostID: h.id, slotIdx: s.index, guest: guest})
		} else if s.state == slotClaimed && s.claim != nil {
			p.settleClaimCostLocked(s.claim, now)
			s.claim.hostLost.Store(true)
		}
	}
	return detached
}

func (p *Pool) reconcileHosts(ctx context.Context) bool {
	select {
	case p.reconcileGate <- struct{}{}:
		defer func() { <-p.reconcileGate }()
	case <-ctx.Done():
		return false
	}
	if !p.cfg.FixedHosts {
		return p.reconcileHostsLocked(ctx) == nil
	}
	// All vault controllers tick the same prepared pool. Share periodic
	// health checks, but never use this result to admit a new assignment.
	if p.now().Before(p.nextInventory) {
		return p.inventoryOK
	}
	p.inventoryOK = p.reconcileHostsLocked(ctx) == nil
	p.nextInventory = p.now().Add(30 * time.Second)
	return p.inventoryOK
}

func (p *Pool) reconcileHostsForAcquire(ctx context.Context) error {
	// An in-flight response may already have sampled a host that has
	// since gone down. Share only a successful check started after this
	// request became eligible, with no intervening failed check.
	seen := p.inventoryStarted.Load()
	select {
	case p.reconcileGate <- struct{}{}:
		defer func() { <-p.reconcileGate }()
	case <-ctx.Done():
		return ctx.Err()
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	if p.inventoryPassed > seen && p.inventoryPassed == p.inventoryStarted.Load() {
		return nil
	}
	return p.reconcileHostsLocked(ctx)
}

func (p *Pool) reconcileHostsLocked(ctx context.Context) error {
	p.mu.Lock()
	seqBeforeList := p.hostSeq
	p.mu.Unlock()

	generation := p.inventoryStarted.Add(1)
	rawList, err := p.lister.ListHosts(ctx)
	if err != nil {
		p.mu.Lock()
		p.lastError = err
		p.mu.Unlock()
		return err
	}

	infos := make([]HostInfo, 0, len(rawList))
	byID := make(map[string]HostInfo, len(rawList))
	for _, raw := range rawList {
		info, normErr := normalizeHostInfo(raw, "", p.defaultHostCapacity)
		if normErr != nil {
			p.mu.Lock()
			p.lastError = normErr
			p.mu.Unlock()
			return normErr
		}
		infos = append(infos, info)
		byID[info.HostID] = info
	}

	var sparesToDestroy []detachedGuest
	var postSnap *launchSnapshot
	dirty := false

	p.mu.Lock()
	now := p.now()
	for _, info := range infos {
		token := info.ClientToken
		reconciledUnresolved := false
		if rec, ok := p.launches[token]; token != "" && ok {
			// A stale ListHosts snapshot must never resurrect a host already marked terminated.
			if rec.Status == LaunchTerminated && !isTerminatedProviderState(info.State) {
				continue
			}
			wasUnresolved := rec.Status == LaunchDispatched && rec.HostID == "" && !p.inFlightLaunches[token]
			newStatus := LaunchConfirmed
			if isTerminatedProviderState(info.State) {
				newStatus = LaunchTerminated
			}
			if rec.HostID != info.HostID || rec.Status != newStatus {
				rec.HostID = info.HostID
				rec.Status = newStatus
				p.launches[token] = rec
				dirty = true
			}
			if wasUnresolved && newStatus == LaunchConfirmed {
				reconciledUnresolved = true
			}
		} else if !isTerminatedProviderState(info.State) {
			adoptedToken := token
			if adoptedToken == "" {
				adoptedToken = "adopted-" + info.HostID
			}
			if _, exists := p.launches[adoptedToken]; !exists {
				p.launches[adoptedToken] = LaunchTokenRecord{
					ClientToken: adoptedToken,
					CreatedAt:   now,
					Status:      LaunchConfirmed,
					HostID:      info.HostID,
				}
				dirty = true
				reconciledUnresolved = true
			}
		}

		sparesToDestroy = append(sparesToDestroy, p.upsertHostFromInfoLocked(info, reconciledUnresolved, now)...)
	}

	for hid, h := range p.hosts {
		if _, present := byID[hid]; present {
			continue
		}
		// Hosts added after ListHosts started cannot be judged missing from that earlier snapshot.
		if h.createdSeq > seqBeforeList {
			continue
		}
		if h.clientToken != "" && p.inFlightLaunches[h.clientToken] {
			continue
		}
		if h.terminatingInFlight {
			continue
		}
		p.stopHostCapacityLocked(h, now)
		sparesToDestroy = append(sparesToDestroy, p.detachLostHostLocked(h, now)...)
		if h.state == HostStateTerminating && h.terminateRequested {
			p.hostTerminations++
		}
		if rec, ok := p.launches[h.clientToken]; h.clientToken != "" && ok {
			rec.Status = LaunchTerminated
			p.launches[h.clientToken] = rec
			dirty = true
		}
		delete(p.hosts, hid)
	}

	p.maybeCancelDrainForDemandLocked("", false, nil)
	p.refreshSurplusLocked(now)
	if dirty {
		snap := p.snapshotLaunchesLocked()
		postSnap = &snap
	}
	p.notifyLocked()
	p.mu.Unlock()

	if postSnap != nil {
		if saveErr := p.store.save(*postSnap); saveErr != nil {
			p.mu.Lock()
			p.lastError = saveErr
			p.mu.Unlock()
		}
	}
	for _, dg := range sparesToDestroy {
		p.discardGuest(dg.hostID, dg.slotIdx, dg.guest)
	}
	p.inventoryPassed = generation
	return nil
}
