package router

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/store"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/wire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerclient"
)

type fakeObjects struct {
	data map[string][]byte
}

func (f *fakeObjects) GetCiphertext(_ context.Context, key string) ([]byte, error) {
	b, ok := f.data[key]
	if !ok {
		return nil, store.ErrNotFound
	}
	return append([]byte(nil), b...), nil
}

type fakeIssuer struct{}

func (fakeIssuer) Attest(context.Context, string, string, []byte, []byte, []byte) error { return nil }
func (fakeIssuer) Wrap(context.Context, string, string, []byte, []byte) ([]byte, error) {
	return []byte("wrapped"), nil
}

type fakeGuest struct {
	alive       atomic.Bool
	assignments *store.MemoryAssignmentStore
	bundle      string

	onOpen          func(ctx context.Context, a hosted.Assignment) error
	onRelay         func(ctx context.Context, req readerclient.E2ERelayRequest) (readerclient.E2ERelayResponse, error)
	onSignModelTurn func(ctx context.Context, subject string, digest [32]byte) ([]byte, error)
}

func (g *fakeGuest) Recipient() (string, string) { return "fp", "chal" }
func (g *fakeGuest) Alive() bool                 { return g.alive.Load() }
func (g *fakeGuest) Open(ctx context.Context, a hosted.Assignment, _ hosted.Authorize) error {
	if g.onOpen != nil {
		if err := g.onOpen(ctx, a); err != nil {
			return err
		}
	}
	return g.assignments.PutAssignment(ctx, wire.ActiveAssignment{
		Vault:        a.Vault,
		Revision:     a.Revision,
		Lease:        a.Lease,
		Generation:   uint64(a.Generation),
		BundleDigest: g.bundle,
		VMSignPub:    "vm-pub-" + a.Lease,
		UpdatedAtMS:  time.Now().UnixMilli(),
	})
}
func (g *fakeGuest) Request(context.Context, string, string, string, hosted.Authorize) (hosted.Reply, error) {
	return hosted.Reply{}, nil
}
func (g *fakeGuest) Metrics() hosted.Metrics { return hosted.Metrics{} }
func (g *fakeGuest) Close() error            { g.alive.Store(false); return nil }
func (g *fakeGuest) E2EHandshake(_ context.Context, req readerclient.E2EHandshakeRequest, _ hosted.Authorize) (readerclient.E2EHandshakeResponse, error) {
	return readerclient.E2EHandshakeResponse{E2ESessionID: req.E2ESessionID}, nil
}
func (g *fakeGuest) E2ERelay(ctx context.Context, req readerclient.E2ERelayRequest, _ hosted.Authorize) (readerclient.E2ERelayResponse, error) {
	if g.onRelay != nil {
		return g.onRelay(ctx, req)
	}
	return readerclient.E2ERelayResponse{
		E2ESessionID: req.E2ESessionID,
		Seq:          req.Seq,
		Ciphertext:   base64.StdEncoding.EncodeToString([]byte("reply-ct")),
		WrappedKey:   base64.StdEncoding.EncodeToString([]byte("wrapped-key")),
	}, nil
}
func (g *fakeGuest) SignModelTurn(ctx context.Context, subject string, digest [32]byte, _ func(context.Context) error) ([]byte, error) {
	if g.onSignModelTurn != nil {
		return g.onSignModelTurn(ctx, subject, digest)
	}
	return []byte("model-turn-sig"), nil
}

type fakeClaim struct {
	pool     *fakePool
	guest    *fakeGuest
	released atomic.Bool
}

func (c *fakeClaim) Guest() hosted.Guest                { return c.guest }
func (c *fakeClaim) HostID() string                     { return "host-1" }
func (c *fakeClaim) Healthy() bool                      { return c.guest.Alive() }
func (c *fakeClaim) Activate(commit func() error) error { return commit() }
func (c *fakeClaim) Release() error {
	if c.released.CompareAndSwap(false, true) {
		c.guest.alive.Store(false)
		c.pool.mu.Lock()
		c.pool.active--
		c.pool.releases++
		c.pool.mu.Unlock()
	}
	return nil
}

type fakePool struct {
	mu           sync.Mutex
	maxNormal    int
	maxTotal     int
	active       int
	acquires     int
	releases     int
	maintains    int
	assignments  *store.MemoryAssignmentStore
	bundle       string
	newGuestHook func(vault string, seq int) *fakeGuest
}

func (p *fakePool) Acquire(_ context.Context, vault string, replacing bool) (hosted.Claim, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	limit := p.maxNormal
	if replacing {
		limit = p.maxTotal
	}
	if p.active >= limit {
		return nil, hosted.ErrCapacity
	}
	p.active++
	p.acquires++
	var g *fakeGuest
	if p.newGuestHook != nil {
		g = p.newGuestHook(vault, p.acquires)
	} else {
		g = &fakeGuest{assignments: p.assignments, bundle: p.bundle}
		g.alive.Store(true)
	}
	return &fakeClaim{pool: p, guest: g}, nil
}

func (p *fakePool) Maintain(context.Context) ([]string, error) {
	p.mu.Lock()
	p.maintains++
	p.mu.Unlock()
	return nil, nil
}
func (p *fakePool) Close() error { return nil }

func setupTestRouter(t *testing.T, pool *fakePool, clock func() time.Time, idle time.Duration) (*Server, ed25519.PrivateKey, *store.MemoryAssignmentStore, *fakeObjects) {
	t.Helper()
	policyPub, policyPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	assignments := pool.assignments
	objects := &fakeObjects{data: make(map[string][]byte)}
	srv, err := New(Config{
		Origin:             "https://d123456.cloudfront.net",
		OriginVerifySecret: "origin-secret-for-router-tests-32!",
		InternalAuthSecret: "internal-secret-for-router-tests!",
		Run:                "rzm-112233445566",
		PolicyPub:          policyPub,
		Pool:               pool,
		Assignments:        assignments,
		Objects:            objects,
		Issuer:             fakeIssuer{},
		IdleTimeout:        idle,
		Clock:              clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv, policyPriv, assignments, objects
}

func seedVaultRevision(t *testing.T, assignments *store.MemoryAssignmentStore, objects *fakeObjects, vault, rev string, gen uint64) {
	t.Helper()
	ct := []byte("sealed-" + vault + "-" + rev)
	sum := sha256.Sum256(ct)
	s3Key := "snapshots/" + vault + "/" + rev + ".enc"
	objects.data[s3Key] = ct
	if err := assignments.PutRevision(context.Background(), wire.PublishedRevision{
		Vault:            vault,
		Revision:         rev,
		Generation:       gen,
		S3Key:            s3Key,
		CiphertextSHA256: hex.EncodeToString(sum[:]),
		CiphertextLen:    uint64(len(ct)),
	}); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureVaultSerializesConcurrentOpens(t *testing.T) {
	assignments := store.NewMemoryAssignmentStore()
	openStarted := make(chan struct{})
	releaseOpen := make(chan struct{})
	var openCount atomic.Int32

	pool := &fakePool{
		maxNormal:   2,
		maxTotal:    3,
		assignments: assignments,
		bundle:      "sha256:" + hex.EncodeToString(make([]byte, 32)),
		newGuestHook: func(vault string, _ int) *fakeGuest {
			g := &fakeGuest{assignments: assignments, bundle: "sha256:" + hex.EncodeToString(make([]byte, 32))}
			g.alive.Store(true)
			g.onOpen = func(ctx context.Context, _ hosted.Assignment) error {
				if openCount.Add(1) == 1 {
					close(openStarted)
					<-releaseOpen
				}
				return nil
			}
			return g
		},
	}
	srv, _, _, objects := setupTestRouter(t, pool, time.Now, 15*time.Minute)
	seedVaultRevision(t, assignments, objects, "vault-race", "rev-1", 1)

	type res struct {
		assign wire.ActiveAssignment
		err    error
	}
	chA := make(chan res, 1)
	chB := make(chan res, 1)

	go func() {
		a, err := srv.EnsureVault(context.Background(), "vault-race")
		chA <- res{a, err}
	}()
	<-openStarted

	// Launch concurrent EnsureVault while request A is paused mid-Open.
	go func() {
		a, err := srv.EnsureVault(context.Background(), "vault-race")
		chB <- res{a, err}
	}()
	// Give goroutine B time to queue on lockVaultEnsure.
	time.Sleep(25 * time.Millisecond)
	close(releaseOpen)

	resA := <-chA
	resB := <-chB
	if resA.err != nil || resB.err != nil {
		t.Fatalf("EnsureVault errors: A=%v B=%v", resA.err, resB.err)
	}
	if got := openCount.Load(); got != 1 {
		t.Fatalf("expected 1 serialized guest.Open, got %d", got)
	}
	if resA.assign.Lease != resB.assign.Lease {
		t.Fatalf("concurrent callers got different leases: A=%q B=%q", resA.assign.Lease, resB.assign.Lease)
	}
	live, err := assignments.GetAssignment(context.Background(), "vault-race")
	if err != nil {
		t.Fatal(err)
	}
	srv.mu.Lock()
	active := srv.active["vault-race"]
	srv.mu.Unlock()
	if active == nil || active.assignment.Lease != live.Lease {
		t.Fatalf("router active lease (%v) does not match DynamoDB (%q)", active, live.Lease)
	}
}

func TestIdleEvictionCoordinatesWithInFlightRequests(t *testing.T) {
	var clockMu sync.Mutex
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	assignments := store.NewMemoryAssignmentStore()
	relayEntered := make(chan struct{})
	releaseRelay := make(chan struct{})
	pool := &fakePool{
		maxNormal:   1,
		maxTotal:    2,
		assignments: assignments,
		bundle:      "sha256:" + hex.EncodeToString(make([]byte, 32)),
		newGuestHook: func(vault string, _ int) *fakeGuest {
			g := &fakeGuest{assignments: assignments, bundle: "sha256:" + hex.EncodeToString(make([]byte, 32))}
			g.alive.Store(true)
			if vault == "vault-a" {
				g.onRelay = func(ctx context.Context, req readerclient.E2ERelayRequest) (readerclient.E2ERelayResponse, error) {
					close(relayEntered)
					<-releaseRelay
					return readerclient.E2ERelayResponse{
						E2ESessionID: req.E2ESessionID,
						Seq:          req.Seq,
						Ciphertext:   base64.StdEncoding.EncodeToString([]byte("ok-reply")),
						WrappedKey:   base64.StdEncoding.EncodeToString([]byte("ok-key")),
					}, nil
				}
			}
			return g
		},
	}

	srv, policyPriv, _, objects := setupTestRouter(t, pool, clock, 5*time.Minute)
	seedVaultRevision(t, assignments, objects, "vault-a", "rev-1", 1)
	seedVaultRevision(t, assignments, objects, "vault-b", "rev-1", 1)

	assignA, err := srv.EnsureVault(context.Background(), "vault-a")
	if err != nil {
		t.Fatal(err)
	}

	// Start an in-flight relay request on vault-a.
	permit, err := wire.SignOuterPermit(policyPriv, wire.OuterPermit{
		PermitID:     "permit-inflight-1",
		Vault:        "vault-a",
		Revision:     assignA.Revision,
		Lease:        assignA.Lease,
		Generation:   assignA.Generation,
		Op:           wire.OuterOpRequest,
		E2ESessionID: "sess-1",
		Seq:          1,
		IssuedAtMS:   clock().UnixMilli(),
		ExpiresAtMS:  clock().Add(time.Minute).UnixMilli(),
	})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{
		"outerPermit":  permit,
		"e2eSessionId": "sess-1",
		"seq":          1,
		"ciphertext":   base64.StdEncoding.EncodeToString([]byte("req-ct")),
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "https://d123456.cloudfront.net/api/vaults/vault-a/e2e/request", bytes.NewReader(body))
	req.Host = "d123456.cloudfront.net"
	req.Header.Set("Origin", "https://d123456.cloudfront.net")
	req.Header.Set("CloudFront-Forwarded-Proto", "https")
	req.Header.Set("X-Rhizome-Origin-Verify", "origin-secret-for-router-tests-32!")
	req.Header.Set("Content-Type", "application/json")

	relayDone := make(chan struct{})
	go func() {
		srv.ServeHTTP(rec, req)
		close(relayDone)
	}()
	select {
	case <-relayEntered:
	case <-relayDone:
		t.Fatalf("relay exited before entering guest: status=%d body=%s", rec.Code, rec.Body.String())
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for relay to enter guest")
	}

	// Advance past IdleTimeout while relay is in flight: neither ReapIdle nor
	// capacity pressure for vault-b may evict vault-a while inFlight > 0.
	advance(10 * time.Minute)
	if reaped := srv.ReapIdle(context.Background()); reaped != 0 {
		t.Fatalf("ReapIdle evicted %d claims while request was in flight", reaped)
	}
	if _, err := srv.EnsureVault(context.Background(), "vault-b"); err != hosted.ErrCapacity {
		t.Fatalf("expected ErrCapacity while vault-a has in-flight request, got %v", err)
	}

	// Finish the in-flight relay request; response must succeed.
	close(releaseRelay)
	<-relayDone
	if rec.Code != http.StatusOK {
		t.Fatalf("in-flight relay failed: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Immediately after completion lastUsed was refreshed, so ReapIdle does not evict yet.
	if reaped := srv.ReapIdle(context.Background()); reaped != 0 {
		t.Fatalf("ReapIdle evicted freshly completed vault: %d", reaped)
	}

	// Advance past IdleTimeout with zero in-flight requests: ReapIdle frees the slot.
	advance(6 * time.Minute)
	if reaped := srv.ReapIdle(context.Background()); reaped != 1 {
		t.Fatalf("expected ReapIdle to evict 1 idle claim, got %d", reaped)
	}
	pool.mu.Lock()
	activeAfterReap := pool.active
	maintainsAfterReap := pool.maintains
	pool.mu.Unlock()
	if activeAfterReap != 0 || maintainsAfterReap == 0 {
		t.Fatalf("expected pool active=0 and Maintain called, got active=%d maintains=%d", activeAfterReap, maintainsAfterReap)
	}

	// Now vault-b can open cleanly on the freed slot.
	assignB, err := srv.EnsureVault(context.Background(), "vault-b")
	if err != nil {
		t.Fatalf("vault-b failed to open after idle eviction: %v", err)
	}
	if assignB.Vault != "vault-b" || assignB.Lease == "" {
		t.Fatalf("unexpected vault-b assignment: %+v", assignB)
	}
}

func TestCapacityPressureEvictsLRUIdleVault(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	assignments := store.NewMemoryAssignmentStore()
	pool := &fakePool{
		maxNormal:   1,
		maxTotal:    2,
		assignments: assignments,
		bundle:      "sha256:" + hex.EncodeToString(make([]byte, 32)),
	}
	srv, _, _, objects := setupTestRouter(t, pool, func() time.Time { return now }, 15*time.Minute)
	seedVaultRevision(t, assignments, objects, "vault-a", "rev-1", 1)
	seedVaultRevision(t, assignments, objects, "vault-b", "rev-1", 1)

	if _, err := srv.EnsureVault(context.Background(), "vault-a"); err != nil {
		t.Fatal(err)
	}
	// Even before IdleTimeout elapses, opening vault-b under ErrCapacity evicts
	// idle (inFlight==0) vault-a so fixed host slots never stay wedged.
	if _, err := srv.EnsureVault(context.Background(), "vault-b"); err != nil {
		t.Fatalf("expected LRU idle eviction to admit vault-b, got %v", err)
	}
	pool.mu.Lock()
	releases := pool.releases
	active := pool.active
	pool.mu.Unlock()
	if releases != 1 || active != 1 {
		t.Fatalf("expected 1 evicted claim and 1 active claim, got releases=%d active=%d", releases, active)
	}
}

func TestSignModelTurnDefersReleaseDuringReplacement(t *testing.T) {
	assignments := store.NewMemoryAssignmentStore()
	signEntered := make(chan struct{})
	releaseSign := make(chan struct{})

	var firstClaim *fakeClaim
	pool := &fakePool{
		maxNormal:   1,
		maxTotal:    2,
		assignments: assignments,
		bundle:      "sha256:" + hex.EncodeToString(make([]byte, 32)),
		newGuestHook: func(vault string, seq int) *fakeGuest {
			g := &fakeGuest{assignments: assignments, bundle: "sha256:" + hex.EncodeToString(make([]byte, 32))}
			g.alive.Store(true)
			if seq == 1 {
				g.onSignModelTurn = func(context.Context, string, [32]byte) ([]byte, error) {
					close(signEntered)
					<-releaseSign
					return []byte("sig-1"), nil
				}
			}
			return g
		},
	}
	srv, _, _, objects := setupTestRouter(t, pool, time.Now, 15*time.Minute)
	seedVaultRevision(t, assignments, objects, "vault-a", "rev-1", 1)

	assign1, err := srv.EnsureVault(context.Background(), "vault-a")
	if err != nil {
		t.Fatal(err)
	}
	srv.mu.Lock()
	firstClaim = srv.active["vault-a"].claim.(*fakeClaim)
	srv.mu.Unlock()

	digest := sha256.Sum256([]byte("turn-digest"))
	body, _ := json.Marshal(wire.SignModelTurnRequest{
		Vault:      "vault-a",
		Generation: assign1.Generation,
		Lease:      assign1.Lease,
		Subject:    "alice@atomicobject.com",
		Digest:     base64.StdEncoding.EncodeToString(digest[:]),
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/internal/router/sign-model-turn", bytes.NewReader(body))
	req.Header.Set("X-Rhizome-Internal-Auth", "internal-secret-for-router-tests!")
	req.Header.Set("Content-Type", "application/json")

	signDone := make(chan struct{})
	go func() {
		srv.ServeHTTP(rec, req)
		close(signDone)
	}()
	select {
	case <-signEntered:
	case <-signDone:
		t.Fatalf("SignModelTurn exited before entering guest: status=%d body=%s", rec.Code, rec.Body.String())
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for SignModelTurn to enter guest")
	}

	// Publish rev-2 and replace vault-a while SignModelTurn is still executing on rev-1.
	seedVaultRevision(t, assignments, objects, "vault-a", "rev-2", 2)
	assign2, err := srv.EnsureVault(context.Background(), "vault-a")
	if err != nil {
		t.Fatalf("replacement EnsureVault failed: %v", err)
	}
	if assign2.Generation != 2 {
		t.Fatalf("expected generation 2, got %d", assign2.Generation)
	}
	if firstClaim.released.Load() {
		t.Fatal("retired rev-1 claim was released while SignModelTurn was still in flight")
	}

	close(releaseSign)
	<-signDone
	if rec.Code != http.StatusOK {
		t.Fatalf("SignModelTurn failed: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !firstClaim.released.Load() {
		t.Fatal("retired rev-1 claim was not released after final in-flight request completed")
	}
}
