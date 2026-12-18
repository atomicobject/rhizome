package warmpool

import (
	"context"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func (p *Pool) discardStaleSpares() {
	type spareProbe struct {
		hostID   string
		slotIdx  int
		guest    hosted.Guest
		guestSeq uint64
		readyAt  time.Time
	}

	p.mu.Lock()
	var spares []spareProbe
	for _, h := range p.readyHostsLocked() {
		for i := range h.slots {
			s := &h.slots[i]
			if s.state == slotReadySpare {
				spares = append(spares, spareProbe{
					hostID:   h.id,
					slotIdx:  s.index,
					guest:    s.guest,
					guestSeq: s.guestSeq,
					readyAt:  s.readyAt,
				})
			}
		}
	}
	p.mu.Unlock()

	for _, sp := range spares {
		if p.now().Sub(sp.readyAt) < p.cfg.SpareLifetime && sp.guest != nil && sp.guest.Alive() {
			continue
		}
		detached := false
		p.mu.Lock()
		if h := p.hosts[sp.hostID]; h != nil && sp.slotIdx < len(h.slots) {
			s := &h.slots[sp.slotIdx]
			if s.state == slotReadySpare && s.guestSeq == sp.guestSeq {
				s.state = slotDestroying
				s.guest = nil
				s.guestSeq = 0
				detached = true
			}
		}
		p.mu.Unlock()
		if detached {
			p.discardGuest(sp.hostID, sp.slotIdx, sp.guest)
		}
	}
}

func (p *Pool) retryFailedDestroys() {
	var retries []detachedGuest
	p.mu.Lock()
	for _, h := range p.hosts {
		for i := range h.slots {
			s := &h.slots[i]
			if s.state == slotDestroyFailed {
				guest := s.guest
				s.guest = nil
				s.guestSeq = 0
				s.state = slotDestroying
				retries = append(retries, detachedGuest{hostID: h.id, slotIdx: s.index, guest: guest})
			}
		}
	}
	p.mu.Unlock()

	for _, dg := range retries {
		_ = p.destroySlotGuest(dg.hostID, dg.slotIdx, dg.guest, true)
	}
}

func (p *Pool) expireIdleClaims() {
	type expiredClaim struct {
		claim   *Claim
		hostID  string
		slotIdx int
		guest   hosted.Guest
	}

	var expired []expiredClaim
	p.mu.Lock()
	now := p.now()
	for id, c := range p.claims {
		if c.released.Load() {
			continue
		}
		if now.Sub(c.lastUsedAt) >= p.cfg.IdleTimeout {
			p.settleClaimCostLocked(c, now)
			c.released.Store(true)
			c.expired.Store(true)
			delete(p.claims, id)
			p.idleExpirations++
			p.releasesTotal++
			guest := c.guest
			if h := p.hosts[c.hostID]; h != nil && c.slot >= 0 && c.slot < len(h.slots) {
				s := &h.slots[c.slot]
				if s.claim == c {
					guest = s.guest
					s.claim = nil
					s.guest = nil
					s.guestSeq = 0
					s.vault = ""
					s.replacing = false
					s.state = slotDestroying
				}
			}
			expired = append(expired, expiredClaim{claim: c, hostID: c.hostID, slotIdx: c.slot, guest: guest})
		}
	}
	if len(expired) > 0 {
		p.refreshSurplusLocked(now)
		p.notifyLocked()
	}
	p.mu.Unlock()

	for _, item := range expired {
		if p.cfg.OnExpire != nil {
			p.cfg.OnExpire(item.claim)
		}
		_ = p.destroySlotGuest(item.hostID, item.slotIdx, item.guest, true)
	}
}

func (p *Pool) topUpSparesSync(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return
		}
		hid, sidx, ok := p.reserveSpareSlotLocked()
		p.mu.Unlock()
		if !ok {
			return
		}
		if !p.runBootSpare(ctx, hid, sidx) {
			return
		}
	}
}
