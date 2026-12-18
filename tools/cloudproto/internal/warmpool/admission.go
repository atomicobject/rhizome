package warmpool

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type admitKind uint8

const (
	admitWait admitKind = iota
	admitRecheck
	admitClaimed
	admitBootClaim
	admitRejected
)

type admitOutcome struct {
	kind                  admitKind
	claim                 *Claim
	hostID                string
	slotIdx               int
	waitingOnBootingSpare bool
	err                   error
}

func (p *Pool) readyHostsLocked() []*host {
	var out []*host
	for _, h := range p.hosts {
		if h.state == HostStateReady {
			out = append(out, h)
		}
	}
	return out
}

func (p *Pool) launchingHostsLocked() []*host {
	var out []*host
	for _, h := range p.hosts {
		if h.state == HostStateLaunching {
			out = append(out, h)
		}
	}
	return out
}

func (p *Pool) drainingHostsLocked() []*host {
	var out []*host
	for _, h := range p.hosts {
		if h.state == HostStateDraining {
			out = append(out, h)
		}
	}
	return out
}

func (p *Pool) unresolvedLaunchTokensLocked() []string {
	var out []string
	for _, rec := range p.launches {
		if rec.Status == LaunchDispatched && rec.HostID == "" {
			out = append(out, rec.ClientToken)
		}
	}
	return out
}

func (p *Pool) capHostCountLocked() int {
	return len(p.hosts) + len(p.unresolvedLaunchTokensLocked())
}

func (p *Pool) activeLaunchingCountLocked() int {
	inFlightWithoutHost := 0
	for tok := range p.inFlightLaunches {
		if rec, ok := p.launches[tok]; ok && rec.HostID == "" {
			inFlightWithoutHost++
		}
	}
	return len(p.launchingHostsLocked()) + inFlightWithoutHost
}

func (p *Pool) atHostCapLocked() bool {
	if p.cfg.FixedHosts {
		return true
	}
	return p.capHostCountLocked() >= p.cfg.MaxHosts && p.activeLaunchingCountLocked() == 0
}

func (p *Pool) uncommittedEligibleSlotsLocked(exclude map[string]struct{}) int {
	total := 0
	for _, h := range p.hosts {
		if h.state != HostStateReady {
			continue
		}
		if _, skip := exclude[h.id]; skip {
			continue
		}
		total += h.countState(slotFree) + h.countState(slotReadySpare) + h.countState(slotBootingSpare)
	}
	return total
}

func (p *Pool) pickFullestReadyHostLocked(target slotState, exclude map[string]struct{}) (*host, *slot) {
	var bestHost *host
	var bestSlot *slot
	var bestActive, bestEff, bestNonFree int

	for _, h := range p.hosts {
		if h.state != HostStateReady {
			continue
		}
		if _, skip := exclude[h.id]; skip {
			continue
		}
		var chosen *slot
		for i := range h.slots {
			if h.slots[i].state == target {
				chosen = &h.slots[i]
				break
			}
		}
		if chosen == nil {
			continue
		}
		active := h.activeClaimCount()
		eff := max(1, h.effectiveSlots)
		nonFree := h.effectiveSlots - h.countState(slotFree)
		if bestHost == nil || fullerHost(active, eff, nonFree, h.createdSeq, bestActive, bestEff, bestNonFree, bestHost.createdSeq) {
			bestHost = h
			bestSlot = chosen
			bestActive = active
			bestEff = eff
			bestNonFree = nonFree
		}
	}
	return bestHost, bestSlot
}

func fullerHost(aActive, aEff, aNonFree, aSeq, bActive, bEff, bNonFree, bSeq int) bool {
	if lhs, rhs := aActive*bEff, bActive*aEff; lhs != rhs {
		return lhs > rhs
	}
	if aActive != bActive {
		return aActive > bActive
	}
	if aNonFree != bNonFree {
		return aNonFree > bNonFree
	}
	return aSeq < bSeq
}

func (p *Pool) tryAdmitLocked(vault, releaseID string, replacing bool, exclude map[string]struct{}, now time.Time, recheck bool) admitOutcome {
	totalUncommitted := p.uncommittedEligibleSlotsLocked(nil)
	eligibleUncommitted := p.uncommittedEligibleSlotsLocked(exclude)
	queuedReplacements := 0
	attachedNormalWaiters := 0
	alreadyAttached := 0
	for _, w := range p.waiters {
		if w.replacing {
			queuedReplacements++
		}
		if w.waitingOnBootingSpare {
			alreadyAttached++
			if !w.replacing {
				attachedNormalWaiters++
			}
		}
	}
	atCap := p.atHostCapLocked()

	if !replacing {
		effectiveForNormal := totalUncommitted - queuedReplacements - attachedNormalWaiters
		if atCap {
			if effectiveForNormal < 2 {
				return admitOutcome{kind: admitWait}
			}
		} else if effectiveForNormal < 1 {
			return admitOutcome{kind: admitWait}
		}
		if eligibleUncommitted < 1 {
			return admitOutcome{kind: admitWait}
		}
	} else if eligibleUncommitted < 1 {
		return admitOutcome{kind: admitWait}
	}

	if h, s := p.pickFullestReadyHostLocked(slotReadySpare, exclude); h != nil {
		if recheck {
			return admitOutcome{kind: admitRecheck}
		}
		claim := p.installClaimLocked(h, s, vault, releaseID, s.guest, s.guestSeq, replacing, now, true)
		return admitOutcome{kind: admitClaimed, claim: claim}
	}

	eligibleBootingSpares := 0
	for _, h := range p.hosts {
		if h.state != HostStateReady {
			continue
		}
		if _, skip := exclude[h.id]; skip {
			continue
		}
		eligibleBootingSpares += h.countState(slotBootingSpare)
	}
	if eligibleBootingSpares > alreadyAttached {
		return admitOutcome{kind: admitWait, waitingOnBootingSpare: true}
	}

	if h, s := p.pickFullestReadyHostLocked(slotFree, exclude); h != nil {
		if err := p.checkTeamPendingStartQuotaLocked(vault); err != nil {
			return admitOutcome{kind: admitRejected, err: err}
		}
		if recheck {
			return admitOutcome{kind: admitRecheck}
		}
		s.state = slotBootingClaim
		s.vault = vault
		s.replacing = replacing
		return admitOutcome{kind: admitBootClaim, hostID: h.id, slotIdx: s.index}
	}
	return admitOutcome{kind: admitWait}
}

func (p *Pool) installClaimLocked(h *host, s *slot, vault, releaseID string, guest hosted.Guest, guestSeq uint64, replacing bool, now time.Time, spareHit bool) *Claim {
	claimID := "claim-" + randomHex(8)
	claim := &Claim{
		pool:       p,
		id:         claimID,
		vault:      vault,
		team:       p.teamForVault(vault),
		releaseID:  normalizeReleaseID(releaseID),
		hostID:     h.id,
		slot:       s.index,
		guest:      guest,
		replacing:  replacing,
		acquiredAt: now,
		lastUsedAt: now,
	}
	s.state = slotClaimed
	s.guest = guest
	s.guestSeq = guestSeq
	s.claim = claim
	s.vault = vault
	s.replacing = replacing
	p.claims[claimID] = claim
	p.recordClaimStartedLocked(vault, releaseID, now)
	p.acquiresTotal++
	if spareHit {
		p.spareHits++
	} else {
		p.coldBoots++
	}
	if replacing {
		p.replacementsTotal++
	}
	return claim
}

func (p *Pool) spareDeficitLocked() int {
	if p.closed || (p.cfg.Floor == 0 && p.isIdleLocked()) {
		return 0
	}
	ready := p.readyHostsLocked()
	if len(ready) == 0 {
		return 0
	}
	current := 0
	for _, h := range ready {
		current += h.countState(slotReadySpare) + h.countState(slotBootingSpare)
	}
	return max(0, p.cfg.TargetSpares-current)
}

func (p *Pool) reserveSpareSlotLocked() (string, int, bool) {
	if p.spareDeficitLocked() <= 0 {
		return "", 0, false
	}
	h, s := p.pickFullestReadyHostLocked(slotFree, nil)
	if h == nil {
		return "", 0, false
	}
	s.state = slotBootingSpare
	return h.id, s.index, true
}

func (p *Pool) prepareLaunchLocked(now time.Time) (string, launchSnapshot, bool) {
	if !p.needsHostLaunchLocked() {
		return "", launchSnapshot{}, false
	}
	var unresolved []LaunchTokenRecord
	for _, rec := range p.launches {
		if rec.Status == LaunchDispatched && rec.HostID == "" && !p.inFlightLaunches[rec.ClientToken] {
			unresolved = append(unresolved, rec)
		}
	}
	var token string
	if len(unresolved) > 0 {
		slices.SortFunc(unresolved, func(a, b LaunchTokenRecord) int {
			if !a.CreatedAt.Equal(b.CreatedAt) {
				if a.CreatedAt.Before(b.CreatedAt) {
					return -1
				}
				return 1
			}
			if a.ClientToken < b.ClientToken {
				return -1
			}
			if a.ClientToken > b.ClientToken {
				return 1
			}
			return 0
		})
		token = unresolved[0].ClientToken
	} else {
		if p.capHostCountLocked() >= p.cfg.MaxHosts {
			return "", launchSnapshot{}, false
		}
		p.launchSeq++
		token = fmt.Sprintf("warm-h%03d-%s", p.launchSeq, randomHex(6))
		p.launches[token] = LaunchTokenRecord{
			ClientToken: token,
			CreatedAt:   now,
			Status:      LaunchDispatched,
		}
	}
	p.inFlightLaunches[token] = true
	p.hostLaunchesStarted++
	p.lastLaunchRefusal = nil
	return token, p.snapshotLaunchesLocked(), true
}

func (p *Pool) snapshotLaunchesLocked() launchSnapshot {
	cp := make(map[string]LaunchTokenRecord, len(p.launches))
	for k, v := range p.launches {
		cp[k] = v
	}
	p.snapshotVersion++
	return launchSnapshot{version: p.snapshotVersion, seq: p.launchSeq, records: cp}
}

func (p *Pool) planBackgroundWorkLocked(now time.Time) []bgTask {
	if p.closed || !p.cfg.Background {
		return nil
	}
	var tasks []bgTask
	if tok, snap, ok := p.prepareLaunchLocked(now); ok {
		tasks = append(tasks, bgTask{kind: bgLaunchHost, token: tok, snap: snap})
	}
	for {
		hid, sidx, ok := p.reserveSpareSlotLocked()
		if !ok {
			break
		}
		tasks = append(tasks, bgTask{kind: bgBootSpare, hostID: hid, slotIdx: sidx})
	}
	return tasks
}

func randomHex(nBytes int) string {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		panic(fmt.Sprintf("warmpool: crypto/rand read failed: %v", err))
	}
	return hex.EncodeToString(buf)
}
