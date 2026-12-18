package warmpool

import (
	"fmt"
	"strings"
)

// ErrTeamQuotaExceeded is returned when a team's active slots, memory, vCPUs,
// or concurrent pending starts would exceed its configured quota. It wraps
// ErrCapacity so callers checking errors.Is(err, hosted.ErrCapacity) continue
// to treat it as a capacity rejection.
var ErrTeamQuotaExceeded = fmt.Errorf("%w: team quota exceeded", ErrCapacity)

// TeamQuota bounds the compute resources a single team may reserve across the
// pool. Zero values leave the corresponding dimension unconstrained.
type TeamQuota struct {
	MaxActiveSlots   int
	MaxMemoryMiB     int
	MaxVCPUs         int
	MaxPendingStarts int
}

func (q TeamQuota) enabled() bool {
	return q.MaxActiveSlots > 0 || q.MaxMemoryMiB > 0 || q.MaxVCPUs > 0 || q.MaxPendingStarts > 0
}

func (q TeamQuota) validate(label string) error {
	if q.MaxActiveSlots < 0 {
		return fmt.Errorf("%w: %s max_active_slots must be >= 0, got %d", ErrInvalidConfig, label, q.MaxActiveSlots)
	}
	if q.MaxMemoryMiB < 0 {
		return fmt.Errorf("%w: %s max_memory_mib must be >= 0, got %d", ErrInvalidConfig, label, q.MaxMemoryMiB)
	}
	if q.MaxVCPUs < 0 {
		return fmt.Errorf("%w: %s max_vcpus must be >= 0, got %d", ErrInvalidConfig, label, q.MaxVCPUs)
	}
	if q.MaxPendingStarts < 0 {
		return fmt.Errorf("%w: %s max_pending_starts must be >= 0, got %d", ErrInvalidConfig, label, q.MaxPendingStarts)
	}
	return nil
}

// QuotaConfig configures optional per-team compute quotas. A zero-value
// QuotaConfig disables quota enforcement.
type QuotaConfig struct {
	TeamForVault     func(vault string) string
	DefaultTeamQuota TeamQuota
	TeamQuotas       map[string]TeamQuota
}

func validateAndCloneQuotaConfig(qc QuotaConfig) (QuotaConfig, error) {
	if err := qc.DefaultTeamQuota.validate("default_team_quota"); err != nil {
		return qc, err
	}
	if len(qc.TeamQuotas) > 0 {
		cloned := make(map[string]TeamQuota, len(qc.TeamQuotas))
		for team, quota := range qc.TeamQuotas {
			if err := quota.validate("team_quota[" + team + "]"); err != nil {
				return qc, err
			}
			cloned[team] = quota
		}
		qc.TeamQuotas = cloned
	}
	return qc, nil
}

// TeamUsage reports the compute resources currently attributed to a team,
// including active claims, in-flight cold boots, uncertain reserved slots,
// and slots whose guest teardown is in progress or failed.
type TeamUsage struct {
	Team            string
	ActiveSlots     int
	ClaimedSlots    int
	PendingStarts   int
	ReservedSlots   int
	DestroyingSlots int
	MemoryMiB       int
	VCPUs           int
}

func (p *Pool) teamForVault(vault string) string {
	if p.cfg.Quota.TeamForVault != nil {
		if team := strings.TrimSpace(p.cfg.Quota.TeamForVault(vault)); team != "" {
			return team
		}
	}
	if trimmed := strings.TrimSpace(vault); trimmed != "" {
		return trimmed
	}
	return "default"
}

func (p *Pool) quotaForTeam(team string) TeamQuota {
	if q, ok := p.cfg.Quota.TeamQuotas[team]; ok {
		return q
	}
	return p.cfg.Quota.DefaultTeamQuota
}

func (p *Pool) teamUsageLocked(team string) TeamUsage {
	usage := TeamUsage{Team: team}
	for _, h := range p.hosts {
		for i := range h.slots {
			s := &h.slots[i]
			if s.vault == "" || p.teamForVault(s.vault) != team {
				continue
			}
			switch s.state {
			case slotClaimed:
				usage.ClaimedSlots++
			case slotBootingClaim:
				usage.PendingStarts++
			case slotReserved:
				usage.ReservedSlots++
			case slotDestroying, slotDestroyFailed:
				usage.DestroyingSlots++
			}
		}
	}
	usage.ActiveSlots = usage.ClaimedSlots + usage.PendingStarts + usage.ReservedSlots + usage.DestroyingSlots
	memPerSlot := p.cfg.GuestSpec.MemMiB + p.cfg.GuestSpec.OverheadMiB
	usage.MemoryMiB = usage.ActiveSlots * memPerSlot
	usage.VCPUs = usage.ActiveSlots * p.cfg.GuestSpec.VCPUs
	return usage
}

// TeamUsage returns a snapshot of the compute resources currently held or
// reserved by the given team.
func (p *Pool) TeamUsage(team string) TeamUsage {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.teamUsageLocked(team)
}

func (p *Pool) vaultHasActiveClaimLocked(vault string) bool {
	for _, h := range p.hosts {
		for i := range h.slots {
			s := &h.slots[i]
			if s.state == slotClaimed && s.vault == vault {
				return true
			}
		}
	}
	return false
}

// checkTeamQuotaLocked enforces active slot, memory, vCPU, and (optionally)
// pending-start quotas before admitting a claim or launching capacity.
//
// Replacement claims (replacing == true) for a vault that already holds an
// active claim are allowed at most +1 slot of replacement headroom above
// MaxActiveSlots/MaxMemoryMiB/MaxVCPUs so handoff and recovery do not deadlock
// when a team is at 100% of its steady-state quota. MaxPendingStarts is always
// enforced strictly.
func (p *Pool) checkTeamQuotaLocked(vault string, replacing bool, checkPendingStart bool) error {
	team := p.teamForVault(vault)
	quota := p.quotaForTeam(team)
	if !quota.enabled() {
		return nil
	}

	usage := p.teamUsageLocked(team)
	extraSlots := 0
	if replacing && p.vaultHasActiveClaimLocked(vault) {
		extraSlots = 1
	}

	memPerSlot := p.cfg.GuestSpec.MemMiB + p.cfg.GuestSpec.OverheadMiB
	vcpusPerSlot := p.cfg.GuestSpec.VCPUs

	if quota.MaxActiveSlots > 0 && usage.ActiveSlots+1 > quota.MaxActiveSlots+extraSlots {
		p.quotaRejections++
		return fmt.Errorf("%w: team %q active slots %d/%d", ErrTeamQuotaExceeded, team, usage.ActiveSlots, quota.MaxActiveSlots)
	}
	if quota.MaxMemoryMiB > 0 && usage.MemoryMiB+memPerSlot > quota.MaxMemoryMiB+extraSlots*memPerSlot {
		p.quotaRejections++
		return fmt.Errorf("%w: team %q memory %d/%d MiB", ErrTeamQuotaExceeded, team, usage.MemoryMiB, quota.MaxMemoryMiB)
	}
	if quota.MaxVCPUs > 0 && usage.VCPUs+vcpusPerSlot > quota.MaxVCPUs+extraSlots*vcpusPerSlot {
		p.quotaRejections++
		return fmt.Errorf("%w: team %q vcpus %d/%d", ErrTeamQuotaExceeded, team, usage.VCPUs, quota.MaxVCPUs)
	}
	if checkPendingStart && quota.MaxPendingStarts > 0 && usage.PendingStarts+1 > quota.MaxPendingStarts {
		p.quotaRejections++
		return fmt.Errorf("%w: team %q pending starts %d/%d", ErrTeamQuotaExceeded, team, usage.PendingStarts, quota.MaxPendingStarts)
	}
	return nil
}

func (p *Pool) checkTeamPendingStartQuotaLocked(vault string) error {
	team := p.teamForVault(vault)
	quota := p.quotaForTeam(team)
	if quota.MaxPendingStarts <= 0 {
		return nil
	}
	usage := p.teamUsageLocked(team)
	if usage.PendingStarts+1 > quota.MaxPendingStarts {
		p.quotaRejections++
		return fmt.Errorf("%w: team %q pending starts %d/%d", ErrTeamQuotaExceeded, team, usage.PendingStarts, quota.MaxPendingStarts)
	}
	return nil
}
