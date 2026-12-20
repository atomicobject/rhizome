package conformance_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/controlplane"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/warmpool"
)

type trackedGuest struct {
	id      string
	alive   atomic.Bool
	onClose func()
}

func (g *trackedGuest) Recipient() (string, string) { return g.id, g.id }
func (g *trackedGuest) Alive() bool                 { return g.alive.Load() }
func (g *trackedGuest) Open(context.Context, hosted.Assignment, hosted.Authorize) error {
	return nil
}
func (g *trackedGuest) Request(context.Context, string, string, string, hosted.Authorize) (hosted.Reply, error) {
	return hosted.Reply{}, nil
}
func (g *trackedGuest) Metrics() hosted.Metrics { return hosted.Metrics{} }
func (g *trackedGuest) Close() error {
	if g.alive.Swap(false) && g.onClose != nil {
		g.onClose()
	}
	return nil
}

type poolGuestHarness struct {
	mu       sync.Mutex
	seq      int
	boots    int
	live     int
	bootHook func(ctx context.Context, hostID string, slot int) error
}

func (h *poolGuestHarness) setBootHook(fn func(ctx context.Context, hostID string, slot int) error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.bootHook = fn
}

func (h *poolGuestHarness) bootCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.boots
}

func (h *poolGuestHarness) liveCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.live
}

func (h *poolGuestHarness) Boot(ctx context.Context, hostID string, slot int) (hosted.Guest, error) {
	h.mu.Lock()
	hook := h.bootHook
	h.boots++
	h.mu.Unlock()

	if hook != nil {
		if err := hook(ctx, hostID, slot); err != nil {
			return nil, err
		}
	}

	h.mu.Lock()
	h.seq++
	h.live++
	gid := fmt.Sprintf("guest-%d@%s:%d", h.seq, hostID, slot)
	h.mu.Unlock()

	g := &trackedGuest{
		id: gid,
		onClose: func() {
			h.mu.Lock()
			h.live--
			h.mu.Unlock()
		},
	}
	g.alive.Store(true)
	return g, nil
}

func teamFromVaultPrefix(vault string) string {
	if team, _, ok := strings.Cut(vault, "/"); ok {
		return team
	}
	return vault
}

func assertApproxFloat(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6 {
		t.Fatalf("%s = %.6f, want %.6f", name, got, want)
	}
}

// TestConformance_ResourceIsolation_CrashBackoffTeamQuotasAccountingAndRouterLimits
// integrates warmpool (QuotaConfig, CrashPolicy, CostReport) and controlplane.Router
// (RouterLimits) to prove per-Particle and per-Team isolation against noisy or
// crash-looping neighbors.
func TestConformance_ResourceIsolation_CrashBackoffTeamQuotasAccountingAndRouterLimits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Part 1: Crash-looping Particle A hits exponential backoff and auto-pause
	// without scaling hosts or starving Particle B.
	t.Run("crash_loop_backoff_and_auto_pause_without_host_scaleout", func(t *testing.T) {
		clk := newFakeClock(time.Date(2026, 6, 4, 0, 0, 0, 0, time.UTC))
		guests := &poolGuestHarness{}
		bootErr := errors.New("guest crash on boot")
		failBoot := true
		guests.setBootHook(func(context.Context, string, int) error {
			if failBoot {
				return bootErr
			}
			return nil
		})

		hostCap := warmpool.HostCapacity{Slots: 2, MempoolMiB: 4096, VCPUs: 2}
		cfg := warmpool.DefaultConfig()
		cfg.Boot = guests.Boot
		cfg.Provider = warmpool.NewLocalHostProvider(&hostCap, "crash-host")
		cfg.Clock = clk.Now
		cfg.Background = false
		cfg.Floor = 1
		cfg.MaxHosts = 3
		cfg.SlotsPerHost = 2
		cfg.TargetSpares = 0
		cfg.ScaleOutThreshold = 1
		cfg.Crash = warmpool.CrashPolicy{
			MaxConsecutiveFailures: 3,
			InitialBackoff:         10 * time.Second,
			MaxBackoff:             25 * time.Second,
			ResetAfter:             60 * time.Second,
		}

		pool, err := warmpool.New(cfg)
		if err != nil {
			t.Fatalf("warmpool.New: %v", err)
		}
		defer func() {
			if err := pool.Close(); err != nil {
				t.Fatalf("pool.Close: %v", err)
			}
			if guests.liveCount() != 0 {
				t.Fatalf("leaked live guests: %d", guests.liveCount())
			}
		}()

		if _, err := pool.Maintain(ctx); err != nil {
			t.Fatalf("Maintain: %v", err)
		}
		launchesBefore := pool.Stats().HostLaunchesStarted

		// Failure #1 -> 10s backoff.
		if _, err := pool.AcquireWithOptions(ctx, "particle-a", warmpool.AcquireOptions{ReleaseID: "rel-bad"}); !errors.Is(err, bootErr) {
			t.Fatalf("failure 1: got %v, want %v", err, bootErr)
		}
		clk.Advance(4 * time.Second)
		bootsBefore := guests.bootCount()
		var backoffErr *warmpool.CrashBackoffError
		if _, err := pool.AcquireWithOptions(ctx, "particle-a", warmpool.AcquireOptions{ReleaseID: "rel-bad"}); !errors.Is(err, warmpool.ErrCrashBackoff) || !errors.As(err, &backoffErr) || backoffErr.RetryAfter != 6*time.Second {
			t.Fatalf("during backoff 1: got err=%v", err)
		}
		if guests.bootCount() != bootsBefore || pool.Stats().HostLaunchesStarted != launchesBefore {
			t.Fatal("backed-off Particle A triggered boot or host scale-out")
		}

		// Particle B acquires unimpeded while Particle A is backed off.
		failBoot = false
		claimB, err := pool.AcquireWithOptions(ctx, "particle-b", warmpool.AcquireOptions{ReleaseID: "rel-good"})
		if err != nil {
			t.Fatalf("Particle B starved by Particle A crash loop: %v", err)
		}
		defer func() { _ = claimB.Release() }()

		// Failure #2 -> 20s exponential backoff; Failure #3 -> auto-paused.
		failBoot = true
		clk.Advance(6 * time.Second)
		if _, err := pool.AcquireWithOptions(ctx, "particle-a", warmpool.AcquireOptions{ReleaseID: "rel-bad"}); !errors.Is(err, bootErr) {
			t.Fatalf("failure 2: got %v", err)
		}
		clk.Advance(15 * time.Second)
		if _, err := pool.AcquireWithOptions(ctx, "particle-a", warmpool.AcquireOptions{ReleaseID: "rel-bad"}); !errors.Is(err, warmpool.ErrCrashBackoff) || !errors.As(err, &backoffErr) || backoffErr.RetryAfter != 5*time.Second {
			t.Fatalf("expected 5s remaining in 20s backoff, got %v", err)
		}
		clk.Advance(5 * time.Second)
		if _, err := pool.AcquireWithOptions(ctx, "particle-a", warmpool.AcquireOptions{ReleaseID: "rel-bad"}); !errors.Is(err, bootErr) {
			t.Fatalf("failure 3: got %v", err)
		}
		if st := pool.ReleaseCrashState("particle-a", "rel-bad"); !st.Paused || st.ConsecutiveFailures != 3 {
			t.Fatalf("expected auto-paused state after 3 failures: %+v", st)
		}
		clk.Advance(time.Hour)
		failBoot = false
		if _, err := pool.AcquireWithOptions(ctx, "particle-a", warmpool.AcquireOptions{ReleaseID: "rel-bad"}); !errors.Is(err, warmpool.ErrReleasePaused) {
			t.Fatalf("paused release must stay blocked: got %v, want ErrReleasePaused", err)
		}
		if pool.Stats().HostLaunchesStarted != launchesBefore {
			t.Fatalf("crash-loop scaled hosts: before=%d after=%d", launchesBefore, pool.Stats().HostLaunchesStarted)
		}
		// New release ID recovers immediately.
		claimA2, err := pool.AcquireWithOptions(ctx, "particle-a", warmpool.AcquireOptions{ReleaseID: "rel-fixed"})
		if err != nil {
			t.Fatalf("new release rel-fixed failed: %v", err)
		}
		_ = claimA2.Release()
	})

	// Part 2: Team A hitting MaxActiveSlots, MaxMemoryMiB, and MaxPendingStarts
	// gets ErrTeamQuotaExceeded while Team B acquires unimpeded.
	t.Run("team_quotas_active_slots_memory_and_pending_starts", func(t *testing.T) {
		clk := newFakeClock(time.Date(2026, 6, 4, 1, 0, 0, 0, time.UTC))
		guests := &poolGuestHarness{}

		bootStarted := make(chan struct{})
		releaseBoot := make(chan struct{})
		var gateFirstBoot atomic.Bool
		gateFirstBoot.Store(true)
		guests.setBootHook(func(context.Context, string, int) error {
			if gateFirstBoot.CompareAndSwap(true, false) {
				close(bootStarted)
				<-releaseBoot
			}
			return nil
		})

		hostCap := warmpool.HostCapacity{Slots: 6, MempoolMiB: 8192, VCPUs: 6}
		cfg := warmpool.DefaultConfig()
		cfg.Boot = guests.Boot
		cfg.Provider = warmpool.NewLocalHostProvider(&hostCap, "quota-host")
		cfg.Clock = clk.Now
		cfg.Background = false
		cfg.Floor = 1
		cfg.MaxHosts = 2
		cfg.SlotsPerHost = 6
		cfg.TargetSpares = 0
		cfg.GuestSpec = warmpool.GuestSpec{MemMiB: 1000, OverheadMiB: 24, VCPUs: 1} // 1024 MiB/slot
		cfg.Quota = warmpool.QuotaConfig{
			TeamForVault: teamFromVaultPrefix,
			TeamQuotas: map[string]warmpool.TeamQuota{
				"team-a": {
					MaxActiveSlots:   2,
					MaxMemoryMiB:     2048,
					MaxPendingStarts: 1,
				},
				"team-mem": {
					MaxMemoryMiB: 1024, // 1 slot worth of memory, MaxActiveSlots unset
				},
			},
		}

		pool, err := warmpool.New(cfg)
		if err != nil {
			t.Fatalf("warmpool.New: %v", err)
		}
		defer func() {
			_ = pool.Close()
			if guests.liveCount() != 0 {
				t.Fatalf("leaked live guests: %d", guests.liveCount())
			}
		}()

		if _, err := pool.Maintain(ctx); err != nil {
			t.Fatalf("Maintain: %v", err)
		}
		launchesBefore := pool.Stats().HostLaunchesStarted

		// Hold Team A's first cold boot in-flight to exercise MaxPendingStarts=1.
		var (
			cA1  *warmpool.Claim
			err1 error
			wg   sync.WaitGroup
		)
		wg.Add(1)
		go func() {
			defer wg.Done()
			cA1, err1 = pool.AcquireWithOptions(ctx, "team-a/p1", warmpool.AcquireOptions{})
		}()
		<-bootStarted

		if _, err := pool.AcquireWithOptions(ctx, "team-a/p2", warmpool.AcquireOptions{}); !errors.Is(err, warmpool.ErrTeamQuotaExceeded) || !errors.Is(err, hosted.ErrCapacity) {
			t.Fatalf("Team A 2nd concurrent start: got %v, want ErrTeamQuotaExceeded", err)
		}

		// Team B acquires unimpeded while Team A is throttled on MaxPendingStarts.
		cB1, err := pool.AcquireWithOptions(ctx, "team-b/p1", warmpool.AcquireOptions{})
		if err != nil {
			t.Fatalf("Team B blocked while Team A booting: %v", err)
		}

		close(releaseBoot)
		wg.Wait()
		if err1 != nil {
			t.Fatalf("Team A p1 failed: %v", err1)
		}

		// Team A takes its 2nd active slot, then hits MaxActiveSlots=2 on the 3rd.
		cA2, err := pool.AcquireWithOptions(ctx, "team-a/p2", warmpool.AcquireOptions{})
		if err != nil {
			t.Fatalf("Team A p2 failed: %v", err)
		}
		if _, err := pool.AcquireWithOptions(ctx, "team-a/p3", warmpool.AcquireOptions{}); !errors.Is(err, warmpool.ErrTeamQuotaExceeded) {
			t.Fatalf("Team A 3rd active slot: got %v, want ErrTeamQuotaExceeded", err)
		}

		// team-mem hits MaxMemoryMiB=1024 on its 2nd slot while Team B still acquires freely.
		cM1, err := pool.AcquireWithOptions(ctx, "team-mem/p1", warmpool.AcquireOptions{})
		if err != nil {
			t.Fatalf("team-mem p1 failed: %v", err)
		}
		if _, err := pool.AcquireWithOptions(ctx, "team-mem/p2", warmpool.AcquireOptions{}); !errors.Is(err, warmpool.ErrTeamQuotaExceeded) {
			t.Fatalf("team-mem 2nd slot (memory quota): got %v, want ErrTeamQuotaExceeded", err)
		}
		cB2, err := pool.AcquireWithOptions(ctx, "team-b/p2", warmpool.AcquireOptions{})
		if err != nil {
			t.Fatalf("Team B 2nd acquire failed: %v", err)
		}

		if pool.Stats().HostLaunchesStarted != launchesBefore {
			t.Fatalf("quota rejections caused host scale-out: before=%d after=%d", launchesBefore, pool.Stats().HostLaunchesStarted)
		}
		_ = cA1.Release()
		_ = cA2.Release()
		_ = cM1.Release()
		_ = cB1.Release()
		_ = cB2.Release()
	})

	// Part 3: CostReport attributes reserved MiB-seconds and vCPU-seconds accurately
	// to Team A, Team B, and idle host capacity.
	t.Run("cost_report_attributes_teams_and_idle_capacity", func(t *testing.T) {
		clk := newFakeClock(time.Date(2026, 6, 4, 2, 0, 0, 0, time.UTC))
		guests := &poolGuestHarness{}
		hostCap := warmpool.HostCapacity{Slots: 4, MempoolMiB: 8192, VCPUs: 8}

		cfg := warmpool.DefaultConfig()
		cfg.Boot = guests.Boot
		cfg.Provider = warmpool.NewLocalHostProvider(&hostCap, "acct-host")
		cfg.Clock = clk.Now
		cfg.Background = false
		cfg.Floor = 1
		cfg.MaxHosts = 1
		cfg.SlotsPerHost = 4
		cfg.TargetSpares = 0
		cfg.GuestSpec = warmpool.GuestSpec{MemMiB: 1024, OverheadMiB: 18, VCPUs: 2} // 1042 MiB, 2 vCPU per slot
		cfg.Quota = warmpool.QuotaConfig{TeamForVault: teamFromVaultPrefix}

		pool, err := warmpool.New(cfg)
		if err != nil {
			t.Fatalf("warmpool.New: %v", err)
		}
		defer func() {
			if guests.liveCount() != 0 {
				t.Fatalf("leaked live guests: %d", guests.liveCount())
			}
		}()

		if _, err := pool.Maintain(ctx); err != nil {
			t.Fatalf("Maintain: %v", err)
		}

		// t=0: Team A acquires 1 slot.
		cA, err := pool.AcquireWithOptions(ctx, "team-a/app1", warmpool.AcquireOptions{})
		if err != nil {
			t.Fatalf("Acquire team-a: %v", err)
		}
		// t=30s: Team B acquires 2 slots.
		clk.Advance(30 * time.Second)
		cB1, err := pool.AcquireWithOptions(ctx, "team-b/app1", warmpool.AcquireOptions{})
		if err != nil {
			t.Fatalf("Acquire team-b/1: %v", err)
		}
		cB2, err := pool.AcquireWithOptions(ctx, "team-b/app2", warmpool.AcquireOptions{})
		if err != nil {
			t.Fatalf("Acquire team-b/2: %v", err)
		}
		// t=60s: Team A releases (ran 60s).
		clk.Advance(30 * time.Second)
		if err := cA.Release(); err != nil {
			t.Fatalf("Release cA: %v", err)
		}
		// t=90s: Team B still active (2 claims * 60s = 120 slot-seconds).
		clk.Advance(30 * time.Second)

		report := pool.CostReport(clk.Now())
		const memSlot = 1042.0
		const vcpuSlot = 2.0

		wantHostMem := 4.0 * memSlot * 90.0
		wantHostVCPU := 4.0 * vcpuSlot * 90.0
		wantAMem := 1.0 * memSlot * 60.0
		wantAVCPU := 1.0 * vcpuSlot * 60.0
		wantBMem := 2.0 * memSlot * 60.0
		wantBVCPU := 2.0 * vcpuSlot * 60.0
		wantIdleMem := wantHostMem - wantAMem - wantBMem
		wantIdleVCPU := wantHostVCPU - wantAVCPU - wantBVCPU

		assertApproxFloat(t, "TotalHostMemMiBSeconds", report.TotalHostMemMiBSeconds, wantHostMem)
		assertApproxFloat(t, "TotalHostVCPUSeconds", report.TotalHostVCPUSeconds, wantHostVCPU)
		assertApproxFloat(t, "IdleMemMiBSeconds", report.IdleMemMiBSeconds, wantIdleMem)
		assertApproxFloat(t, "IdleVCPUSeconds", report.IdleVCPUSeconds, wantIdleVCPU)
		assertApproxFloat(t, "team-a MemMiBSeconds", report.ByTeam["team-a"].MemMiBSeconds, wantAMem)
		assertApproxFloat(t, "team-a VCPUSeconds", report.ByTeam["team-a"].VCPUSeconds, wantAVCPU)
		assertApproxFloat(t, "team-b MemMiBSeconds", report.ByTeam["team-b"].MemMiBSeconds, wantBMem)
		assertApproxFloat(t, "team-b VCPUSeconds", report.ByTeam["team-b"].VCPUSeconds, wantBVCPU)

		if err := pool.CloseWithOptions(ctx, warmpool.CloseOptions{DestroyActive: true, TerminateHosts: true}); err != nil {
			t.Fatalf("CloseWithOptions: %v", err)
		}
		_ = cB1.Release()
		_ = cB2.Release()

		clk.Advance(60 * time.Second)
		postClose := pool.CostReport(clk.Now())
		assertApproxFloat(t, "post-close TotalHostMemMiBSeconds", postClose.TotalHostMemMiBSeconds, wantHostMem)
		assertApproxFloat(t, "post-close team-b MemMiBSeconds", postClose.ByTeam["team-b"].MemMiBSeconds, wantBMem)
	})

	// Part 4: Router concurrency, ciphertext size, and byte/request rate limits
	// throttle noisy Particle A without blocking Particle B.
	t.Run("router_limits_isolate_noisy_particle_from_peer", func(t *testing.T) {
		clk := newFakeClock(time.Date(2026, 6, 4, 3, 0, 0, 0, time.UTC))
		releaseAuth, err := controlplane.NewReleaseAuthority("owner-ops")
		if err != nil {
			t.Fatalf("NewReleaseAuthority: %v", err)
		}
		policy, err := controlplane.NewPolicyService(releaseAuth.PublicKey(), controlplane.WithClock(clk.Now))
		if err != nil {
			t.Fatalf("NewPolicyService: %v", err)
		}

		register := func(id controlplane.ParticleID, suffix string) {
			b := controlplane.ParticleBinding{
				ParticleID:    id,
				KeyARN:        "arn:aws:kms:us-east-1:333333333333:key/" + suffix,
				DBBinding:     "s3://bucket/" + suffix,
				BrowserOrigin: "https://" + suffix + ".particles.example",
			}
			app, err := releaseAuth.SignRelease(controlplane.ReleaseTuple{
				ParticleID:    id,
				BundleDigest:  controlplane.BundleDigest("sha256:bundle-" + suffix),
				Capabilities:  []controlplane.Capability{controlplane.CapReadDB},
				KeyARN:        b.KeyARN,
				DBBinding:     b.DBBinding,
				BrowserOrigin: b.BrowserOrigin,
			}, clk.Now())
			if err != nil {
				t.Fatalf("SignRelease(%s): %v", id, err)
			}
			if err := policy.RegisterParticle(b, app, []controlplane.Capability{controlplane.CapReadDB}, []controlplane.ViewerID{"u1"}, controlplane.AssignmentID("assign-"+suffix)); err != nil {
				t.Fatalf("RegisterParticle(%s): %v", id, err)
			}
		}
		register("particle-a", "a")
		register("particle-b", "b")

		blockA := make(chan struct{})
		aStarted := make(chan struct{})
		var gateA atomic.Bool

		router, err := controlplane.NewRouter(
			policy.PublicKey(),
			policy,
			forwarderFunc(func(_ context.Context, assign controlplane.Assignment, req controlplane.EncryptedEnvelope) (controlplane.EncryptedReply, error) {
				if assign.ParticleID == "particle-a" && gateA.CompareAndSwap(true, false) {
					close(aStarted)
					<-blockA
				}
				return controlplane.EncryptedReply{
					ParticleID:   assign.ParticleID,
					AssignmentID: assign.AssignmentID,
					Generation:   assign.Generation,
					Ciphertext:   []byte("ok"),
				}, nil
			}),
			controlplane.RouterLimits{
				MaxConcurrentPerParticle:        1,
				MaxCiphertextBytes:              64,
				MaxBytesPerSecPerParticle:       96,
				MaxRequestsPerWindowPerParticle: 2,
				RateWindow:                      time.Second,
			},
			controlplane.WithRouterClock(clk.Now),
		)
		if err != nil {
			t.Fatalf("NewRouter: %v", err)
		}

		issue := func(particle controlplane.ParticleID, seq uint64) controlplane.AccessPermit {
			p, err := policy.IssuePermit(ctx, controlplane.PermitRequest{
				Viewer:        "u1",
				ParticleID:    particle,
				SessionID:     "sess-limits",
				Operation:     "read",
				RequestDigest: fmt.Sprintf("digest-%s-%d", particle, seq),
				Seq:           seq,
			})
			if err != nil {
				t.Fatalf("IssuePermit(%s, %d): %v", particle, seq, err)
			}
			return p
		}

		// 4a. Ciphertext size limit (>64 bytes) rejected with ErrPayloadTooLarge.
		oversized := make([]byte, 65)
		if _, err := router.Route(ctx, controlplane.EncryptedEnvelope{
			Permit:     issue("particle-a", 1),
			Ciphertext: oversized,
		}); !errors.Is(err, controlplane.ErrPayloadTooLarge) {
			t.Fatalf("oversized ciphertext: got %v, want ErrPayloadTooLarge", err)
		}

		// 4b. Concurrency limit (=1) blocks 2nd in-flight request for Particle A while Particle B succeeds.
		gateA.Store(true)
		var wg sync.WaitGroup
		var firstAErr error
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, firstAErr = router.Route(ctx, controlplane.EncryptedEnvelope{
				Permit:     issue("particle-a", 2),
				Ciphertext: make([]byte, 50),
			})
		}()
		<-aStarted

		if _, err := router.Route(ctx, controlplane.EncryptedEnvelope{
			Permit:     issue("particle-a", 3),
			Ciphertext: make([]byte, 10),
		}); !errors.Is(err, controlplane.ErrConcurrencyLimitExceeded) {
			t.Fatalf("concurrent request on Particle A: got %v, want ErrConcurrencyLimitExceeded", err)
		}
		// Particle B is unaffected while Particle A is saturated.
		if _, err := router.Route(ctx, controlplane.EncryptedEnvelope{
			Permit:     issue("particle-b", 1),
			Ciphertext: make([]byte, 50),
		}); err != nil {
			t.Fatalf("Particle B blocked by Particle A concurrency saturation: %v", err)
		}
		close(blockA)
		wg.Wait()
		if firstAErr != nil {
			t.Fatalf("first Particle A request failed: %v", firstAErr)
		}

		// 4c. Byte rate limit (96 B/s window; 50 bytes already used -> 50 more exceeds 96 -> ErrRateLimitExceeded).
		if _, err := router.Route(ctx, controlplane.EncryptedEnvelope{
			Permit:     issue("particle-a", 4),
			Ciphertext: make([]byte, 50),
		}); !errors.Is(err, controlplane.ErrRateLimitExceeded) {
			t.Fatalf("byte rate limit on Particle A: got %v, want ErrRateLimitExceeded", err)
		}
		// Smaller 40-byte request fits (50+40=90 <= 96) and uses request 2 of 2 in window.
		if _, err := router.Route(ctx, controlplane.EncryptedEnvelope{
			Permit:     issue("particle-a", 5),
			Ciphertext: make([]byte, 40),
		}); err != nil {
			t.Fatalf("second small Particle A request within budget failed: %v", err)
		}
		// 4d. Request count rate limit (2 req/window exhausted) rejects 3rd tiny request on A, while B succeeds.
		if _, err := router.Route(ctx, controlplane.EncryptedEnvelope{
			Permit:     issue("particle-a", 6),
			Ciphertext: []byte("x"),
		}); !errors.Is(err, controlplane.ErrRateLimitExceeded) {
			t.Fatalf("request rate limit on Particle A: got %v, want ErrRateLimitExceeded", err)
		}
		if _, err := router.Route(ctx, controlplane.EncryptedEnvelope{
			Permit:     issue("particle-b", 2),
			Ciphertext: make([]byte, 40),
		}); err != nil {
			t.Fatalf("Particle B blocked by Particle A rate limit: %v", err)
		}
	})
}
