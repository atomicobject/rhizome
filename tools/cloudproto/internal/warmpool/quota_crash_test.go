package warmpool

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func teamFromPrefix(vault string) string {
	if team, _, ok := strings.Cut(vault, "/"); ok {
		return team
	}
	return vault
}

func assertApproxEqual(t *testing.T, label string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6 {
		t.Fatalf("%s = %.6f, want %.6f", label, got, want)
	}
}

func TestTeamQuotaActiveSlotsAndReplacementIsolation(t *testing.T) {
	clk := newFakeClock(100)
	guests := newGuestTracker(false)
	provider := newFakeHostProvider(&HostCapacity{Slots: 4, MempoolMiB: 8192, VCPUs: 4}, false, "ready")

	cfg := DefaultConfig()
	cfg.Boot = guests.Boot
	cfg.Provider = provider
	cfg.Clock = clk.Now
	cfg.Background = false
	cfg.Floor = 1
	cfg.MaxHosts = 3
	cfg.SlotsPerHost = 4
	cfg.TargetSpares = 0
	cfg.ScaleOutThreshold = 1
	cfg.Quota = QuotaConfig{
		TeamForVault: teamFromPrefix,
		DefaultTeamQuota: TeamQuota{
			MaxActiveSlots: 4,
		},
		TeamQuotas: map[string]TeamQuota{
			"team-a": {MaxActiveSlots: 2},
		},
	}

	p, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() {
		if err := p.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		guests.assertClean(t)
	}()

	ctx := context.Background()
	if _, err := p.Maintain(ctx); err != nil {
		t.Fatalf("Maintain: %v", err)
	}

	// Team A fills its 2-slot quota.
	cA1, err := p.AcquireWithOptions(ctx, "team-a/v1", AcquireOptions{})
	if err != nil {
		t.Fatalf("Acquire team-a/v1: %v", err)
	}
	cA2, err := p.AcquireWithOptions(ctx, "team-a/v2", AcquireOptions{})
	if err != nil {
		t.Fatalf("Acquire team-a/v2: %v", err)
	}

	usageA := p.TeamUsage("team-a")
	memPerSlot := cfg.GuestSpec.MemMiB + cfg.GuestSpec.OverheadMiB
	if usageA.ActiveSlots != 2 || usageA.ClaimedSlots != 2 || usageA.MemoryMiB != 2*memPerSlot || usageA.VCPUs != 2 {
		t.Fatalf("unexpected TeamUsage(team-a): %+v", usageA)
	}

	launchesBefore := p.Stats().HostLaunchesStarted

	// Team A's 3rd normal acquire must fail immediately with ErrTeamQuotaExceeded
	// (wrapping ErrCapacity / hosted.ErrCapacity) and must NOT trigger host scale-out.
	if _, err := p.AcquireWithOptions(ctx, "team-a/v3", AcquireOptions{}); !errors.Is(err, ErrTeamQuotaExceeded) || !errors.Is(err, hosted.ErrCapacity) {
		t.Fatalf("expected ErrTeamQuotaExceeded (wrapping ErrCapacity), got %v", err)
	}
	stats := p.Stats()
	if stats.QuotaRejections != 1 {
		t.Fatalf("QuotaRejections = %d, want 1", stats.QuotaRejections)
	}
	if stats.HostLaunchesStarted != launchesBefore {
		t.Fatalf("quota-rejected acquire triggered host launch: before=%d after=%d", launchesBefore, stats.HostLaunchesStarted)
	}

	// Team B acquires unimpeded on the same pool.
	cB1, err := p.AcquireWithOptions(ctx, "team-b/v1", AcquireOptions{})
	if err != nil {
		t.Fatalf("Acquire team-b/v1: %v", err)
	}
	if uB := p.TeamUsage("team-b"); uB.ActiveSlots != 1 || uB.ClaimedSlots != 1 {
		t.Fatalf("unexpected TeamUsage(team-b): %+v", uB)
	}

	// A replacement claim for an existing Team A vault gets +1 replacement headroom
	// so handoff/recovery does not deadlock at 100% quota.
	cA1Repl, err := p.AcquireWithOptions(ctx, "team-a/v1", AcquireOptions{Replacing: true})
	if err != nil {
		t.Fatalf("replacement Acquire team-a/v1 failed: %v", err)
	}
	// A second overlapping replacement beyond MaxActiveSlots+1 is bounded and rejected.
	if _, err := p.AcquireWithOptions(ctx, "team-a/v2", AcquireOptions{Replacing: true}); !errors.Is(err, ErrTeamQuotaExceeded) {
		t.Fatalf("expected second overlapping replacement to fail quota, got %v", err)
	}

	// Complete handoff and release cA1; Team A returns to 2 active slots, then release cA2 -> 1 slot.
	if err := cA1.Release(); err != nil {
		t.Fatalf("Release cA1: %v", err)
	}
	if err := cA2.Release(); err != nil {
		t.Fatalf("Release cA2: %v", err)
	}
	cA3, err := p.AcquireWithOptions(ctx, "team-a/v3", AcquireOptions{})
	if err != nil {
		t.Fatalf("Acquire team-a/v3 after release: %v", err)
	}
	_ = cA1Repl.Release()
	_ = cA3.Release()
	_ = cB1.Release()
}

func TestTeamQuotaPendingStartsAndReservedSlots(t *testing.T) {
	clk := newFakeClock(200)
	guests := newGuestTracker(false)
	provider := newFakeHostProvider(&HostCapacity{Slots: 4, MempoolMiB: 8192, VCPUs: 4}, false, "ready")

	bootStarted := make(chan struct{})
	releaseBoot := make(chan struct{})
	var bootOnce sync.Once
	guests.setBootHook(func(_ context.Context, _ string, slot int) error {
		if slot == 0 {
			bootOnce.Do(func() {
				close(bootStarted)
				<-releaseBoot
			})
		}
		return nil
	})

	cfg := DefaultConfig()
	cfg.Boot = guests.Boot
	cfg.Provider = provider
	cfg.Clock = clk.Now
	cfg.Background = false
	cfg.Floor = 1
	cfg.MaxHosts = 2
	cfg.SlotsPerHost = 4
	cfg.TargetSpares = 0
	cfg.Quota = QuotaConfig{
		TeamForVault: teamFromPrefix,
		TeamQuotas: map[string]TeamQuota{
			"team-a": {
				MaxActiveSlots:   2,
				MaxPendingStarts: 1,
			},
		},
	}

	p, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() {
		if err := p.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		guests.assertClean(t)
	}()

	ctx := context.Background()
	if _, err := p.Maintain(ctx); err != nil {
		t.Fatalf("Maintain: %v", err)
	}

	// Start Team A's first cold boot and pause it in-flight.
	var (
		cA1  *Claim
		err1 error
		wg   sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		cA1, err1 = p.AcquireWithOptions(ctx, "team-a/v1", AcquireOptions{})
	}()

	<-bootStarted
	if u := p.TeamUsage("team-a"); u.PendingStarts != 1 || u.ActiveSlots != 1 {
		t.Fatalf("expected 1 pending start for team-a, got %+v", u)
	}

	// Second concurrent start for Team A must hit MaxPendingStarts immediately.
	if _, err := p.AcquireWithOptions(ctx, "team-a/v2", AcquireOptions{}); !errors.Is(err, ErrTeamQuotaExceeded) {
		t.Fatalf("expected ErrTeamQuotaExceeded on pending starts, got %v", err)
	}

	// Team B is unaffected by Team A's pending-start quota.
	cB1, err := p.AcquireWithOptions(ctx, "team-b/v1", AcquireOptions{})
	if err != nil {
		t.Fatalf("Team B acquire while Team A booting: %v", err)
	}

	close(releaseBoot)
	wg.Wait()
	if err1 != nil {
		t.Fatalf("Team A first acquire failed: %v", err1)
	}

	// Release Team A's claim, then fail a boot with ErrSlotReserved (uncertain slot).
	if err := cA1.Release(); err != nil {
		t.Fatalf("Release cA1: %v", err)
	}
	guests.setBootHook(func(_ context.Context, _ string, _ int) error {
		return ErrSlotReserved
	})
	if _, err := p.AcquireWithOptions(ctx, "team-a/v-uncertain", AcquireOptions{}); !errors.Is(err, ErrSlotReserved) {
		t.Fatalf("expected ErrSlotReserved, got %v", err)
	}
	u := p.TeamUsage("team-a")
	if u.ReservedSlots != 1 || u.ActiveSlots != 1 {
		t.Fatalf("expected uncertain reserved slot attributed to team-a, got %+v", u)
	}

	// Now allow boots again: Team A has 1 reserved slot and MaxActiveSlots=2,
	// so only 1 additional slot may be claimed.
	guests.setBootHook(nil)
	cA2, err := p.AcquireWithOptions(ctx, "team-a/v2", AcquireOptions{})
	if err != nil {
		t.Fatalf("Team A second slot (with 1 reserved): %v", err)
	}
	if _, err := p.AcquireWithOptions(ctx, "team-a/v3", AcquireOptions{}); !errors.Is(err, ErrTeamQuotaExceeded) {
		t.Fatalf("expected reserved slot to count against MaxActiveSlots=2, got %v", err)
	}
	_ = cA2.Release()
	_ = cB1.Release()
}

func TestTeamQuotaMemoryVCPUAndValidation(t *testing.T) {
	guests := newGuestTracker(false)

	// Negative quota / crash settings must fail validation.
	badQuota := DefaultConfig()
	badQuota.Boot = guests.Boot
	badQuota.Quota.DefaultTeamQuota.MaxMemoryMiB = -1
	if _, err := New(badQuota); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for negative memory quota, got %v", err)
	}
	badCrash := DefaultConfig()
	badCrash.Boot = guests.Boot
	badCrash.Crash = CrashPolicy{InitialBackoff: 30 * time.Second, MaxBackoff: 10 * time.Second}
	if _, err := New(badCrash); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig when InitialBackoff > MaxBackoff, got %v", err)
	}

	// Enforce MaxMemoryMiB and MaxVCPUs without setting MaxActiveSlots.
	cfg := DefaultConfig()
	cfg.Boot = guests.Boot
	cfg.Background = false
	cfg.Floor = 1
	cfg.MaxHosts = 1
	cfg.SlotsPerHost = 4
	cfg.TargetSpares = 0
	cfg.GuestSpec = GuestSpec{MemMiB: 1000, OverheadMiB: 24, VCPUs: 2}
	cfg.HostCapacity = &HostCapacity{Slots: 4, MempoolMiB: 8192, VCPUs: 8}
	cfg.Quota = QuotaConfig{
		TeamForVault: teamFromPrefix,
		TeamQuotas: map[string]TeamQuota{
			"mem-team":  {MaxMemoryMiB: 2048}, // fits 2 * 1024 MiB
			"vcpu-team": {MaxVCPUs: 2},        // fits 1 * 2 vCPUs
		},
	}

	p, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() {
		_ = p.Close()
		guests.assertClean(t)
	}()

	ctx := context.Background()
	if _, err := p.Maintain(ctx); err != nil {
		t.Fatalf("Maintain: %v", err)
	}

	m1, err := p.AcquireWithOptions(ctx, "mem-team/a", AcquireOptions{})
	if err != nil {
		t.Fatalf("mem-team/a: %v", err)
	}
	m2, err := p.AcquireWithOptions(ctx, "mem-team/b", AcquireOptions{})
	if err != nil {
		t.Fatalf("mem-team/b: %v", err)
	}
	if _, err := p.AcquireWithOptions(ctx, "mem-team/c", AcquireOptions{}); !errors.Is(err, ErrTeamQuotaExceeded) {
		t.Fatalf("expected memory quota rejection, got %v", err)
	}

	v1, err := p.AcquireWithOptions(ctx, "vcpu-team/a", AcquireOptions{})
	if err != nil {
		t.Fatalf("vcpu-team/a: %v", err)
	}
	if _, err := p.AcquireWithOptions(ctx, "vcpu-team/b", AcquireOptions{}); !errors.Is(err, ErrTeamQuotaExceeded) {
		t.Fatalf("expected vCPU quota rejection, got %v", err)
	}
	_ = m1.Release()
	_ = m2.Release()
	_ = v1.Release()
}

func TestTeamQuotaCountsDestroyingSlotUntilCloseCompletes(t *testing.T) {
	clk := newFakeClock(300)
	guests := newGuestTracker(false)
	provider := newFakeHostProvider(&HostCapacity{Slots: 4, MempoolMiB: 8192, VCPUs: 4}, false, "ready")

	cfg := DefaultConfig()
	cfg.Boot = guests.Boot
	cfg.Provider = provider
	cfg.Clock = clk.Now
	cfg.Background = false
	cfg.Floor = 1
	cfg.MaxHosts = 1
	cfg.SlotsPerHost = 4
	cfg.TargetSpares = 0
	cfg.Quota = QuotaConfig{
		TeamForVault: teamFromPrefix,
		TeamQuotas: map[string]TeamQuota{
			"team-a": {MaxActiveSlots: 1},
		},
	}

	p, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() {
		if err := p.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		guests.assertClean(t)
	}()

	ctx := context.Background()
	if _, err := p.Maintain(ctx); err != nil {
		t.Fatalf("Maintain: %v", err)
	}

	cA1, err := p.AcquireWithOptions(ctx, "team-a/v1", AcquireOptions{})
	if err != nil {
		t.Fatalf("Acquire team-a/v1: %v", err)
	}
	targetGuestID, _ := cA1.Guest().Recipient()

	closeStarted := make(chan struct{})
	unblockClose := make(chan struct{})
	var closeOnce sync.Once
	guests.setDestroyHook(func(guestID string) error {
		if guestID == targetGuestID {
			closeOnce.Do(func() {
				close(closeStarted)
				<-unblockClose
			})
		}
		return nil
	})

	var (
		releaseErr error
		wg         sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		releaseErr = cA1.Release()
	}()

	<-closeStarted

	memPerSlot := cfg.GuestSpec.MemMiB + cfg.GuestSpec.OverheadMiB
	u := p.TeamUsage("team-a")
	if u.DestroyingSlots != 1 || u.ClaimedSlots != 0 || u.ActiveSlots != 1 || u.MemoryMiB != memPerSlot || u.VCPUs != cfg.GuestSpec.VCPUs {
		t.Fatalf("expected destroying slot counted in TeamUsage(team-a), got %+v", u)
	}

	if _, err := p.AcquireWithOptions(ctx, "team-a/v2", AcquireOptions{}); !errors.Is(err, ErrTeamQuotaExceeded) {
		t.Fatalf("expected ErrTeamQuotaExceeded while team-a slot is destroying, got %v", err)
	}
	if _, err := p.AcquireWithOptions(ctx, "team-a/v1", AcquireOptions{Replacing: true}); !errors.Is(err, ErrTeamQuotaExceeded) {
		t.Fatalf("expected destroying slot not to grant replacement headroom, got %v", err)
	}

	cB1, err := p.AcquireWithOptions(ctx, "team-b/v1", AcquireOptions{})
	if err != nil {
		t.Fatalf("Team B acquire while Team A is destroying: %v", err)
	}

	close(unblockClose)
	wg.Wait()
	if releaseErr != nil {
		t.Fatalf("Release cA1: %v", releaseErr)
	}

	u = p.TeamUsage("team-a")
	if u.DestroyingSlots != 0 || u.ActiveSlots != 0 || u.MemoryMiB != 0 || u.VCPUs != 0 {
		t.Fatalf("expected zero usage for team-a after Close completes, got %+v", u)
	}

	cA2, err := p.AcquireWithOptions(ctx, "team-a/v2", AcquireOptions{})
	if err != nil {
		t.Fatalf("Acquire team-a/v2 after Close completed: %v", err)
	}
	if err := cA2.Release(); err != nil {
		t.Fatalf("Release cA2: %v", err)
	}
	if err := cB1.Release(); err != nil {
		t.Fatalf("Release cB1: %v", err)
	}
}

func TestTeamQuotaCountsDestroyFailedSlotUntilReclaimed(t *testing.T) {
	clk := newFakeClock(400)
	guests := newGuestTracker(false)
	provider := newFakeHostProvider(&HostCapacity{Slots: 4, MempoolMiB: 8192, VCPUs: 4}, false, "ready")

	cfg := DefaultConfig()
	cfg.Boot = guests.Boot
	cfg.Provider = provider
	cfg.Clock = clk.Now
	cfg.Background = false
	cfg.Floor = 1
	cfg.MaxHosts = 1
	cfg.SlotsPerHost = 4
	cfg.TargetSpares = 0
	cfg.Quota = QuotaConfig{
		TeamForVault: teamFromPrefix,
		TeamQuotas: map[string]TeamQuota{
			"team-a": {MaxActiveSlots: 1},
		},
	}

	p, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() {
		if err := p.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		guests.assertClean(t)
	}()

	ctx := context.Background()
	if _, err := p.Maintain(ctx); err != nil {
		t.Fatalf("Maintain: %v", err)
	}

	cA1, err := p.AcquireWithOptions(ctx, "team-a/v1", AcquireOptions{})
	if err != nil {
		t.Fatalf("Acquire team-a/v1: %v", err)
	}

	destroyErr := errors.New("guest stop timeout")
	guests.setDestroyHook(func(_ string) error {
		return destroyErr
	})

	if err := cA1.Release(); !errors.Is(err, destroyErr) {
		t.Fatalf("expected destroyErr from Release, got %v", err)
	}
	if st := p.Stats(); st.DestroyFailedSlots != 1 {
		t.Fatalf("DestroyFailedSlots = %d, want 1", st.DestroyFailedSlots)
	}

	memPerSlot := cfg.GuestSpec.MemMiB + cfg.GuestSpec.OverheadMiB
	u := p.TeamUsage("team-a")
	if u.DestroyingSlots != 1 || u.ClaimedSlots != 0 || u.ActiveSlots != 1 || u.MemoryMiB != memPerSlot || u.VCPUs != cfg.GuestSpec.VCPUs {
		t.Fatalf("expected destroy-failed slot counted in TeamUsage(team-a), got %+v", u)
	}

	if _, err := p.AcquireWithOptions(ctx, "team-a/v2", AcquireOptions{}); !errors.Is(err, ErrTeamQuotaExceeded) {
		t.Fatalf("expected ErrTeamQuotaExceeded while team-a slot is destroy-failed, got %v", err)
	}
	if _, err := p.AcquireWithOptions(ctx, "team-a/v1", AcquireOptions{Replacing: true}); !errors.Is(err, ErrTeamQuotaExceeded) {
		t.Fatalf("expected destroy-failed slot not to grant replacement headroom, got %v", err)
	}

	cB1, err := p.AcquireWithOptions(ctx, "team-b/v1", AcquireOptions{})
	if err != nil {
		t.Fatalf("Team B acquire while Team A has destroy-failed slot: %v", err)
	}

	// Allow guest Close to succeed and reclaim via Maintain.
	guests.setDestroyHook(nil)
	if _, err := p.Maintain(ctx); err != nil {
		t.Fatalf("Maintain retryFailedDestroys: %v", err)
	}
	if st := p.Stats(); st.DestroyFailedSlots != 0 {
		t.Fatalf("DestroyFailedSlots after Maintain = %d, want 0", st.DestroyFailedSlots)
	}

	u = p.TeamUsage("team-a")
	if u.DestroyingSlots != 0 || u.ActiveSlots != 0 || u.MemoryMiB != 0 || u.VCPUs != 0 {
		t.Fatalf("expected zero usage for team-a after reclaim, got %+v", u)
	}

	cA2, err := p.AcquireWithOptions(ctx, "team-a/v2", AcquireOptions{})
	if err != nil {
		t.Fatalf("Acquire team-a/v2 after reclaim: %v", err)
	}
	if err := cA2.Release(); err != nil {
		t.Fatalf("Release cA2: %v", err)
	}
	if err := cB1.Release(); err != nil {
		t.Fatalf("Release cB1: %v", err)
	}
}

func TestCrashLoopBackoffAndAutoPauseIsolation(t *testing.T) {
	clk := newFakeClock(1000)
	guests := newGuestTracker(false)
	provider := newFakeHostProvider(&HostCapacity{Slots: 2, MempoolMiB: 4096, VCPUs: 2}, false, "ready")

	failBoots := true
	bootErr := errors.New("guest init panic")
	guests.setBootHook(func(_ context.Context, _ string, _ int) error {
		if failBoots {
			return bootErr
		}
		return nil
	})

	cfg := DefaultConfig()
	cfg.Boot = guests.Boot
	cfg.Provider = provider
	cfg.Clock = clk.Now
	cfg.Background = false
	cfg.Floor = 1
	cfg.MaxHosts = 3
	cfg.SlotsPerHost = 2
	cfg.TargetSpares = 0
	cfg.ScaleOutThreshold = 1
	cfg.Crash = CrashPolicy{
		MaxConsecutiveFailures: 3,
		InitialBackoff:         10 * time.Second,
		MaxBackoff:             25 * time.Second,
		ResetAfter:             60 * time.Second,
	}

	p, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() {
		if err := p.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		guests.assertClean(t)
	}()

	ctx := context.Background()
	if _, err := p.Maintain(ctx); err != nil {
		t.Fatalf("Maintain: %v", err)
	}
	launchesBefore := p.Stats().HostLaunchesStarted

	// Failure #1 for Particle A release "rel-1": backoff 10s.
	if _, err := p.AcquireWithOptions(ctx, "particle-a", AcquireOptions{ReleaseID: "rel-1"}); !errors.Is(err, bootErr) {
		t.Fatalf("expected bootErr on failure 1, got %v", err)
	}
	if st := p.ReleaseCrashState("particle-a", "rel-1"); st.ConsecutiveFailures != 1 || st.Paused {
		t.Fatalf("unexpected state after failure 1: %+v", st)
	}

	// Retry during backoff window must be rejected immediately with RetryAfter=5s,
	// zero extra boots, and zero host launches.
	clk.Advance(5 * time.Second)
	bootsBefore := guests.bootCount()
	_, err = p.AcquireWithOptions(ctx, "particle-a", AcquireOptions{ReleaseID: "rel-1"})
	var backoffErr *CrashBackoffError
	if !errors.Is(err, ErrCrashBackoff) || !errors.Is(err, ErrCapacity) || !errors.As(err, &backoffErr) {
		t.Fatalf("expected CrashBackoffError, got %v", err)
	}
	if backoffErr.RetryAfter != 5*time.Second || backoffErr.Failures != 1 {
		t.Fatalf("unexpected backoff details: %+v", backoffErr)
	}
	if guests.bootCount() != bootsBefore || p.Stats().HostLaunchesStarted != launchesBefore {
		t.Fatalf("backed-off release caused boot or host launch")
	}

	// Particle B acquires immediately while Particle A is backed off.
	failBoots = false
	cB, err := p.AcquireWithOptions(ctx, "particle-b", AcquireOptions{ReleaseID: "rel-1"})
	if err != nil {
		t.Fatalf("Particle B acquire blocked by Particle A crash loop: %v", err)
	}

	// Failure #2 for Particle A after backoff expires -> 20s exponential backoff.
	failBoots = true
	clk.Advance(5 * time.Second) // now at +10s
	if _, err := p.AcquireWithOptions(ctx, "particle-a", AcquireOptions{ReleaseID: "rel-1"}); !errors.Is(err, bootErr) {
		t.Fatalf("expected bootErr on failure 2, got %v", err)
	}
	clk.Advance(15 * time.Second) // 5s left in 20s backoff
	_, err = p.AcquireWithOptions(ctx, "particle-a", AcquireOptions{ReleaseID: "rel-1"})
	if !errors.Is(err, ErrCrashBackoff) || !errors.As(err, &backoffErr) || backoffErr.RetryAfter != 5*time.Second {
		t.Fatalf("expected 5s remaining in 20s backoff, got err=%v", err)
	}

	// Failure #3 hits MaxConsecutiveFailures=3 -> release is automatically paused.
	clk.Advance(5 * time.Second)
	if _, err := p.AcquireWithOptions(ctx, "particle-a", AcquireOptions{ReleaseID: "rel-1"}); !errors.Is(err, bootErr) {
		t.Fatalf("expected bootErr on failure 3, got %v", err)
	}
	if st := p.ReleaseCrashState("particle-a", "rel-1"); !st.Paused || st.ConsecutiveFailures != 3 {
		t.Fatalf("expected paused state after 3 failures, got %+v", st)
	}

	// Even far in the future, paused release fails immediately without host scale-out.
	clk.Advance(time.Hour)
	failBoots = false
	if _, err := p.AcquireWithOptions(ctx, "particle-a", AcquireOptions{ReleaseID: "rel-1"}); !errors.Is(err, ErrReleasePaused) || !errors.Is(err, ErrCapacity) {
		t.Fatalf("expected ErrReleasePaused, got %v", err)
	}
	stats := p.Stats()
	if stats.CrashBackoffRejections != 2 || stats.PausedReleaseRejections != 1 {
		t.Fatalf("unexpected crash rejection stats: backoff=%d paused=%d", stats.CrashBackoffRejections, stats.PausedReleaseRejections)
	}
	if stats.HostLaunchesStarted != launchesBefore {
		t.Fatalf("crash-looping release triggered EC2 scale-out: before=%d after=%d", launchesBefore, stats.HostLaunchesStarted)
	}

	// Deploying a new release ID starts with a clean failure counter and succeeds.
	cA2, err := p.AcquireWithOptions(ctx, "particle-a", AcquireOptions{ReleaseID: "rel-2"})
	if err != nil {
		t.Fatalf("new release rel-2 should acquire cleanly: %v", err)
	}
	if err := cA2.Release(); err != nil {
		t.Fatalf("Release cA2: %v", err)
	}

	// Explicitly resuming rel-1 also restores admission.
	p.ResumeRelease("particle-a", "rel-1")
	cA1, err := p.AcquireWithOptions(ctx, "particle-a", AcquireOptions{ReleaseID: "rel-1"})
	if err != nil {
		t.Fatalf("resumed release rel-1 should acquire cleanly: %v", err)
	}
	_ = cA1.Release()
	_ = cB.Release()
}

func TestCrashLoopRuntimeRecordCrashAndHealthyReset(t *testing.T) {
	clk := newFakeClock(500)
	guests := newGuestTracker(false)

	cfg := DefaultConfig()
	cfg.Boot = guests.Boot
	cfg.Clock = clk.Now
	cfg.Background = false
	cfg.Floor = 1
	cfg.MaxHosts = 1
	cfg.SlotsPerHost = 2
	cfg.TargetSpares = 0
	cfg.Crash = CrashPolicy{
		MaxConsecutiveFailures: 3,
		InitialBackoff:         10 * time.Second,
		MaxBackoff:             60 * time.Second,
		ResetAfter:             60 * time.Second,
	}

	p, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() {
		_ = p.Close()
		guests.assertClean(t)
	}()

	ctx := context.Background()
	if _, err := p.Maintain(ctx); err != nil {
		t.Fatalf("Maintain: %v", err)
	}

	// Acquire succeeds, then crashes after 10s (< ResetAfter=60s).
	c1, err := p.AcquireWithOptions(ctx, "particle-a", AcquireOptions{ReleaseID: "r1"})
	if err != nil {
		t.Fatalf("Acquire 1: %v", err)
	}
	clk.Advance(10 * time.Second)
	_ = c1.Release()
	st := p.RecordCrash("particle-a", "r1")
	if st.ConsecutiveFailures != 1 || st.Paused {
		t.Fatalf("expected failure 1, got %+v", st)
	}

	// Backoff 10s passes, acquire succeeds, crashes again after 10s -> failure 2 (NOT reset).
	clk.Advance(10 * time.Second)
	c2, err := p.AcquireWithOptions(ctx, "particle-a", AcquireOptions{ReleaseID: "r1"})
	if err != nil {
		t.Fatalf("Acquire 2: %v", err)
	}
	clk.Advance(10 * time.Second)
	_ = c2.Release()
	st = p.RecordCrash("particle-a", "r1")
	if st.ConsecutiveFailures != 2 || st.Paused {
		t.Fatalf("expected failure 2 without premature reset, got %+v", st)
	}

	// Backoff 20s passes, acquire succeeds and runs healthy for 65s (>= ResetAfter=60s).
	clk.Advance(20 * time.Second)
	c3, err := p.AcquireWithOptions(ctx, "particle-a", AcquireOptions{ReleaseID: "r1"})
	if err != nil {
		t.Fatalf("Acquire 3: %v", err)
	}
	clk.Advance(65 * time.Second)
	_ = c3.Release()
	// A crash now starts fresh at failure 1 (not 3 / paused).
	st = p.RecordCrash("particle-a", "r1")
	if st.ConsecutiveFailures != 1 || st.Paused {
		t.Fatalf("expected failure counter reset after ResetAfter healthy run, got %+v", st)
	}

	// Explicit RecordHealthy clears consecutive failures and backoff immediately.
	p.RecordHealthy("particle-a", "r1")
	if st := p.ReleaseCrashState("particle-a", "r1"); st.ConsecutiveFailures != 0 || !st.BackoffUntil.IsZero() {
		t.Fatalf("expected RecordHealthy to reset failures and backoff, got %+v", st)
	}
}

func TestCrashLoopZeroResetAfterEscalatesAndResetsOnRecordHealthy(t *testing.T) {
	clk := newFakeClock(600)
	guests := newGuestTracker(false)

	cfg := DefaultConfig()
	cfg.Boot = guests.Boot
	cfg.Clock = clk.Now
	cfg.Background = false
	cfg.Floor = 1
	cfg.MaxHosts = 1
	cfg.SlotsPerHost = 2
	cfg.TargetSpares = 0
	cfg.Crash = CrashPolicy{
		MaxConsecutiveFailures: 3,
		InitialBackoff:         10 * time.Second,
		MaxBackoff:             60 * time.Second,
		ResetAfter:             0,
	}

	p, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() {
		_ = p.Close()
		guests.assertClean(t)
	}()

	ctx := context.Background()
	if _, err := p.Maintain(ctx); err != nil {
		t.Fatalf("Maintain: %v", err)
	}

	// Failure 1 after claim start -> 10s backoff.
	c1, err := p.AcquireWithOptions(ctx, "particle-z", AcquireOptions{ReleaseID: "r0"})
	if err != nil {
		t.Fatalf("Acquire 1: %v", err)
	}
	_ = c1.Release()
	st := p.RecordCrash("particle-z", "r0")
	if st.ConsecutiveFailures != 1 || st.Paused {
		t.Fatalf("expected failure 1, got %+v", st)
	}

	// Backoff 10s expires, claim starts again, then crashes -> MUST escalate to
	// failure 2 with 20s backoff (ResetAfter == 0 must not reset on claim start).
	clk.Advance(10 * time.Second)
	c2, err := p.AcquireWithOptions(ctx, "particle-z", AcquireOptions{ReleaseID: "r0"})
	if err != nil {
		t.Fatalf("Acquire 2: %v", err)
	}
	if stMid := p.ReleaseCrashState("particle-z", "r0"); stMid.ConsecutiveFailures != 1 || !stMid.BackoffUntil.IsZero() {
		t.Fatalf("expected claim start with ResetAfter=0 to keep failures=1 and clear BackoffUntil, got %+v", stMid)
	}
	_ = c2.Release()
	st = p.RecordCrash("particle-z", "r0")
	if st.ConsecutiveFailures != 2 || st.Paused {
		t.Fatalf("expected failure 2, got %+v", st)
	}

	// Verify 20s backoff is active (at +15s, 5s remain).
	clk.Advance(15 * time.Second)
	var backoffErr *CrashBackoffError
	if _, err := p.AcquireWithOptions(ctx, "particle-z", AcquireOptions{ReleaseID: "r0"}); !errors.Is(err, ErrCrashBackoff) || !errors.As(err, &backoffErr) || backoffErr.RetryAfter != 5*time.Second || backoffErr.Failures != 2 {
		t.Fatalf("expected 5s remaining in 20s backoff for failure 2, got err=%v", err)
	}

	// Explicit RecordHealthy resets ConsecutiveFailures and BackoffUntil.
	p.RecordHealthy("particle-z", "r0")
	if stH := p.ReleaseCrashState("particle-z", "r0"); stH.ConsecutiveFailures != 0 || !stH.BackoffUntil.IsZero() {
		t.Fatalf("expected RecordHealthy to reset failures and backoff, got %+v", stH)
	}

	// Three consecutive acquire -> RecordCrash cycles now hit auto-pause.
	backoffs := []time.Duration{10 * time.Second, 20 * time.Second, 0}
	for i := 1; i <= 3; i++ {
		c, err := p.AcquireWithOptions(ctx, "particle-z", AcquireOptions{ReleaseID: "r0"})
		if err != nil {
			t.Fatalf("Acquire cycle %d: %v", i, err)
		}
		_ = c.Release()
		st = p.RecordCrash("particle-z", "r0")
		if st.ConsecutiveFailures != i {
			t.Fatalf("cycle %d: ConsecutiveFailures = %d, want %d", i, st.ConsecutiveFailures, i)
		}
		if backoffs[i-1] > 0 {
			clk.Advance(backoffs[i-1])
		}
	}
	if !st.Paused {
		t.Fatalf("expected auto-pause on 3rd failure with ResetAfter=0, got %+v", st)
	}
	if _, err := p.AcquireWithOptions(ctx, "particle-z", AcquireOptions{ReleaseID: "r0"}); !errors.Is(err, ErrReleasePaused) {
		t.Fatalf("expected ErrReleasePaused after auto-pause, got %v", err)
	}
}

func TestCostAccountingTeamsAndIdleCapacity(t *testing.T) {
	clk := newFakeClock(0)
	guests := newGuestTracker(false)
	provider := newFakeHostProvider(&HostCapacity{Slots: 4, MempoolMiB: 8192, VCPUs: 8}, false, "ready")

	cfg := DefaultConfig()
	cfg.Boot = guests.Boot
	cfg.Provider = provider
	cfg.Clock = clk.Now
	cfg.Background = false
	cfg.Floor = 1
	cfg.MaxHosts = 2
	cfg.SlotsPerHost = 4
	cfg.TargetSpares = 0
	cfg.GuestSpec = GuestSpec{MemMiB: 1024, OverheadMiB: 18, VCPUs: 2}
	cfg.Quota = QuotaConfig{
		TeamForVault: teamFromPrefix,
	}

	p, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() {
		guests.assertClean(t)
	}()

	ctx := context.Background()
	// Host 1 (4 slots, 1042 MiB and 2 vCPUs per slot) becomes ready at t=0.
	if _, err := p.Maintain(ctx); err != nil {
		t.Fatalf("Maintain: %v", err)
	}

	// t=0: Team A acquires 1 claim.
	cA1, err := p.AcquireWithOptions(ctx, "team-a/v1", AcquireOptions{})
	if err != nil {
		t.Fatalf("Acquire team-a/v1: %v", err)
	}

	// t=30s: Team B acquires 2 claims.
	clk.Advance(30 * time.Second)
	cB1, err := p.AcquireWithOptions(ctx, "team-b/v1", AcquireOptions{})
	if err != nil {
		t.Fatalf("Acquire team-b/v1: %v", err)
	}
	cB2, err := p.AcquireWithOptions(ctx, "team-b/v2", AcquireOptions{})
	if err != nil {
		t.Fatalf("Acquire team-b/v2: %v", err)
	}

	// t=60s: Team A releases its claim (ran for 60s).
	clk.Advance(30 * time.Second)
	if err := cA1.Release(); err != nil {
		t.Fatalf("Release cA1: %v", err)
	}

	// t=90s: Team B claims are still active (each ran for 60s).
	clk.Advance(30 * time.Second)
	report := p.CostReport(clk.Now())

	const memPerSlot = 1042.0
	const vcpusPerSlot = 2.0

	wantHostMem := 4.0 * memPerSlot * 90.0
	wantHostVCPU := 4.0 * vcpusPerSlot * 90.0
	wantTeamAMem := 1.0 * memPerSlot * 60.0
	wantTeamAVCPU := 1.0 * vcpusPerSlot * 60.0
	wantTeamBMem := 2.0 * memPerSlot * 60.0
	wantTeamBVCPU := 2.0 * vcpusPerSlot * 60.0
	wantIdleMem := wantHostMem - wantTeamAMem - wantTeamBMem
	wantIdleVCPU := wantHostVCPU - wantTeamAVCPU - wantTeamBVCPU

	assertApproxEqual(t, "TotalHostMemMiBSeconds", report.TotalHostMemMiBSeconds, wantHostMem)
	assertApproxEqual(t, "TotalHostVCPUSeconds", report.TotalHostVCPUSeconds, wantHostVCPU)
	assertApproxEqual(t, "IdleMemMiBSeconds", report.IdleMemMiBSeconds, wantIdleMem)
	assertApproxEqual(t, "IdleVCPUSeconds", report.IdleVCPUSeconds, wantIdleVCPU)

	recA := report.ByTeam["team-a"]
	if recA.ActiveClaims != 0 || recA.CompletedClaims != 1 {
		t.Fatalf("unexpected team-a claim counts: %+v", recA)
	}
	assertApproxEqual(t, "team-a MemMiBSeconds", recA.MemMiBSeconds, wantTeamAMem)
	assertApproxEqual(t, "team-a VCPUSeconds", recA.VCPUSeconds, wantTeamAVCPU)

	recB := report.ByTeam["team-b"]
	if recB.ActiveClaims != 2 || recB.CompletedClaims != 0 {
		t.Fatalf("unexpected team-b claim counts: %+v", recB)
	}
	assertApproxEqual(t, "team-b MemMiBSeconds", recB.MemMiBSeconds, wantTeamBMem)
	assertApproxEqual(t, "team-b VCPUSeconds", recB.VCPUSeconds, wantTeamBVCPU)

	// Close pool with TerminateHosts at t=90s; advancing clock to t=150s must NOT
	// accrue additional host or team usage once claims and host are terminated.
	if err := p.CloseWithOptions(ctx, CloseOptions{DestroyActive: true, TerminateHosts: true}); err != nil {
		t.Fatalf("CloseWithOptions: %v", err)
	}
	_ = cB1.Release() // idempotent after close, must not double-count
	_ = cB2.Release()

	clk.Advance(60 * time.Second)
	finalReport := p.CostReport(clk.Now())
	assertApproxEqual(t, "post-close TotalHostMemMiBSeconds", finalReport.TotalHostMemMiBSeconds, wantHostMem)
	assertApproxEqual(t, "post-close team-b MemMiBSeconds", finalReport.ByTeam["team-b"].MemMiBSeconds, wantTeamBMem)
	if finalReport.ByTeam["team-b"].ActiveClaims != 0 || finalReport.ByTeam["team-b"].CompletedClaims != 2 {
		t.Fatalf("expected team-b claims settled on close, got %+v", finalReport.ByTeam["team-b"])
	}
}

func TestCostReportKeepsAccruingWhenHostTerminationFails(t *testing.T) {
	clk := newFakeClock(0)
	guests := newGuestTracker(false)
	provider := newFakeHostProvider(&HostCapacity{Slots: 2, MempoolMiB: 4096, VCPUs: 4}, false, "ready")

	cfg := DefaultConfig()
	cfg.Boot = guests.Boot
	cfg.Provider = provider
	cfg.Clock = clk.Now
	cfg.Background = false
	cfg.Floor = 1
	cfg.MaxHosts = 2
	cfg.SlotsPerHost = 2
	cfg.TargetSpares = 0
	cfg.SurplusWindow = 10 * time.Second
	cfg.GuestSpec = GuestSpec{MemMiB: 1024, OverheadMiB: 18, VCPUs: 2}

	p, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() {
		_ = p.Close()
		guests.assertClean(t)
	}()

	ctx := context.Background()
	// Boot initial floor host at t=0.
	if _, err := p.Maintain(ctx); err != nil {
		t.Fatalf("Maintain initial: %v", err)
	}
	// Scale out to 2 hosts at t=0 by claiming 3 slots (2 on host-1, 1 on host-2).
	c1, err := p.Acquire(ctx, "team-a/p1", false)
	if err != nil {
		t.Fatalf("Acquire c1: %v", err)
	}
	c2, err := p.Acquire(ctx, "team-a/p2", false)
	if err != nil {
		t.Fatalf("Acquire c2: %v", err)
	}
	c3, err := p.Acquire(ctx, "team-a/p3", false)
	if err != nil {
		t.Fatalf("Acquire c3: %v", err)
	}
	// Release all claims at t=10s so the surplus host becomes eligible to drain.
	clk.Advance(10 * time.Second)
	_ = c1.Release()
	_ = c2.Release()
	_ = c3.Release()
	if _, err := p.Maintain(ctx); err != nil {
		t.Fatalf("Maintain after release: %v", err)
	}

	// Advance past SurplusWindow (t=20s) and fail TerminateHost once so host-2
	// remains running in HostStateTerminating awaiting retry.
	provider.mu.Lock()
	provider.failNextTerm = true
	provider.mu.Unlock()
	clk.Advance(10 * time.Second)
	if _, err := p.Maintain(ctx); err != nil {
		t.Fatalf("Maintain drain with failed terminate: %v", err)
	}

	const memPerSlot = 1042.0
	const vcpusPerSlot = 2.0

	// Advance 30s (t=50s) while host-2 is STILL running because termination failed:
	// BOTH hosts (4 total slots) MUST accrue compute cost across the failure window!
	clk.Advance(30 * time.Second)
	midReport := p.CostReport(clk.Now())
	wantBothHostsMem := 4.0 * memPerSlot * 50.0
	wantBothHostsVCPU := 4.0 * vcpusPerSlot * 50.0
	assertApproxEqual(t, "mid TotalHostMemMiBSeconds (failed terminate still running)", midReport.TotalHostMemMiBSeconds, wantBothHostsMem)
	assertApproxEqual(t, "mid TotalHostVCPUSeconds (failed terminate still running)", midReport.TotalHostVCPUSeconds, wantBothHostsVCPU)

	// Retry succeeds at t=50s; host-2 is now confirmed terminated.
	if _, err := p.Maintain(ctx); err != nil {
		t.Fatalf("Maintain retry terminate: %v", err)
	}
	// Advance another 20s (t=70s): only host-1 (2 slots) should accrue now!
	clk.Advance(20 * time.Second)
	afterRetry := p.CostReport(clk.Now())
	wantAfterRetryMem := wantBothHostsMem + 2.0*memPerSlot*20.0
	wantAfterRetryVCPU := wantBothHostsVCPU + 2.0*vcpusPerSlot*20.0
	assertApproxEqual(t, "after-retry TotalHostMemMiBSeconds", afterRetry.TotalHostMemMiBSeconds, wantAfterRetryMem)
	assertApproxEqual(t, "after-retry TotalHostVCPUSeconds", afterRetry.TotalHostVCPUSeconds, wantAfterRetryVCPU)

	// Also verify CloseWithOptions keeps accruing when TerminateHost fails.
	provider.mu.Lock()
	provider.failNextTerm = true
	provider.mu.Unlock()
	if err := p.CloseWithOptions(ctx, CloseOptions{DestroyActive: true, TerminateHosts: true}); err == nil {
		t.Fatal("expected CloseWithOptions error when TerminateHost fails")
	}
	clk.Advance(10 * time.Second)
	afterFailedClose := p.CostReport(clk.Now())
	wantAfterFailedCloseMem := wantAfterRetryMem + 2.0*memPerSlot*10.0
	assertApproxEqual(t, "after-failed-close TotalHostMemMiBSeconds", afterFailedClose.TotalHostMemMiBSeconds, wantAfterFailedCloseMem)
}
