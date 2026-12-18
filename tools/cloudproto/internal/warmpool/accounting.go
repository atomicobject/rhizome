package warmpool

import (
	"maps"
	"time"
)

// TeamCostRecord summarizes reserved compute time attributed to a single team.
type TeamCostRecord struct {
	MemMiBSeconds   float64
	VCPUSeconds     float64
	ActiveClaims    int
	CompletedClaims int
}

// CostReport attributes host compute capacity across teams and idle overhead
// as of a specific point in time.
type CostReport struct {
	AsOf                   time.Time
	ByTeam                 map[string]TeamCostRecord
	TotalHostMemMiBSeconds float64
	TotalHostVCPUSeconds   float64
	IdleMemMiBSeconds      float64
	IdleVCPUSeconds        float64
}

func (p *Pool) startHostCapacityLocked(h *host, now time.Time) {
	if h == nil || h.capacityActive {
		return
	}
	if h.state != HostStateReady && h.state != HostStateDraining {
		return
	}
	h.capacityActive = true
	h.capacitySince = now
}

func (p *Pool) stopHostCapacityLocked(h *host, now time.Time) {
	if h == nil || !h.capacityActive {
		return
	}
	elapsed := now.Sub(h.capacitySince).Seconds()
	if elapsed > 0 && h.effectiveSlots > 0 {
		memPerSlot := float64(p.cfg.GuestSpec.MemMiB + p.cfg.GuestSpec.OverheadMiB)
		vcpusPerSlot := float64(p.cfg.GuestSpec.VCPUs)
		p.completedHostMemMiBSeconds += float64(h.effectiveSlots) * memPerSlot * elapsed
		p.completedHostVCPUSeconds += float64(h.effectiveSlots) * vcpusPerSlot * elapsed
	}
	h.capacityActive = false
	h.capacitySince = time.Time{}
}

func (p *Pool) settleClaimCostLocked(c *Claim, now time.Time) {
	if c == nil || c.costSettled {
		return
	}
	c.costSettled = true
	elapsed := now.Sub(c.acquiredAt).Seconds()
	if elapsed < 0 {
		elapsed = 0
	}
	memPerSlot := float64(p.cfg.GuestSpec.MemMiB + p.cfg.GuestSpec.OverheadMiB)
	vcpusPerSlot := float64(p.cfg.GuestSpec.VCPUs)
	team := c.team
	if team == "" {
		team = p.teamForVault(c.vault)
	}
	rec := p.teamCosts[team]
	rec.MemMiBSeconds += memPerSlot * elapsed
	rec.VCPUSeconds += vcpusPerSlot * elapsed
	rec.CompletedClaims++
	p.teamCosts[team] = rec
}

// CostReport computes cumulative compute-second attribution across teams and
// idle host capacity as of now (or p.clock() when now is zero).
func (p *Pool) CostReport(now time.Time) CostReport {
	p.mu.Lock()
	defer p.mu.Unlock()

	if now.IsZero() {
		now = p.now()
	}

	memPerSlot := float64(p.cfg.GuestSpec.MemMiB + p.cfg.GuestSpec.OverheadMiB)
	vcpusPerSlot := float64(p.cfg.GuestSpec.VCPUs)

	byTeam := make(map[string]TeamCostRecord, len(p.teamCosts))
	maps.Copy(byTeam, p.teamCosts)

	for _, c := range p.claims {
		if c == nil || c.costSettled {
			continue
		}
		elapsed := now.Sub(c.acquiredAt).Seconds()
		if elapsed < 0 {
			elapsed = 0
		}
		team := c.team
		if team == "" {
			team = p.teamForVault(c.vault)
		}
		rec := byTeam[team]
		rec.MemMiBSeconds += memPerSlot * elapsed
		rec.VCPUSeconds += vcpusPerSlot * elapsed
		rec.ActiveClaims++
		byTeam[team] = rec
	}

	totalHostMem := p.completedHostMemMiBSeconds
	totalHostVCPU := p.completedHostVCPUSeconds
	for _, h := range p.hosts {
		if !h.capacityActive || h.effectiveSlots <= 0 {
			continue
		}
		elapsed := now.Sub(h.capacitySince).Seconds()
		if elapsed <= 0 {
			continue
		}
		totalHostMem += float64(h.effectiveSlots) * memPerSlot * elapsed
		totalHostVCPU += float64(h.effectiveSlots) * vcpusPerSlot * elapsed
	}

	var totalTeamMem, totalTeamVCPU float64
	for _, rec := range byTeam {
		totalTeamMem += rec.MemMiBSeconds
		totalTeamVCPU += rec.VCPUSeconds
	}

	idleMem := totalHostMem - totalTeamMem
	if idleMem < 0 {
		idleMem = 0
	}
	idleVCPU := totalHostVCPU - totalTeamVCPU
	if idleVCPU < 0 {
		idleVCPU = 0
	}

	return CostReport{
		AsOf:                   now,
		ByTeam:                 byTeam,
		TotalHostMemMiBSeconds: totalHostMem,
		TotalHostVCPUSeconds:   totalHostVCPU,
		IdleMemMiBSeconds:      idleMem,
		IdleVCPUSeconds:        idleVCPU,
	}
}
