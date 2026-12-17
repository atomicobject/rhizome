package warmpool

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type miniController struct {
	mu         sync.Mutex
	vault      string
	pool       hosted.Pool
	active     hosted.Claim
	generation int64
}

func (c *miniController) openOrRelocate(ctx context.Context, relocate bool) error {
	c.mu.Lock()
	hasActive := c.active != nil
	c.mu.Unlock()
	if hasActive && !relocate {
		return nil
	}

	claim, err := c.pool.Acquire(ctx, c.vault, hasActive)
	if err != nil {
		return err
	}
	var old hosted.Claim
	err = claim.Activate(func() error {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.generation++
		old = c.active
		c.active = claim
		return nil
	})
	if err != nil {
		_ = claim.Release()
		return err
	}
	if old != nil {
		_ = old.Release()
	}
	return nil
}

func (c *miniController) detectLoss() bool {
	c.mu.Lock()
	active := c.active
	if active != nil && !active.Healthy() {
		c.active = nil
		c.mu.Unlock()
		_ = active.Release()
		return true
	}
	c.mu.Unlock()
	return false
}

func (c *miniController) close() {
	c.mu.Lock()
	old := c.active
	c.active = nil
	c.mu.Unlock()
	if old != nil {
		_ = old.Release()
	}
}

func TestPublicationConsolidatesThenReplacesLostHost(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() {
		_ = pool.Close()
		tracker.assertClean(t)
	}()

	var hostedPool hosted.Pool = pool
	controllers := make([]*miniController, 5)
	for i := range 5 {
		controllers[i] = &miniController{vault: fmt.Sprintf("vault%d", i), pool: hostedPool}
		if _, err := hostedPool.Maintain(context.Background()); err != nil {
			t.Fatalf("Maintain %d: %v", i, err)
		}
		if err := controllers[i].openOrRelocate(context.Background(), false); err != nil {
			t.Fatalf("open vault%d: %v", i, err)
		}
	}
	if pool.Stats().ReadyHosts != 2 {
		t.Fatalf("ReadyHosts = %d, want 2", pool.Stats().ReadyHosts)
	}

	for _, ctrl := range controllers[:3] {
		ctrl.close()
	}
	clock.Advance(901 * time.Second)
	for _, ctrl := range controllers[3:] {
		moves, err := hostedPool.Maintain(context.Background())
		if err != nil {
			t.Fatalf("Maintain during drain: %v", err)
		}
		for _, v := range moves {
			if v == ctrl.vault {
				if err := ctrl.openOrRelocate(context.Background(), true); err != nil {
					t.Fatalf("relocate %s: %v", v, err)
				}
			}
		}
	}
	if _, err := hostedPool.Maintain(context.Background()); err != nil {
		t.Fatalf("final Maintain: %v", err)
	}
	if st := pool.Stats(); st.ActiveClaims != 2 || st.ReadyHosts != 1 {
		t.Fatalf("expected consolidation to 1 host and 2 active claims: %+v", st)
	}
	maxGen := max(controllers[3].generation, controllers[4].generation)
	if maxGen != 2 {
		t.Fatalf("expected relocated vault at generation 2, got %d", maxGen)
	}

	keep := controllers[4]
	genBefore := keep.generation
	pool.MarkHostUnhealthy(keep.active.HostID())
	if !keep.detectLoss() {
		t.Fatal("expected lost claim detection after MarkHostUnhealthy")
	}
	if err := keep.openOrRelocate(context.Background(), false); err != nil {
		t.Fatalf("reopen after host loss: %v", err)
	}
	if keep.generation <= genBefore || !keep.active.Healthy() {
		t.Fatalf("expected healthy replacement generation > %d, got %d", genBefore, keep.generation)
	}
	controllers[3].close()
	controllers[4].close()
}

func TestExclusiveActivateBlocksConcurrentHostLossAndRelease(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	_, _ = pool.Maintain(context.Background())
	claim, err := pool.Acquire(context.Background(), "v1", false)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}

	entered := make(chan struct{})
	releaseCommit := make(chan struct{})
	activateDone := make(chan error, 1)
	go func() {
		activateDone <- claim.Activate(func() error {
			if !claim.Healthy() {
				return errors.New("claim became unhealthy inside exclusive commit")
			}
			close(entered)
			<-releaseCommit
			if !claim.Healthy() {
				return errors.New("host loss raced past Activate lock")
			}
			return nil
		})
	}()

	<-entered
	lossDone := make(chan struct{})
	go func() {
		pool.MarkHostUnhealthy(claim.HostID())
		close(lossDone)
	}()

	select {
	case <-lossDone:
		t.Fatal("MarkHostUnhealthy completed while Activate held pool ownership")
	case <-time.After(40 * time.Millisecond):
	}

	close(releaseCommit)
	if err := <-activateDone; err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	select {
	case <-lossDone:
	case <-time.After(2 * time.Second):
		t.Fatal("MarkHostUnhealthy did not resume after Activate released ownership")
	}
	if claim.Healthy() {
		t.Fatal("claim should become unhealthy after MarkHostUnhealthy completes")
	}

	committedAfterLoss := false
	err = claim.Activate(func() error {
		committedAfterLoss = true
		return nil
	})
	if !errors.Is(err, ErrHostUnavailable) || committedAfterLoss {
		t.Fatalf("Activate after host loss must fail with ErrHostUnavailable without running commit: err=%v ran=%v", err, committedAfterLoss)
	}
	_ = claim.Release()
}

func TestReplacementLostAtCommitDoesNotDisplaceHealthyReader(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Floor = 2
	cfg.MaxHosts = 2
	cfg.SlotsPerHost = 1
	cfg.TargetSpares = 0
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	_, _ = pool.Maintain(context.Background())
	before, err := pool.Acquire(context.Background(), "v1", false)
	if err != nil {
		t.Fatalf("Acquire before: %v", err)
	}
	repl, err := pool.Acquire(context.Background(), "v1", true)
	if err != nil {
		t.Fatalf("Acquire repl: %v", err)
	}

	pool.MarkHostUnhealthy(repl.HostID())

	active := before
	err = repl.Activate(func() error {
		active = repl
		return nil
	})
	if !errors.Is(err, ErrHostUnavailable) {
		t.Fatalf("expected ErrHostUnavailable on lost replacement, got %v", err)
	}
	_ = repl.Release()
	if active != before || !before.Healthy() {
		t.Fatal("healthy original claim was displaced by failed replacement activation")
	}
	_ = before.Release()
}

func TestContextCancellationAndFakeClockTimeout(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Floor = 1
	cfg.MaxHosts = 1
	cfg.SlotsPerHost = 2
	cfg.TargetSpares = 0
	cfg.AcquireTimeout = 30 * time.Second
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	_, _ = pool.Maintain(context.Background())
	c1, err := pool.Acquire(context.Background(), "v1", false)
	if err != nil {
		t.Fatalf("Acquire v1: %v", err)
	}

	cancelCtx, cancel := context.WithCancel(context.Background())
	cancelErr := make(chan error, 1)
	go func() {
		_, err := pool.Acquire(cancelCtx, "v-cancel", false)
		cancelErr <- err
	}()
	waitUntil(t, 2*time.Second, func() bool { return pool.Stats().QueuedOpens == 1 })
	cancel()
	if err := <-cancelErr; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if pool.Stats().AcquireTimeouts != 0 || pool.Stats().QueuedOpens != 0 {
		t.Fatalf("context cancel must clean waiter without counting timeout: %+v", pool.Stats())
	}

	fakeErr := make(chan error, 1)
	go func() {
		_, err := pool.Acquire(context.Background(), "v-fake-timeout", false)
		fakeErr <- err
	}()
	waitUntil(t, 2*time.Second, func() bool { return pool.Stats().QueuedOpens == 1 })
	clock.Advance(31 * time.Second)
	select {
	case err := <-fakeErr:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected DeadlineExceeded on fake clock advance, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("fake clock timeout did not wake Acquire promptly")
	}
	if pool.Stats().AcquireTimeouts != 1 {
		t.Fatalf("AcquireTimeouts = %d, want 1", pool.Stats().AcquireTimeouts)
	}

	ctxTimeout, stop := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer stop()
	if _, err := pool.Acquire(ctxTimeout, "v-ctx-timeout", false); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded from context deadline, got %v", err)
	}
	if pool.Stats().AcquireTimeouts != 2 {
		t.Fatalf("AcquireTimeouts = %d, want 2", pool.Stats().AcquireTimeouts)
	}

	cancelledMaint, cancelMaint := context.WithCancel(context.Background())
	cancelMaint()
	if _, err := pool.Maintain(cancelledMaint); !errors.Is(err, context.Canceled) {
		t.Fatalf("Maintain with canceled context expected context.Canceled, got %v", err)
	}
	_ = c1.Release()
}

func TestTerminalRefusalDuringAcquireFailsFastWithHostedErrCapacity(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	provider := newFakeHostProvider(nil, false, "ready")
	provider.refuseNext = true

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = provider
	cfg.Floor = 0
	cfg.MaxHosts = 1
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	_, err = pool.Acquire(context.Background(), "v1", false)
	if !errors.Is(err, hosted.ErrCapacity) || !errors.Is(err, ErrHostLaunchRefused) {
		t.Fatalf("expected hosted.ErrCapacity wrapping ErrHostLaunchRefused, got %v", err)
	}
}

func TestCloseOptionsAndCorruptStateFileRejection(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	provider := newFakeHostProvider(nil, false, "ready")

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = provider
	cfg.Floor = 1
	cfg.TargetSpares = 1
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_, _ = pool.Maintain(context.Background())
	claim, err := pool.Acquire(context.Background(), "v1", false)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	if err := pool.CloseWithOptions(context.Background(), CloseOptions{DestroyActive: false, TerminateHosts: true}); err != nil {
		t.Fatalf("CloseWithOptions: %v", err)
	}
	if len(provider.terminateCalls()) != 0 {
		t.Fatalf("CloseWithOptions must not terminate host while active claim stays live: %v", provider.terminateCalls())
	}
	if err := claim.Release(); err != nil {
		t.Fatalf("Release after DestroyActive=false close: %v", err)
	}
	if err := pool.CloseWithOptions(context.Background(), CloseOptions{DestroyActive: true, TerminateHosts: true}); err != nil {
		t.Fatalf("second CloseWithOptions: %v", err)
	}
	if len(provider.terminateCalls()) != 1 {
		t.Fatalf("expected host termination once all slots free, got %v", provider.terminateCalls())
	}
	tracker.assertClean(t)

	badState := filepath.Join(t.TempDir(), "corrupt.json")
	if err := os.WriteFile(badState, []byte("{not-json"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	cfg.StatePath = badState
	if _, err := New(cfg); err == nil {
		t.Fatal("expected New to reject corrupt persisted launch state")
	}
}

func TestLocalHostProviderIdempotencyAndUntrackedAdoption(t *testing.T) {
	clock := newFakeClock(50)
	tracker := newGuestTracker(false)
	capSpec := HostCapacity{Slots: 4, MempoolMiB: 5888, VCPUs: 4}
	local := NewLocalHostProvider(&capSpec, "local")

	first, err := local.LaunchHost(context.Background(), "tok-1")
	if err != nil {
		t.Fatalf("LaunchHost first: %v", err)
	}
	replay, err := local.LaunchHost(context.Background(), "tok-1")
	if err != nil || replay.HostID != first.HostID {
		t.Fatalf("LaunchHost replay must be idempotent: first=%+v replay=%+v err=%v", first, replay, err)
	}

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = local
	cfg.Floor = 1
	cfg.TargetSpares = 1
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	if _, err := pool.Maintain(context.Background()); err != nil {
		t.Fatalf("Maintain adopt: %v", err)
	}
	if st := pool.Stats(); st.ReadyHosts != 1 || st.HostLaunchesReconciled != 1 || st.ReadySpares != 1 {
		t.Fatalf("expected pool to adopt existing host from LocalHostProvider: %+v", st)
	}

	claim, err := pool.AcquireWithOptions(context.Background(), "v1", AcquireOptions{})
	if err != nil {
		t.Fatalf("AcquireWithOptions: %v", err)
	}
	if claim.ID() == "" || claim.HostID() != "local-1" || claim.Slot() != 0 || claim.Replacing() {
		t.Fatalf("unexpected claim metadata: id=%q host=%q slot=%d repl=%v", claim.ID(), claim.HostID(), claim.Slot(), claim.Replacing())
	}
	if !claim.AcquiredAt().Equal(clock.Now()) || !claim.LastUsedAt().Equal(clock.Now()) {
		t.Fatalf("unexpected claim timestamps: acq=%v last=%v", claim.AcquiredAt(), claim.LastUsedAt())
	}
	_ = claim.Release()
}

func TestBackgroundRefusalFailsFastAndDestroyHostUnavailableMarksHostUnhealthy(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	provider := newFakeHostProvider(nil, false, "ready")
	provider.refuseNext = true

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = provider
	cfg.Floor = 0
	cfg.MaxHosts = 1
	cfg.Clock = clock.Now
	cfg.Background = true

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_, err = pool.AcquireWithOptions(context.Background(), "v1", AcquireOptions{Timeout: durPtr(2 * time.Second)})
	if !errors.Is(err, hosted.ErrCapacity) {
		t.Fatalf("background launch refusal must fast-fail Acquire with hosted.ErrCapacity, got %v", err)
	}
	if pool.LastError() == nil {
		t.Fatal("expected LastError recorded after launch refusal")
	}
	_ = pool.Close()

	provider2 := newFakeHostProvider(nil, false, "ready")
	tracker2 := newGuestTracker(false)
	var failDestroyHost atomic.Bool
	tracker2.setDestroyHook(func(_ string) error {
		if failDestroyHost.CompareAndSwap(true, false) {
			return fmt.Errorf("%w: peer lost during teardown", ErrHostUnavailable)
		}
		return nil
	})
	cfg2 := DefaultConfig()
	cfg2.Boot = tracker2.Boot
	cfg2.Provider = provider2
	cfg2.Floor = 1
	cfg2.MaxHosts = 2
	cfg2.TargetSpares = 0
	cfg2.Clock = clock.Now
	cfg2.Background = false

	pool2, err := New(cfg2)
	if err != nil {
		t.Fatalf("New pool2: %v", err)
	}
	defer func() { _ = pool2.Close() }()

	_, _ = pool2.Maintain(context.Background())
	c, err := pool2.Acquire(context.Background(), "v1", false)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	failDestroyHost.Store(true)
	if err := c.Release(); !errors.Is(err, ErrHostUnavailable) {
		t.Fatalf("expected ErrHostUnavailable from Release, got %v", err)
	}
	if st := pool2.Stats(); st.UnhealthyHosts != 1 || st.DestroyFailedSlots != 0 {
		t.Fatalf("host unavailable during destroy must mark host unhealthy without quarantining slot: %+v", st)
	}
}

func TestRefusalAfterProviderCreatedHostAdoptsHost(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	provider := newFakeHostProvider(nil, false, "ready")

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = &wrappedLaunchProvider{
		base: provider,
		launchFn: func(ctx context.Context, token string) (HostInfo, error) {
			_, _ = provider.LaunchHost(ctx, token)
			return HostInfo{}, fmt.Errorf("%w: spurious refusal after create", ErrHostLaunchRefused)
		},
	}
	cfg.Floor = 1
	cfg.MaxHosts = 1
	cfg.TargetSpares = 0
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	if _, err := pool.Maintain(context.Background()); err != nil {
		t.Fatalf("Maintain: %v", err)
	}
	if st := pool.Stats(); st.ReadyHosts != 1 || st.UnresolvedLaunches != 0 || st.HostLaunchesFailed != 0 {
		t.Fatalf("refusal after provider created host must adopt host cleanly: %+v", st)
	}
}

type procGuest struct {
	cmd    *exec.Cmd
	done   chan struct{}
	closed atomic.Bool
}

func (g *procGuest) Recipient() (string, string) { return "proc", "proc" }
func (g *procGuest) Alive() bool {
	select {
	case <-g.done:
		return false
	default:
		return true
	}
}
func (g *procGuest) Open(context.Context, hosted.Assignment, hosted.Authorize) error { return nil }
func (g *procGuest) Request(context.Context, string, string, string, hosted.Authorize) (hosted.Reply, error) {
	return hosted.Reply{}, nil
}
func (g *procGuest) Metrics() hosted.Metrics { return hosted.Metrics{} }
func (g *procGuest) Close() error {
	if !g.closed.CompareAndSwap(false, true) {
		return nil
	}
	if g.cmd.Process != nil {
		_ = g.cmd.Process.Kill()
	}
	<-g.done
	return nil
}

func TestHelperProcess(t *testing.T) {
	if os.Getenv("WARMPOOL_TEST_HELPER_PROC") != "1" {
		return
	}
	time.Sleep(60 * time.Second)
	os.Exit(0)
}

func TestRealLocalSubprocessGuestCallbacks(t *testing.T) {
	var mu sync.Mutex
	var spawned []*procGuest

	cfg := DefaultConfig()
	cfg.Floor = 1
	cfg.TargetSpares = 1
	cfg.Background = false
	cfg.Boot = func(_ context.Context, _ string, _ int) (hosted.Guest, error) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$")
		cmd.Env = append(os.Environ(), "WARMPOOL_TEST_HELPER_PROC=1")
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		pg := &procGuest{cmd: cmd, done: make(chan struct{})}
		go func() {
			_ = cmd.Wait()
			close(pg.done)
		}()
		mu.Lock()
		spawned = append(spawned, pg)
		mu.Unlock()
		return pg, nil
	}

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := pool.Maintain(context.Background()); err != nil {
		t.Fatalf("Maintain: %v", err)
	}
	claim, err := pool.Acquire(context.Background(), "local-vault", false)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	if !claim.Guest().Alive() {
		t.Fatal("expected live subprocess guest")
	}
	if err := claim.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if claim.Guest().Alive() {
		t.Fatal("subprocess guest should be terminated after Release")
	}
	if err := pool.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(spawned) < 1 {
		t.Fatal("expected at least one spawned subprocess guest")
	}
	for _, pg := range spawned {
		if pg.Alive() {
			t.Fatal("leaked subprocess guest after pool Close")
		}
	}
}

type staleListProvider struct {
	base   *fakeHostProvider
	listFn func(ctx context.Context) ([]HostInfo, error)
}

func (s *staleListProvider) LaunchHost(ctx context.Context, token string) (HostInfo, error) {
	return s.base.LaunchHost(ctx, token)
}
func (s *staleListProvider) TerminateHost(ctx context.Context, hostID string) error {
	return s.base.TerminateHost(ctx, hostID)
}
func (s *staleListProvider) ListHosts(ctx context.Context) ([]HostInfo, error) {
	return s.listFn(ctx)
}

func TestStaleListHostsDoesNotEvictNewlyLaunchedHost(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	provider := newFakeHostProvider(nil, false, "ready")

	listPaused := make(chan struct{})
	listResume := make(chan struct{})
	var gateArmed atomic.Bool

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = &staleListProvider{
		base: provider,
		listFn: func(ctx context.Context) ([]HostInfo, error) {
			snapshot, err := provider.ListHosts(ctx)
			if err != nil {
				return nil, err
			}
			if gateArmed.CompareAndSwap(true, false) {
				close(listPaused)
				select {
				case <-listResume:
				case <-time.After(3 * time.Second):
					return nil, errors.New("stale list gate timed out")
				}
			}
			return snapshot, nil
		},
	}
	cfg.Floor = 1
	cfg.MaxHosts = 2
	cfg.SlotsPerHost = 2
	cfg.TargetSpares = 0
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	resumed := false
	resumeList := func() {
		if !resumed {
			resumed = true
			close(listResume)
		}
	}
	defer func() {
		resumeList()
		_ = pool.Close()
	}()

	if _, err := pool.Maintain(context.Background()); err != nil {
		t.Fatalf("initial Maintain: %v", err)
	}
	c1, err := pool.Acquire(context.Background(), "v1", false)
	if err != nil {
		t.Fatalf("Acquire v1: %v", err)
	}

	gateArmed.Store(true)
	maintDone := make(chan error, 1)
	go func() {
		_, err := pool.Maintain(context.Background())
		maintDone <- err
	}()
	select {
	case <-listPaused:
	case <-time.After(2 * time.Second):
		t.Fatal("ListHosts did not pause on gate")
	}

	c2, err := pool.AcquireWithOptions(context.Background(), "v2", AcquireOptions{
		ExcludeHosts: []string{c1.HostID()},
	})
	if err != nil {
		t.Fatalf("Acquire v2 scaling out host-2: %v", err)
	}
	if c2.HostID() != "ec2-host-2" || pool.Stats().ReadyHosts != 2 {
		t.Fatalf("expected ec2-host-2 ready before stale list resumes: host=%s stats=%+v", c2.HostID(), pool.Stats())
	}

	resumeList()
	if err := <-maintDone; err != nil {
		t.Fatalf("Maintain with stale ListHosts: %v", err)
	}

	st := pool.Stats()
	if st.ReadyHosts != 2 || st.CapHosts != 2 || len(provider.tokensSeen()) != 2 {
		t.Fatalf("stale ListHosts must not evict ec2-host-2 or launch a 3rd host: stats=%+v tokens=%v", st, provider.tokensSeen())
	}
	if !c2.Healthy() {
		t.Fatal("claim on ec2-host-2 became unhealthy after stale ListHosts")
	}
	_ = c1.Release()
	_ = c2.Release()
}
