package warmpool

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(initialSeconds float64) *fakeClock {
	ns := int64(initialSeconds * float64(time.Second))
	return &fakeClock{now: time.Unix(0, ns).UTC()}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return c.now
}

func (c *fakeClock) SetSeconds(seconds float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = time.Unix(0, int64(seconds*float64(time.Second))).UTC()
}

type slotKey struct {
	hostID string
	slot   int
}

type fakeGuest struct {
	id       string
	hostID   string
	slot     int
	alive    atomic.Bool
	tracker  *guestTracker
	revision string
}

func (g *fakeGuest) Recipient() (string, string) { return g.id, g.id }
func (g *fakeGuest) Alive() bool                 { return g.alive.Load() }
func (g *fakeGuest) Open(_ context.Context, a hosted.Assignment, auth hosted.Authorize) error {
	if auth != nil {
		if err := auth(context.Background()); err != nil {
			return err
		}
	}
	g.revision = a.Revision
	return nil
}
func (g *fakeGuest) Request(_ context.Context, _, _, _ string, auth hosted.Authorize) (hosted.Reply, error) {
	if auth != nil {
		if err := auth(context.Background()); err != nil {
			return hosted.Reply{}, err
		}
	}
	return hosted.Reply{Body: []byte(g.revision)}, nil
}
func (g *fakeGuest) Metrics() hosted.Metrics { return hosted.Metrics{} }
func (g *fakeGuest) Close() error            { return g.tracker.destroy(g.id, g) }

// opaqueValueGuest intentionally contains a slice so interface equality would panic if attempted.
type opaqueValueGuest struct {
	id      string
	tags    []string
	alive   *atomic.Bool
	tracker *guestTracker
}

func (g opaqueValueGuest) Recipient() (string, string) { return g.id, g.id }
func (g opaqueValueGuest) Alive() bool                 { return g.alive.Load() }
func (g opaqueValueGuest) Open(context.Context, hosted.Assignment, hosted.Authorize) error {
	return nil
}
func (g opaqueValueGuest) Request(context.Context, string, string, string, hosted.Authorize) (hosted.Reply, error) {
	return hosted.Reply{}, nil
}
func (g opaqueValueGuest) Metrics() hosted.Metrics { return hosted.Metrics{} }
func (g opaqueValueGuest) Close() error            { return g.tracker.destroy(g.id, g) }

type guestTracker struct {
	mu             sync.Mutex
	uncomparable   bool
	seq            int
	bootCalls      []slotKey
	destroyCalls   []string
	liveBySlot     map[slotKey]string
	liveIDs        map[string]struct{}
	slotCollisions []slotKey
	doubleDestroys []string
	bootHook       func(ctx context.Context, hostID string, slot int) error
	destroyHook    func(guestID string) error
}

func newGuestTracker(uncomparable bool) *guestTracker {
	return &guestTracker{
		uncomparable: uncomparable,
		liveBySlot:   make(map[slotKey]string),
		liveIDs:      make(map[string]struct{}),
	}
}

func (t *guestTracker) Boot(ctx context.Context, hostID string, slot int) (hosted.Guest, error) {
	t.mu.Lock()
	hook := t.bootHook
	t.mu.Unlock()
	if hook != nil {
		if err := hook(ctx, hostID, slot); err != nil {
			return nil, err
		}
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.seq++
	gid := fmt.Sprintf("guest-%d@%s:%d", t.seq, hostID, slot)
	key := slotKey{hostID: hostID, slot: slot}
	if _, exists := t.liveBySlot[key]; exists {
		t.slotCollisions = append(t.slotCollisions, key)
	}
	t.liveBySlot[key] = gid
	t.liveIDs[gid] = struct{}{}
	t.bootCalls = append(t.bootCalls, key)

	if t.uncomparable {
		alive := &atomic.Bool{}
		alive.Store(true)
		return opaqueValueGuest{id: gid, tags: []string{hostID}, alive: alive, tracker: t}, nil
	}
	g := &fakeGuest{id: gid, hostID: hostID, slot: slot, tracker: t}
	g.alive.Store(true)
	return g, nil
}

func (t *guestTracker) destroy(gid string, _ hosted.Guest) error {
	t.mu.Lock()
	hook := t.destroyHook
	t.mu.Unlock()
	if hook != nil {
		if err := hook(gid); err != nil {
			return err
		}
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.destroyCalls = append(t.destroyCalls, gid)
	if _, exists := t.liveIDs[gid]; !exists {
		t.doubleDestroys = append(t.doubleDestroys, gid)
		return nil
	}
	delete(t.liveIDs, gid)
	for key, val := range t.liveBySlot {
		if val == gid {
			delete(t.liveBySlot, key)
			break
		}
	}
	return nil
}

func (t *guestTracker) setBootHook(fn func(ctx context.Context, hostID string, slot int) error) {
	t.mu.Lock()
	t.bootHook = fn
	t.mu.Unlock()
}

func (t *guestTracker) setDestroyHook(fn func(guestID string) error) {
	t.mu.Lock()
	t.destroyHook = fn
	t.mu.Unlock()
}

func (t *guestTracker) assertClean(tb testing.TB) {
	tb.Helper()
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.liveIDs) != 0 {
		tb.Fatalf("leaked live guests: %v", t.liveIDs)
	}
	if len(t.slotCollisions) != 0 {
		tb.Fatalf("slot collisions observed: %v", t.slotCollisions)
	}
	if len(t.doubleDestroys) != 0 {
		tb.Fatalf("double destroys observed: %v", t.doubleDestroys)
	}
}

func (t *guestTracker) bootCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.bootCalls)
}

func (t *guestTracker) destroyCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.destroyCalls)
}

type fakeHostProvider struct {
	mu           sync.Mutex
	capacity     *HostCapacity
	asyncTerm    bool
	initialState string
	seq          int
	byToken      map[string]string
	hosts        map[string]HostInfo
	launchTokens []string
	termCalls    []string
	listCalls    int
	launchHook   func(clientToken string) error
	termHook     func(hostID string) error
	listHook     func() error
	lostAfter    bool
	lostBefore   bool
	refuseNext   bool
	failNextTerm bool
	failList     bool
}

var (
	_ HostProvider = (*fakeHostProvider)(nil)
	_ HostLister   = (*fakeHostProvider)(nil)
)

func newFakeHostProvider(capacity *HostCapacity, asyncTerm bool, initialState string) *fakeHostProvider {
	if initialState == "" {
		initialState = "ready"
	}
	return &fakeHostProvider{
		capacity:     cloneCapacity(capacity),
		asyncTerm:    asyncTerm,
		initialState: initialState,
		byToken:      make(map[string]string),
		hosts:        make(map[string]HostInfo),
	}
}

func (f *fakeHostProvider) LaunchHost(_ context.Context, clientToken string) (HostInfo, error) {
	f.mu.Lock()
	hook := f.launchHook
	f.mu.Unlock()
	if hook != nil {
		if err := hook(clientToken); err != nil {
			return HostInfo{}, err
		}
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.launchTokens = append(f.launchTokens, clientToken)
	if f.refuseNext {
		f.refuseNext = false
		return HostInfo{}, fmt.Errorf("%w: InsufficientInstanceCapacity", ErrHostLaunchRefused)
	}
	if f.lostBefore {
		f.lostBefore = false
		return HostInfo{}, errors.New("network drop before provider received request")
	}

	var info HostInfo
	if existingID, ok := f.byToken[clientToken]; ok {
		if existing, exists := f.hosts[existingID]; exists {
			info = existing
		}
	}
	if info.HostID == "" {
		f.seq++
		hostID := fmt.Sprintf("ec2-host-%d", f.seq)
		info = HostInfo{
			HostID:      hostID,
			State:       f.initialState,
			ClientToken: clientToken,
			Capacity:    cloneCapacity(f.capacity),
		}
		f.byToken[clientToken] = hostID
		f.hosts[hostID] = info
	}
	if f.lostAfter {
		f.lostAfter = false
		return HostInfo{}, errors.New("response lost after instance creation")
	}
	return cloneHostInfo(info), nil
}

func (f *fakeHostProvider) TerminateHost(_ context.Context, hostID string) error {
	f.mu.Lock()
	hook := f.termHook
	f.mu.Unlock()
	if hook != nil {
		if err := hook(hostID); err != nil {
			return err
		}
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.termCalls = append(f.termCalls, hostID)
	if f.failNextTerm {
		f.failNextTerm = false
		return errors.New("transient terminate failure")
	}
	if info, ok := f.hosts[hostID]; ok {
		if f.asyncTerm {
			info.State = "shutting-down"
		} else {
			info.State = "terminated"
		}
		f.hosts[hostID] = info
	}
	return nil
}

func (f *fakeHostProvider) ListHosts(_ context.Context) ([]HostInfo, error) {
	f.mu.Lock()
	hook := f.listHook
	f.mu.Unlock()
	if hook != nil {
		if err := hook(); err != nil {
			return nil, err
		}
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.listCalls++
	if f.failList {
		return nil, errors.New("describe hosts unavailable")
	}
	out := make([]HostInfo, 0, len(f.hosts))
	for _, info := range f.hosts {
		out = append(out, cloneHostInfo(info))
	}
	return out, nil
}

func (f *fakeHostProvider) setHostState(hostID, state string, capacity *HostCapacity) {
	f.mu.Lock()
	defer f.mu.Unlock()
	info := f.hosts[hostID]
	info.State = state
	if capacity != nil {
		info.Capacity = cloneCapacity(capacity)
	}
	f.hosts[hostID] = info
}

func (f *fakeHostProvider) dropHost(hostID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.hosts, hostID)
}

func (f *fakeHostProvider) tokensSeen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := make([]string, len(f.launchTokens))
	copy(cp, f.launchTokens)
	return cp
}

func (f *fakeHostProvider) terminateCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := make([]string, len(f.termCalls))
	copy(cp, f.termCalls)
	return cp
}

type plainProvider struct {
	launch    func(ctx context.Context, token string) (HostInfo, error)
	terminate func(ctx context.Context, hostID string) error
}

func (p plainProvider) LaunchHost(ctx context.Context, token string) (HostInfo, error) {
	return p.launch(ctx, token)
}

func (p plainProvider) TerminateHost(ctx context.Context, hostID string) error {
	return p.terminate(ctx, hostID)
}

func waitUntil(t *testing.T, timeout time.Duration, pred func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if pred() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

func durPtr(d time.Duration) *time.Duration { return &d }
