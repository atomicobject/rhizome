package warmpool

import (
	"context"
	"errors"
	"time"
)

func (p *Pool) runBGHostLaunch(ctx context.Context, token string, snap launchSnapshot) {
	if _, err := p.executeHostLaunch(ctx, token, snap); err != nil {
		return
	}

	var bgTasks []bgTask
	p.mu.Lock()
	if p.cfg.Background && !p.closed {
		bgTasks = p.planBackgroundWorkLocked(p.now())
	}
	p.mu.Unlock()
	if len(bgTasks) > 0 {
		p.submitBG(bgTasks)
	}
}

func (p *Pool) executeHostLaunch(ctx context.Context, token string, snap launchSnapshot) (string, error) {
	// Persist the client token before invoking the provider so a crash or lost reply stays bounded.
	if err := p.store.save(snap); err != nil {
		p.mu.Lock()
		delete(p.inFlightLaunches, token)
		p.hostLaunchesFailed++
		p.lastError = err
		p.notifyLocked()
		p.mu.Unlock()
		return "", err
	}

	rawInfo, err := p.provider.LaunchHost(ctx, token)
	if err != nil {
		if errors.Is(err, ErrHostLaunchRefused) {
			adoptedID := ""
			if p.lister != nil {
				p.reconcileHosts(ctx)
				p.mu.Lock()
				if rec, ok := p.launches[token]; ok && rec.HostID != "" {
					adoptedID = rec.HostID
				}
				p.mu.Unlock()
			}
			if adoptedID != "" {
				p.mu.Lock()
				delete(p.inFlightLaunches, token)
				p.notifyLocked()
				p.mu.Unlock()
				return adoptedID, nil
			}

			p.mu.Lock()
			delete(p.inFlightLaunches, token)
			if rec, ok := p.launches[token]; ok && rec.HostID == "" {
				rec.Status = LaunchFailed
				p.launches[token] = rec
			}
			p.hostLaunchesFailed++
			p.lastLaunchRefusal = err
			p.lastError = err
			postSnap := p.snapshotLaunchesLocked()
			p.notifyLocked()
			p.mu.Unlock()

			if saveErr := p.store.save(postSnap); saveErr != nil {
				p.mu.Lock()
				p.lastError = saveErr
				p.mu.Unlock()
			}
			return "", err
		}

		p.mu.Lock()
		delete(p.inFlightLaunches, token)
		p.hostLaunchesFailed++
		p.lastError = err
		postSnap := p.snapshotLaunchesLocked()
		p.notifyLocked()
		p.mu.Unlock()

		if saveErr := p.store.save(postSnap); saveErr != nil {
			p.mu.Lock()
			p.lastError = saveErr
			p.mu.Unlock()
		}
		return "", err
	}

	info, err := normalizeHostInfo(rawInfo, token, p.defaultHostCapacity)
	if err != nil {
		p.mu.Lock()
		delete(p.inFlightLaunches, token)
		p.hostLaunchesFailed++
		p.lastError = err
		p.notifyLocked()
		p.mu.Unlock()
		return "", err
	}

	p.mu.Lock()
	delete(p.inFlightLaunches, token)
	rec, hasRec := p.launches[token]
	alreadyConfirmed := hasRec && rec.Status == LaunchConfirmed
	if hasRec {
		rec.HostID = info.HostID
		if isTerminatedProviderState(info.State) {
			rec.Status = LaunchTerminated
		} else {
			rec.Status = LaunchConfirmed
		}
		p.launches[token] = rec
	}
	if !alreadyConfirmed {
		p.hostLaunchesConfirmed++
	}
	now := p.now()
	sparesToDestroy := p.upsertHostFromInfoLocked(info, false, now)
	p.refreshSurplusLocked(now)
	postSnap := p.snapshotLaunchesLocked()
	p.notifyLocked()
	p.mu.Unlock()

	if saveErr := p.store.save(postSnap); saveErr != nil {
		p.mu.Lock()
		p.lastError = saveErr
		p.mu.Unlock()
	}
	for _, dg := range sparesToDestroy {
		_ = p.destroySlotGuest(dg.hostID, dg.slotIdx, dg.guest, true)
	}
	return info.HostID, nil
}

func (p *Pool) reconcileDrains(ctx context.Context) {
	var sparesToDestroy []detachedGuest
	p.mu.Lock()
	now := p.now()
	p.maybeCancelDrainForDemandLocked("", false, nil)
	p.refreshSurplusLocked(now)

	if p.hasSurplus && now.Sub(p.surplusSince) >= p.cfg.SurplusWindow {
		ready := p.readyHostsLocked()
		if candidate := p.selectDrainCandidateLocked(ready); candidate != nil {
			candidate.state = HostStateDraining
			p.drainsStarted++
			p.hasSurplus = false
			p.surplusSince = time.Time{}
		}
	}

	for _, h := range p.hosts {
		if h.state == HostStateDraining || h.state == HostStateUnhealthy {
			for i := range h.slots {
				s := &h.slots[i]
				if s.state == slotReadySpare {
					guest := s.guest
					s.guest = nil
					s.guestSeq = 0
					s.state = slotDestroying
					sparesToDestroy = append(sparesToDestroy, detachedGuest{hostID: h.id, slotIdx: s.index, guest: guest})
				}
			}
		}
	}
	p.notifyLocked()
	p.mu.Unlock()

	for _, dg := range sparesToDestroy {
		_ = p.destroySlotGuest(dg.hostID, dg.slotIdx, dg.guest, true)
	}

	var hostsToTerminate []string
	if !p.cfg.FixedHosts {
		p.mu.Lock()
		termNow := p.now()
		for _, h := range p.hosts {
			if (h.state == HostStateDraining || h.state == HostStateUnhealthy) && h.allFree() && !h.terminatingInFlight {
				p.stopHostCapacityLocked(h, termNow)
				h.state = HostStateTerminating
				h.terminatingInFlight = true
				hostsToTerminate = append(hostsToTerminate, h.id)
			}
		}
		p.notifyLocked()
		p.mu.Unlock()
	}

	for _, hid := range hostsToTerminate {
		if ctx.Err() != nil {
			return
		}
		_ = p.executeTerminateHost(ctx, hid)
	}
}

func (p *Pool) retryTerminations(ctx context.Context) {
	if p.cfg.FixedHosts {
		return
	}
	var toRetry []string
	p.mu.Lock()
	for _, h := range p.hosts {
		if h.state == HostStateTerminating && h.allFree() && !h.terminatingInFlight && !h.terminateRequested {
			h.terminatingInFlight = true
			toRetry = append(toRetry, h.id)
		}
	}
	p.mu.Unlock()

	for _, hid := range toRetry {
		if ctx.Err() != nil {
			return
		}
		_ = p.executeTerminateHost(ctx, hid)
	}
}

func (p *Pool) executeTerminateHost(ctx context.Context, hostID string) error {
	if err := p.provider.TerminateHost(ctx, hostID); err != nil {
		p.mu.Lock()
		if h := p.hosts[hostID]; h != nil {
			h.terminatingInFlight = false
		}
		p.lastError = err
		p.notifyLocked()
		p.mu.Unlock()
		return err
	}

	if p.lister != nil {
		p.mu.Lock()
		if h := p.hosts[hostID]; h != nil {
			h.terminatingInFlight = false
			h.terminateRequested = true
		}
		p.notifyLocked()
		p.mu.Unlock()
		p.reconcileHosts(ctx)
		return nil
	}

	var postSnap *launchSnapshot
	p.mu.Lock()
	now := p.now()
	if h, ok := p.hosts[hostID]; ok {
		p.stopHostCapacityLocked(h, now)
		delete(p.hosts, hostID)
		p.hostTerminations++
		if rec, exists := p.launches[h.clientToken]; h.clientToken != "" && exists {
			rec.Status = LaunchTerminated
			p.launches[h.clientToken] = rec
			snap := p.snapshotLaunchesLocked()
			postSnap = &snap
		}
	}
	p.refreshSurplusLocked(now)
	p.notifyLocked()
	p.mu.Unlock()

	if postSnap != nil {
		if saveErr := p.store.save(*postSnap); saveErr != nil {
			p.mu.Lock()
			p.lastError = saveErr
			p.mu.Unlock()
		}
	}
	return nil
}

func (p *Pool) ensureHostsSync(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return
		}
		tok, snap, ok := p.prepareLaunchLocked(p.now())
		p.mu.Unlock()
		if !ok {
			return
		}
		if _, err := p.executeHostLaunch(ctx, tok, snap); err != nil {
			return
		}
	}
}
