package decision

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHelperProcess(t *testing.T) {
	mode := os.Getenv("CLOUDPROTO_TEST_HELPER_MODE")
	if mode == "" {
		return
	}

	logPath := os.Getenv("CLOUDPROTO_TEST_HELPER_LOG")
	markerPath := os.Getenv("CLOUDPROTO_TEST_HELPER_MARKER")
	delayStr := os.Getenv("CLOUDPROTO_TEST_HELPER_DELAY")
	var delay time.Duration
	if delayStr != "" {
		delay, _ = time.ParseDuration(delayStr)
	}

	reader := bufio.NewReaderSize(os.Stdin, maxMessageBytes)
	for {
		raw, err := reader.ReadSlice('\n')
		if err != nil {
			os.Exit(0)
		}
		line := bytes.TrimSpace(raw)
		if logPath != "" {
			f, openErr := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
			if openErr == nil {
				_, _ = f.Write(append(append([]byte(nil), line...), '\n'))
				_ = f.Close()
			}
		}

		var req wireRequest
		if err := json.Unmarshal(line, &req); err != nil {
			os.Exit(2)
		}

		if req.Kind == kindHealth {
			switch mode {
			case "bad_health_exit":
				os.Exit(1)
			case "bad_health_id":
				fmt.Fprintf(os.Stdout, `{"kind":"health","id":"wrong-id","ok":true}`+"\n")
				continue
			case "bad_health_false":
				fmt.Fprintf(os.Stdout, `{"kind":"health","id":%q,"ok":false}`+"\n", req.ID)
				continue
			case "bad_health_malformed":
				fmt.Fprintf(os.Stdout, "{bad\n")
				continue
			default:
				fmt.Fprintf(os.Stdout, `{"kind":"health","id":%q,"ok":true}`+"\n", req.ID)
				continue
			}
		}

		if markerPath != "" {
			_ = os.WriteFile(markerPath, []byte(req.ID), 0o600)
		}

		switch mode {
		case "normal":
			allow := syntheticTestGrant(req.Subject, req.Vault, req.Operation)
			emitDecision(req.ID, req.Subject, req.Vault, req.Operation, allow)
		case "slow":
			time.Sleep(delay)
			allow := syntheticTestGrant(req.Subject, req.Vault, req.Operation)
			emitDecision(req.ID, req.Subject, req.Vault, req.Operation, allow)
		case "hang":
			time.Sleep(time.Hour)
		case "invalid_json":
			fmt.Fprint(os.Stdout, "{not-valid-json\n")
		case "duplicate_allow", "case_alias":
			field := "allow"
			if mode == "case_alias" {
				field = "Allow"
			}
			fmt.Fprintf(os.Stdout, `{"kind":"decide","id":%q,"subject":%q,"vault":%q,"operation":%q,"allow":false,%q:true}`+"\n", req.ID, req.Subject, req.Vault, req.Operation, field)
		case "missing_allow":
			fmt.Fprintf(os.Stdout, `{"kind":"decide","id":%q,"subject":%q,"vault":%q,"operation":%q}`+"\n",
				req.ID, req.Subject, req.Vault, req.Operation)
		case "unknown_field":
			fmt.Fprintf(os.Stdout, `{"kind":"decide","id":%q,"subject":%q,"vault":%q,"operation":%q,"allow":true,"extra":"nope"}`+"\n",
				req.ID, req.Subject, req.Vault, req.Operation)
		case "trailing_garbage":
			fmt.Fprintf(os.Stdout, `{"kind":"decide","id":%q,"subject":%q,"vault":%q,"operation":%q,"allow":true} trailing`+"\n",
				req.ID, req.Subject, req.Vault, req.Operation)
		case "oversized":
			fmt.Fprint(os.Stdout, strings.Repeat("a", maxMessageBytes+1024)+"\n")
		case "wrong_kind":
			fmt.Fprintf(os.Stdout, `{"kind":"health","id":%q,"subject":%q,"vault":%q,"operation":%q,"allow":true}`+"\n",
				req.ID, req.Subject, req.Vault, req.Operation)
		case "wrong_id":
			emitDecision("stale-different-id", req.Subject, req.Vault, req.Operation, true)
		case "wrong_subject":
			emitDecision(req.ID, "other-subject", req.Vault, req.Operation, true)
		case "wrong_vault":
			emitDecision(req.ID, req.Subject, "other-vault", req.Operation, true)
		case "wrong_operation":
			emitDecision(req.ID, req.Subject, req.Vault, "other-op", true)
		case "unexpected_ok_field":
			fmt.Fprintf(os.Stdout, `{"kind":"decide","id":%q,"subject":%q,"vault":%q,"operation":%q,"allow":true,"ok":true}`+"\n",
				req.ID, req.Subject, req.Vault, req.Operation)
		case "double_reply":
			allow := syntheticTestGrant(req.Subject, req.Vault, req.Operation)
			b, _ := json.Marshal(wireResponse{
				Kind:      kindDecide,
				ID:        req.ID,
				Subject:   req.Subject,
				Vault:     req.Vault,
				Operation: req.Operation,
				Allow:     &allow,
			})
			double := append(append(b, '\n'), b...)
			double = append(double, '\n')
			_, _ = os.Stdout.Write(double)
		case "early_exit":
			os.Exit(1)
		default:
			os.Exit(3)
		}
	}
}

func emitDecision(id, subject, vault, op string, allow bool) {
	b, _ := json.Marshal(wireResponse{
		Kind:      kindDecide,
		ID:        id,
		Subject:   subject,
		Vault:     vault,
		Operation: op,
		Allow:     &allow,
	})
	_, _ = os.Stdout.Write(append(b, '\n'))
}

func syntheticTestGrant(subject, vault, op string) bool {
	switch subject {
	case "u1":
		return vault == "alpha" && (op == "search" || op == "read")
	case "u2":
		return vault == "beta" && (op == "search" || op == "read")
	case "u3":
		return vault == "alpha" && op == "search"
	default:
		return false
	}
}

type helperSpec struct {
	mode       string
	delay      time.Duration
	logPath    string
	markerPath string
}

type sequenceLauncher struct {
	mu       sync.Mutex
	specs    []helperSpec
	launches int
}

func (l *sequenceLauncher) launch(hostWorkDir string) (*helperProcess, error) {
	l.mu.Lock()
	idx := l.launches
	l.launches++
	var spec helperSpec
	if idx < len(l.specs) {
		spec = l.specs[idx]
	} else {
		spec = l.specs[len(l.specs)-1]
	}
	l.mu.Unlock()

	env := []string{
		"CLOUDPROTO_TEST_HELPER_MODE=" + spec.mode,
	}
	if spec.delay > 0 {
		env = append(env, "CLOUDPROTO_TEST_HELPER_DELAY="+spec.delay.String())
	}
	if spec.logPath != "" {
		env = append(env, "CLOUDPROTO_TEST_HELPER_LOG="+spec.logPath)
	}
	if spec.markerPath != "" {
		env = append(env, "CLOUDPROTO_TEST_HELPER_MARKER="+spec.markerPath)
	}

	return startCommandProcess(
		os.Args[0],
		[]string{"-test.run=^TestHelperProcess$"},
		hostWorkDir,
		"",
		env,
	)
}

func waitForFile(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for marker file %s", path)
}

func TestAllowlistedDockerEnvDropsSecrets(t *testing.T) {
	in := []string{
		"PATH=/usr/local/bin:/usr/bin",
		"HOME=/Users/dev",
		"DOCKER_HOST=unix:///tmp/docker.sock",
		"DOCKER_CONTEXT=desktop-linux",
		"DOCKER_CONFIG=/Users/dev/.docker",
		"AWS_SECRET_ACCESS_KEY=dummy1",
		"AWS_SESSION_TOKEN=dummy2",
		"RHIZOME_TOKEN=dummy3",
		"UNALLOWED_HOST_VAR=dummy4",
		"EMPTY_UNALLOWED=",
		"DOCKER_TLS_VERIFY=",
	}

	got := allowlistedDockerEnv(in)
	joined := strings.Join(got, "\n")

	for _, want := range []string{
		"PATH=/usr/local/bin:/usr/bin",
		"HOME=/Users/dev",
		"DOCKER_HOST=unix:///tmp/docker.sock",
		"DOCKER_CONTEXT=desktop-linux",
		"DOCKER_CONFIG=/Users/dev/.docker",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected allowlisted env to retain %q, got %v", want, got)
		}
	}

	for _, forbidden := range []string{
		"AWS_SECRET_ACCESS_KEY",
		"AWS_SESSION_TOKEN",
		"RHIZOME_TOKEN",
		"UNALLOWED_HOST_VAR",
		"EMPTY_UNALLOWED",
		"DOCKER_TLS_VERIFY",
	} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("expected allowlisted env to drop %q, got %v", forbidden, got)
		}
	}
}

func TestWireMessagesContainOnlyOpaqueIdentifiers(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "wire.log")
	launcher := &sequenceLauncher{
		specs: []helperSpec{
			{mode: "normal", logPath: logPath},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := startWithLauncher(ctx, launcher)
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	defer func() { _ = client.Close() }()

	if err := client.Health(ctx); err != nil {
		t.Fatalf("health failed: %v", err)
	}

	calls := []struct {
		subject, vault, op string
		want               bool
	}{
		{"u1", "alpha", "search", true},
		{"u1", "alpha", "read", true},
		{"u3", "alpha", "read", false},
		{"u2", "beta", "search", true},
	}
	for _, tc := range calls {
		allowed, _, rt, err := client.Decide(ctx, tc.subject, tc.vault, tc.op)
		if err != nil {
			t.Fatalf("decide %+v failed: %v", tc, err)
		}
		if allowed != tc.want {
			t.Fatalf("decide %+v: got %v, want %v", tc, allowed, tc.want)
		}
		// Fast local replies can complete within one clock tick.
		if rt < 0 {
			t.Fatalf("negative roundTrip duration: %v", rt)
		}
	}

	rawLog, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read wire log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawLog)), "\n")
	if len(lines) != 2+len(calls) {
		t.Fatalf("expected %d wire lines (2 health + %d decide), got %d", 2+len(calls), len(calls), len(lines))
	}

	seenIDs := make(map[string]struct{}, len(lines))
	for i, line := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("line %d invalid json: %v", i, err)
		}
		id, ok := m["id"].(string)
		if !ok || len(id) != 32 {
			t.Fatalf("line %d unexpected id: %v", i, m["id"])
		}
		if _, dup := seenIDs[id]; dup {
			t.Fatalf("duplicate request id observed: %s", id)
		}
		seenIDs[id] = struct{}{}

		kind, _ := m["kind"].(string)
		switch kind {
		case kindHealth:
			if len(m) != 2 {
				t.Fatalf("health line %d has unexpected keys: %v", i, m)
			}
		case kindDecide:
			if len(m) != 5 {
				t.Fatalf("decide line %d has unexpected keys: %v", i, m)
			}
			for _, k := range []string{"kind", "id", "subject", "vault", "operation"} {
				if _, exists := m[k]; !exists {
					t.Fatalf("decide line %d missing key %q: %v", i, k, m)
				}
			}
		default:
			t.Fatalf("line %d unexpected kind %q", i, kind)
		}
	}
}

func TestInputValidationFailsClosedWithoutRestart(t *testing.T) {
	launcher := &sequenceLauncher{specs: []helperSpec{{mode: "normal"}}}
	ctx := context.Background()

	client, err := startWithLauncher(ctx, launcher)
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	defer func() { _ = client.Close() }()

	if _, err := Start(ctx, ""); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for empty image, got %v", err)
	}
	if _, err := Start(ctx, "--privileged"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for flag-like image, got %v", err)
	}

	badCases := []struct {
		subject, vault, op string
	}{
		{"", "alpha", "search"},
		{"u1", "", "search"},
		{"u1", "alpha", ""},
		{"u1\n", "alpha", "search"},
		{"u1", "../beta", "search"},
		{"u1", "alpha", "search read"},
		{strings.Repeat("x", maxFieldBytes+1), "alpha", "search"},
	}

	for _, tc := range badCases {
		allowed, _, _, err := client.Decide(ctx, tc.subject, tc.vault, tc.op)
		if allowed || !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("input %+v: got allowed=%v err=%v, want false + ErrInvalidInput", tc, allowed, err)
		}
	}

	// Passing nil context explicitly verifies the client boundary rejects nil without panicking.
	//nolint:staticcheck
	if allowed, _, _, err := client.Decide(nil, "u1", "alpha", "search"); allowed || !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("nil ctx: got allowed=%v err=%v, want false + ErrInvalidInput", allowed, err)
	}

	if client.Restarts() != 0 {
		t.Fatalf("input validation errors must not restart helper, got %d restarts", client.Restarts())
	}

	allowed, _, _, err := client.Decide(ctx, "u1", "alpha", "search")
	if err != nil || !allowed {
		t.Fatalf("expected healthy helper after invalid inputs, got allowed=%v err=%v", allowed, err)
	}
}

func TestQueueTimeoutDeniesOnlyTimedOutCaller(t *testing.T) {
	markerPath := filepath.Join(t.TempDir(), "in-flight.marker")
	launcher := &sequenceLauncher{
		specs: []helperSpec{
			{mode: "slow", delay: 250 * time.Millisecond, markerPath: markerPath},
		},
	}

	ctx := context.Background()
	client, err := startWithLauncher(ctx, launcher)
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	defer func() { _ = client.Close() }()

	type result struct {
		allowed bool
		queue   time.Duration
		rt      time.Duration
		err     error
	}
	firstDone := make(chan result, 1)
	go func() {
		a, q, rt, err := client.Decide(ctx, "u1", "alpha", "search")
		firstDone <- result{a, q, rt, err}
	}()

	waitForFile(t, markerPath, 2*time.Second)

	shortCtx, cancel := context.WithTimeout(ctx, 40*time.Millisecond)
	defer cancel()
	allowedB, queueB, rtB, errB := client.Decide(shortCtx, "u2", "beta", "read")
	if allowedB {
		t.Fatalf("expected queued timeout caller to be denied")
	}
	if !errors.Is(errB, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded for queued caller, got %v", errB)
	}
	if queueB < 20*time.Millisecond {
		t.Fatalf("expected measurable queue wait, got %v", queueB)
	}
	if rtB != 0 {
		t.Fatalf("expected zero roundTrip for queue-only timeout, got %v", rtB)
	}

	resA := <-firstDone
	if resA.err != nil || !resA.allowed {
		t.Fatalf("expected in-flight caller A to succeed, got allowed=%v err=%v", resA.allowed, resA.err)
	}
	if client.Restarts() != 0 {
		t.Fatalf("queue timeout must not reap or restart helper, got %d restarts", client.Restarts())
	}
}

func TestQueueTimeIncludedInCallerDeadline(t *testing.T) {
	markerPath := filepath.Join(t.TempDir(), "inflight.marker")
	launcher := &sequenceLauncher{
		specs: []helperSpec{
			{mode: "slow", delay: 180 * time.Millisecond, markerPath: markerPath},
			{mode: "normal"},
		},
	}

	ctx := context.Background()
	client, err := startWithLauncher(ctx, launcher)
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	defer func() { _ = client.Close() }()

	firstDone := make(chan error, 1)
	go func() {
		allowed, _, _, err := client.Decide(ctx, "u1", "alpha", "search")
		if err != nil {
			firstDone <- err
			return
		}
		if !allowed {
			firstDone <- errors.New("expected allow for caller A")
			return
		}
		firstDone <- nil
	}()

	waitForFile(t, markerPath, 2*time.Second)

	// Total deadline (250ms) exceeds caller A's remaining ~180ms wait, leaving ~70ms for caller B's 180ms round trip.
	ctxB, cancelB := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancelB()
	allowedB, queueB, rtB, errB := client.Decide(ctxB, "u2", "beta", "search")
	if allowedB || !errors.Is(errB, context.DeadlineExceeded) {
		t.Fatalf("expected caller B to fail with DeadlineExceeded, got allowed=%v err=%v", allowedB, errB)
	}
	if queueB < 80*time.Millisecond {
		t.Fatalf("expected queue wait to consume part of deadline, got queue=%v", queueB)
	}
	if rtB <= 0 {
		t.Fatalf("expected caller B to enter in-flight before timing out, got roundTrip=%v", rtB)
	}

	if err := <-firstDone; err != nil {
		t.Fatalf("caller A failed: %v", err)
	}

	allowedC, _, _, errC := client.Decide(ctx, "u2", "beta", "read")
	if errC != nil || !allowedC {
		t.Fatalf("expected fresh helper recovery after caller B in-flight timeout, got allowed=%v err=%v", allowedC, errC)
	}
	if client.Restarts() != 1 {
		t.Fatalf("expected 1 restart after in-flight timeout, got %d", client.Restarts())
	}
}

func TestInFlightTimeoutReapsHelperAndStartsFreshWithNewID(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "ids.log")
	launcher := &sequenceLauncher{
		specs: []helperSpec{
			{mode: "slow", delay: 800 * time.Millisecond, logPath: logPath},
			{mode: "normal", logPath: logPath},
		},
	}

	ctx := context.Background()
	client, err := startWithLauncher(ctx, launcher)
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	defer func() { _ = client.Close() }()

	firstProc := client.currentProc()
	if firstProc == nil {
		t.Fatalf("expected live helper after start")
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 60*time.Millisecond)
	defer cancel()

	start := time.Now()
	allowed, _, _, err := client.Decide(timeoutCtx, "u1", "alpha", "search")
	elapsed := time.Since(start)
	if allowed || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected in-flight DeadlineExceeded, got allowed=%v err=%v", allowed, err)
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("in-flight timeout returned too slowly (%v), possible hang on late reply", elapsed)
	}
	if client.currentProc() != nil {
		t.Fatalf("expected helper to be discarded and reaped on in-flight timeout")
	}
	if firstProc.cmd.ProcessState == nil {
		t.Fatalf("expected first helper process to be reaped via Wait()")
	}

	allowed2, _, _, err2 := client.Decide(ctx, "u1", "alpha", "read")
	if err2 != nil || !allowed2 {
		t.Fatalf("expected next request to succeed on fresh helper, got allowed=%v err=%v", allowed2, err2)
	}
	if client.Restarts() != 1 {
		t.Fatalf("expected Restarts()==1, got %d", client.Restarts())
	}

	rawLog, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	var decideIDs []string
	for _, line := range strings.Split(strings.TrimSpace(string(rawLog)), "\n") {
		var req wireRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			t.Fatalf("unmarshal logged request: %v", err)
		}
		if req.Kind == kindDecide {
			decideIDs = append(decideIDs, req.ID)
		}
	}
	if len(decideIDs) != 2 {
		t.Fatalf("expected 2 decide requests logged, got %d", len(decideIDs))
	}
	if decideIDs[0] == decideIDs[1] {
		t.Fatalf("expected fresh request ID after restart, got duplicate %q", decideIDs[0])
	}
}

func TestMalformedAndMismatchedRepliesFailClosedAndReap(t *testing.T) {
	faultModes := []struct {
		mode    string
		wantErr error
	}{
		{mode: "invalid_json", wantErr: ErrProtocol},
		{mode: "duplicate_allow", wantErr: ErrProtocol},
		{mode: "case_alias", wantErr: ErrProtocol},
		{mode: "missing_allow", wantErr: ErrProtocol},
		{mode: "unknown_field", wantErr: ErrProtocol},
		{mode: "trailing_garbage", wantErr: ErrProtocol},
		{mode: "oversized", wantErr: ErrProtocol},
		{mode: "wrong_kind", wantErr: ErrProtocol},
		{mode: "wrong_id", wantErr: ErrProtocol},
		{mode: "wrong_subject", wantErr: ErrProtocol},
		{mode: "wrong_vault", wantErr: ErrProtocol},
		{mode: "wrong_operation", wantErr: ErrProtocol},
		{mode: "unexpected_ok_field", wantErr: ErrProtocol},
		{mode: "double_reply", wantErr: ErrProtocol},
		{mode: "early_exit", wantErr: ErrHelperExited},
	}

	for _, tc := range faultModes {
		t.Run(tc.mode, func(t *testing.T) {
			launcher := &sequenceLauncher{
				specs: []helperSpec{
					{mode: tc.mode},
					{mode: "normal"},
				},
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			client, err := startWithLauncher(ctx, launcher)
			if err != nil {
				t.Fatalf("start failed: %v", err)
			}
			defer func() { _ = client.Close() }()

			firstProc := client.currentProc()
			allowed, _, _, err := client.Decide(ctx, "u1", "alpha", "search")
			if allowed {
				t.Fatalf("fault mode %s unexpectedly allowed request", tc.mode)
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("fault mode %s: got err=%v, want %v", tc.mode, err, tc.wantErr)
			}
			if client.currentProc() != nil {
				t.Fatalf("fault mode %s left broken helper installed", tc.mode)
			}
			if firstProc.cmd.ProcessState == nil {
				t.Fatalf("fault mode %s did not reap helper process", tc.mode)
			}

			allowedNext, _, _, errNext := client.Decide(ctx, "u1", "alpha", "search")
			if errNext != nil || !allowedNext {
				t.Fatalf("fault mode %s failed to recover on next request: allowed=%v err=%v", tc.mode, allowedNext, errNext)
			}
			if client.Restarts() != 1 {
				t.Fatalf("fault mode %s: expected 1 restart, got %d", tc.mode, client.Restarts())
			}
		})
	}
}

func TestBadHealthFailsStart(t *testing.T) {
	modes := []string{
		"bad_health_exit",
		"bad_health_id",
		"bad_health_false",
		"bad_health_malformed",
	}

	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			launcher := &sequenceLauncher{specs: []helperSpec{{mode: mode}}}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()

			client, err := startWithLauncher(ctx, launcher)
			if err == nil {
				_ = client.Close()
				t.Fatalf("mode %s unexpectedly succeeded on Start", mode)
			}
		})
	}
}

func TestCloseIdempotentAndUnblocksInFlight(t *testing.T) {
	markerPath := filepath.Join(t.TempDir(), "hang.marker")
	launcher := &sequenceLauncher{
		specs: []helperSpec{
			{mode: "hang", markerPath: markerPath},
		},
	}

	ctx := context.Background()
	client, err := startWithLauncher(ctx, launcher)
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	workDir := client.hostWorkDir

	decideDone := make(chan error, 1)
	go func() {
		allowed, _, _, err := client.Decide(ctx, "u1", "alpha", "search")
		if allowed {
			decideDone <- errors.New("hung call returned allow")
			return
		}
		decideDone <- err
	}()

	waitForFile(t, markerPath, 2*time.Second)

	var wg sync.WaitGroup
	var closeErrs atomic.Int64
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := client.Close(); err != nil {
				closeErrs.Add(1)
			}
		}()
	}

	select {
	case err := <-decideDone:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("expected ErrClosed on unblocked call, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("Close() did not unblock hung in-flight Decide")
	}

	wg.Wait()
	if closeErrs.Load() != 0 {
		t.Fatalf("expected nil Close errors, got %d", closeErrs.Load())
	}

	if _, err := os.Stat(workDir); !os.IsNotExist(err) {
		t.Fatalf("expected hostWorkDir %s to be removed on Close", workDir)
	}

	if allowed, _, _, err := client.Decide(ctx, "u1", "alpha", "search"); allowed || !errors.Is(err, ErrClosed) {
		t.Fatalf("post-close Decide: got allowed=%v err=%v, want false + ErrClosed", allowed, err)
	}
	if err := client.Health(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("post-close Health: got err=%v, want ErrClosed", err)
	}
}

func TestStartContextCancelAfterStartDoesNotKillHelper(t *testing.T) {
	launcher := &sequenceLauncher{specs: []helperSpec{{mode: "normal"}}}

	startCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	client, err := startWithLauncher(startCtx, launcher)
	if err != nil {
		cancel()
		t.Fatalf("start failed: %v", err)
	}
	defer func() { _ = client.Close() }()

	cancel()

	allowed, _, _, err := client.Decide(context.Background(), "u1", "alpha", "search")
	if err != nil || !allowed {
		t.Fatalf("canceling Start ctx must not kill persistent helper: allowed=%v err=%v", allowed, err)
	}
	if client.Restarts() != 0 {
		t.Fatalf("expected 0 restarts, got %d", client.Restarts())
	}
}

func (c *Client) Health(ctx context.Context) error {
	if c == nil {
		return ErrClosed
	}
	if ctx == nil {
		return ErrInvalidInput
	}
	if _, err := c.acquireSlot(ctx); err != nil {
		return err
	}
	defer func() { <-c.slot }()

	proc := c.currentProc()
	if proc == nil {
		return ErrHelperExited
	}
	if err := c.probeHealth(ctx, proc); err != nil {
		c.discardAndReap(proc)
		return err
	}
	return nil
}
