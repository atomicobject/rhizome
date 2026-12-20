package mailbox

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/testcli"
)

const (
	testVault     = "vault-spec0149_1"
	testIssuerHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

var (
	relayBinOnce  sync.Once
	relayBinDir   string
	relayBinPath  string
	fakeGuestPath string
	relayBuildErr error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if relayBinDir != "" {
		_ = os.RemoveAll(relayBinDir)
	}
	testcli.Cleanup()
	os.Exit(code)
}

func findRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

func buildTestRelayAndFakeGuest(t *testing.T) (string, string) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix relay executable and socket fixtures")
	}
	t.Helper()
	relayBinOnce.Do(func() {
		root := findRepoRoot(t)
		dir, err := os.MkdirTemp("", "rzm-mailbox-relay-bin-*")
		if err != nil {
			relayBuildErr = err
			return
		}
		relayBinDir = dir
		relayBinPath = filepath.Join(dir, "relay")
		cmd := exec.Command("go", "build", "-o", relayBinPath, ".")
		cmd.Dir = filepath.Join(root, "tools", "cloudproto", "aws", "relay")
		cmd.Env = append(os.Environ(), "GOPROXY=off")
		if out, err := cmd.CombinedOutput(); err != nil {
			relayBuildErr = errors.New("build relay: " + err.Error() + "\n" + string(out))
			return
		}

		src := filepath.Join(dir, "fake_guest.go")
		if err := os.WriteFile(src, []byte(fakeGuestSource), 0o600); err != nil {
			relayBuildErr = err
			return
		}
		fakeGuestPath = filepath.Join(dir, "cloudguest")
		gcmd := exec.Command("go", "build", "-o", fakeGuestPath, src)
		gcmd.Dir = dir
		if out, err := gcmd.CombinedOutput(); err != nil {
			relayBuildErr = errors.New("build fake guest: " + err.Error() + "\n" + string(out))
			return
		}
	})
	if relayBuildErr != nil {
		t.Fatalf("%v", relayBuildErr)
	}
	return relayBinPath, fakeGuestPath
}

const fakeGuestSource = `package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

func main() {
	fmt.Fprintln(os.Stderr, "STDERR_LEAK_CANARY_MUST_BE_DISCARDED")
	envMap := make(map[string]string)
	for _, entry := range os.Environ() {
		if k, v, ok := strings.Cut(entry, "="); ok {
			envMap[k] = v
		}
	}
	reader := bufio.NewReaderSize(os.Stdin, 64<<10)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) == 0 && err != nil {
			return
		}
		if err != nil {
			os.Exit(3)
		}
		trimmed := strings.TrimRight(string(line), "\r\n")
		var frame map[string]any
		if err := json.Unmarshal([]byte(trimmed), &frame); err != nil {
			os.Exit(4)
		}
		rawSum := sha256.Sum256([]byte(trimmed))
		reply := map[string]any{
			"ok":         true,
			"op":         frame["op"],
			"args":       os.Args[1:],
			"env":        envMap,
			"raw_sha256": hex.EncodeToString(rawSum[:]),
			"raw_len":    len(trimmed),
			"echo_meta":  frame["meta"],
		}
		if snap, ok := frame["snapshot"].(string); ok {
			sum := sha256.Sum256([]byte(snap))
			reply["snap_b64_sha256"] = hex.EncodeToString(sum[:])
			reply["snap_b64_len"] = len(snap)
		}
		if nested, ok := frame["nested"].(map[string]any); ok {
			if items, ok := nested["items"].([]any); ok && len(items) > 1 {
				if obj, ok := items[1].(map[string]any); ok {
					if blob, ok := obj["blob"].(string); ok {
						sum := sha256.Sum256([]byte(blob))
						reply["nested_blob_sha256"] = hex.EncodeToString(sum[:])
					}
				}
			}
		}
		enc, _ := json.Marshal(reply)
		_, _ = os.Stdout.Write(append(enc, '\n'))
	}
}
`

func newTestMailbox(t *testing.T, mock *StrictMockS3, mutate func(*MailboxConfig)) *Mailbox {
	t.Helper()
	store, err := NewLoopbackStore(mock.EndpointURL(), DriverAccessKey, 10*time.Second)
	if err != nil {
		t.Fatalf("NewLoopbackStore: %v", err)
	}
	t.Cleanup(store.Close)
	cfg := MailboxConfig{
		Store:           store,
		Bucket:          MockBucket,
		Vault:           testVault,
		Timeout:         10 * time.Second,
		BindTimeout:     10 * time.Second,
		PollInterval:    10 * time.Millisecond,
		MaxPollInterval: 50 * time.Millisecond,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	mb, err := NewMailbox(cfg)
	if err != nil {
		t.Fatalf("NewMailbox: %v", err)
	}
	return mb
}

type runningRelay struct {
	cmd     *exec.Cmd
	stdout  bytes.Buffer
	stderr  bytes.Buffer
	done    chan struct{}
	exitErr error
}

func startTestRelay(t *testing.T, relayBin string, mock *StrictMockS3, guestBin, tmpDir, sockPath string, mmapCap int) *runningRelay {
	t.Helper()
	args := []string{
		"--vault", testVault,
		"--issuer", testIssuerHex,
		"--bucket", MockBucket,
		"--region", MockRegion,
		"--s3-endpoint", mock.EndpointURL(),
		"--poll-initial", "10ms",
		"--poll-max", "25ms",
		"--bind-timeout", "10s",
		"--idle-timeout", "10s",
	}
	if sockPath != "" {
		args = append(args, "--socket", sockPath)
	} else {
		args = append(args, "--guest-bin", guestBin, "--tmp-dir", tmpDir, "--mmap-cap", "8388608")
		_ = mmapCap
	}
	cmd := exec.Command(relayBin, args...)
	cmd.Env = []string{
		"AWS_ACCESS_KEY_ID=" + RelayAccessKey,
		"AWS_SECRET_ACCESS_KEY=" + RelaySecretKey,
		"PARENT_SECRET_CANARY=MUST_NOT_ENTER_CLOUDGUEST",
	}
	r := &runningRelay{cmd: cmd, done: make(chan struct{})}
	cmd.Stdout = &r.stdout
	cmd.Stderr = &r.stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start relay: %v", err)
	}
	go func() {
		r.exitErr = cmd.Wait()
		close(r.done)
	}()
	t.Cleanup(func() {
		select {
		case <-r.done:
			return
		default:
		}
		_ = r.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-r.done:
		case <-time.After(3 * time.Second):
			_ = r.cmd.Process.Kill()
			<-r.done
		}
	})
	return r
}

func (r *runningRelay) stopAndWait(t *testing.T) (error, string) {
	t.Helper()
	_ = r.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-r.done:
		return r.exitErr, r.stdout.String() + r.stderr.String()
	case <-time.After(5 * time.Second):
		_ = r.cmd.Process.Kill()
		<-r.done
		return r.exitErr, r.stdout.String() + r.stderr.String()
	}
}

func TestMailboxPublishDedupAndValidation(t *testing.T) {
	t.Parallel()
	mock, err := NewStrictMockS3(MockBucket, testVault)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mock.Close() }()

	mb := newTestMailbox(t, mock, nil)
	ct := make([]byte, 4101)
	copy(ct, "RCSP\x01")
	_, _ = rand.Read(ct[5:])
	sum := sha256.Sum256(ct)
	wantKey := "objects/" + testVault + "/" + hex.EncodeToString(sum[:])

	k1, err := mb.Publish(context.Background(), ct)
	if err != nil {
		t.Fatalf("Publish 1: %v", err)
	}
	k2, err := mb.Publish(context.Background(), ct)
	if err != nil {
		t.Fatalf("Publish 2: %v", err)
	}
	if k1 != wantKey || k2 != wantKey {
		t.Fatalf("unexpected keys %q %q, want %q", k1, k2, wantKey)
	}
	if mock.PutCount(wantKey) != 1 {
		t.Fatalf("expected 1 PUT, got %d", mock.PutCount(wantKey))
	}
	m := mb.Metrics()
	if m.PublishPuts != 1 || m.PublishDedupHits != 1 || m.PublishBytes != int64(len(ct)) {
		t.Fatalf("unexpected publish metrics: %+v", m)
	}
	if _, err := mb.Publish(context.Background(), nil); !errors.Is(err, ErrMailboxValidation) {
		t.Fatalf("expected ErrMailboxValidation on empty bytes, got %v", err)
	}
	if len(mock.ForbiddenOps()) != 0 {
		t.Fatalf("unexpected forbidden ops: %v", mock.ForbiddenOps())
	}
}

func TestStrictMockS3IAMPolicyEnforcement(t *testing.T) {
	t.Parallel()
	mock, err := NewStrictMockS3(MockBucket, testVault)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mock.Close() }()

	doReq := func(method, path, auth string) int {
		req, _ := http.NewRequest(method, mock.EndpointURL()+path, nil)
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("http %s %s: %v", method, path, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	driverAuth := "AWS4-HMAC-SHA256 Credential=" + DriverAccessKey + "/x"
	relayAuth := "AWS4-HMAC-SHA256 Credential=" + RelayAccessKey + "/x"

	if code := doReq(http.MethodGet, "/"+MockBucket+"/mail/"+testVault+"/in/boot", driverAuth); code != 403 {
		t.Fatalf("driver GET in/ must be 403, got %d", code)
	}
	if code := doReq(http.MethodPut, "/"+MockBucket+"/mail/"+testVault+"/out/x", driverAuth); code != 403 {
		t.Fatalf("driver PUT out/ must be 403, got %d", code)
	}
	if code := doReq(http.MethodGet, "/"+MockBucket+"/mail/"+testVault+"/out/x", relayAuth); code != 403 {
		t.Fatalf("relay GET out/ must be 403, got %d", code)
	}
	if code := doReq(http.MethodPut, "/"+MockBucket+"/objects/"+testVault+"/abc", relayAuth); code != 403 {
		t.Fatalf("relay PUT objects/ must be 403, got %d", code)
	}
	if code := doReq(http.MethodGet, "/"+MockBucket+"/?list-type=2", driverAuth); code != 403 {
		t.Fatalf("ListBucket must be 403, got %d", code)
	}
	if code := doReq(http.MethodDelete, "/"+MockBucket+"/objects/"+testVault+"/abc", driverAuth); code != 403 {
		t.Fatalf("DELETE must be 403, got %d", code)
	}
	if code := doReq(http.MethodGet, "/"+MockBucket+"/mail/"+testVault+"/out/missing", "bad-auth"); code != 403 {
		t.Fatalf("unknown auth must be 403, got %d", code)
	}
	if len(mock.ForbiddenOps()) != 7 {
		t.Fatalf("expected 7 forbidden ops recorded, got %d: %v", len(mock.ForbiddenOps()), mock.ForbiddenOps())
	}
	if code := doReq(http.MethodGet, "/"+MockBucket+"/mail/"+testVault+"/in/boot", relayAuth); code != 403 {
		t.Fatalf("relay missing key must be 403, got %d", code)
	}
	if code := doReq(http.MethodGet, "/"+MockBucket+"/mail/"+testVault+"/out/missing", driverAuth); code != 404 {
		t.Fatalf("driver missing key must be 404, got %d", code)
	}
	if len(mock.ForbiddenOps()) != 7 {
		t.Fatalf("allowed missing key checks must not record forbidden ops, got %d", len(mock.ForbiddenOps()))
	}
}

func TestMailboxEndToEndChildModeSnapshotSubstitutionIsolationAndMetrics(t *testing.T) {
	t.Parallel()
	relayBin, guestBin := buildTestRelayAndFakeGuest(t)
	mock, err := NewStrictMockS3(MockBucket, testVault)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mock.Close() }()

	scratchDir := filepath.Join(t.TempDir(), "scratch")
	if err := os.Mkdir(scratchDir, 0o700); err != nil {
		t.Fatal(err)
	}
	relay := startTestRelay(t, relayBin, mock, guestBin, scratchDir, "", 8388608)

	mb := newTestMailbox(t, mock, nil)
	snap := bytes.Repeat([]byte("RCSP\x01sealed-snapshot-body-"), 100000)
	snapB64 := base64.StdEncoding.EncodeToString(snap)
	snapSHA := sha256.Sum256(snap)
	snapSHAHex := hex.EncodeToString(snapSHA[:])

	pubKey, err := mb.Publish(context.Background(), snap)
	if err != nil || pubKey != "objects/"+testVault+"/"+snapSHAHex {
		t.Fatalf("Publish: key=%q err=%v", pubKey, err)
	}
	challenge, err := mb.Reset(context.Background())
	if err != nil || len(challenge) != 64 {
		t.Fatalf("Reset: challenge=%q err=%v", challenge, err)
	}

	otherB64 := base64.StdEncoding.EncodeToString([]byte("small-grant-not-published"))
	canaryStr := "FRAME_CONFIDENTIAL_CANARY_424242"
	origFrame := map[string]any{
		"op":       "open",
		"meta":     map[string]any{"grant": otherB64, "canary": canaryStr, "keep_null": nil},
		"snapshot": snapB64,
		"nested":   map[string]any{"items": []any{1, map[string]any{"blob": snapB64}}},
	}
	beforeJSON, _ := json.Marshal(origFrame)

	reply, err := mb.ExchangeMap(context.Background(), origFrame)
	if err != nil {
		t.Fatalf("ExchangeMap: %v", err)
	}
	afterJSON, _ := json.Marshal(origFrame)
	if !bytes.Equal(beforeJSON, afterJSON) {
		t.Fatal("ExchangeMap mutated caller frame")
	}
	if reply["ok"] != true || reply["op"] != "open" {
		t.Fatalf("unexpected reply: %v", reply)
	}
	envMap := reply["env"].(map[string]any)
	if len(envMap) != 3 || envMap["RHIZOME_SQLITE_MMAP_SIZE"] != "8388608" || envMap["TMPDIR"] != scratchDir || envMap["SQLITE_TMPDIR"] != scratchDir {
		t.Fatalf("unexpected child env: %v", envMap)
	}
	wantB64SHA := sha256.Sum256([]byte(snapB64))
	wantB64Hex := hex.EncodeToString(wantB64SHA[:])
	if reply["snap_b64_sha256"] != wantB64Hex || reply["nested_blob_sha256"] != wantB64Hex {
		t.Fatalf("restored snapshot hash mismatch: %v", reply)
	}

	inKey := "mail/" + testVault + "/in/" + challenge + "/" + mb.RelayNonce() + "/1"
	rawIn, ok := mock.GetDirect(inKey)
	if !ok || len(rawIn) >= 4096 {
		t.Fatalf("expected compact inbound envelope <4KiB, ok=%v len=%d", ok, len(rawIn))
	}
	var inDoc map[string]any
	if err := json.Unmarshal(rawIn, &inDoc); err != nil {
		t.Fatal(err)
	}
	refs := inDoc["refs"].([]any)
	if len(refs) != 2 {
		t.Fatalf("expected 2 refs, got %d", len(refs))
	}

	ex, hasEx := mb.LastExchangeMetrics()
	if !hasEx || ex.Seq != 1 || ex.SubstitutedRefs != 2 || ex.SubstitutedBytes != int64(2*len(snap)) {
		t.Fatalf("unexpected exchange metrics: %+v", ex)
	}
	if ex.Relay == nil || ex.Relay.ObjectCount != 2 || ex.Relay.ObjectBytes != int64(2*len(snap)) {
		t.Fatalf("unexpected relay metrics: %+v", ex.Relay)
	}

	reply2, err := mb.ExchangeMap(context.Background(), map[string]any{"op": "search", "meta": map[string]any{"q": "alpha"}})
	if err != nil || reply2["op"] != "search" || mb.Metrics().Exchanges != 2 {
		t.Fatalf("second exchange failed: reply=%v err=%v metrics=%+v", reply2, err, mb.Metrics())
	}
	if len(mock.ForbiddenOps()) != 0 {
		t.Fatalf("unexpected forbidden ops: %v", mock.ForbiddenOps())
	}

	exitErr, logs := relay.stopAndWait(t)
	if exitErr != nil {
		t.Fatalf("expected clean relay exit on SIGTERM, got %v (logs=%q)", exitErr, logs)
	}
	for _, forbidden := range []string{
		canaryStr, "STDERR_LEAK_CANARY_MUST_BE_DISCARDED",
		RelayAccessKey, RelaySecretKey, "MUST_NOT_ENTER_CLOUDGUEST", "sealed-snapshot-body-",
	} {
		if strings.Contains(logs, forbidden) {
			t.Fatalf("sensitive canary %q leaked into relay logs", forbidden)
		}
	}
}

func TestMailboxEndToEndDirectUnixSocketMode(t *testing.T) {
	t.Parallel()
	relayBin, _ := buildTestRelayAndFakeGuest(t)
	mock, err := NewStrictMockS3(MockBucket, testVault)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mock.Close() }()

	sockDir, err := os.MkdirTemp("/tmp", "rzm-sock-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(sockDir) }()
	sockPath := filepath.Join(sockDir, "g.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	var mu sync.Mutex
	var gotFrames []map[string]any
	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		r := bufio.NewReader(conn)
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				return
			}
			var f map[string]any
			if err := json.Unmarshal(line, &f); err != nil {
				return
			}
			mu.Lock()
			gotFrames = append(gotFrames, f)
			mu.Unlock()
			snap, _ := f["snap"].(string)
			resp, _ := marshalCompactJSON(map[string]any{"via": "unix-socket", "op": f["op"], "len": len(snap)})
			_, _ = conn.Write(append(resp, '\n'))
		}
	}()

	relay := startTestRelay(t, relayBin, mock, "", "", sockPath, 0)
	mb := newTestMailbox(t, mock, nil)
	snap := bytes.Repeat([]byte("direct-mode-snapshot-"), 5000)
	snapB64 := base64.StdEncoding.EncodeToString(snap)
	if _, err := mb.Publish(context.Background(), snap); err != nil {
		t.Fatal(err)
	}
	if _, err := mb.Reset(context.Background()); err != nil {
		t.Fatal(err)
	}

	reply, err := mb.ExchangeMap(context.Background(), map[string]any{"op": "open-direct", "snap": snapB64})
	if err != nil {
		t.Fatalf("ExchangeMap: %v", err)
	}
	if reply["via"] != "unix-socket" || reply["op"] != "open-direct" {
		t.Fatalf("unexpected socket reply: %v", reply)
	}
	mu.Lock()
	if len(gotFrames) != 1 || gotFrames[0]["snap"] != snapB64 {
		t.Fatalf("expected restored snap over unix socket")
	}
	mu.Unlock()
	if len(mock.ForbiddenOps()) != 0 {
		t.Fatalf("unexpected forbidden ops: %v", mock.ForbiddenOps())
	}

	_, _ = relay.stopAndWait(t)
	<-srvDone
}

func TestMailboxRestartAntiReplayAndConcurrentSerialExchange(t *testing.T) {
	t.Parallel()
	relayBin, guestBin := buildTestRelayAndFakeGuest(t)
	mock, err := NewStrictMockS3(MockBucket, testVault)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mock.Close() }()

	s1 := filepath.Join(t.TempDir(), "s1")
	s2 := filepath.Join(t.TempDir(), "s2")
	_ = os.Mkdir(s1, 0o700)
	_ = os.Mkdir(s2, 0o700)

	mb := newTestMailbox(t, mock, nil)
	c1, err := mb.Reset(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	p1 := startTestRelay(t, relayBin, mock, guestBin, s1, "", 0)
	r1, err := mb.ExchangeMap(context.Background(), map[string]any{"op": "launch1-req1"})
	if err != nil || r1["op"] != "launch1-req1" {
		t.Fatalf("launch1 exchange: %v %v", r1, err)
	}
	rn1 := mb.RelayNonce()
	_, _ = p1.stopAndWait(t)

	p2 := startTestRelay(t, relayBin, mock, guestBin, s2, "", 0)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if raw, ok := mock.GetDirect("mail/" + testVault + "/out/" + c1 + "/hello"); ok {
			var doc map[string]any
			_ = json.Unmarshal(raw, &doc)
			if doc["relay_nonce"] != rn1 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	outKey1 := "mail/" + testVault + "/out/" + c1 + "/" + rn1 + "/1"
	outBefore, _ := mock.GetDirect(outKey1)
	time.Sleep(80 * time.Millisecond)
	outAfter, _ := mock.GetDirect(outKey1)
	if !bytes.Equal(outBefore, outAfter) {
		t.Fatal("launch 2 replayed launch 1 frame")
	}

	c2, err := mb.Reset(context.Background())
	if err != nil || c2 == c1 {
		t.Fatalf("Reset c2: %q %v", c2, err)
	}
	var wg sync.WaitGroup
	var opsMu sync.Mutex
	var gotOps []string
	for _, op := range []string{"op-a", "op-b"} {
		wg.Add(1)
		go func(op string) {
			defer wg.Done()
			res, err := mb.ExchangeMap(context.Background(), map[string]any{"op": op})
			if err != nil {
				t.Errorf("concurrent exchange %s: %v", op, err)
				return
			}
			opsMu.Lock()
			gotOps = append(gotOps, res["op"].(string))
			opsMu.Unlock()
		}(op)
	}
	wg.Wait()
	if len(gotOps) != 2 || mb.RelayNonce() == rn1 || mb.Metrics().Exchanges != 3 {
		t.Fatalf("unexpected concurrent results: ops=%v rn=%s metrics=%+v", gotOps, mb.RelayNonce(), mb.Metrics())
	}
	_, _ = p2.stopAndWait(t)
}

func TestMailboxFailClosedHostileEnvelopesBudgetsAuthAndCorruption(t *testing.T) {
	t.Parallel()
	relayBin, guestBin := buildTestRelayAndFakeGuest(t)
	mock, err := NewStrictMockS3(MockBucket, testVault)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mock.Close() }()

	mb := newTestMailbox(t, mock, func(c *MailboxConfig) {
		c.Timeout = 120 * time.Millisecond
		c.BindTimeout = 120 * time.Millisecond
	})
	if _, err := mb.Reset(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := mb.Exchange(context.Background(), []byte(`{"op":"hello"}`)); !errors.Is(err, ErrMailboxTimeout) {
		t.Fatalf("expected ErrMailboxTimeout, got %v", err)
	}
	if _, err := mb.Exchange(context.Background(), []byte(`{"op":"after-poison"}`)); !errors.Is(err, ErrMailboxState) {
		t.Fatalf("expected ErrMailboxState after poison, got %v", err)
	}

	c2, err := mb.Reset(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	rn := strings.Repeat("a", 64)
	hello, _ := marshalCompactJSON(map[string]any{"v": 1, "vault": testVault, "challenge": c2, "relay_nonce": rn})
	mock.PutDirect("mail/"+testVault+"/out/"+c2+"/hello", hello)
	badOut, _ := marshalCompactJSON(map[string]any{"v": 1, "vault": testVault, "challenge": c2, "relay_nonce": rn, "seq": 99, "frame": map[string]any{}})
	mock.PutDirect("mail/"+testVault+"/out/"+c2+"/"+rn+"/1", badOut)
	if _, err := mb.Exchange(context.Background(), []byte(`{"op":"tampered-seq"}`)); !errors.Is(err, ErrMailboxProtocol) {
		t.Fatalf("expected ErrMailboxProtocol on bad seq, got %v", err)
	}
	if !mb.Broken() {
		t.Fatal("expected mailbox to be poisoned after protocol error")
	}

	for _, rawHello := range []string{
		`{"v":"1","vault":"` + testVault + `","challenge":"` + c2 + `","relay_nonce":"` + rn + `"}`,
		`{"v":1,"vault":"` + testVault + `","challenge":"` + c2 + `","relay_nonce":"` + rn + `","extra":1}`,
		`{"v":1,"vault":"` + testVault + `","challenge":"` + c2 + `"}`,
	} {
		if _, err := parseHelloDoc([]byte(rawHello), testVault, c2); !errors.Is(err, ErrMailboxProtocol) {
			t.Fatalf("expected ErrMailboxProtocol for hello %s, got %v", rawHello, err)
		}
	}
	for _, rawOut := range []string{
		`{"v":"1","vault":"` + testVault + `","challenge":"` + c2 + `","relay_nonce":"` + rn + `","seq":1,"frame":{}}`,
		`{"v":1,"vault":"` + testVault + `","challenge":"` + c2 + `","relay_nonce":"` + rn + `","seq":"1","frame":{}}`,
		`{"v":1,"vault":"` + testVault + `","challenge":"` + c2 + `","relay_nonce":"` + rn + `","seq":1,"frame":null}`,
		`{"v":1,"vault":"` + testVault + `","challenge":"` + c2 + `","relay_nonce":"` + rn + `","seq":1,"frame":{},"metrics":{"object_fetch_ms":"0","object_bytes":0,"object_count":0,"guest_ms":0,"relay_total_ms":0,"in_polls":1}}`,
		`{"v":1,"vault":"` + testVault + `","challenge":"` + c2 + `","relay_nonce":"` + rn + `","seq":1,"frame":{},"metrics":{"object_fetch_ms":0,"object_bytes":"0","object_count":0,"guest_ms":0,"relay_total_ms":0,"in_polls":1}}`,
		`{"v":1,"vault":"` + testVault + `","challenge":"` + c2 + `","relay_nonce":"` + rn + `","seq":1,"frame":{},"metrics":{}}`,
	} {
		if _, _, err := parseOutboundEnvelope([]byte(rawOut), testVault, c2, rn, 1, MaxMailBytes); !errors.Is(err, ErrMailboxProtocol) {
			t.Fatalf("expected ErrMailboxProtocol for outbound %s, got %v", rawOut, err)
		}
	}

	mbVal := newTestMailbox(t, mock, func(c *MailboxConfig) { c.MaxMailBytes = 64 << 10 })
	if _, err := mbVal.Reset(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := mbVal.ExchangeMap(context.Background(), map[string]any{"bad": math.NaN()}); !errors.Is(err, ErrMailboxValidation) {
		t.Fatalf("expected ErrMailboxValidation for NaN, got %v", err)
	}
	if _, err := mbVal.Exchange(context.Background(), []byte(`[]`)); !errors.Is(err, ErrMailboxValidation) {
		t.Fatalf("expected ErrMailboxValidation for array root, got %v", err)
	}
	deep := strings.Repeat(`{"a":`, MaxJSONDepth+2) + `1` + strings.Repeat(`}`, MaxJSONDepth+2)
	if _, err := mbVal.Exchange(context.Background(), []byte(deep)); !errors.Is(err, ErrMailboxValidation) {
		t.Fatalf("expected ErrMailboxValidation for depth limit, got %v", err)
	}
	unpublished := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("unpublished-blob"), 5000))
	if _, err := mbVal.ExchangeMap(context.Background(), map[string]any{"op": "open", "snapshot": unpublished}); !errors.Is(err, ErrMailboxValidation) {
		t.Fatalf("expected ErrMailboxValidation for oversized unpublished blob, got %v", err)
	}
	if mbVal.Broken() {
		t.Fatal("validation errors must not poison mailbox")
	}

	mbBudget := newTestMailbox(t, mock, func(c *MailboxConfig) {
		c.MaxRequests = 3
		c.BindTimeout = 5 * time.Second
	})
	if _, err := mbBudget.Reset(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := mbBudget.Exchange(context.Background(), []byte(`{"op":"budget"}`)); !errors.Is(err, ErrMailboxBudget) {
		t.Fatalf("expected ErrMailboxBudget, got %v", err)
	}

	mbPolls := newTestMailbox(t, mock, func(c *MailboxConfig) {
		c.MaxPollsPerExchange = 2
		c.BindTimeout = 5 * time.Second
	})
	if _, err := mbPolls.Reset(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := mbPolls.Exchange(context.Background(), []byte(`{"op":"polls"}`)); !errors.Is(err, ErrMailboxBudget) {
		t.Fatalf("expected ErrMailboxBudget on poll cap, got %v", err)
	}

	mbCancel := newTestMailbox(t, mock, func(c *MailboxConfig) { c.BindTimeout = 5 * time.Second })
	if _, err := mbCancel.Reset(context.Background()); err != nil {
		t.Fatal(err)
	}
	cancelCtx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(40*time.Millisecond, cancel)
	if _, err := mbCancel.Exchange(cancelCtx, []byte(`{"op":"cancel"}`)); !errors.Is(err, ErrMailboxTimeout) || !errors.Is(err, context.Canceled) {
		t.Fatalf("expected ErrMailboxTimeout wrapping context.Canceled, got %v", err)
	}

	for _, withLen := range []bool{true, false} {
		oversizeMB, err := NewMailbox(MailboxConfig{
			Store: &oversizedStubStore{
				payload:          bytes.Repeat([]byte("x"), MaxBootBytes+10),
				hasContentLength: withLen,
			},
			Bucket:      MockBucket,
			Vault:       testVault,
			Timeout:     time.Second,
			BindTimeout: time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := oversizeMB.Reset(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, err := oversizeMB.Exchange(context.Background(), []byte(`{"op":"oversize"}`)); !errors.Is(err, ErrMailboxProtocol) {
			t.Fatalf("withContentLength=%v: expected ErrMailboxProtocol, got %v", withLen, err)
		}
	}

	mbAuth := newTestMailbox(t, mock, func(c *MailboxConfig) { c.BindTimeout = 5 * time.Second })
	if _, err := mbAuth.Reset(context.Background()); err != nil {
		t.Fatal(err)
	}
	mock.SetForcedErrorCode("InvalidAccessKeyId")
	t0 := time.Now()
	_, err = mbAuth.Exchange(context.Background(), []byte(`{"op":"auth-fail"}`))
	elapsed := time.Since(t0)
	mock.SetForcedErrorCode("")
	if !errors.Is(err, ErrMailboxTransport) || elapsed >= time.Second {
		t.Fatalf("expected fast ErrMailboxTransport, got err=%v elapsed=%v", err, elapsed)
	}

	corruptDir := filepath.Join(t.TempDir(), "corrupt")
	_ = os.Mkdir(corruptDir, 0o700)
	relay := startTestRelay(t, relayBin, mock, guestBin, corruptDir, "", 0)
	mbCorrupt := newTestMailbox(t, mock, func(c *MailboxConfig) {
		c.Timeout = time.Second
		c.BindTimeout = 5 * time.Second
	})
	snap := bytes.Repeat([]byte("good-snapshot-bytes"), 100)
	key, err := mbCorrupt.Publish(context.Background(), snap)
	if err != nil {
		t.Fatal(err)
	}
	mock.PutDirect(key, bytes.Repeat([]byte("evil-snapshot-bytes"), 100))
	if _, err := mbCorrupt.Reset(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := mbCorrupt.ExchangeMap(context.Background(), map[string]any{
		"op": "open", "snapshot": base64.StdEncoding.EncodeToString(snap),
	}); !errors.Is(err, ErrMailboxTimeout) {
		t.Fatalf("expected ErrMailboxTimeout on relay abort, got %v", err)
	}
	select {
	case <-relay.done:
		if relay.exitErr == nil {
			t.Fatal("expected relay to exit non-zero on corrupted object")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("relay did not exit after corrupted object")
	}
}

type oversizedStubStore struct {
	payload          []byte
	hasContentLength bool
}

func (s *oversizedStubStore) PutObject(context.Context, PutObjectInput) error { return nil }

func (s *oversizedStubStore) GetObject(context.Context, GetObjectInput) (GetObjectOutput, error) {
	out := GetObjectOutput{Body: io.NopCloser(bytes.NewReader(s.payload))}
	if s.hasContentLength {
		out.ContentLength = int64(len(s.payload))
		out.HasContentLength = true
	}
	return out, nil
}
