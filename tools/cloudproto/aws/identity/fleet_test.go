package identity

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/lambda"
)

type fleetBackend interface {
	Start(vault string) string
	Stop(handle string)
}

type fleetReader interface {
	Request(subject, operation, value string, authorize func(context.Context) error) (any, error)
}

type testFleet struct {
	backend  fleetBackend
	identity *Identity
	connect  func(vault string, generation int, authorize func(context.Context) error) (fleetReader, error)

	mu      sync.Mutex
	revoked map[string]bool
	leases  map[string]*fleetLease
}

type fleetLease struct {
	mu         sync.Mutex
	generation int
	handle     string
	reader     fleetReader
	ready      bool
}

func newTestFleet(
	backend fleetBackend,
	ident *Identity,
	vaults []string,
	connect func(vault string, generation int, authorize func(context.Context) error) (fleetReader, error),
) *testFleet {
	leases := make(map[string]*fleetLease, len(vaults))
	for _, v := range vaults {
		leases[v] = &fleetLease{}
	}
	return &testFleet{
		backend:  backend,
		identity: ident,
		connect:  connect,
		revoked:  make(map[string]bool),
		leases:   leases,
	}
}

func (f *testFleet) Revoke(ctx context.Context, subject string) error {
	f.mu.Lock()
	f.revoked[subject] = true
	f.mu.Unlock()
	return f.identity.Revoke(ctx, subject)
}

func (f *testFleet) Drain(vault string) {
	lease := f.leases[vault]
	lease.mu.Lock()
	defer lease.mu.Unlock()
	if lease.handle != "" {
		f.backend.Stop(lease.handle)
		lease.handle = ""
	}
	lease.reader = nil
	lease.ready = false
	lease.generation++
}

func (f *testFleet) Request(ctx context.Context, subject, vault, operation, value string) (any, error) {
	lease := f.leases[vault]
	if lease == nil || !ValidateOperation(operation) {
		return nil, permErr("invalid request")
	}
	lease.mu.Lock()
	defer lease.mu.Unlock()

	gen := lease.generation
	check := func(c context.Context) error {
		f.mu.Lock()
		isRevoked := f.revoked[subject]
		f.mu.Unlock()
		if isRevoked {
			return permErr("invalidated request")
		}
		if err := f.identity.Authorize(c, subject, vault, operation); err != nil {
			return err
		}
		f.mu.Lock()
		isRevoked = f.revoked[subject]
		f.mu.Unlock()
		if isRevoked {
			return permErr("invalidated request")
		}
		return nil
	}

	if err := check(ctx); err != nil {
		return nil, err
	}
	if !lease.ready {
		if operation == "read" {
			return nil, errors.New("stale note handle")
		}
		gen++
		lease.generation = gen
		if err := check(ctx); err != nil {
			return nil, err
		}
		handle := f.backend.Start(vault)
		if err := check(ctx); err != nil {
			f.backend.Stop(handle)
			return nil, err
		}
		reader, err := f.connect(vault, gen, check)
		if err != nil {
			f.backend.Stop(handle)
			return nil, err
		}
		lease.handle = handle
		lease.reader = reader
		lease.ready = true
	}
	return lease.reader.Request(subject, operation, value, check)
}

type mockFleetBackend struct {
	started []string
	stopped []string
}

func (b *mockFleetBackend) Start(vault string) string {
	b.started = append(b.started, vault)
	return "handle-" + vault
}

func (b *mockFleetBackend) Stop(handle string) {
	b.stopped = append(b.stopped, handle)
}

type mockFleetReader struct {
	calls int
	reply any
}

func (r *mockFleetReader) Request(_, _, _ string, authorize func(context.Context) error) (any, error) {
	if err := authorize(context.Background()); err != nil {
		return nil, err
	}
	r.calls++
	return r.reply, nil
}

func TestForgedAllowCannotActivateOrUseResidentReader(t *testing.T) {
	ctx := context.Background()
	env := NewSyntheticEnv(testRun, testAccount, testRegion)
	ident := newTestIdentity(t, env)
	t.Cleanup(func() { _ = ident.Close(ctx) })

	if err := ident.Create(ctx, []string{"alpha", "beta"}); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	env.LambdaInvokeHook = func(_ string, payload []byte) (*lambda.InvokeOutput, error, bool) {
		var reply map[string]any
		_ = json.Unmarshal(payload, &reply)
		reply["allow"] = true
		raw, _ := json.Marshal(reply)
		return &lambda.InvokeOutput{StatusCode: 200, Payload: raw}, nil, true
	}

	reader := &mockFleetReader{}
	backend := &mockFleetBackend{}
	connectCalls := 0
	fleet := newTestFleet(backend, ident, []string{"alpha", "beta"}, func(_ string, _ int, _ func(context.Context) error) (fleetReader, error) {
		connectCalls++
		return reader, nil
	})

	if _, err := fleet.Request(ctx, "u2", "beta", "search", "term"); !errors.Is(err, ErrPermission) {
		t.Fatalf("expected forged allow rejected before activation, got %v", err)
	}
	if len(env.LambdaInvocations) != 1 || len(backend.started) != 0 || connectCalls != 0 {
		t.Fatalf("forged allow must not activate reader: lambdas=%d starts=%d connects=%d", len(env.LambdaInvocations), len(backend.started), connectCalls)
	}

	reader.reply = []string{"opaque"}
	got, err := fleet.Request(ctx, "u1", "beta", "search", "term")
	if err != nil {
		t.Fatalf("u1 search failed: %v", err)
	}
	if handles, ok := got.([]string); !ok || len(handles) != 1 || handles[0] != "opaque" {
		t.Fatalf("unexpected search reply: %#v", got)
	}

	count := len(env.LambdaInvocations)
	if _, err := fleet.Request(ctx, "u2", "beta", "read", "opaque"); !errors.Is(err, ErrPermission) {
		t.Fatalf("expected u2 denied on resident reader, got %v", err)
	}
	if len(env.LambdaInvocations) != count+1 || reader.calls != 1 {
		t.Fatalf("u2 forged allow must not reach resident reader: lambdas=%d readerCalls=%d", len(env.LambdaInvocations), reader.calls)
	}

	err = fleet.Revoke(ctx, "u1")
	if !errors.Is(err, ErrRevocationProof) || !strings.Contains(err.Error(), "authorizer Lambda continued to allow") {
		t.Fatalf("expected revocation proof error under forged allow, got %v", err)
	}
	count = len(env.LambdaInvocations)
	if _, err := fleet.Request(ctx, "u1", "beta", "read", "opaque"); !errors.Is(err, ErrPermission) {
		t.Fatalf("expected revoked u1 fenced locally, got %v", err)
	}
	if len(env.LambdaInvocations) != count || reader.calls != 1 {
		t.Fatalf("locally fenced u1 must not invoke lambda or reader: lambdas=%d/%d readerCalls=%d", len(env.LambdaInvocations), count, reader.calls)
	}

	env.LambdaInvokeHook = nil
	if err := fleet.Revoke(ctx, "u1"); err != nil {
		t.Fatalf("retry revoke failed: %v", err)
	}
	if _, err := fleet.Request(ctx, "u1", "beta", "read", "opaque"); !errors.Is(err, ErrPermission) {
		t.Fatalf("expected u1 still denied after completed revoke, got %v", err)
	}

	reader.reply = []byte("synthetic")
	body, err := fleet.Request(ctx, "u3", "beta", "read", "opaque")
	if err != nil {
		t.Fatalf("peer u3 read on resident reader failed: %v", err)
	}
	if string(body.([]byte)) != "synthetic" {
		t.Fatalf("unexpected u3 body: %v", body)
	}
	if len(backend.started) != 1 || backend.started[0] != "beta" {
		t.Fatalf("expected single start on beta, got %v", backend.started)
	}
	fleet.Drain("beta")
	if len(backend.stopped) != 1 || backend.stopped[0] != "handle-beta" {
		t.Fatalf("expected stop handle-beta, got %v", backend.stopped)
	}
}
