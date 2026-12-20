package trials_test

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/trials"
)

type fakePreflightClient struct {
	region      string
	stsEndpoint string
	caller      trials.CallerIdentity
	callerCalls int
	checkedRole []string
	instances   []trials.InstanceTypeInfo
}

func (f *fakePreflightClient) Region() string      { return f.region }
func (f *fakePreflightClient) STSEndpoint() string { return f.stsEndpoint }
func (f *fakePreflightClient) CallerIdentity(context.Context) (trials.CallerIdentity, error) {
	f.callerCalls++
	return f.caller, nil
}
func (f *fakePreflightClient) CheckRole(_ context.Context, roleName string) error {
	f.checkedRole = append(f.checkedRole, roleName)
	return nil
}
func (f *fakePreflightClient) DescribeInstanceTypes(context.Context, []string) ([]trials.InstanceTypeInfo, error) {
	return f.instances, nil
}

func newValidPreflightClient(account string) *fakePreflightClient {
	return &fakePreflightClient{
		region:      trials.DefaultRegion,
		stsEndpoint: "https://sts." + trials.DefaultRegion + ".amazonaws.com",
		caller: trials.CallerIdentity{
			Account: account,
			ARN:     "arn:aws:iam::000000000000:user/test",
		},
		instances: []trials.InstanceTypeInfo{
			{
				InstanceType:         "m6g.large",
				NitroEnclavesSupport: "supported",
				Architectures:        []string{"arm64"},
			},
		},
	}
}

func TestSafetyAdmissionAndPreflight(t *testing.T) {
	t.Parallel()
	if 2*trials.ForecastTotalUSD() >= trials.CostLimitUSD {
		t.Fatalf("forecast %.2f exceeds cost limit %.2f", 2*trials.ForecastTotalUSD(), trials.CostLimitUSD)
	}
	account := strings.Repeat("0", 12)
	client := newValidPreflightClient(account)
	arn, err := trials.Preflight(t.Context(), client, account, "managed", false)
	if err != nil || arn != client.caller.ARN {
		t.Fatalf("Preflight failed: arn=%q err=%v", arn, err)
	}
	if len(client.checkedRole) != 2 {
		t.Fatalf("expected 2 ECS service role checks, got %v", client.checkedRole)
	}

	optInClient := newValidPreflightClient(account)
	if _, err := trials.Preflight(t.Context(), optInClient, account, "managed", true); err != nil {
		t.Fatalf("Preflight with allowECSComputeRole failed: %v", err)
	}
	if len(optInClient.checkedRole) != 1 || optInClient.checkedRole[0] != "AWSServiceRoleForECS" {
		t.Fatalf("opt-in must only relax AWSServiceRoleForECSCompute, checked %v", optInClient.checkedRole)
	}
}

func TestSafetyWrongAccountRootAndEndpointOverride(t *testing.T) {
	t.Parallel()
	account := strings.Repeat("0", 12)

	wrongAcct := newValidPreflightClient(account)
	if _, err := trials.Preflight(t.Context(), wrongAcct, strings.Repeat("1", 12), "managed", false); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied for wrong account, got %v", err)
	}
	if len(wrongAcct.checkedRole) != 0 {
		t.Fatalf("wrong account must not check IAM roles")
	}

	rootClient := newValidPreflightClient(account)
	rootClient.caller.ARN = "arn:aws:iam::000000000000:root"
	if _, err := trials.Preflight(t.Context(), rootClient, account, "managed", false); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied for root credentials, got %v", err)
	}
	if len(rootClient.checkedRole) != 0 {
		t.Fatalf("root credentials must not check IAM roles")
	}

	badEndpoint := newValidPreflightClient(account)
	badEndpoint.stsEndpoint = "https://example.invalid"
	if _, err := trials.Preflight(t.Context(), badEndpoint, account, "managed", false); !errors.Is(err, trials.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for endpoint override, got %v", err)
	}
	if badEndpoint.callerCalls != 0 {
		t.Fatalf("endpoint override must fail before calling STS")
	}
}

func TestSafetyDeadlineBudgetAndCleanupDisarm(t *testing.T) {
	t.Parallel()
	clk := newFakeClock()
	expired := trials.NewLimits(trials.LimitsConfig{
		Started: clk.Now().Add(-2 * time.Hour),
		Clock:   clk.Now,
	})
	if err := expired.Check(trials.BudgetCheck{}); !errors.Is(err, trials.ErrDeadlineExceeded) {
		t.Fatalf("expected deadline error, got %v", err)
	}

	reqFull := trials.NewLimits(trials.LimitsConfig{
		Started:  clk.Now(),
		Clock:    clk.Now,
		Requests: trials.MaxRequests,
	})
	if err := reqFull.Check(trials.BudgetCheck{Attempt: true}); !errors.Is(err, trials.ErrBudgetExceeded) {
		t.Fatalf("expected request budget error, got %v", err)
	}

	if err := trials.NewLimits(trials.LimitsConfig{Started: clk.Now(), Clock: clk.Now}).Check(trials.BudgetCheck{Size: trials.MaxBytes + 1}); !errors.Is(err, trials.ErrBudgetExceeded) {
		t.Fatalf("expected transfer budget error, got %v", err)
	}
	launchFull := trials.NewLimits(trials.LimitsConfig{
		Started:  clk.Now(),
		Clock:    clk.Now,
		Launches: trials.MaxStarts,
	})
	if err := launchFull.Check(trials.BudgetCheck{Launch: true}); !errors.Is(err, trials.ErrBudgetExceeded) {
		t.Fatalf("expected launch budget error, got %v", err)
	}

	shared := trials.NewLimits(trials.LimitsConfig{
		Started:  clk.Now(),
		Clock:    clk.Now,
		Requests: trials.MaxRequests - 2,
	})
	for range 2 {
		if err := shared.Check(trials.BudgetCheck{Attempt: true, Size: 2}); err != nil {
			t.Fatalf("unexpected error within shared budget: %v", err)
		}
	}
	snap := shared.Snapshot()
	if snap.Requests != trials.MaxRequests || snap.Transferred != 4 {
		t.Fatalf("unexpected shared budget snapshot: %+v", snap)
	}
	cleanupObservedDisarmed := false
	err := trials.WithCleanup(
		shared,
		func() error { return shared.Check(trials.BudgetCheck{Attempt: true}) },
		func() error {
			cleanupObservedDisarmed = shared.Snapshot().Cleanup
			return shared.Check(trials.BudgetCheck{Attempt: true, Size: 1024})
		},
	)
	if !errors.Is(err, trials.ErrBudgetExceeded) {
		t.Fatalf("expected budget failure from workload, got %v", err)
	}
	if !cleanupObservedDisarmed {
		t.Fatal("WithCleanup must disarm limits before running inner cleanup")
	}
}

type fakeHostInventory struct {
	inv    trials.HostInventory
	states []string
}

func (f *fakeHostInventory) DescribeSubnetInstances(_ context.Context, _ string, states []string) (trials.HostInventory, error) {
	f.states = states
	return f.inv, nil
}

func TestSafetyPhysicalHostCountFailsClosedOnPagination(t *testing.T) {
	t.Parallel()
	inv := &fakeHostInventory{inv: trials.HostInventory{Instances: 2, HasMore: false}}
	n, err := trials.PhysicalHostCount(t.Context(), inv, "subnet-123")
	if err != nil || n != 2 || len(inv.states) != 5 {
		t.Fatalf("unexpected PhysicalHostCount: n=%d states=%v err=%v", n, inv.states, err)
	}
	inv.inv.HasMore = true
	if _, err := trials.PhysicalHostCount(t.Context(), inv, "subnet-123"); err == nil {
		t.Fatal("expected pagination to fail closed")
	}
}

type fakeKeyWrapper struct {
	calls int
}

func (k *fakeKeyWrapper) Wrap(context.Context, []byte, []byte) ([]byte, error) {
	k.calls++
	return []byte("opaque"), nil
}

func TestOpenGuardDocumentOrderingReplayAndRevocation(t *testing.T) {
	t.Parallel()
	verify := func(context.Context, []byte, []byte, []byte) error { return nil }
	allow := func(context.Context) error { return nil }

	t.Run("wrong_document_never_reaches_key", func(t *testing.T) {
		reg := trials.NewRecipientRegistry()
		key := &fakeKeyWrapper{}
		g, err := reg.NewOpenGuard(verify, key, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := g.Attest(t.Context(), []byte("nonce"), []byte("doc"), []byte("pub")); err != nil {
			t.Fatal(err)
		}
		if _, err := g.Wrap(t.Context(), []byte("other"), nil, allow); !errors.Is(err, hosted.ErrDenied) {
			t.Fatalf("expected ErrDenied, got %v", err)
		}
		if key.calls != 0 {
			t.Fatalf("key.Wrap must not be called for wrong document")
		}
	})

	t.Run("release_cannot_precede_challenge", func(t *testing.T) {
		reg := trials.NewRecipientRegistry()
		key := &fakeKeyWrapper{}
		g, err := reg.NewOpenGuard(verify, key, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := g.Attest(t.Context(), []byte("nonce"), []byte("doc"), []byte("pub")); err != nil {
			t.Fatal(err)
		}
		if _, err := g.Wrap(t.Context(), []byte("doc"), nil, allow); !errors.Is(err, hosted.ErrDenied) {
			t.Fatalf("expected ErrDenied for release before challenge, got %v", err)
		}
		if key.calls != 0 {
			t.Fatalf("key.Wrap must not be called out of order")
		}
	})

	t.Run("replay_after_new_generation", func(t *testing.T) {
		reg := trials.NewRecipientRegistry()
		key := &fakeKeyWrapper{}
		g1, _ := reg.NewOpenGuard(verify, key, nil)
		if err := g1.Attest(t.Context(), []byte("nonce"), []byte("doc"), []byte("pub")); err != nil {
			t.Fatal(err)
		}
		if _, err := g1.Wrap(t.Context(), []byte("doc"), []byte("secret"), allow); err != nil {
			t.Fatal(err)
		}
		if _, err := g1.Wrap(t.Context(), []byte("doc"), nil, allow); err != nil {
			t.Fatal(err)
		}
		if err := g1.Complete(); err != nil {
			t.Fatal(err)
		}

		g2, _ := reg.NewOpenGuard(verify, key, nil)
		if err := g2.Attest(t.Context(), []byte("nonce"), []byte("doc"), []byte("pub")); !errors.Is(err, hosted.ErrDenied) {
			t.Fatalf("expected repeated recipient key rejected across generations, got %v", err)
		}
		if key.calls != 2 {
			t.Fatalf("expected exactly 2 wrap calls, got %d", key.calls)
		}
	})

	t.Run("revocation_while_waiting_for_kms", func(t *testing.T) {
		reg := trials.NewRecipientRegistry()
		key := &fakeKeyWrapper{}
		g, _ := reg.NewOpenGuard(verify, key, nil)
		if err := g.Attest(t.Context(), []byte("nonce"), []byte("doc"), []byte("pub")); err != nil {
			t.Fatal(err)
		}
		authCount := 0
		revokeAfterWrap := func(context.Context) error {
			authCount++
			if authCount == 2 {
				return hosted.ErrDenied
			}
			return nil
		}
		if _, err := g.Wrap(t.Context(), []byte("doc"), []byte("secret"), revokeAfterWrap); !errors.Is(err, hosted.ErrDenied) {
			t.Fatalf("expected post-KMS revocation denial, got %v", err)
		}
		if key.calls != 1 {
			t.Fatalf("expected 1 key wrap before post-check denial, got %d", key.calls)
		}
	})
}

func TestCheckTransferDeltaAndCanaryScans(t *testing.T) {
	t.Parallel()
	before := trials.TransferMetrics{}
	after := trials.TransferMetrics{SubstitutedRefs: 1, SubstitutedBytes: 11, RelayGuestMS: 5}
	delta, err := trials.CheckTransferDelta(before, after, 11)
	if err != nil || delta.RelayGuestMS != 5 {
		t.Fatalf("unexpected transfer delta: %+v err=%v", delta, err)
	}
	if _, err := trials.CheckTransferDelta(before, before, 11); !errors.Is(err, trials.ErrVerification) {
		t.Fatalf("expected cold upload mismatch error, got %v", err)
	}
	if _, err := trials.CheckTransferDelta(before, after, 0); !errors.Is(err, trials.ErrVerification) {
		t.Fatalf("expected warm refetch error, got %v", err)
	}

	for _, leaked := range [][]byte{
		[]byte(`{"msg":"secret"}`),
		[]byte(`{"msg":"` + base64.StdEncoding.EncodeToString([]byte("secret")) + `"}`),
	} {
		if err := trials.CheckTransport(leaked, [][]byte{[]byte("secret")}); !errors.Is(err, trials.ErrCanaryLeak) {
			t.Fatalf("expected canary leak error for %q, got %v", leaked, err)
		}
	}
}

type fakeLogClient struct {
	ownerTag string
	messages []string
	scanned  int
}

func (f *fakeLogClient) FindLogGroup(_ context.Context, name string) (trials.LogGroupInfo, error) {
	return trials.LogGroupInfo{Name: name, ARN: "arn:test:" + name + ":*"}, nil
}
func (f *fakeLogClient) LogGroupTags(_ context.Context, arn string) (map[string]string, error) {
	if strings.HasSuffix(arn, ":*") {
		return nil, errors.New("ARN suffix :* was not trimmed")
	}
	return map[string]string{"RunId": f.ownerTag}, nil
}
func (f *fakeLogClient) ScanLogEvents(_ context.Context, _ string, visit func(string) error) error {
	f.scanned++
	for _, m := range f.messages {
		if err := visit(m); err != nil {
			return err
		}
	}
	return nil
}

func TestCheckLogsOwnershipAndNoCanaryEcho(t *testing.T) {
	t.Parallel()
	fix := trials.Fixture{
		Vault:    "a",
		Revision: "r",
		Probes:   []trials.Probe{{Query: "example-query", Body: []byte("example-note")}},
	}
	logs := &fakeLogClient{ownerTag: "other", messages: []string{"safe"}}
	if _, err := trials.CheckLogs(t.Context(), logs, "test", []trials.Fixture{fix}); err == nil {
		t.Fatal("expected foreign log group rejection")
	}
	if logs.scanned != 0 {
		t.Fatalf("must not scan foreign log group")
	}

	logs.ownerTag = "test"
	count, err := trials.CheckLogs(t.Context(), logs, "test", []trials.Fixture{fix})
	if err != nil || count != 3 {
		t.Fatalf("expected 3 scanned safe events, got count=%d err=%v", count, err)
	}

	logs.messages = []string{"secret example-query"}
	_, err = trials.CheckLogs(t.Context(), logs, "test", []trials.Fixture{fix})
	if !errors.Is(err, trials.ErrCanaryLeak) {
		t.Fatalf("expected ErrCanaryLeak, got %v", err)
	}
	if strings.Contains(err.Error(), "example-query") {
		t.Fatalf("error must not echo canary: %q", err.Error())
	}
}

type fakeRetirementInvoker struct {
	retired string
	err     error
}

func (f *fakeRetirementInvoker) InvokeRetirement(_ context.Context, _ string) (string, error) {
	return f.retired, f.err
}

func TestRehearseRetirementNoLocalStopMasksFailure(t *testing.T) {
	t.Parallel()
	h := newRunnerHarness(t, nil, nil)
	hosts := []string{"host-1"}
	floorCalls := []int{}
	h.backend.floorFn = func(_ context.Context, count int) ([]string, error) {
		floorCalls = append(floorCalls, count)
		return []string{"task"}, nil
	}
	h.backend.hostsFn = func(_ context.Context) ([]string, error) { return hosts, nil }
	h.backend.healthyFn = func(_ context.Context, _ string) (bool, error) { return true, nil }

	failing := &fakeRetirementInvoker{err: errors.New("Unhandled")}
	if err := trials.RehearseRetirement(t.Context(), h.runner, failing); err == nil {
		t.Fatal("expected retirement failure")
	}
	if len(h.backend.stopCalls) != 0 {
		t.Fatalf("local stop must not mask failed expiry role, got %v", h.backend.stopCalls)
	}

	succeeding := &fakeRetirementInvoker{retired: "task"}
	h.backend.floorFn = func(_ context.Context, count int) ([]string, error) {
		floorCalls = append(floorCalls, count)
		hosts = []string{"host-1"}
		return []string{"task"}, nil
	}
	invoker := &callbackRetirementInvoker{
		fn: func(_ context.Context, task string) (string, error) {
			hosts = nil
			return succeeding.InvokeRetirement(t.Context(), task)
		},
	}
	if err := trials.RehearseRetirement(t.Context(), h.runner, invoker); err != nil {
		t.Fatalf("RehearseRetirement failed: %v", err)
	}
	if len(h.backend.stopCalls) != 0 {
		t.Fatalf("retirement rehearsal must rely on cleanup lambda, not local stop: %v", h.backend.stopCalls)
	}
	for _, c := range floorCalls {
		if c != 1 {
			t.Fatalf("RehearseRetirement should only call SetFloor(1), got %v", floorCalls)
		}
	}
}

type callbackRetirementInvoker struct {
	fn func(context.Context, string) (string, error)
}

func (c *callbackRetirementInvoker) InvokeRetirement(ctx context.Context, task string) (string, error) {
	return c.fn(ctx, task)
}
