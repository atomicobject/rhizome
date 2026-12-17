package warmpool

import (
	"context"
	"errors"
	"fmt"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func (p *Pool) submitBGTasks(tasks []bgTask) {
	p.mu.Lock()
	if p.closed || !p.cfg.Background {
		for _, task := range tasks {
			switch task.kind {
			case bgBootSpare:
				if h := p.hosts[task.hostID]; h != nil && task.slotIdx < len(h.slots) && h.slots[task.slotIdx].state == slotBootingSpare {
					h.slots[task.slotIdx].state = slotFree
				}
			case bgLaunchHost:
				delete(p.inFlightLaunches, task.token)
			}
		}
		p.notifyLocked()
		p.mu.Unlock()
		return
	}
	p.bgWG.Add(len(tasks))
	p.mu.Unlock()

	for _, task := range tasks {
		go func(t bgTask) {
			defer p.bgWG.Done()
			switch t.kind {
			case bgBootSpare:
				p.runBootSpare(context.Background(), t.hostID, t.slotIdx)
			case bgLaunchHost:
				p.runBGHostLaunch(context.Background(), t.token, t.snap)
			}
		}(task)
	}
}

func (p *Pool) releaseClaim(c *Claim) error {
	var guestToDestroy hosted.Guest
	shouldDestroy := false
	hostID := c.hostID
	slotIdx := c.slot

	p.mu.Lock()
	if !c.released.CompareAndSwap(false, true) {
		p.mu.Unlock()
		return nil
	}
	delete(p.claims, c.id)
	p.releasesTotal++
	if h := p.hosts[hostID]; h != nil && slotIdx >= 0 && slotIdx < len(h.slots) {
		s := &h.slots[slotIdx]
		if s.claim == c {
			guestToDestroy = s.guest
			s.claim = nil
			s.guest = nil
			s.guestSeq = 0
			s.vault = ""
			s.replacing = false
			s.state = slotDestroying
			shouldDestroy = true
		}
	} else {
		guestToDestroy = c.guest
		shouldDestroy = true
	}
	p.refreshSurplusLocked(p.now())
	p.notifyLocked()
	p.mu.Unlock()

	if !shouldDestroy {
		return nil
	}

	err := p.destroySlotGuest(hostID, slotIdx, guestToDestroy, false)

	var bgTasks []bgTask
	p.mu.Lock()
	now := p.now()
	p.refreshSurplusLocked(now)
	if p.cfg.Background && !p.closed {
		bgTasks = p.planBackgroundWorkLocked(now)
	}
	p.notifyLocked()
	p.mu.Unlock()

	if len(bgTasks) > 0 {
		p.submitBG(bgTasks)
	}
	return err
}

// A lost boot reply can leave a live VM without a usable guest handle.
// Only operator reconciliation and a clean restart release that slot.
func failedBootState(err error) slotState {
	if errors.Is(err, ErrSlotReserved) {
		return slotReserved
	}
	return slotFree
}

func (p *Pool) executeBootClaim(ctx context.Context, vault string, replacing bool, hostID string, slotIdx int) (*Claim, error) {
	guest, err := p.cfg.Boot(ctx, hostID, slotIdx)
	if err == nil && guest == nil {
		err = fmt.Errorf("%w: boot returned nil guest", ErrHostUnavailable)
	}
	if err != nil {
		p.mu.Lock()
		p.bootFailures++
		p.lastError = err
		if h := p.hosts[hostID]; h != nil && slotIdx >= 0 && slotIdx < len(h.slots) {
			s := &h.slots[slotIdx]
			if s.state == slotBootingClaim {
				s.state = failedBootState(err)
				s.vault = ""
				s.replacing = false
			}
		}
		if !errors.Is(err, ErrHostUnavailable) {
			p.refreshSurplusLocked(p.now())
		}
		p.notifyLocked()
		p.mu.Unlock()

		if errors.Is(err, ErrHostUnavailable) {
			p.MarkHostUnhealthy(hostID)
			return nil, nil
		}
		return nil, err
	}

	var bgTasks []bgTask
	var claim *Claim
	mustDestroy := false
	closedAbort := false

	p.mu.Lock()
	h := p.hosts[hostID]
	now := p.now()
	if p.closed || ctx.Err() != nil {
		mustDestroy = true
		closedAbort = p.closed
		if h != nil && slotIdx >= 0 && slotIdx < len(h.slots) {
			s := &h.slots[slotIdx]
			s.state = slotDestroying
			s.vault = ""
			s.replacing = false
		}
	} else if h == nil || h.state == HostStateUnhealthy || h.state == HostStateTerminating {
		mustDestroy = true
		if h != nil && slotIdx >= 0 && slotIdx < len(h.slots) {
			s := &h.slots[slotIdx]
			s.state = slotDestroying
			s.vault = ""
			s.replacing = false
		}
	} else {
		s := &h.slots[slotIdx]
		claim = p.installClaimLocked(h, s, vault, guest, p.nextGuestSeqLocked(), replacing, now, false)
		p.refreshSurplusLocked(now)
		if p.cfg.Background {
			bgTasks = p.planBackgroundWorkLocked(now)
		}
		p.notifyLocked()
	}
	p.mu.Unlock()

	if mustDestroy {
		p.discardGuest(hostID, slotIdx, guest)
		if closedAbort {
			return nil, ErrClosed
		}
		return nil, nil
	}
	if len(bgTasks) > 0 {
		p.submitBG(bgTasks)
	}
	return claim, nil
}

func (p *Pool) runBootSpare(ctx context.Context, hostID string, slotIdx int) bool {
	guest, err := p.cfg.Boot(ctx, hostID, slotIdx)
	if err == nil && guest == nil {
		err = fmt.Errorf("%w: boot returned nil guest", ErrHostUnavailable)
	}
	if err != nil {
		p.mu.Lock()
		p.bootFailures++
		p.lastError = err
		if h := p.hosts[hostID]; h != nil && slotIdx >= 0 && slotIdx < len(h.slots) && h.slots[slotIdx].state == slotBootingSpare {
			h.slots[slotIdx].state = failedBootState(err)
		}
		p.notifyLocked()
		p.mu.Unlock()
		if errors.Is(err, ErrHostUnavailable) {
			p.MarkHostUnhealthy(hostID)
		}
		return false
	}

	discard := false
	p.mu.Lock()
	h := p.hosts[hostID]
	if p.closed || h == nil || h.state != HostStateReady || slotIdx < 0 || slotIdx >= len(h.slots) {
		discard = true
		if h != nil && slotIdx >= 0 && slotIdx < len(h.slots) {
			h.slots[slotIdx].state = slotDestroying
		}
	} else {
		s := &h.slots[slotIdx]
		s.guest = guest
		s.guestSeq = p.nextGuestSeqLocked()
		s.readyAt = p.now()
		s.state = slotReadySpare
	}
	p.notifyLocked()
	p.mu.Unlock()

	if discard {
		_ = p.destroySlotGuest(hostID, slotIdx, guest, true)
		return false
	}
	return true
}

// A retired spare can need a slow remote stop. Keep its slot unavailable
// through cleanup without putting that work on the admission path.
func (p *Pool) discardGuest(hostID string, slotIdx int, guest hosted.Guest) {
	if p.cfg.FixedHosts && p.cfg.Background {
		p.mu.Lock()
		if !p.closed {
			p.bgWG.Add(1)
			p.mu.Unlock()
			go func() {
				defer p.bgWG.Done()
				_ = p.destroySlotGuest(hostID, slotIdx, guest, true)
			}()
			return
		}
		p.mu.Unlock()
	}
	_ = p.destroySlotGuest(hostID, slotIdx, guest, true)
}

func (p *Pool) destroySlotGuest(hostID string, slotIdx int, guest hosted.Guest, ignoreHostError bool) error {
	var closeErr error
	if guest != nil {
		closeErr = guest.Close()
	}
	if closeErr != nil {
		if errors.Is(closeErr, ErrHostUnavailable) {
			p.mu.Lock()
			p.lastError = closeErr
			p.mu.Unlock()

			p.MarkHostUnhealthy(hostID)

			p.mu.Lock()
			if h := p.hosts[hostID]; h != nil && slotIdx >= 0 && slotIdx < len(h.slots) && h.slots[slotIdx].state == slotDestroying {
				h.slots[slotIdx].state = slotFree
				h.slots[slotIdx].guest = nil
				h.slots[slotIdx].guestSeq = 0
			}
			p.notifyLocked()
			p.mu.Unlock()
			if ignoreHostError {
				return nil
			}
			return closeErr
		}

		p.mu.Lock()
		p.destroyFailures++
		p.lastError = closeErr
		if h := p.hosts[hostID]; h != nil && slotIdx >= 0 && slotIdx < len(h.slots) && h.slots[slotIdx].state == slotDestroying {
			h.slots[slotIdx].state = slotDestroyFailed
			h.slots[slotIdx].guest = guest
		}
		p.notifyLocked()
		p.mu.Unlock()
		return closeErr
	}

	p.mu.Lock()
	if h := p.hosts[hostID]; h != nil && slotIdx >= 0 && slotIdx < len(h.slots) && h.slots[slotIdx].state == slotDestroying {
		h.slots[slotIdx].state = slotFree
		h.slots[slotIdx].guest = nil
		h.slots[slotIdx].guestSeq = 0
	}
	p.notifyLocked()
	p.mu.Unlock()
	return nil
}
