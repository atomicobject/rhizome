package trials_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/trials"
)

type stubBackend struct {
	mu         sync.Mutex
	startFn    func(ctx context.Context, vault string) (string, error)
	stopFn     func(ctx context.Context, handle string) error
	loseFn     func(ctx context.Context, handle string) error
	healthyFn  func(ctx context.Context, handle string) (bool, error)
	hostsFn    func(ctx context.Context) ([]string, error)
	floorFn    func(ctx context.Context, count int) ([]string, error)
	startCalls []string
	stopCalls  []string
	loseCalls  []string
	healthyCnt int
}

func (b *stubBackend) Start(ctx context.Context, vault string) (string, error) {
	b.mu.Lock()
	b.startCalls = append(b.startCalls, vault)
	fn := b.startFn
	b.mu.Unlock()
	if fn != nil {
		return fn(ctx, vault)
	}
	return "task-" + vault, nil
}

func (b *stubBackend) Stop(ctx context.Context, handle string) error {
	b.mu.Lock()
	b.stopCalls = append(b.stopCalls, handle)
	fn := b.stopFn
	b.mu.Unlock()
	if fn != nil {
		return fn(ctx, handle)
	}
	return nil
}

func (b *stubBackend) Lose(ctx context.Context, handle string) error {
	b.mu.Lock()
	b.loseCalls = append(b.loseCalls, handle)
	fn := b.loseFn
	b.mu.Unlock()
	if fn != nil {
		return fn(ctx, handle)
	}
	return nil
}

func (b *stubBackend) Healthy(ctx context.Context, handle string) (bool, error) {
	b.mu.Lock()
	b.healthyCnt++
	fn := b.healthyFn
	b.mu.Unlock()
	if fn != nil {
		return fn(ctx, handle)
	}
	return true, nil
}

func (b *stubBackend) Hosts(ctx context.Context) ([]string, error) {
	b.mu.Lock()
	fn := b.hostsFn
	b.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	return nil, nil
}

func (b *stubBackend) Floor(ctx context.Context, count int) ([]string, error) {
	b.mu.Lock()
	fn := b.floorFn
	b.mu.Unlock()
	if fn != nil {
		return fn(ctx, count)
	}
	return nil, nil
}

type stubAuthorizer struct {
	mu       sync.Mutex
	authFn   func(ctx context.Context, subject, vault, op string) error
	revokeFn func(ctx context.Context, subject string) error
	calls    []string
}

func (a *stubAuthorizer) Authorize(ctx context.Context, subject, vault, op string) error {
	a.mu.Lock()
	a.calls = append(a.calls, subject+":"+vault+":"+op)
	fn := a.authFn
	a.mu.Unlock()
	if fn != nil {
		return fn(ctx, subject, vault, op)
	}
	return nil
}

func (a *stubAuthorizer) Revoke(ctx context.Context, subject string) error {
	a.mu.Lock()
	fn := a.revokeFn
	a.mu.Unlock()
	if fn != nil {
		return fn(ctx, subject)
	}
	return nil
}

type stubFleetReader struct {
	mu    sync.Mutex
	reqFn func(ctx context.Context, subject, op, value string, check hosted.Authorize) (hosted.Reply, error)
	calls int
}

func (r *stubFleetReader) Request(ctx context.Context, subject, op, value string, check hosted.Authorize) (hosted.Reply, error) {
	r.mu.Lock()
	r.calls++
	fn := r.reqFn
	r.mu.Unlock()
	if fn != nil {
		return fn(ctx, subject, op, value, check)
	}
	return hosted.Reply{Handles: []string{"opaque"}}, nil
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func TestFleetColdDenialAndStaleReadDoNotLaunch(t *testing.T) {
	t.Parallel()
	backend := &stubBackend{}
	auth := &stubAuthorizer{
		authFn: func(_ context.Context, _, _, _ string) error { return hosted.ErrDenied },
	}
	reader := &stubFleetReader{}
	fleet, err := trials.NewFleet(trials.FleetConfig{
		Backend:  backend,
		Identity: auth,
		Vaults:   []string{"a", "b"},
		Connect: func(_ context.Context, _ string, _ int64, _ hosted.Authorize) (trials.FleetReader, error) {
			return reader, nil
		},
		Idle: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := fleet.Request(t.Context(), "u1", "a", "search", "term"); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied, got %v", err)
	}
	auth.mu.Lock()
	auth.authFn = nil
	auth.mu.Unlock()
	if _, err := fleet.Request(t.Context(), "u1", "a", "read", "id"); !errors.Is(err, trials.ErrStaleHandle) {
		t.Fatalf("expected ErrStaleHandle, got %v", err)
	}
	if len(backend.startCalls) != 0 {
		t.Fatalf("backend.Start should not be called, got %v", backend.startCalls)
	}
}

func TestFleetCoalescesAndExpires(t *testing.T) {
	t.Parallel()
	clk := newFakeClock()
	backend := &stubBackend{}
	auth := &stubAuthorizer{}
	reader := &stubFleetReader{}
	fleet, err := trials.NewFleet(trials.FleetConfig{
		Backend:  backend,
		Identity: auth,
		Vaults:   []string{"a", "b"},
		Connect: func(_ context.Context, _ string, _ int64, _ hosted.Authorize) (trials.FleetReader, error) {
			return reader, nil
		},
		Idle:  5 * time.Second,
		Clock: clk.Now,
	})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make([]error, 16)
	for i := range 16 {
		user := "u1"
		if i%2 == 1 {
			user = "u2"
		}
		wg.Add(1)
		go func(idx int, subj string) {
			defer wg.Done()
			reply, reqErr := fleet.Request(t.Context(), subj, "a", "search", "term")
			if reqErr != nil {
				errs[idx] = reqErr
				return
			}
			if len(reply.Handles) != 1 || reply.Handles[0] != "opaque" {
				errs[idx] = errors.New("unexpected handle")
			}
		}(i, user)
	}
	wg.Wait()
	for _, e := range errs {
		if e != nil {
			t.Fatalf("concurrent search failed: %v", e)
		}
	}
	if len(backend.startCalls) != 1 || backend.startCalls[0] != "a" {
		t.Fatalf("expected single start for vault a, got %v", backend.startCalls)
	}

	if err := fleet.Revoke(t.Context(), "u1"); err != nil {
		t.Fatal(err)
	}
	if _, err := fleet.Request(t.Context(), "u1", "a", "search", "term"); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("revoked user should be denied, got %v", err)
	}
	if _, err := fleet.Request(t.Context(), "u2", "a", "search", "term"); err != nil {
		t.Fatalf("peer u2 should retain access: %v", err)
	}

	clk.Advance(5 * time.Second)
	if err := fleet.Expire(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := fleet.Expire(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(backend.stopCalls) != 1 || backend.stopCalls[0] != "task-a" {
		t.Fatalf("expected single stop(task-a), got %v", backend.stopCalls)
	}
	snap, _ := fleet.LeaseSnapshot("a")
	if snap.State != trials.LeaseAbsent {
		t.Fatalf("expected LeaseAbsent, got %s", snap.State)
	}
}

func TestFleetRevokeDuringLaunch(t *testing.T) {
	t.Parallel()
	backend := &stubBackend{}
	auth := &stubAuthorizer{}
	connectCalls := 0
	var fleet *trials.Fleet
	backend.startFn = func(ctx context.Context, _ string) (string, error) {
		_ = fleet.Revoke(ctx, "u1")
		return "late", nil
	}
	var err error
	fleet, err = trials.NewFleet(trials.FleetConfig{
		Backend:  backend,
		Identity: auth,
		Vaults:   []string{"a"},
		Connect: func(_ context.Context, _ string, _ int64, _ hosted.Authorize) (trials.FleetReader, error) {
			connectCalls++
			return &stubFleetReader{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := fleet.Request(t.Context(), "u1", "a", "search", "term"); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied after mid-launch revoke, got %v", err)
	}
	if connectCalls != 0 {
		t.Fatalf("connect must not run after revoke, got %d", connectCalls)
	}
	if len(backend.stopCalls) != 1 || backend.stopCalls[0] != "late" {
		t.Fatalf("started handle must be stopped, got %v", backend.stopCalls)
	}
}

func TestFleetLateResultNotReturned(t *testing.T) {
	t.Parallel()
	backend := &stubBackend{}
	auth := &stubAuthorizer{}
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	reader := &stubFleetReader{
		reqFn: func(_ context.Context, _, _, _ string, _ hosted.Authorize) (hosted.Reply, error) {
			once.Do(func() {
				close(entered)
				<-release
			})
			return hosted.Reply{Handles: []string{"late"}}, nil
		},
	}
	fleet, err := trials.NewFleet(trials.FleetConfig{
		Backend:  backend,
		Identity: auth,
		Vaults:   []string{"a"},
		Connect: func(_ context.Context, _ string, _ int64, _ hosted.Authorize) (trials.FleetReader, error) {
			return reader, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	errCh := make(chan error, 1)
	go func() {
		_, reqErr := fleet.Request(t.Context(), "u1", "a", "search", "term")
		errCh <- reqErr
	}()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for reader.Request")
	}
	fleet.Invalidate("a")
	if err := fleet.Expire(t.Context()); err != nil {
		t.Fatal(err)
	}
	close(release)

	if err := <-errCh; !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected late result fenced with ErrDenied, got %v", err)
	}
	if err := fleet.Expire(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(backend.stopCalls) != 1 {
		t.Fatalf("expected stop count 1, got %d", len(backend.stopCalls))
	}
	if _, err := fleet.Request(t.Context(), "u1", "a", "search", "term"); err != nil {
		t.Fatalf("expected relaunch after expire, got %v", err)
	}
	if len(backend.startCalls) != 2 {
		t.Fatalf("expected start count 2, got %d", len(backend.startCalls))
	}
}

func TestFleetActiveReaderChecksAccessWithoutHostManagementCalls(t *testing.T) {
	t.Parallel()
	clk := newFakeClock()
	backend := &stubBackend{}
	auth := &stubAuthorizer{}
	reader := &stubFleetReader{}
	fleet, err := trials.NewFleet(trials.FleetConfig{
		Backend:  backend,
		Identity: auth,
		Vaults:   []string{"a"},
		Connect: func(_ context.Context, _ string, _ int64, _ hosted.Authorize) (trials.FleetReader, error) {
			return reader, nil
		},
		Clock: clk.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fleet.Request(t.Context(), "u1", "a", "search", "term"); err != nil {
		t.Fatal(err)
	}
	auth.mu.Lock()
	auth.calls = nil
	auth.mu.Unlock()
	if _, err := fleet.Request(t.Context(), "u2", "a", "search", "term"); err != nil {
		t.Fatal(err)
	}
	if len(auth.calls) == 0 || auth.calls[len(auth.calls)-1] != "u2:a:search" {
		t.Fatalf("expected u2 authorize call, got %v", auth.calls)
	}
	if backend.healthyCnt != 0 {
		t.Fatalf("healthy probe should not fire before idle threshold, got %d", backend.healthyCnt)
	}
}

func TestFleetHostLostSearchCanRecover(t *testing.T) {
	t.Parallel()
	clk := newFakeClock()
	backend := &stubBackend{}
	auth := &stubAuthorizer{}
	reader := &stubFleetReader{}
	var gens []int64
	fleet, err := trials.NewFleet(trials.FleetConfig{
		Backend:  backend,
		Identity: auth,
		Vaults:   []string{"a"},
		Connect: func(_ context.Context, _ string, gen int64, _ hosted.Authorize) (trials.FleetReader, error) {
			gens = append(gens, gen)
			return reader, nil
		},
		Clock: clk.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fleet.Request(t.Context(), "u1", "a", "search", "term"); err != nil {
		t.Fatal(err)
	}
	clk.Advance(45 * time.Second)
	backend.healthyFn = func(_ context.Context, _ string) (bool, error) { return false, nil }
	if _, err := fleet.Request(t.Context(), "u1", "a", "search", "term"); err != nil {
		t.Fatalf("search should recover after host loss: %v", err)
	}
	if len(gens) != 2 || gens[1] <= gens[0] {
		t.Fatalf("expected monotonically increasing generation on reconnect, got %v", gens)
	}
}

func TestFleetStopFailureFencesUntilReconciled(t *testing.T) {
	t.Parallel()
	backend := &stubBackend{}
	auth := &stubAuthorizer{}
	reader := &stubFleetReader{}
	fleet, err := trials.NewFleet(trials.FleetConfig{
		Backend:  backend,
		Identity: auth,
		Vaults:   []string{"a"},
		Connect: func(_ context.Context, _ string, _ int64, _ hosted.Authorize) (trials.FleetReader, error) {
			return reader, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fleet.Request(t.Context(), "u1", "a", "search", "term"); err != nil {
		t.Fatal(err)
	}
	backend.stopFn = func(_ context.Context, _ string) error { return errors.New("stop failed") }
	if err := fleet.Drain(t.Context(), "a"); err == nil {
		t.Fatal("expected drain failure")
	}
	if _, err := fleet.Request(t.Context(), "u1", "a", "search", "term"); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("fenced lease must deny requests, got %v", err)
	}
	backend.stopFn = nil
	if err := fleet.Expire(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := fleet.Request(t.Context(), "u1", "a", "search", "term"); err != nil {
		t.Fatalf("reconciled lease should relaunch: %v", err)
	}
	if len(backend.startCalls) != 2 {
		t.Fatalf("expected 2 starts, got %d", len(backend.startCalls))
	}
}

func TestFleetDriverDeadlineAndAutomaticIdleRetirement(t *testing.T) {
	t.Parallel()
	clk := newFakeClock()
	backend := &stubBackend{}
	auth := &stubAuthorizer{}
	reader := &stubFleetReader{
		reqFn: func(_ context.Context, _, _, _ string, _ hosted.Authorize) (hosted.Reply, error) {
			clk.Advance(400 * time.Second)
			return hosted.Reply{Handles: []string{"late"}}, nil
		},
	}
	fleet, err := trials.NewFleet(trials.FleetConfig{
		Backend:  backend,
		Identity: auth,
		Vaults:   []string{"a"},
		Connect: func(_ context.Context, _ string, _ int64, _ hosted.Authorize) (trials.FleetReader, error) {
			return reader, nil
		},
		Clock: clk.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fleet.Request(t.Context(), "u1", "a", "search", "term"); !errors.Is(err, trials.ErrDeadlineExceeded) {
		t.Fatalf("expected deadline error, got %v", err)
	}

	clk2 := newFakeClock()
	retired := make(chan struct{})
	backend2 := &stubBackend{
		stopFn: func(_ context.Context, _ string) error {
			close(retired)
			return nil
		},
	}
	fleet2, err := trials.NewFleet(trials.FleetConfig{
		Backend:  backend2,
		Identity: &stubAuthorizer{},
		Vaults:   []string{"a"},
		Connect: func(_ context.Context, _ string, _ int64, _ hosted.Authorize) (trials.FleetReader, error) {
			return &stubFleetReader{}, nil
		},
		Idle:  5 * time.Second,
		Clock: clk2.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fleet2.Request(t.Context(), "u1", "a", "search", "term"); err != nil {
		t.Fatal(err)
	}
	stopMaintain := fleet2.Maintain(t.Context(), 10*time.Millisecond)
	clk2.Advance(6 * time.Second)
	select {
	case <-retired:
	case <-time.After(2 * time.Second):
		t.Fatal("idle reader was not retired automatically")
	}
	if err := stopMaintain(); err != nil {
		t.Fatalf("maintain exited with error: %v", err)
	}
	if len(backend2.stopCalls) != 1 {
		t.Fatalf("expected 1 stop call, got %d", len(backend2.stopCalls))
	}
}

func TestFleetFailedRemoteRevokeStillFencesLocally(t *testing.T) {
	t.Parallel()
	backend := &stubBackend{}
	auth := &stubAuthorizer{
		authFn: func(_ context.Context, subject, vault, _ string) error {
			if subject == "u2" && vault == "beta" {
				return hosted.ErrDenied
			}
			return nil
		},
		revokeFn: func(_ context.Context, _ string) error {
			return errors.New("authorizer Lambda continued to allow")
		},
	}
	reader := &stubFleetReader{
		reqFn: func(ctx context.Context, _, op, _ string, check hosted.Authorize) (hosted.Reply, error) {
			if err := check(ctx); err != nil {
				return hosted.Reply{}, err
			}
			if op == "search" {
				return hosted.Reply{Handles: []string{"opaque"}}, nil
			}
			return hosted.Reply{Body: []byte("synthetic")}, nil
		},
	}
	fleet, err := trials.NewFleet(trials.FleetConfig{
		Backend:  backend,
		Identity: auth,
		Vaults:   []string{"alpha", "beta"},
		Connect: func(_ context.Context, _ string, _ int64, _ hosted.Authorize) (trials.FleetReader, error) {
			return reader, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := fleet.Request(t.Context(), "u2", "beta", "search", "term"); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected u2 denied on beta, got %v", err)
	}
	if len(backend.startCalls) != 0 {
		t.Fatalf("denied user must not start reader")
	}
	if _, err := fleet.Request(t.Context(), "u1", "beta", "search", "term"); err != nil {
		t.Fatal(err)
	}
	if err := fleet.Revoke(t.Context(), "u1"); err == nil {
		t.Fatal("expected remote revoke error to surface")
	}
	callsBefore := len(auth.calls)
	if _, err := fleet.Request(t.Context(), "u1", "beta", "read", "opaque"); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("locally fenced u1 must be denied even when remote revoke failed, got %v", err)
	}
	if len(auth.calls) != callsBefore {
		t.Fatalf("locally fenced subject should not reach remote authorizer")
	}
	reply, err := fleet.Request(t.Context(), "u3", "beta", "read", "opaque")
	if err != nil || string(reply.Body) != "synthetic" {
		t.Fatalf("peer u3 should retain read access: reply=%q err=%v", reply.Body, err)
	}
	if err := fleet.Drain(t.Context(), "beta"); err != nil {
		t.Fatal(err)
	}
}

func TestFleetHostLostReadReturnsStaleWithoutRelaunch(t *testing.T) {
	t.Parallel()
	clk := newFakeClock()
	backend := &stubBackend{}
	fleet, err := trials.NewFleet(trials.FleetConfig{
		Backend:  backend,
		Identity: &stubAuthorizer{},
		Vaults:   []string{"a"},
		Connect: func(_ context.Context, _ string, _ int64, _ hosted.Authorize) (trials.FleetReader, error) {
			return &stubFleetReader{}, nil
		},
		Clock: clk.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fleet.Request(t.Context(), "u1", "a", "search", "term"); err != nil {
		t.Fatal(err)
	}
	clk.Advance(45 * time.Second)
	backend.healthyFn = func(_ context.Context, _ string) (bool, error) { return false, nil }
	if _, err := fleet.Request(t.Context(), "u1", "a", "read", "opaque"); !errors.Is(err, trials.ErrStaleHandle) {
		t.Fatalf("expected ErrStaleHandle on lost host read, got %v", err)
	}
	if len(backend.startCalls) != 1 {
		t.Fatalf("lost host read must not relaunch reader, starts=%d", len(backend.startCalls))
	}
}

func TestFleetMaintainErrorInvalidatesAllVaults(t *testing.T) {
	t.Parallel()
	clk := newFakeClock()
	failed := make(chan struct{})
	var once sync.Once
	backend := &stubBackend{
		stopFn: func(_ context.Context, _ string) error {
			once.Do(func() { close(failed) })
			return errors.New("backend stop boom")
		},
	}
	fleet, err := trials.NewFleet(trials.FleetConfig{
		Backend:  backend,
		Identity: &stubAuthorizer{},
		Vaults:   []string{"a", "b"},
		Connect: func(_ context.Context, _ string, _ int64, _ hosted.Authorize) (trials.FleetReader, error) {
			return &stubFleetReader{}, nil
		},
		Idle:  5 * time.Second,
		Clock: clk.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fleet.Request(t.Context(), "u1", "a", "search", "term"); err != nil {
		t.Fatal(err)
	}
	stop := fleet.Maintain(t.Context(), 10*time.Millisecond)
	clk.Advance(6 * time.Second)
	select {
	case <-failed:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for maintain stop attempt")
	}
	if err := stop(); err == nil {
		t.Fatal("expected Maintain stop to return cleanup failure")
	}
	for _, vault := range []string{"a", "b"} {
		snap, _ := fleet.LeaseSnapshot(vault)
		if snap.State != trials.LeaseDraining {
			t.Fatalf("vault %s should be invalidated to draining on sweep failure, got %s", vault, snap.State)
		}
	}
}
