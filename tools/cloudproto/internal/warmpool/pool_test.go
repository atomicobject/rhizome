package warmpool

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func TestUnhealthyAndExpiredSparesReplacedBeforeDelivery(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	var mu sync.Mutex
	var readers []*fakeGuest

	cfg := DefaultConfig()
	cfg.Clock = clock.Now
	cfg.Background = false
	cfg.Boot = func(ctx context.Context, hostID string, slot int) (hosted.Guest, error) {
		g, err := tracker.Boot(ctx, hostID, slot)
		if err != nil {
			return nil, err
		}
		mu.Lock()
		readers = append(readers, g.(*fakeGuest))
		mu.Unlock()
		return g, nil
	}

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	if _, err := pool.Maintain(context.Background()); err != nil {
		t.Fatalf("Maintain: %v", err)
	}
	if len(readers) != 2 {
		t.Fatalf("expected 2 initial spares, got %d", len(readers))
	}

	readers[0].alive.Store(false)
	first, err := pool.Acquire(context.Background(), "one", false)
	if err != nil {
		t.Fatalf("Acquire one: %v", err)
	}
	if tracker.destroyCount() != 1 || !first.Guest().Alive() {
		t.Fatalf("dead spare was not closed before delivering alive spare")
	}

	if _, err := pool.Maintain(context.Background()); err != nil {
		t.Fatalf("Maintain after first acquire: %v", err)
	}
	originalIDs := map[string]bool{}
	for _, r := range readers {
		originalIDs[r.id] = true
	}

	clock.Advance(750 * time.Second)
	second, err := pool.Acquire(context.Background(), "two", false)
	if err != nil {
		t.Fatalf("Acquire two: %v", err)
	}
	if originalIDs[second.Guest().(*fakeGuest).id] {
		t.Fatalf("expired spare was delivered instead of a fresh guest")
	}
	if !first.Healthy() {
		t.Fatalf("active claim should remain healthy when expired spares are replaced")
	}
	firstID := first.Guest().(*fakeGuest).id
	tracker.mu.Lock()
	_, stillLive := tracker.liveIDs[firstID]
	tracker.mu.Unlock()
	if !stillLive {
		t.Fatalf("active claim guest was closed unexpectedly")
	}
}

func TestFastLaunchDoesNotLoseNotification(t *testing.T) {
	tracker := newGuestTracker(false)
	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Floor = 0
	cfg.Background = true

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	pool.submitBG = func(tasks []bgTask) {
		for _, task := range tasks {
			switch task.kind {
			case bgLaunchHost:
				pool.runBGHostLaunch(context.Background(), task.token, task.snap)
			case bgBootSpare:
				pool.runBootSpare(context.Background(), task.hostID, task.slotIdx)
			default:
				t.Errorf("unexpected task kind %d", task.kind)
			}
		}
	}

	claim, err := pool.AcquireWithOptions(context.Background(), "first", AcquireOptions{Timeout: durPtr(time.Second)})
	if err != nil {
		t.Fatalf("AcquireWithOptions: %v", err)
	}
	if !claim.Healthy() {
		t.Fatalf("expected healthy claim after synchronous fast launch")
	}
}

func TestDefaultsFloorSparesNoDoubleCountAndOpaqueGuests(t *testing.T) {
	clock := newFakeClock(100)
	tracker := newGuestTracker(true)
	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	moves, err := pool.Maintain(context.Background())
	if err != nil || len(moves) != 0 {
		t.Fatalf("initial Maintain = (%v, %v), want empty", moves, err)
	}
	st := pool.Stats()
	if st.ReadyHosts != 1 || st.ReadySpares != 2 || st.EligibleFreeSlots != 2 || st.UsableSlots != 4 || st.EligibleTotalSlots != 4 {
		t.Fatalf("unexpected default stats: %+v", st)
	}
	if tracker.bootCount() != 2 {
		t.Fatalf("boot count = %d, want 2", tracker.bootCount())
	}

	moves, err = pool.Maintain(context.Background())
	if err != nil || len(moves) != 0 || tracker.bootCount() != 2 {
		t.Fatalf("repeat Maintain should be a no-op: moves=%v err=%v boots=%d", moves, err, tracker.bootCount())
	}

	claim, err := pool.Acquire(context.Background(), "vault-a", false)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	if _, ok := claim.Guest().(opaqueValueGuest); !ok {
		t.Fatalf("expected non-comparable opaqueValueGuest, got %T", claim.Guest())
	}
	if claim.HostID() != "host-1" {
		t.Fatalf("HostID = %q, want host-1", claim.HostID())
	}
	st = pool.Stats()
	if st.SpareHits != 1 || st.ColdBoots != 0 || st.ActiveClaims != 1 || st.ReadySpares != 1 || st.EligibleFreeSlots != 2 || st.UsableSlots != 3 {
		t.Fatalf("unexpected post-acquire stats: %+v", st)
	}

	if err := claim.Release(); err != nil {
		t.Fatalf("first Release: %v", err)
	}
	if err := claim.Release(); err != nil {
		t.Fatalf("second Release: %v", err)
	}
	if tracker.destroyCount() != 1 {
		t.Fatalf("destroy count = %d, want 1", tracker.destroyCount())
	}
	st = pool.Stats()
	if st.ActiveClaims != 0 || st.EligibleFreeSlots != 3 || st.UsableSlots != 4 {
		t.Fatalf("unexpected post-release stats: %+v", st)
	}

	if err := pool.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	tracker.assertClean(t)
}

func TestBackgroundReplenishmentAndAsyncScaleOutAtUsableOne(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	provider := newFakeHostProvider(nil, false, "ready")

	host2Started := make(chan struct{})
	host2Release := make(chan struct{})
	var launches atomic.Int32
	provider.launchHook = func(_ string) error {
		if launches.Add(1) == 2 {
			close(host2Started)
			select {
			case <-host2Release:
			case <-time.After(3 * time.Second):
				return errors.New("timed out waiting for host2 release")
			}
		}
		return nil
	}

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = provider
	cfg.Clock = clock.Now
	cfg.Background = true

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	released := false
	releaseHost2 := func() {
		if !released {
			released = true
			close(host2Release)
		}
	}
	defer func() {
		releaseHost2()
		_ = pool.Close()
	}()

	if moves, err := pool.Maintain(context.Background()); err != nil || len(moves) != 0 {
		t.Fatalf("Maintain: %v %v", moves, err)
	}
	if st := pool.Stats(); st.ReadyHosts != 1 || st.ReadySpares != 2 {
		t.Fatalf("unexpected initial stats: %+v", st)
	}

	c1, err := pool.Acquire(context.Background(), "v1", false)
	if err != nil {
		t.Fatalf("Acquire v1: %v", err)
	}
	waitUntil(t, 3*time.Second, func() bool { return pool.Stats().ReadySpares == 2 })
	if pool.Stats().CapHosts != 1 {
		t.Fatalf("CapHosts = %d, want 1", pool.Stats().CapHosts)
	}

	c2, err := pool.Acquire(context.Background(), "v2", false)
	if err != nil {
		t.Fatalf("Acquire v2: %v", err)
	}
	waitUntil(t, 3*time.Second, func() bool { return pool.Stats().ReadySpares == 2 })
	if st := pool.Stats(); st.CapHosts != 1 || st.UsableSlots != 2 {
		t.Fatalf("unexpected stats after c2: %+v", st)
	}

	c3, err := pool.Acquire(context.Background(), "v3", false)
	if err != nil {
		t.Fatalf("Acquire v3: %v", err)
	}
	select {
	case <-host2Started:
	case <-time.After(2 * time.Second):
		t.Fatal("host-2 async scale-out did not start at usable == 1")
	}
	if st := pool.Stats(); st.ReadyHosts != 1 || st.LaunchingHosts != 1 || st.CapHosts != 2 || st.UsableSlots != 1 {
		t.Fatalf("unexpected scale-out stats: %+v", st)
	}

	c4, err := pool.Acquire(context.Background(), "v4", false)
	if err != nil {
		t.Fatalf("Acquire v4: %v", err)
	}
	if c4.HostID() != c1.HostID() || pool.Stats().UsableSlots != 0 {
		t.Fatalf("c4 should claim 4th warm spare on host-1 while host-2 launches")
	}

	type acqRes struct {
		claim *Claim
		err   error
	}
	c5Ch := make(chan acqRes, 1)
	go func() {
		cl, err := pool.AcquireWithOptions(context.Background(), "v5", AcquireOptions{Timeout: durPtr(2 * time.Second)})
		c5Ch <- acqRes{cl, err}
	}()
	waitUntil(t, 2*time.Second, func() bool { return pool.Stats().QueuedOpens == 1 })
	releaseHost2()

	res := <-c5Ch
	if res.err != nil {
		t.Fatalf("Acquire v5: %v", res.err)
	}
	c5 := res.claim
	if c5.HostID() == c1.HostID() {
		t.Fatalf("expected c5 on host-2, got %s", c5.HostID())
	}
	waitUntil(t, 3*time.Second, func() bool { return pool.Stats().ReadySpares == 2 })
	if st := pool.Stats(); st.ReadyHosts != 2 || st.ActiveClaims != 5 || st.UsableSlots != 3 {
		t.Fatalf("unexpected stats with 2 hosts: %+v", st)
	}

	for _, c := range []hosted.Claim{c1, c2, c3, c4, c5} {
		if err := c.Release(); err != nil {
			t.Fatalf("Release: %v", err)
		}
	}
	if err := pool.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	tracker.assertClean(t)
}

func TestHandoffReservationCountsTowardScaleOut(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	provider := newFakeHostProvider(nil, false, "ready")

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = provider
	cfg.Clock = clock.Now
	cfg.Background = true

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	if _, err := pool.Maintain(context.Background()); err != nil {
		t.Fatalf("Maintain: %v", err)
	}
	c1, err := pool.Acquire(context.Background(), "v1", false)
	if err != nil {
		t.Fatalf("Acquire v1: %v", err)
	}
	c2, err := pool.Acquire(context.Background(), "v2", false)
	if err != nil {
		t.Fatalf("Acquire v2: %v", err)
	}
	waitUntil(t, 3*time.Second, func() bool { return pool.Stats().ReadySpares == 2 })
	if pool.Stats().CapHosts != 1 {
		t.Fatalf("CapHosts = %d, want 1", pool.Stats().CapHosts)
	}

	c1New, err := pool.Acquire(context.Background(), "v1", true)
	if err != nil {
		t.Fatalf("Acquire replacement v1: %v", err)
	}
	waitUntil(t, 3*time.Second, func() bool { return pool.Stats().ReadyHosts == 2 })
	_ = c1.Release()
	_ = c1New.Release()
	_ = c2.Release()
}

func TestNoDuplicateBootAttachesToInFlightSpare(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	bootEntered := make(chan struct{})
	bootRelease := make(chan struct{})
	var gated atomic.Bool

	tracker.setBootHook(func(_ context.Context, _ string, _ int) error {
		if gated.CompareAndSwap(false, true) {
			close(bootEntered)
			select {
			case <-bootRelease:
			case <-time.After(3 * time.Second):
				return errors.New("boot gate timed out")
			}
		}
		return nil
	})

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.TargetSpares = 1
	cfg.Clock = clock.Now
	cfg.Background = true

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	released := false
	releaseBoot := func() {
		if !released {
			released = true
			close(bootRelease)
		}
	}
	defer func() {
		releaseBoot()
		_ = pool.Close()
	}()

	maintDone := make(chan error, 1)
	go func() {
		_, err := pool.Maintain(context.Background())
		maintDone <- err
	}()
	select {
	case <-bootEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("spare boot never started")
	}

	if st := pool.Stats(); st.BootingSpares != 1 || st.EligibleFreeSlots != 3 || st.UsableSlots != 4 {
		t.Fatalf("booting spare double counted: %+v", st)
	}

	type acqRes struct {
		claim *Claim
		err   error
	}
	acqCh := make(chan acqRes, 1)
	go func() {
		cl, err := pool.AcquireWithOptions(context.Background(), "v1", AcquireOptions{Timeout: durPtr(2 * time.Second)})
		acqCh <- acqRes{cl, err}
	}()
	waitUntil(t, 2*time.Second, func() bool { return pool.Stats().QueuedOpens == 1 })
	if tracker.bootCount() != 0 {
		t.Fatalf("expected no duplicate boot while spare is in flight, got %d", tracker.bootCount())
	}

	releaseBoot()
	if err := <-maintDone; err != nil {
		t.Fatalf("Maintain: %v", err)
	}
	res := <-acqCh
	if res.err != nil {
		t.Fatalf("Acquire: %v", res.err)
	}
	if res.claim.Vault() != "v1" || pool.Stats().SpareHits != 1 || pool.Stats().ColdBoots != 0 {
		t.Fatalf("expected spare hit without cold boot: stats=%+v", pool.Stats())
	}
	_ = res.claim.Release()
}

func TestPackingPrefersFullestSuitableHost(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Floor = 2
	cfg.MaxHosts = 2
	cfg.SlotsPerHost = 4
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
	if pool.Stats().ReadyHosts != 2 {
		t.Fatalf("ReadyHosts = %d, want 2", pool.Stats().ReadyHosts)
	}

	var h1Claims []hosted.Claim
	for i := range 4 {
		c, err := pool.Acquire(context.Background(), fmt.Sprintf("v%d", i), false)
		if err != nil {
			t.Fatalf("Acquire v%d: %v", i, err)
		}
		if c.HostID() != "host-1" {
			t.Fatalf("v%d landed on %s, want host-1", i, c.HostID())
		}
		h1Claims = append(h1Claims, c)
	}

	c5, err := pool.Acquire(context.Background(), "v5", false)
	if err != nil {
		t.Fatalf("Acquire v5: %v", err)
	}
	c6, err := pool.Acquire(context.Background(), "v6", false)
	if err != nil {
		t.Fatalf("Acquire v6: %v", err)
	}
	if c5.HostID() != "host-2" || c6.HostID() != "host-2" {
		t.Fatalf("expected v5 and v6 on host-2, got %s and %s", c5.HostID(), c6.HostID())
	}

	for _, c := range h1Claims[:3] {
		_ = c.Release()
	}

	c7, err := pool.Acquire(context.Background(), "v7", false)
	if err != nil {
		t.Fatalf("Acquire v7: %v", err)
	}
	if c7.HostID() != "host-2" {
		t.Fatalf("v7 should pack onto fuller host-2, got %s", c7.HostID())
	}

	for _, c := range []hosted.Claim{h1Claims[3], c5, c6, c7} {
		_ = c.Release()
	}
}

func TestReserveLastSlotAtCapForReplacementsAndBackpressure(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Floor = 2
	cfg.MaxHosts = 2
	cfg.SlotsPerHost = 4
	cfg.TargetSpares = 2
	cfg.MaxQueue = 2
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
	var claims []hosted.Claim
	for i := range 7 {
		c, err := pool.Acquire(context.Background(), fmt.Sprintf("v%d", i), false)
		if err != nil {
			t.Fatalf("Acquire v%d: %v", i, err)
		}
		claims = append(claims, c)
	}
	if _, err := pool.Maintain(context.Background()); err != nil {
		t.Fatalf("Maintain 8th spare: %v", err)
	}

	st := pool.Stats()
	if st.ActiveClaims != 7 || st.ReadySpares != 1 || st.UsableSlots != 1 || !st.AtHostCap || !st.LastSlotReserved || st.UsableForNormal != 0 {
		t.Fatalf("unexpected cap-reserve stats: %+v", st)
	}

	_, err = pool.AcquireWithOptions(context.Background(), "v-normal", AcquireOptions{Timeout: durPtr(40 * time.Millisecond)})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded on reserved last slot, got %v", err)
	}
	if pool.Stats().AcquireTimeouts != 1 {
		t.Fatalf("AcquireTimeouts = %d, want 1", pool.Stats().AcquireTimeouts)
	}

	type res struct {
		c   *Claim
		err error
	}
	q1Ch := make(chan res, 1)
	q2Ch := make(chan res, 1)
	go func() {
		c, err := pool.AcquireWithOptions(context.Background(), "q1", AcquireOptions{Timeout: durPtr(2 * time.Second)})
		q1Ch <- res{c, err}
	}()
	go func() {
		c, err := pool.AcquireWithOptions(context.Background(), "q2", AcquireOptions{Timeout: durPtr(2 * time.Second)})
		q2Ch <- res{c, err}
	}()
	waitUntil(t, 2*time.Second, func() bool { return pool.Stats().QueuedOpens == 2 })

	_, err = pool.AcquireWithOptions(context.Background(), "q3", AcquireOptions{Timeout: durPtr(time.Second)})
	if !errors.Is(err, hosted.ErrCapacity) || !errors.Is(err, ErrCapacity) {
		t.Fatalf("expected ErrCapacity on full queue, got %v", err)
	}
	if pool.Stats().BackpressureRejections != 1 {
		t.Fatalf("BackpressureRejections = %d, want 1", pool.Stats().BackpressureRejections)
	}

	repl, err := pool.AcquireWithOptions(context.Background(), "v0", AcquireOptions{Replacing: true, Timeout: durPtr(time.Second)})
	if err != nil {
		t.Fatalf("replacement should bypass normal queue and take reserved slot: %v", err)
	}
	if st := pool.Stats(); st.ActiveClaims != 8 || st.ReplacementsTotal != 1 {
		t.Fatalf("unexpected stats after replacement: %+v", st)
	}

	_ = claims[0].Release()
	time.Sleep(30 * time.Millisecond)
	select {
	case <-q1Ch:
		t.Fatal("q1 consumed reserved 8th slot")
	case <-q2Ch:
		t.Fatal("q2 consumed reserved 8th slot")
	default:
	}

	_ = claims[1].Release()
	_ = claims[2].Release()

	r1 := <-q1Ch
	r2 := <-q2Ch
	if r1.err != nil || r2.err != nil {
		t.Fatalf("queued opens failed after freeing capacity: q1=%v q2=%v", r1.err, r2.err)
	}
	if pool.Stats().ActiveClaims != 7 {
		t.Fatalf("ActiveClaims = %d, want 7", pool.Stats().ActiveClaims)
	}

	_ = repl.Release()
	_ = r1.c.Release()
	_ = r2.c.Release()
	for _, c := range claims[3:] {
		_ = c.Release()
	}
	if err := pool.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	tracker.assertClean(t)
}

func TestFloorZeroIdleNoReplenishmentAndDrainToZero(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	provider := newFakeHostProvider(nil, false, "ready")

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = provider
	cfg.Floor = 0
	cfg.MaxHosts = 2
	cfg.SlotsPerHost = 4
	cfg.TargetSpares = 2
	cfg.SurplusWindow = 900 * time.Second
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	if moves, err := pool.Maintain(context.Background()); err != nil || len(moves) != 0 {
		t.Fatalf("Maintain: %v %v", moves, err)
	}
	if st := pool.Stats(); st.ReadyHosts != 0 || st.ReadySpares != 0 || len(provider.tokensSeen()) != 0 || tracker.bootCount() != 0 {
		t.Fatalf("floor=0 idle should launch zero hosts and zero spares: %+v", st)
	}

	c1, err := pool.Acquire(context.Background(), "v1", false)
	if err != nil {
		t.Fatalf("Acquire v1: %v", err)
	}
	if pool.Stats().ReadyHosts != 1 {
		t.Fatalf("ReadyHosts = %d, want 1", pool.Stats().ReadyHosts)
	}
	if _, err := pool.Maintain(context.Background()); err != nil {
		t.Fatalf("Maintain active: %v", err)
	}
	if pool.Stats().ReadySpares != 2 {
		t.Fatalf("ReadySpares = %d, want 2", pool.Stats().ReadySpares)
	}

	_ = c1.Release()
	bootsBefore := tracker.bootCount()
	clock.Advance(899 * time.Second)
	if moves, err := pool.Maintain(context.Background()); err != nil || len(moves) != 0 {
		t.Fatalf("Maintain at 899s: %v %v", moves, err)
	}
	if pool.Stats().ReadyHosts != 1 || tracker.bootCount() != bootsBefore {
		t.Fatalf("floor=0 idle should hold host until 900s without booting spares")
	}

	clock.Advance(time.Second)
	if moves, err := pool.Maintain(context.Background()); err != nil || len(moves) != 0 {
		t.Fatalf("Maintain at 900s: %v %v", moves, err)
	}
	st := pool.Stats()
	if st.ReadyHosts != 0 || st.ReadySpares != 0 || st.HostTerminations != 1 {
		t.Fatalf("expected drain to 0 hosts: %+v", st)
	}
	tracker.assertClean(t)

	clock.Advance(100 * time.Second)
	if _, err := pool.Maintain(context.Background()); err != nil {
		t.Fatalf("Maintain at 1000s: %v", err)
	}
	if pool.Stats().ReadyHosts != 0 {
		t.Fatalf("ReadyHosts = %d, want 0", pool.Stats().ReadyHosts)
	}
}

func TestSustainedSurplusFragmentedDrainRelocationAndFailedHandoff(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	provider := newFakeHostProvider(nil, false, "ready")

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = provider
	cfg.Floor = 1
	cfg.MaxHosts = 2
	cfg.SlotsPerHost = 4
	cfg.TargetSpares = 2
	cfg.DrainHeadroom = 2
	cfg.SurplusWindow = 900 * time.Second
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	_, _ = pool.Maintain(context.Background())
	c1, _ := pool.Acquire(context.Background(), "v1", false)
	c2, _ := pool.Acquire(context.Background(), "v2", false)
	c3, _ := pool.Acquire(context.Background(), "v3", false)
	_, _ = pool.Maintain(context.Background())
	if pool.Stats().ReadyHosts != 2 {
		t.Fatalf("ReadyHosts = %d, want 2", pool.Stats().ReadyHosts)
	}
	c4, _ := pool.Acquire(context.Background(), "v4", false)
	c5, _ := pool.Acquire(context.Background(), "v5", false)
	c6, _ := pool.Acquire(context.Background(), "v6", false)
	if c4.HostID() != "ec2-host-1" || c6.HostID() != "ec2-host-2" {
		t.Fatalf("unexpected initial placement: c4=%s c6=%s", c4.HostID(), c6.HostID())
	}

	_ = c1.Release()
	_ = c2.Release()
	_ = c3.Release()
	_ = c5.Release()
	if pool.Stats().SurplusSince == nil {
		t.Fatal("expected surplus countdown to start")
	}

	clock.Advance(500 * time.Second)
	spike, err := pool.Acquire(context.Background(), "v-spike", false)
	if err != nil {
		t.Fatalf("Acquire spike: %v", err)
	}
	if pool.Stats().SurplusSince != nil {
		t.Fatal("transient spike must reset surplus countdown")
	}
	_ = spike.Release()
	if st := pool.Stats(); st.SurplusSince == nil || !st.SurplusSince.Equal(clock.Now()) {
		t.Fatalf("expected surplus countdown reset to t=500, got %v", st.SurplusSince)
	}

	clock.Advance(899 * time.Second)
	if moves, err := pool.Maintain(context.Background()); err != nil || len(moves) != 0 || pool.Stats().DrainingHosts != 0 {
		t.Fatalf("drain started before 900s window: moves=%v draining=%d", moves, pool.Stats().DrainingHosts)
	}

	clock.Advance(time.Second)
	relocate, err := pool.Maintain(context.Background())
	if err != nil || !slices.Equal(relocate, []string{"v6"}) {
		t.Fatalf("expected relocation [v6], got %v (err=%v)", relocate, err)
	}
	st := pool.Stats()
	if !slices.Equal(st.DrainingHostIDs, []string{"ec2-host-2"}) || !slices.Equal(st.ReadyHostIDs, []string{"ec2-host-1"}) {
		t.Fatalf("unexpected drain host sets: %+v", st)
	}
	if len(provider.terminateCalls()) != 0 {
		t.Fatalf("must never terminate host with active reader: %v", provider.terminateCalls())
	}

	failedCand, err := pool.Acquire(context.Background(), "v6", true)
	if err != nil || failedCand.HostID() != "ec2-host-1" {
		t.Fatalf("replacement candidate must land on host-1: host=%v err=%v", failedCand, err)
	}
	_ = failedCand.Release()
	if !c6.Healthy() {
		t.Fatal("failed handoff must leave original claim healthy")
	}
	if moves, _ := pool.Maintain(context.Background()); !slices.Equal(moves, []string{"v6"}) || len(provider.terminateCalls()) != 0 {
		t.Fatalf("relocation must be retried after failed handoff: moves=%v terms=%v", moves, provider.terminateCalls())
	}

	newC6, err := pool.Acquire(context.Background(), "v6", true)
	if err != nil || newC6.HostID() != "ec2-host-1" {
		t.Fatalf("successful replacement must land on host-1: err=%v", err)
	}
	if moves, _ := pool.Maintain(context.Background()); len(moves) != 0 || !slices.Equal(pool.Stats().DrainingHostIDs, []string{"ec2-host-2"}) || len(provider.terminateCalls()) != 0 {
		t.Fatalf("in-flight handoff should not cancel drain, spam relocation, or terminate host-2")
	}

	_ = c6.Release()
	if moves, err := pool.Maintain(context.Background()); err != nil || len(moves) != 0 {
		t.Fatalf("Maintain after handoff: %v %v", moves, err)
	}
	st = pool.Stats()
	if st.ReadyHosts != 1 || st.DrainingHosts != 0 || st.HostTerminations != 1 || st.ReadySpares != 2 || st.UsableSlots != 2 {
		t.Fatalf("unexpected post-consolidation stats: %+v", st)
	}
	if !slices.Equal(provider.terminateCalls(), []string{"ec2-host-2"}) {
		t.Fatalf("terminateCalls = %v, want [ec2-host-2]", provider.terminateCalls())
	}

	_ = c4.Release()
	_ = newC6.Release()
	_ = pool.Close()
	tracker.assertClean(t)
}

func TestDrainPicksEmptyHostWithZeroRelocations(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	provider := newFakeHostProvider(nil, false, "ready")

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = provider
	cfg.Floor = 1
	cfg.MaxHosts = 2
	cfg.SlotsPerHost = 4
	cfg.TargetSpares = 0
	cfg.SurplusWindow = 900 * time.Second
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	_, _ = pool.Maintain(context.Background())
	var h1 []hosted.Claim
	for i := range 4 {
		c, _ := pool.Acquire(context.Background(), fmt.Sprintf("a%d", i), false)
		h1 = append(h1, c)
	}
	_, _ = pool.Maintain(context.Background())
	b0, _ := pool.Acquire(context.Background(), "b0", false)
	b1, _ := pool.Acquire(context.Background(), "b1", false)
	for _, c := range h1 {
		_ = c.Release()
	}

	clock.Advance(900 * time.Second)
	if moves, err := pool.Maintain(context.Background()); err != nil || len(moves) != 0 {
		t.Fatalf("expected zero relocations draining empty host-1: moves=%v err=%v", moves, err)
	}
	if !slices.Equal(provider.terminateCalls(), []string{"ec2-host-1"}) || !slices.Equal(pool.Stats().ReadyHostIDs, []string{"ec2-host-2"}) {
		t.Fatalf("expected ec2-host-1 terminated and ec2-host-2 ready")
	}
	_ = b0.Release()
	_ = b1.Release()
}

func TestCancelDrainOnRenewedDemandAndOnPeerHostLoss(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	provider := newFakeHostProvider(nil, false, "ready")

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = provider
	cfg.Floor = 1
	cfg.MaxHosts = 2
	cfg.SlotsPerHost = 4
	cfg.TargetSpares = 1
	cfg.SurplusWindow = 900 * time.Second
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	_, _ = pool.Maintain(context.Background())
	c1, _ := pool.Acquire(context.Background(), "v1", false)
	c2, _ := pool.Acquire(context.Background(), "v2", false)
	c3, _ := pool.Acquire(context.Background(), "v3", false)
	_, _ = pool.Maintain(context.Background())
	c4, _ := pool.Acquire(context.Background(), "v4", false)
	c5, _ := pool.Acquire(context.Background(), "v5", false)
	_ = c1.Release()
	_ = c2.Release()
	_ = c3.Release()

	clock.Advance(900 * time.Second)
	if moves, _ := pool.Maintain(context.Background()); !slices.Equal(moves, []string{"v5"}) {
		t.Fatalf("expected [v5] relocation, got %v", moves)
	}

	c6, err := pool.Acquire(context.Background(), "v6", false)
	if err != nil {
		t.Fatalf("Acquire v6: %v", err)
	}
	st := pool.Stats()
	if st.DrainingHosts != 0 || st.ReadyHosts != 2 || st.DrainsCancelled != 1 || len(provider.tokensSeen()) != 2 {
		t.Fatalf("renewed demand should cancel drain without launching new host: %+v", st)
	}

	_ = c6.Release()
	clock.Advance(900 * time.Second)
	if moves, _ := pool.Maintain(context.Background()); !slices.Equal(moves, []string{"v5"}) {
		t.Fatalf("expected re-drain [v5], got %v", moves)
	}

	pool.MarkHostUnhealthy("ec2-host-1")
	st = pool.Stats()
	if st.DrainingHosts != 0 || !slices.Equal(st.ReadyHostIDs, []string{"ec2-host-2"}) || st.DrainsCancelled != 2 {
		t.Fatalf("peer loss must cancel drain to preserve floor=1: %+v", st)
	}
	if c4.Healthy() || !c4.(*Claim).HostLost() {
		t.Fatal("claim on unhealthy peer host should report host lost")
	}
	_ = c4.Release()
	_ = c5.Release()
}

func TestFakeClockIdleReaderExpiration(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	var expiredVaults []string

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.IdleTimeout = 300 * time.Second
	cfg.TargetSpares = 0
	cfg.Clock = clock.Now
	cfg.Background = false
	cfg.OnExpire = func(c *Claim) { expiredVaults = append(expiredVaults, c.Vault()) }

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	_, _ = pool.Maintain(context.Background())
	c1, _ := pool.AcquireWithOptions(context.Background(), "v1", AcquireOptions{})
	c2, _ := pool.AcquireWithOptions(context.Background(), "v2", AcquireOptions{})

	clock.Advance(200 * time.Second)
	c1.Touch()
	if _, err := pool.Maintain(context.Background()); err != nil || len(expiredVaults) != 0 {
		t.Fatalf("unexpected expiration at t=200: %v %v", expiredVaults, err)
	}

	clock.Advance(100 * time.Second)
	_, _ = pool.Maintain(context.Background())
	if !slices.Equal(expiredVaults, []string{"v2"}) || !c2.Expired() || !c2.Released() || c1.Released() {
		t.Fatalf("expected only v2 expired at t=300: expired=%v", expiredVaults)
	}
	if st := pool.Stats(); st.IdleExpirations != 1 || st.ActiveClaims != 1 {
		t.Fatalf("unexpected idle stats: %+v", st)
	}

	if err := c2.Release(); err != nil {
		t.Fatalf("release after expiry must be no-op: %v", err)
	}

	clock.Advance(199 * time.Second)
	_, _ = pool.Maintain(context.Background())
	if c1.Released() {
		t.Fatal("v1 should remain alive at 299s idle")
	}

	clock.Advance(time.Second)
	_, _ = pool.Maintain(context.Background())
	if !c1.Expired() || !slices.Equal(expiredVaults, []string{"v2", "v1"}) || pool.Stats().ActiveClaims != 0 {
		t.Fatalf("v1 should expire at 300s idle: expired=%v stats=%+v", expiredVaults, pool.Stats())
	}
	_ = pool.Close()
	tracker.assertClean(t)
}

func TestShuttingDownHostCountsAgainstCap(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	provider := newFakeHostProvider(nil, true, "ready")

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = provider
	cfg.Floor = 1
	cfg.MaxHosts = 2
	cfg.SlotsPerHost = 4
	cfg.TargetSpares = 1
	cfg.SurplusWindow = 900 * time.Second
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	_, _ = pool.Maintain(context.Background())
	c1, _ := pool.Acquire(context.Background(), "v1", false)
	c2, _ := pool.Acquire(context.Background(), "v2", false)
	c3, _ := pool.Acquire(context.Background(), "v3", false)
	_, _ = pool.Maintain(context.Background())
	if pool.Stats().ReadyHosts != 2 {
		t.Fatalf("ReadyHosts = %d, want 2", pool.Stats().ReadyHosts)
	}

	_ = c1.Release()
	_ = c2.Release()
	_ = c3.Release()
	clock.Advance(900 * time.Second)
	_, _ = pool.Maintain(context.Background())
	if st := pool.Stats(); st.ReadyHosts != 1 || st.TerminatingHosts != 1 || st.CapHosts != 2 || !st.AtHostCap {
		t.Fatalf("shutting-down host must count against cap: %+v", st)
	}

	a1, _ := pool.Acquire(context.Background(), "a1", false)
	a2, _ := pool.Acquire(context.Background(), "a2", false)
	a3, _ := pool.Acquire(context.Background(), "a3", false)
	_, _ = pool.Maintain(context.Background())
	if len(provider.tokensSeen()) != 2 {
		t.Fatalf("cap full with shutting-down host must prevent 3rd launch: %v", provider.tokensSeen())
	}
	if _, err := pool.AcquireWithOptions(context.Background(), "a4", AcquireOptions{Timeout: durPtr(30 * time.Millisecond)}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected timeout on reserved last slot, got %v", err)
	}
	repl, err := pool.Acquire(context.Background(), "a1", true)
	if err != nil {
		t.Fatalf("replacement should succeed on reserved slot: %v", err)
	}
	_ = a1.Release()

	provider.setHostState("ec2-host-2", "terminated", nil)
	_, _ = pool.Maintain(context.Background())
	if st := pool.Stats(); st.TerminatingHosts != 0 || st.ReadyHosts != 2 || len(provider.tokensSeen()) != 3 {
		t.Fatalf("terminated host should free cap for ec2-host-3: %+v tokens=%d", st, len(provider.tokensSeen()))
	}
	_ = repl.Release()
	_ = a2.Release()
	_ = a3.Release()
}

func TestPersistedLaunchTokenReconcilesLostResponseAcrossRestart(t *testing.T) {
	clock := newFakeClock(10)
	tracker := newGuestTracker(false)
	provider := newFakeHostProvider(nil, false, "ready")
	statePath := filepath.Join(t.TempDir(), "warm_pool_state.json")

	provider.lostAfter = true
	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = provider
	cfg.Floor = 1
	cfg.MaxHosts = 2
	cfg.StatePath = statePath
	cfg.Clock = clock.Now
	cfg.Background = false

	pool1, err := New(cfg)
	if err != nil {
		t.Fatalf("New pool1: %v", err)
	}
	_, _ = pool1.Maintain(context.Background())
	st := pool1.Stats()
	if st.ReadyHosts != 0 || st.UnresolvedLaunches != 1 || st.CapHosts != 1 {
		t.Fatalf("unexpected unresolved launch stats: %+v", st)
	}
	tokens := provider.tokensSeen()
	if len(tokens) != 1 {
		t.Fatalf("expected 1 launch token, got %v", tokens)
	}
	lostToken := tokens[0]
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("expected persisted state file at %s: %v", statePath, err)
	}
	_ = pool1.Close()

	pool2, err := New(cfg)
	if err != nil {
		t.Fatalf("New pool2: %v", err)
	}
	defer func() { _ = pool2.Close() }()

	if moves, err := pool2.Maintain(context.Background()); err != nil || len(moves) != 0 {
		t.Fatalf("pool2 Maintain: %v %v", moves, err)
	}
	st = pool2.Stats()
	if st.ReadyHosts != 1 || st.UnresolvedLaunches != 0 || st.HostLaunchesReconciled != 1 || st.ReadySpares != 2 {
		t.Fatalf("unexpected reconciled stats: %+v", st)
	}
	if !slices.Equal(provider.tokensSeen(), []string{lostToken}) {
		t.Fatalf("restart reconciliation must not launch a duplicate host: %v", provider.tokensSeen())
	}
	rec := pool2.LaunchRecords()[lostToken]
	if rec.Status != LaunchConfirmed || rec.HostID != "ec2-host-1" {
		t.Fatalf("unexpected reconciled record: %+v", rec)
	}

	provider.lostBefore = true
	c1, _ := pool2.Acquire(context.Background(), "v1", false)
	c2, _ := pool2.Acquire(context.Background(), "v2", false)
	c3, _ := pool2.Acquire(context.Background(), "v3", false)
	_, _ = pool2.Maintain(context.Background())
	if st := pool2.Stats(); st.ReadyHosts != 1 || st.UnresolvedLaunches != 1 || st.CapHosts != 2 {
		t.Fatalf("expected unresolved retry token counting against cap: %+v", st)
	}
	retryToken := provider.tokensSeen()[1]

	_, _ = pool2.Maintain(context.Background())
	if st := pool2.Stats(); st.ReadyHosts != 2 || st.UnresolvedLaunches != 0 {
		t.Fatalf("expected idempotent retry to succeed: %+v", st)
	}
	if !slices.Equal(provider.tokensSeen(), []string{lostToken, retryToken, retryToken}) {
		t.Fatalf("retry must reuse exact client token: %v", provider.tokensSeen())
	}
	_ = c1.Release()
	_ = c2.Release()
	_ = c3.Release()
}

func TestTerminalLaunchRefusalAndListHostsFailureSafety(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	provider := newFakeHostProvider(nil, false, "ready")
	provider.refuseNext = true

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = provider
	cfg.Floor = 1
	cfg.MaxHosts = 2
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	_, _ = pool.Maintain(context.Background())
	if st := pool.Stats(); st.ReadyHosts != 0 || st.UnresolvedLaunches != 0 || st.CapHosts != 0 || st.HostLaunchesFailed != 1 {
		t.Fatalf("terminal refusal must free cap: %+v", st)
	}

	_, _ = pool.Maintain(context.Background())
	if pool.Stats().ReadyHosts != 1 {
		t.Fatalf("expected retry after terminal refusal to launch host-1")
	}

	c1, _ := pool.Acquire(context.Background(), "v1", false)
	c2, _ := pool.Acquire(context.Background(), "v2", false)
	c3, _ := pool.Acquire(context.Background(), "v3", false)
	provider.mu.Lock()
	provider.failList = true
	provider.mu.Unlock()
	launchesBefore := len(provider.tokensSeen())
	_, _ = pool.Maintain(context.Background())
	if pool.Stats().ReadyHosts != 1 || len(provider.tokensSeen()) != launchesBefore {
		t.Fatalf("list_hosts failure must fail closed without launching new hosts")
	}

	provider.mu.Lock()
	provider.failList = false
	provider.mu.Unlock()
	_, _ = pool.Maintain(context.Background())
	if pool.Stats().ReadyHosts != 2 {
		t.Fatalf("ReadyHosts = %d, want 2 after ListHosts recovers", pool.Stats().ReadyHosts)
	}
	_ = c1.Release()
	_ = c2.Release()
	_ = c3.Release()
}

func TestHostCapacityMemoryVCPUAndPendingToReadyDiscovery(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	provider := newFakeHostProvider(nil, false, "pending")

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = provider
	cfg.Floor = 1
	cfg.MaxHosts = 1
	cfg.SlotsPerHost = 4
	cfg.TargetSpares = 2
	cfg.GuestSpec = GuestSpec{MemMiB: 1024, OverheadMiB: 18, VCPUs: 1}
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	_, _ = pool.Maintain(context.Background())
	if st := pool.Stats(); st.LaunchingHosts != 1 || st.ReadyHosts != 0 || st.CapHosts != 1 {
		t.Fatalf("expected pending host in launching state: %+v", st)
	}

	tighter := HostCapacity{Slots: 4, MempoolMiB: 2500, VCPUs: 4}
	provider.setHostState("ec2-host-1", "ready", &tighter)
	_, _ = pool.Maintain(context.Background())
	if st := pool.Stats(); st.ReadyHosts != 1 || st.EligibleTotalSlots != 2 || st.ReadySpares != 2 {
		t.Fatalf("expected 2 effective slots from 2500 MiB mempool: %+v", st)
	}

	c1, err := pool.Acquire(context.Background(), "v1", false)
	if err != nil {
		t.Fatalf("Acquire v1: %v", err)
	}
	if _, err := pool.AcquireWithOptions(context.Background(), "v2", AcquireOptions{Timeout: durPtr(30 * time.Millisecond)}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected 2nd slot reserved at cap, got %v", err)
	}
	c1New, err := pool.Acquire(context.Background(), "v1", true)
	if err != nil {
		t.Fatalf("replacement should claim 2nd slot: %v", err)
	}
	_ = c1.Release()
	_ = c1New.Release()
}

func TestHostLossFailoverAndBootDestroyFailureRecovery(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	provider := newFakeHostProvider(nil, false, "ready")

	var failHost1Boot atomic.Bool
	var failDestroyOnce atomic.Bool
	tracker.setBootHook(func(_ context.Context, hostID string, _ int) error {
		if failHost1Boot.Load() && hostID == "ec2-host-1" {
			return fmt.Errorf("%w: host-1 unreachable", ErrHostUnavailable)
		}
		return nil
	})
	tracker.setDestroyHook(func(_ string) error {
		if failDestroyOnce.CompareAndSwap(true, false) {
			return errors.New("transient destroy failure")
		}
		return nil
	})

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = provider
	cfg.Floor = 2
	cfg.MaxHosts = 2
	cfg.TargetSpares = 0
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	_, _ = pool.Maintain(context.Background())
	if pool.Stats().ReadyHosts != 2 {
		t.Fatalf("ReadyHosts = %d, want 2", pool.Stats().ReadyHosts)
	}

	failHost1Boot.Store(true)
	c1, err := pool.Acquire(context.Background(), "v1", false)
	if err != nil {
		t.Fatalf("Acquire failover: %v", err)
	}
	if c1.HostID() != "ec2-host-2" || pool.Stats().UnhealthyHosts != 1 || pool.Stats().ReadyHosts != 1 {
		t.Fatalf("expected failover to ec2-host-2: host=%s stats=%+v", c1.HostID(), pool.Stats())
	}

	failDestroyOnce.Store(true)
	if err := c1.Release(); err == nil {
		t.Fatal("expected transient destroy failure from Release")
	}
	if st := pool.Stats(); st.ActiveClaims != 0 || st.DestroyFailedSlots != 1 || st.EligibleFreeSlots != 3 {
		t.Fatalf("failed destroy must quarantine slot: %+v", st)
	}

	failHost1Boot.Store(false)
	_, _ = pool.Maintain(context.Background())
	if st := pool.Stats(); st.DestroyFailedSlots != 0 || st.UnhealthyHosts != 0 || st.ReadyHosts != 2 {
		t.Fatalf("Maintain must recover quarantined slot and restore floor=2: %+v", st)
	}

	c2, err := pool.Acquire(context.Background(), "v2", false)
	if err != nil {
		t.Fatalf("Acquire v2: %v", err)
	}
	provider.dropHost(c2.HostID())
	_, _ = pool.Maintain(context.Background())
	if c2.Healthy() || !c2.(*Claim).HostLost() || pool.Stats().ReadyHosts != 2 {
		t.Fatalf("dropped host must mark claim lost and restore floor=2")
	}
	_ = c2.Release()
	_ = pool.Close()
	tracker.assertClean(t)
}

func TestNoIOHoldingGlobalLock(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	provider := newFakeHostProvider(nil, false, "ready")

	var mu sync.Mutex
	checked := map[string]bool{}
	var pool *Pool

	verifyLockFree := func(name string) error {
		_ = pool.Stats()
		done := make(chan struct{})
		go func() {
			_ = pool.Stats()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			return fmt.Errorf("global lock held during %s", name)
		}
		mu.Lock()
		checked[name] = true
		mu.Unlock()
		return nil
	}

	tracker.setBootHook(func(_ context.Context, _ string, _ int) error { return verifyLockFree("boot") })
	tracker.setDestroyHook(func(_ string) error { return verifyLockFree("destroy") })
	provider.launchHook = func(_ string) error { return verifyLockFree("launch_host") }
	provider.termHook = func(_ string) error { return verifyLockFree("terminate_host") }
	provider.listHook = func() error { return verifyLockFree("list_hosts") }

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = provider
	cfg.Floor = 0
	cfg.MaxHosts = 2
	cfg.TargetSpares = 1
	cfg.SurplusWindow = 10 * time.Second
	cfg.Clock = clock.Now
	cfg.Background = false

	var err error
	pool, err = New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	_, _ = pool.Maintain(context.Background())
	c, err := pool.Acquire(context.Background(), "v1", false)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	_, _ = pool.Maintain(context.Background())
	_ = c.Release()
	clock.Advance(10 * time.Second)
	_, _ = pool.Maintain(context.Background())

	for _, name := range []string{"boot", "destroy", "launch_host", "terminate_host", "list_hosts"} {
		if !checked[name] {
			t.Fatalf("callback %s was not exercised", name)
		}
	}
}

func TestConcurrentAcquireReleaseMaintainAndCloseRaces(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	provider := newFakeHostProvider(nil, false, "ready")

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = provider
	cfg.Floor = 1
	cfg.MaxHosts = 2
	cfg.SlotsPerHost = 4
	cfg.TargetSpares = 2
	cfg.MaxQueue = 32
	cfg.Clock = clock.Now
	cfg.Background = true

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	var errMu sync.Mutex
	var errs []error
	recordErr := func(e error) {
		errMu.Lock()
		errs = append(errs, e)
		errMu.Unlock()
	}

	stopMaint := make(chan struct{})
	var maintWG sync.WaitGroup
	maintWG.Add(1)
	go func() {
		defer maintWG.Done()
		for {
			select {
			case <-stopMaint:
				return
			default:
				if _, err := pool.Maintain(context.Background()); err != nil {
					recordErr(err)
				}
				st := pool.Stats()
				if st.CapHosts > st.MaxHosts {
					recordErr(fmt.Errorf("cap exceeded: %d > %d", st.CapHosts, st.MaxHosts))
				}
				time.Sleep(2 * time.Millisecond)
			}
		}
	}()

	var workerWG sync.WaitGroup
	for i := range 6 {
		workerWG.Add(1)
		go func(idx int) {
			defer workerWG.Done()
			for step := range 12 {
				vault := fmt.Sprintf("v-%d-%d", idx, step)
				claim, err := pool.AcquireWithOptions(context.Background(), vault, AcquireOptions{
					Replacing: step%4 == 0,
					Timeout:   durPtr(3 * time.Second),
				})
				if err != nil {
					recordErr(err)
					return
				}
				claim.Touch()
				if step%3 == 0 {
					repl, err := pool.AcquireWithOptions(context.Background(), vault, AcquireOptions{
						Replacing: true,
						Timeout:   durPtr(3 * time.Second),
					})
					if err != nil {
						_ = claim.Release()
						recordErr(err)
						return
					}
					_ = claim.Release()
					_ = repl.Release()
				} else {
					_ = claim.Release()
				}
			}
		}(i)
	}

	workerWG.Wait()
	close(stopMaint)
	maintWG.Wait()
	_ = pool.Close()

	if len(errs) != 0 {
		t.Fatalf("concurrent errors: %v", errs)
	}
	tracker.assertClean(t)
}

func TestCloseInterruptsWaitersAndDestroysLateBoot(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	bootEntered := make(chan struct{})
	bootRelease := make(chan struct{})
	var gateArmed atomic.Bool

	tracker.setBootHook(func(_ context.Context, _ string, _ int) error {
		if gateArmed.CompareAndSwap(true, false) {
			close(bootEntered)
			select {
			case <-bootRelease:
			case <-time.After(3 * time.Second):
				return errors.New("late boot gate timed out")
			}
		}
		return nil
	})

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Floor = 1
	cfg.MaxHosts = 1
	cfg.SlotsPerHost = 2
	cfg.TargetSpares = 0
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_, _ = pool.Maintain(context.Background())
	_, err = pool.Acquire(context.Background(), "v1", false)
	if err != nil {
		t.Fatalf("Acquire v1: %v", err)
	}

	waiterErr := make(chan error, 1)
	go func() {
		_, err := pool.AcquireWithOptions(context.Background(), "v2", AcquireOptions{Timeout: durPtr(5 * time.Second)})
		waiterErr <- err
	}()
	waitUntil(t, 2*time.Second, func() bool { return pool.Stats().QueuedOpens == 1 })

	gateArmed.Store(true)
	bootErr := make(chan error, 1)
	go func() {
		_, err := pool.AcquireWithOptions(context.Background(), "v1", AcquireOptions{Replacing: true, Timeout: durPtr(5 * time.Second)})
		bootErr <- err
	}()
	select {
	case <-bootEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("replacement boot did not enter hook")
	}

	closeDone := make(chan error, 1)
	go func() { closeDone <- pool.Close() }()

	if err := <-waiterErr; !errors.Is(err, ErrClosed) {
		t.Fatalf("waiter expected ErrClosed, got %v", err)
	}
	close(bootRelease)
	if err := <-bootErr; !errors.Is(err, ErrClosed) {
		t.Fatalf("late boot expected ErrClosed, got %v", err)
	}
	if err := <-closeDone; err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := pool.Acquire(context.Background(), "v3", false); !errors.Is(err, ErrClosed) {
		t.Fatalf("post-close Acquire expected ErrClosed, got %v", err)
	}
	tracker.assertClean(t)
}

func TestPlainLaunchAndTerminateProviderWithTerminateRetry(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	var mu sync.Mutex
	tokensByID := map[string]string{}
	var terminated []string
	failFirst := true

	prov := plainProvider{
		launch: func(_ context.Context, token string) (HostInfo, error) {
			mu.Lock()
			defer mu.Unlock()
			id, ok := tokensByID[token]
			if !ok {
				id = fmt.Sprintf("custom-%d", len(tokensByID)+1)
				tokensByID[token] = id
			}
			return HostInfo{HostID: id, State: "ready", ClientToken: token}, nil
		},
		terminate: func(_ context.Context, hostID string) error {
			mu.Lock()
			defer mu.Unlock()
			terminated = append(terminated, hostID)
			if failFirst {
				failFirst = false
				return errors.New("transient terminate error")
			}
			return nil
		},
	}

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = prov
	cfg.Floor = 0
	cfg.MaxHosts = 2
	cfg.TargetSpares = 0
	cfg.SurplusWindow = 60 * time.Second
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	c, err := pool.Acquire(context.Background(), "v1", false)
	if err != nil || c.HostID() != "custom-1" {
		t.Fatalf("expected custom-1, got %v err=%v", c, err)
	}
	_ = c.Release()

	clock.Advance(60 * time.Second)
	_, _ = pool.Maintain(context.Background())
	if st := pool.Stats(); st.TerminatingHosts != 1 || st.CapHosts != 1 || !slices.Equal(terminated, []string{"custom-1"}) {
		t.Fatalf("failed terminate must retain host in terminating state: %+v terminated=%v", st, terminated)
	}

	_, _ = pool.Maintain(context.Background())
	if st := pool.Stats(); st.TerminatingHosts != 0 || st.CapHosts != 0 || st.HostTerminations != 1 || !slices.Equal(terminated, []string{"custom-1", "custom-1"}) {
		t.Fatalf("second Maintain must retry terminate and succeed: %+v terminated=%v", st, terminated)
	}
}

func TestLaunchAndTerminateRacesWithConcurrentReconcile(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	provider := newFakeHostProvider(nil, false, "ready")

	launchPaused := make(chan struct{})
	launchResume := make(chan struct{})

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = &wrappedLaunchProvider{
		base: provider,
		launchFn: func(ctx context.Context, token string) (HostInfo, error) {
			info, err := provider.LaunchHost(ctx, token)
			if err != nil {
				return info, err
			}
			close(launchPaused)
			select {
			case <-launchResume:
			case <-time.After(3 * time.Second):
				return HostInfo{}, errors.New("launch resume timed out")
			}
			return info, nil
		},
	}
	cfg.Floor = 1
	cfg.MaxHosts = 2
	cfg.TargetSpares = 0
	cfg.SurplusWindow = 10 * time.Second
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := pool.Maintain(context.Background())
		done <- err
	}()
	select {
	case <-launchPaused:
	case <-time.After(2 * time.Second):
		t.Fatal("launch did not pause")
	}

	_, _ = pool.Maintain(context.Background())
	if st := pool.Stats(); st.ReadyHosts != 1 || st.HostLaunchesReconciled != 0 {
		t.Fatalf("in-flight launch seen by ListHosts must not count as reconciled orphan: %+v", st)
	}
	close(launchResume)
	if err := <-done; err != nil {
		t.Fatalf("Maintain: %v", err)
	}
	if st := pool.Stats(); st.ReadyHosts != 1 || st.CapHosts != 1 || len(provider.tokensSeen()) != 1 {
		t.Fatalf("unexpected post-race launch stats: %+v", st)
	}
	_ = pool.Close()

	provider2 := newFakeHostProvider(nil, false, "ready")
	termPaused := make(chan struct{})
	termResume := make(chan struct{})
	cfg2 := DefaultConfig()
	cfg2.Boot = tracker.Boot
	cfg2.Provider = &wrappedTermProvider{
		base: provider2,
		termFn: func(ctx context.Context, hostID string) error {
			close(termPaused)
			select {
			case <-termResume:
			case <-time.After(3 * time.Second):
				return errors.New("terminate resume timed out")
			}
			return provider2.TerminateHost(ctx, hostID)
		},
	}
	cfg2.Floor = 0
	cfg2.MaxHosts = 1
	cfg2.TargetSpares = 0
	cfg2.SurplusWindow = 10 * time.Second
	cfg2.Clock = clock.Now
	cfg2.Background = false

	pool2, err := New(cfg2)
	if err != nil {
		t.Fatalf("New pool2: %v", err)
	}
	defer func() { _ = pool2.Close() }()

	c, err := pool2.Acquire(context.Background(), "v1", false)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	_ = c.Release()
	clock.Advance(10 * time.Second)

	done2 := make(chan error, 1)
	go func() {
		_, err := pool2.Maintain(context.Background())
		done2 <- err
	}()
	select {
	case <-termPaused:
	case <-time.After(2 * time.Second):
		t.Fatal("terminate did not pause")
	}

	_, _ = pool2.Maintain(context.Background())
	if st := pool2.Stats(); st.TerminatingHosts != 1 || st.ReadyHosts != 0 {
		t.Fatalf("reconcile must not resurrect TERMINATING host: %+v", st)
	}
	close(termResume)
	if err := <-done2; err != nil {
		t.Fatalf("Maintain pool2: %v", err)
	}
	if st := pool2.Stats(); st.CapHosts != 0 || st.HostTerminations != 1 {
		t.Fatalf("expected completed termination: %+v", st)
	}
}

type wrappedLaunchProvider struct {
	base     *fakeHostProvider
	launchFn func(ctx context.Context, token string) (HostInfo, error)
}

func (w *wrappedLaunchProvider) LaunchHost(ctx context.Context, token string) (HostInfo, error) {
	return w.launchFn(ctx, token)
}
func (w *wrappedLaunchProvider) TerminateHost(ctx context.Context, hostID string) error {
	return w.base.TerminateHost(ctx, hostID)
}
func (w *wrappedLaunchProvider) ListHosts(ctx context.Context) ([]HostInfo, error) {
	return w.base.ListHosts(ctx)
}

type wrappedTermProvider struct {
	base   *fakeHostProvider
	termFn func(ctx context.Context, hostID string) error
}

func (w *wrappedTermProvider) LaunchHost(ctx context.Context, token string) (HostInfo, error) {
	return w.base.LaunchHost(ctx, token)
}
func (w *wrappedTermProvider) TerminateHost(ctx context.Context, hostID string) error {
	return w.termFn(ctx, hostID)
}
func (w *wrappedTermProvider) ListHosts(ctx context.Context) ([]HostInfo, error) {
	return w.base.ListHosts(ctx)
}

func TestRelocationWaitsForHeadroomAndExcludeHostsScalesOut(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	provider := newFakeHostProvider(nil, false, "ready")

	destroyPaused := make(chan struct{})
	destroyResume := make(chan struct{})
	var gateMu sync.Mutex
	var gateGuestID string
	tracker.setDestroyHook(func(gid string) error {
		gateMu.Lock()
		match := gateGuestID != "" && gid == gateGuestID
		gateMu.Unlock()
		if match {
			close(destroyPaused)
			select {
			case <-destroyResume:
			case <-time.After(3 * time.Second):
				return errors.New("destroy resume timed out")
			}
		}
		return nil
	})

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = provider
	cfg.Floor = 1
	cfg.MaxHosts = 2
	cfg.SlotsPerHost = 4
	cfg.TargetSpares = 0
	cfg.DrainHeadroom = 2
	cfg.SurplusWindow = 100 * time.Second
	cfg.Clock = clock.Now
	cfg.Background = false

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	resumed := false
	resumeDestroy := func() {
		if !resumed {
			resumed = true
			close(destroyResume)
		}
	}
	defer func() {
		resumeDestroy()
		_ = pool.Close()
	}()

	_, _ = pool.Maintain(context.Background())
	c1, err := pool.Acquire(context.Background(), "v1", false)
	if err != nil {
		t.Fatalf("Acquire v1: %v", err)
	}
	c1Other, err := pool.AcquireWithOptions(context.Background(), "v1", AcquireOptions{
		Replacing:    true,
		ExcludeHosts: []string{c1.HostID()},
	})
	if err != nil {
		t.Fatalf("Acquire excluding host-1: %v", err)
	}
	if c1.HostID() != "ec2-host-1" || c1Other.HostID() != "ec2-host-2" {
		t.Fatalf("exclude_hosts must scale out host-2: c1=%s other=%s", c1.HostID(), c1Other.HostID())
	}

	c2, _ := pool.Acquire(context.Background(), "v2", false)
	c3, _ := pool.Acquire(context.Background(), "v3", false)
	_ = c1.Release()
	if c2.HostID() != "ec2-host-1" || c3.HostID() != "ec2-host-1" {
		t.Fatalf("expected c2 and c3 packed on host-1: c2=%s c3=%s", c2.HostID(), c3.HostID())
	}

	gateMu.Lock()
	gateGuestID = c3.Guest().(*fakeGuest).id
	gateMu.Unlock()

	relDone := make(chan error, 1)
	go func() { relDone <- c3.Release() }()
	select {
	case <-destroyPaused:
	case <-time.After(2 * time.Second):
		t.Fatal("c3 destroy did not pause")
	}

	clock.Advance(100 * time.Second)
	moves, err := pool.Maintain(context.Background())
	if err != nil || len(moves) != 0 || !slices.Equal(pool.Stats().DrainingHostIDs, []string{"ec2-host-2"}) {
		t.Fatalf("relocation must wait while slot is destroying: moves=%v draining=%v", moves, pool.Stats().DrainingHostIDs)
	}

	resumeDestroy()
	if err := <-relDone; err != nil {
		t.Fatalf("c3 Release: %v", err)
	}
	moves, err = pool.Maintain(context.Background())
	if err != nil || !slices.Equal(moves, []string{"v1"}) {
		t.Fatalf("expected [v1] relocation once headroom freed: moves=%v err=%v", moves, err)
	}

	_ = c2.Release()
	_ = c1Other.Release()
}

func TestParameterValidation(t *testing.T) {
	tracker := newGuestTracker(false)
	cases := []struct {
		name   string
		mutate func(*Config)
	}{
		{"missing boot", func(c *Config) { c.Boot = nil }},
		{"negative floor", func(c *Config) { c.Floor = -1 }},
		{"floor exceeds max", func(c *Config) { c.Floor = 3; c.MaxHosts = 2 }},
		{"zero max hosts", func(c *Config) { c.MaxHosts = 0; c.Floor = 0 }},
		{"zero slots", func(c *Config) { c.SlotsPerHost = 0 }},
		{"negative target spares", func(c *Config) { c.TargetSpares = -1 }},
		{"negative scale out", func(c *Config) { c.ScaleOutThreshold = -1 }},
		{"negative drain headroom", func(c *Config) { c.DrainHeadroom = -1 }},
		{"negative surplus window", func(c *Config) { c.SurplusWindow = -time.Second }},
		{"negative idle timeout", func(c *Config) { c.IdleTimeout = -time.Second }},
		{"negative max queue", func(c *Config) { c.MaxQueue = -1 }},
		{"negative acquire timeout", func(c *Config) { c.AcquireTimeout = -time.Second }},
		{"negative spare lifetime", func(c *Config) { c.SpareLifetime = -time.Second }},
		{"invalid guest spec", func(c *Config) { c.GuestSpec = GuestSpec{MemMiB: 0, VCPUs: 1} }},
		{"host capacity cannot fit guest", func(c *Config) {
			c.HostCapacity = &HostCapacity{Slots: 4, MempoolMiB: 512, VCPUs: 4}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.Boot = tracker.Boot
			tc.mutate(&cfg)
			if _, err := New(cfg); !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("expected ErrInvalidConfig for %s, got %v", tc.name, err)
			}
		})
	}

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Floor = 0
	cfg.Background = false
	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = pool.Close() }()

	if _, err := pool.Acquire(context.Background(), "", false); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("empty vault expected ErrInvalidConfig, got %v", err)
	}
	if _, err := pool.AcquireWithOptions(context.Background(), "v1", AcquireOptions{Timeout: durPtr(-time.Second)}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("negative timeout expected ErrInvalidConfig, got %v", err)
	}
}

type fixedTestProvider struct {
	mu          sync.Mutex
	hosts       []HostInfo
	listErr     error
	listCalls   int
	launchCalls int
	termCalls   int
	listHook    func()
}

func (p *fixedTestProvider) ListHosts(context.Context) ([]HostInfo, error) {
	p.mu.Lock()
	p.listCalls++
	hook, err := p.listHook, p.listErr
	out := make([]HostInfo, len(p.hosts))
	for i, h := range p.hosts {
		out[i] = cloneHostInfo(h)
	}
	p.mu.Unlock()
	if hook != nil {
		hook()
	}
	return out, err
}

func (p *fixedTestProvider) LaunchHost(context.Context, string) (HostInfo, error) {
	p.mu.Lock()
	p.launchCalls++
	p.mu.Unlock()
	return HostInfo{}, ErrHostLaunchRefused
}

func (p *fixedTestProvider) TerminateHost(context.Context, string) error {
	p.mu.Lock()
	p.termCalls++
	p.mu.Unlock()
	return ErrHostLaunchRefused
}

func TestFixedHostsReconcileBeforeAdmissionAndPreserveHeadroom(t *testing.T) {
	clock := newFakeClock(0)
	tracker := newGuestTracker(false)
	cap2 := &HostCapacity{Slots: 2, MempoolMiB: 4096, VCPUs: 2}
	prov := &fixedTestProvider{
		hosts: []HostInfo{
			{HostID: "h1", State: "ready", Capacity: cap2},
			{HostID: "h2", State: "ready", Capacity: cap2},
		},
	}

	cfg := DefaultConfig()
	cfg.Boot = tracker.Boot
	cfg.Provider = prov
	cfg.Floor = 2
	cfg.MaxHosts = 2
	cfg.TargetSpares = 2
	cfg.Clock = clock.Now
	cfg.Background = false
	cfg.FixedHosts = true

	pool, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() {
		_ = pool.CloseWithOptions(context.Background(), CloseOptions{DestroyActive: true, TerminateHosts: true})
	}()

	if _, err := pool.Maintain(context.Background()); err != nil {
		t.Fatalf("Maintain: %v", err)
	}
	if st := pool.Stats(); st.ReadyHosts != 2 || st.ReadySpares != 2 {
		t.Fatalf("expected 2 ready hosts and 2 warm spares, got %+v", st)
	}

	// Acquire one claim on preferred host h1 (leaves 1 warm spare on h1).
	cOnH1, err := pool.Acquire(context.Background(), "v-on-h1", false)
	if err != nil {
		t.Fatalf("Acquire v-on-h1: %v", err)
	}
	if cOnH1.HostID() != "h1" {
		t.Fatalf("expected preferred host h1, got %s", cOnH1.HostID())
	}

	// Kill h1 without calling Maintain; the warm spare on h1 must not be handed out.
	prov.mu.Lock()
	prov.hosts[0].State = "terminated"
	prov.mu.Unlock()

	cSurvivor, err := pool.Acquire(context.Background(), "v-survivor", false)
	if err != nil {
		t.Fatalf("Acquire on survivor failed: %v", err)
	}
	if cSurvivor.HostID() != "h2" {
		t.Fatalf("expected survivor h2 after h1 termination, got %s", cSurvivor.HostID())
	}
	// Ownership of lost claim on h1 must be invalidated.
	if cOnH1.Healthy() {
		t.Fatal("claim on terminated h1 remained healthy")
	}
	committed := false
	if err := cOnH1.Activate(func() error { committed = true; return nil }); !errors.Is(err, ErrHostUnavailable) || committed {
		t.Fatalf("Activate on lost host claim must fail with ErrHostUnavailable without commit: err=%v committed=%v", err, committed)
	}
	_ = cOnH1.Release()

	// Replacement headroom on surviving h2 (1 free slot left) must be preserved even though h1 was removed.
	if _, err := pool.AcquireWithOptions(context.Background(), "v-blocked", AcquireOptions{Timeout: durPtr(25 * time.Millisecond)}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected last slot reserved for replacement headroom, got %v", err)
	}
	cRepl, err := pool.Acquire(context.Background(), "v-survivor", true)
	if err != nil || cRepl.HostID() != "h2" {
		t.Fatalf("expected replacement claim on h2 headroom slot, got claim=%v err=%v", cRepl, err)
	}
	_ = cSurvivor.Release()
	_ = cRepl.Release()

	// ListHosts error must fail closed without handing out spares.
	if _, err := pool.Maintain(context.Background()); err != nil {
		t.Fatalf("Maintain on survivor: %v", err)
	}
	prov.mu.Lock()
	prov.listErr = errors.New("ec2 unreachable")
	prov.mu.Unlock()
	if _, err := pool.Acquire(context.Background(), "v-err", false); !errors.Is(err, ErrCapacity) {
		t.Fatalf("expected ErrCapacity when ListHosts fails, got %v", err)
	}
	prov.mu.Lock()
	prov.listErr = nil
	prov.mu.Unlock()

	// The second admission starts during a list and needs a newer sample.
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	prov.mu.Lock()
	beforeCalls := prov.listCalls
	prov.listHook = func() {
		once.Do(func() {
			close(entered)
			<-release
		})
	}
	prov.mu.Unlock()

	var wg sync.WaitGroup
	errs := make([]error, 2)
	claims := make([]hosted.Claim, 2)
	wg.Add(1)
	go func() {
		defer wg.Done()
		claims[0], errs[0] = pool.Acquire(context.Background(), "v-c1", true)
	}()
	<-entered
	wg.Add(1)
	go func() {
		defer wg.Done()
		claims[1], errs[1] = pool.Acquire(context.Background(), "v-c2", true)
	}()
	time.Sleep(25 * time.Millisecond)
	close(release)
	wg.Wait()

	prov.mu.Lock()
	prov.listHook = nil
	deltaCalls := prov.listCalls - beforeCalls
	prov.mu.Unlock()
	if deltaCalls != 2 {
		t.Fatalf("expected a fresh inventory for the later admission, got %d calls", deltaCalls)
	}
	for i, c := range claims {
		if errs[i] != nil {
			t.Fatalf("concurrent acquire %d failed: %v", i, errs[i])
		}
		_ = c.Release()
	}

	// All fixed hosts dead fails closed immediately with ErrCapacity.
	prov.mu.Lock()
	prov.hosts[1].State = "unhealthy"
	prov.mu.Unlock()
	if _, err := pool.Acquire(context.Background(), "v-none", false); !errors.Is(err, ErrCapacity) {
		t.Fatalf("expected immediate ErrCapacity when all fixed hosts dead, got %v", err)
	}

	if err := pool.CloseWithOptions(context.Background(), CloseOptions{DestroyActive: true, TerminateHosts: true}); err != nil {
		t.Fatalf("CloseWithOptions: %v", err)
	}
	prov.mu.Lock()
	launches, terms := prov.launchCalls, prov.termCalls
	prov.mu.Unlock()
	if launches != 0 || terms != 0 {
		t.Fatalf("fixed hosts must never launch or terminate: launches=%d terms=%d", launches, terms)
	}
}

func TestFixedPoolSharesMaintenanceAcrossVaults(t *testing.T) {
	clock := newFakeClock(0)
	provider := &fixedTestProvider{hosts: []HostInfo{{HostID: "primary", State: "ready"}}}
	cfg := DefaultConfig()
	cfg.Provider, cfg.FixedHosts, cfg.Clock = provider, true, clock.Now
	cfg.Boot = newGuestTracker(false).Boot
	cfg.Background = false
	pool, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for range 128 {
		if _, err := pool.Maintain(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if provider.listCalls != 1 {
		t.Fatalf("one tick across 128 controllers made %d requests", provider.listCalls)
	}
	provider.hosts[0].State = "terminated"
	if _, err := pool.Acquire(t.Context(), "vault", false); !errors.Is(err, ErrCapacity) {
		t.Fatal("stale host admitted", err)
	}
	if provider.listCalls != 2 {
		t.Fatal("admission skipped fresh inventory")
	}
	clock.Advance(30 * time.Second)
	if _, err := pool.Maintain(t.Context()); err != nil || provider.listCalls != 3 {
		t.Fatal("maintenance didn't resume", err, provider.listCalls)
	}
}

func TestFixedAdmissionCanCancelBehindInventory(t *testing.T) {
	provider := &fixedTestProvider{hosts: []HostInfo{{HostID: "primary", State: "ready"}}}
	cfg := DefaultConfig()
	cfg.Provider, cfg.FixedHosts, cfg.Background = provider, true, false
	cfg.Boot = newGuestTracker(false).Boot
	pool, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	provider.listHook = func() { once.Do(func() { close(entered); <-release }) }
	go func() { defer close(done); _, _ = pool.Maintain(t.Context()) }()
	<-entered
	defer func() { close(release); <-done }()
	result := make(chan error, 1)
	go func() {
		_, err := pool.AcquireWithOptions(t.Context(), "other", AcquireOptions{Timeout: durPtr(25 * time.Millisecond)})
		result <- err
	}()
	select {
	case err := <-result:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Error("acquire timeout excluded inventory wait")
	}
}

func TestCanceledFixedBootKeepsSlotUntilRemoteStop(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tracker := newGuestTracker(false)
	tracker.setBootHook(func(context.Context, string, int) error {
		cancel()
		return nil // Successful boot raced cancellation.
	})
	release := make(chan struct{})
	tracker.setDestroyHook(func(string) error { <-release; return nil })
	cfg := DefaultConfig()
	cfg.Boot, cfg.FixedHosts, cfg.TargetSpares = tracker.Boot, true, 0
	cfg.Provider = &fixedTestProvider{hosts: []HostInfo{{HostID: "primary", State: "ready"}}}
	pool, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		close(release)
		if err := pool.Close(); err != nil {
			t.Error(err)
		}
		tracker.assertClean(t)
	}()
	result := make(chan error, 1)
	go func() {
		_, err := pool.Acquire(ctx, "a", false)
		result <- err
	}()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) || pool.Stats().DestroyingSlots != 1 {
			t.Fatal("canceled admission lost ownership of cleanup", err, pool.Stats())
		}
	case <-time.After(time.Second):
		t.Error("canceled admission waited for remote stop")
	}
}

func TestQueuedAdmissionRechecksSpareAfterHostLoss(t *testing.T) {
	for _, overlap := range []bool{false, true} {
		t.Run(fmt.Sprintf("overlap-%t", overlap), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { queuedHostLoss(t, overlap) })
		})
	}
}

func queuedHostLoss(t *testing.T, overlap bool) {
	cap2 := &HostCapacity{Slots: 2, MempoolMiB: 4096, VCPUs: 2}
	prov := &fixedTestProvider{hosts: []HostInfo{
		{HostID: "a", State: "ready", Capacity: cap2},
		{HostID: "b", State: "ready", Capacity: cap2},
	}}
	cfg := DefaultConfig()
	cfg.FixedHosts, cfg.Background, cfg.Provider = true, false, prov
	cfg.Boot = newGuestTracker(false).Boot
	p, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err = p.Maintain(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Leave only a warm spare on A, reserved for replacements.
	first, err := p.Acquire(t.Context(), "one", false)
	if err != nil || first.HostID() != "a" {
		t.Fatal(first, err)
	}
	var held []*Claim
	for _, vault := range []string{"two", "three"} {
		c, err := p.AcquireWithOptions(t.Context(), vault, AcquireOptions{ExcludeHosts: []string{"a"}})
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
	}
	time.Sleep(31 * time.Second) // Advance virtual time past the maintenance interval.
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	got := make(chan string, 1)
	go func() {
		c, err := p.Acquire(ctx, "queued", false)
		if err != nil {
			got <- err.Error()
			return
		}
		got <- c.HostID()
	}()
	synctest.Wait()
	if p.Stats().QueuedOpens != 1 {
		t.Fatal("expected queued admission")
	}
	// Hold back a maintenance response that still shows both hosts alive.
	release := make(chan struct{})
	if overlap {
		sampled := make(chan struct{})
		var once sync.Once
		prov.listHook = func() { once.Do(func() { close(sampled); <-release }) }
		go func() { _, _ = p.Maintain(ctx) }()
		<-sampled
	}
	prov.mu.Lock()
	prov.hosts[0].State = "terminated"
	prov.mu.Unlock()
	for _, c := range held {
		if err := c.Release(); err != nil {
			t.Fatal(err)
		}
	}
	synctest.Wait()
	close(release)
	synctest.Wait()
	if id := <-got; id != "b" || first.Healthy() {
		t.Fatalf("queued assignment used stale inventory: %s", id)
	}
}

func TestAdmissionsShareCheckStartedAfterBothArrive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		prov := &fixedTestProvider{hosts: []HostInfo{{HostID: "only", State: "ready"}}}
		release := make(chan struct{})
		var first sync.Once
		prov.listHook = func() { first.Do(func() { <-release }) }
		cfg := DefaultConfig()
		cfg.TargetSpares = 0
		cfg.FixedHosts, cfg.Background, cfg.Provider = true, false, prov
		cfg.Boot = newGuestTracker(false).Boot
		p, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		// Both admissions arrive during maintenance. They need one newer
		// sample between them, regardless of which reaches the gate first.
		go func() { _, _ = p.Maintain(t.Context()) }()
		synctest.Wait()
		results := make(chan error, 2)
		for _, id := range []string{"first", "second"} {
			go func() { _, err := p.Acquire(t.Context(), id, false); results <- err }()
		}
		synctest.Wait()
		close(release)
		synctest.Wait()
		for range 2 {
			if err := <-results; err != nil {
				t.Fatal(err)
			}
		}
		if prov.listCalls != 2 {
			t.Fatalf("expected maintenance and one shared fresh check, got %d", prov.listCalls)
		}
	})
}
