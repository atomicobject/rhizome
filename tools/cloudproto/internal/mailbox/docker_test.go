//go:build cloudproto_docker

package mailbox

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

type dockerTestEnv struct {
	artifactsDir string
	cliPath      string
	imageTag     string
}

func prepareDockerTestEnv(t *testing.T) dockerTestEnv {
	t.Helper()
	if _, err := exec.LookPath("docker"); err != nil {
		t.Fatalf("docker unavailable: %v", err)
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Fatalf("docker daemon unavailable: %v", err)
	}

	root := findRepoRoot(t)
	workDir := t.TempDir()
	artifactsDir := filepath.Join(workDir, "artifacts")
	if err := os.Mkdir(artifactsDir, 0o700); err != nil {
		t.Fatal(err)
	}

	cliPath := filepath.Join(artifactsDir, "rzm-cli")
	if envCLI := strings.TrimSpace(os.Getenv("RZM_CLOUDPROTO_CLI")); envCLI != "" {
		cliPath = envCLI
	} else if candidate := filepath.Join(root, "bin", runtime.GOOS, "rzm-cli"); isExecFile(candidate) {
		cliPath = candidate
	} else {
		cmd := exec.Command("go", "build", "-mod=vendor", "-tags", "fts5", "-o", cliPath, ".")
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build rzm-cli: %v\n%s", err, out)
		}
	}

	relayPath := filepath.Join(artifactsDir, "relay")
	relayCmd := exec.Command("go", "build", "-o", relayPath, ".")
	relayCmd.Dir = filepath.Join(root, "tools", "cloudproto", "aws", "relay")
	relayCmd.Env = append(os.Environ(), "GOPROXY=off")
	if out, err := relayCmd.CombinedOutput(); err != nil {
		t.Fatalf("build relay: %v\n%s", err, out)
	}

	guestBin := filepath.Join(workDir, "cloudguest")
	recBin := filepath.Join(workDir, "testrecipient")
	buildCmd := exec.Command(
		filepath.Join(root, "tools", "cloudproto", "cmd", "cloudguest", "build.sh"),
		"--test-recipient", recBin, guestBin,
	)
	buildCmd.Dir = root
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build.sh failed: %v\n%s", err, out)
	}

	dockerCtx := filepath.Join(workDir, "docker-ctx")
	if err := os.Mkdir(dockerCtx, 0o700); err != nil {
		t.Fatal(err)
	}
	copyTestFile(t, guestBin, filepath.Join(dockerCtx, "cloudguest"), 0o555)
	copyTestFile(t, recBin, filepath.Join(dockerCtx, "recipient"), 0o555)
	dockerfile := "FROM scratch\n" +
		"COPY --chmod=0555 cloudguest /cloudguest\n" +
		"COPY --chmod=0555 recipient /recipient\n" +
		"USER 65532:65532\n" +
		"ENTRYPOINT [\"/cloudguest\"]\n"
	if err := os.WriteFile(filepath.Join(dockerCtx, "Dockerfile"), []byte(dockerfile), 0o600); err != nil {
		t.Fatal(err)
	}

	imageTag := fmt.Sprintf("rhizome-cloudproto-mailbox-test:%d", time.Now().UnixNano())
	imgCmd := exec.Command("docker", "build", "--platform", "linux/arm64", "-q", "-t", imageTag, dockerCtx)
	if out, err := imgCmd.CombinedOutput(); err != nil {
		t.Fatalf("docker build: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		_ = exec.Command("docker", "image", "rm", "-f", imageTag).Run()
	})

	return dockerTestEnv{
		artifactsDir: artifactsDir,
		cliPath:      cliPath,
		imageTag:     imageTag,
	}
}

func isExecFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Mode().Perm()&0o111 != 0
}

func copyTestFile(t *testing.T, src, dst string, mode os.FileMode) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read %s: %v", src, err)
	}
	if err := os.WriteFile(dst, data, mode); err != nil {
		t.Fatalf("write %s: %v", dst, err)
	}
}

func listBaselineContainers(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("docker", "ps", "-a", "--filter", "name=rzm-cmp-", "--format", "{{.Names}}").Output()
	if err != nil {
		t.Fatalf("docker ps: %v", err)
	}
	return strings.TrimSpace(string(out))
}

func TestBaselineReal4000NoteDockerInterop(t *testing.T) {
	env := prepareDockerTestEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	vault := "vault-4000-interop"
	revision := "r1"
	key, ct, err := snapshot.Build(ctx, env.cliPath, vault, revision, 4000)
	if err != nil {
		t.Fatalf("snapshot.Build(4000): %v", err)
	}

	guest, err := NewBaseline(ctx, env.artifactsDir, env.imageTag, vault, revision, [32]byte(key), ct)
	if err != nil {
		t.Fatalf("NewBaseline: %v", err)
	}
	defer func() { _ = guest.Close() }()

	base := guest.(*Baseline)
	if !guest.Alive() {
		t.Fatal("prestaged baseline must report Alive")
	}
	if fp, chal := guest.Recipient(); fp != "" || chal != "" {
		t.Fatalf("expected empty Recipient before Open, got fp=%q chal=%q", fp, chal)
	}
	preMetrics := base.BaselineMetrics()
	if preMetrics.Preboot <= 0 || preMetrics.Mailbox.PublishPuts <= 1 || preMetrics.Mailbox.PublishBytes != int64(len(ct)) {
		t.Fatalf("expected multi-chunk prestaging in NewBaseline, got %+v (ct=%d)", preMetrics, len(ct))
	}
	if preMetrics.ObjectBytes != 0 {
		t.Fatalf("expected 0 transferred ObjectBytes before Open, got %d", preMetrics.ObjectBytes)
	}
	if running := listBaselineContainers(t); running != "" {
		t.Fatalf("NewBaseline must not start Docker container before Open, found %q", running)
	}

	var openAuthCalls atomic.Int32
	openAuth := func(context.Context) error {
		openAuthCalls.Add(1)
		return nil
	}
	assign := hosted.Assignment{
		Run:        "rzm-4k-docker",
		Vault:      vault,
		Revision:   revision,
		Generation: 1,
	}
	if err := guest.Open(ctx, assign, openAuth); err != nil {
		t.Fatalf("Baseline.Open(4000): %v", err)
	}
	if openAuthCalls.Load() < 6 {
		t.Fatalf("expected >=6 authorize checks during Open, got %d", openAuthCalls.Load())
	}
	if !guest.Alive() {
		t.Fatal("opened baseline must report Alive")
	}
	fp, chal := guest.Recipient()
	if len(fp) != 64 || len(chal) != 64 {
		t.Fatalf("expected 64-hex fingerprint and challenge after Open, got fp=%q chal=%q", fp, chal)
	}

	m := guest.Metrics()
	if m.Open <= 0 || m.PeakRSSKiB <= 0 || m.ObjectBytes != int64(len(ct)) {
		t.Fatalf("unexpected hosted.Metrics after 4000-note Open: %+v (want ObjectBytes=%d)", m, len(ct))
	}
	bm := base.BaselineMetrics()
	if bm.Mailbox.SubstitutedRefs <= 1 || bm.Mailbox.SubstitutedBytes != int64(len(ct)) {
		t.Fatalf("expected multi-chunk substituted transfer, got %+v", bm.Mailbox)
	}
	if bm.ForbiddenS3Ops != 0 || bm.GuestStderrBytes != 0 {
		t.Fatalf("expected zero forbidden S3 ops and empty guest stderr, got forbidden=%d stderr=%d", bm.ForbiddenS3Ops, bm.GuestStderrBytes)
	}

	for _, idx := range []int{0, 1999, 3999} {
		q, wantBody := snapshot.Fixture(vault, revision, idx)
		var authCalls atomic.Int32
		check := func(context.Context) error {
			authCalls.Add(1)
			return nil
		}
		sr, err := guest.Request(ctx, "u1", "search", q, check)
		if err != nil || len(sr.Handles) != 1 || authCalls.Load() != 2 {
			t.Fatalf("note %d search failed: handles=%v auth=%d err=%v", idx, sr.Handles, authCalls.Load(), err)
		}
		rr, err := guest.Request(ctx, "u2", "read", sr.Handles[0], check)
		if err != nil || !bytes.Equal(rr.Body, wantBody) || authCalls.Load() != 4 {
			t.Fatalf("note %d read mismatch: got=%d want=%d auth=%d err=%v", idx, len(rr.Body), len(wantBody), authCalls.Load(), err)
		}
	}

	var wg sync.WaitGroup
	var errMu sync.Mutex
	var errs []error
	for worker := range 4 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for step := range 3 {
				idx := worker*1000 + step*7
				q, wantBody := snapshot.Fixture(vault, revision, idx)
				sr, err := guest.Request(ctx, fmt.Sprintf("u%d", worker+1), "search", q, noopAuth)
				if err != nil || len(sr.Handles) != 1 {
					errMu.Lock()
					errs = append(errs, fmt.Errorf("worker %d idx %d search: handles=%v err=%v", worker, idx, sr.Handles, err))
					errMu.Unlock()
					return
				}
				rr, err := guest.Request(ctx, fmt.Sprintf("u%d", worker+1), "read", sr.Handles[0], noopAuth)
				if err != nil || !bytes.Equal(rr.Body, wantBody) {
					errMu.Lock()
					errs = append(errs, fmt.Errorf("worker %d idx %d read mismatch: err=%v", worker, idx, err))
					errMu.Unlock()
					return
				}
			}
		}(worker)
	}
	wg.Wait()
	if len(errs) != 0 {
		t.Fatalf("concurrent warm errors: %v", errs)
	}

	if got := guest.Metrics().ObjectBytes; got != int64(len(ct)) {
		t.Fatalf("warm requests transferred extra object bytes: got=%d want=%d", got, len(ct))
	}

	if _, err := guest.Request(ctx, "u1", "search", "Sentinel", func(context.Context) error { return hosted.ErrDenied }); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected hosted.ErrDenied, got %v", err)
	}
	if _, err := guest.Request(ctx, "u1", "read", "n_stale_missing", noopAuth); !errors.Is(err, hosted.ErrRemoved) || !errors.Is(err, ErrStaleHandle) {
		t.Fatalf("expected hosted.ErrRemoved + ErrStaleHandle, got %v", err)
	}
	q0, want0 := snapshot.Fixture(vault, revision, 0)
	sr, err := guest.Request(ctx, "u1", "search", q0, noopAuth)
	if err != nil || len(sr.Handles) != 1 {
		t.Fatalf("search after stale_handle failed: %v %v", sr, err)
	}
	rr, err := guest.Request(ctx, "u1", "read", sr.Handles[0], noopAuth)
	if err != nil || !bytes.Equal(rr.Body, want0) {
		t.Fatalf("read after stale_handle failed: %v", err)
	}

	if err := guest.Close(); err != nil {
		t.Fatalf("Baseline.Close: %v", err)
	}
	if guest.Alive() {
		t.Fatal("closed baseline must not report Alive")
	}
	if _, err := guest.Request(ctx, "u1", "search", q0, noopAuth); !errors.Is(err, hosted.ErrDisconnected) {
		t.Fatalf("expected hosted.ErrDisconnected after Close, got %v", err)
	}
	finalBM := base.BaselineMetrics()
	if finalBM.ForbiddenS3Ops != 0 || finalBM.GuestStderrBytes != 0 {
		t.Fatalf("final metrics violation: forbidden=%d guestStderr=%d", finalBM.ForbiddenS3Ops, finalBM.GuestStderrBytes)
	}
	if leftovers := listBaselineContainers(t); leftovers != "" {
		t.Fatalf("leftover Docker baseline containers after Close: %q", leftovers)
	}
}

type dockerPipeGuest struct {
	cmd    *exec.Cmd
	stdin  *os.File
	stdout *os.File
	reader *bufio.Reader
	stderr bytes.Buffer
	mu     sync.Mutex
}

func spawnDirectDockerGuest(t *testing.T, image, vault, issuerHex string) *dockerPipeGuest {
	t.Helper()
	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		t.Fatal(err)
	}
	cmd := exec.Command("docker",
		"run", "--rm", "-i", "--pull=never", "--platform", "linux/arm64",
		"--read-only", "--network=none", "--memory=512m", "--memory-swap=512m",
		"--tmpfs", "/tmp:rw,noexec,nosuid,size=128m", "-e", "TMPDIR=/tmp",
		image, "--vault", vault, "--issuer", issuerHex,
	)
	g := &dockerPipeGuest{
		cmd:    cmd,
		stdin:  stdinW,
		stdout: stdoutR,
		reader: bufio.NewReaderSize(stdoutR, 64<<10),
	}
	cmd.Stdin = stdinR
	cmd.Stdout = stdoutW
	cmd.Stderr = &g.stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start docker guest: %v", err)
	}
	_ = stdinR.Close()
	_ = stdoutW.Close()
	return g
}

func (g *dockerPipeGuest) exchange(captured *[][]byte) ExchangeFunc {
	return func(_ context.Context, req []byte) ([]byte, error) {
		g.mu.Lock()
		defer g.mu.Unlock()
		line := append(append([]byte(nil), req...), '\n')
		if captured != nil {
			*captured = append(*captured, line)
		}
		if err := writeAllBytes(g.stdin, line); err != nil {
			return nil, err
		}
		reply, eof, err := readBoundedLineWithNL(g.reader, confidential.MaxLineBytes)
		if err != nil || eof {
			return nil, fmt.Errorf("%w: guest closed stdout unexpectedly", ErrProtocol)
		}
		if captured != nil {
			*captured = append(*captured, reply)
		}
		return bytes.TrimRight(reply, "\r\n"), nil
	}
}

func (g *dockerPipeGuest) close(t *testing.T) string {
	t.Helper()
	_ = g.stdin.Close()
	_, _ = io.Copy(io.Discard, g.stdout)
	_ = g.stdout.Close()
	_ = g.cmd.Wait()
	return g.stderr.String()
}

func TestRealDockerGuestProtocolSecurityAndRecovery(t *testing.T) {
	env := prepareDockerTestEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	keyA1, ctA1, err := snapshot.Build(ctx, env.cliPath, "alpha", "r1", 16)
	if err != nil {
		t.Fatal(err)
	}
	_, ctA2, err := snapshot.Build(ctx, env.cliPath, "alpha", "r2", 8)
	if err != nil {
		t.Fatal(err)
	}
	qBeta, _ := snapshot.Fixture("beta", "r1", 0)
	q0, body0 := snapshot.Fixture("alpha", "r1", 0)
	q15, body15 := snapshot.Fixture("alpha", "r1", 15)

	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	issuerHex, _ := IssuerPublicKeyHex(priv)

	proc := spawnDirectDockerGuest(t, env.imageTag, "alpha", issuerHex)
	var captured [][]byte
	ex := proc.exchange(&captured)
	sess, err := NewSession(SessionConfig{
		Vault: "alpha", Revision: "r1", Run: "go-interop-1", Generation: 1, SigningKey: priv, ChunkSize: 16384,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.Start(ctx, ex, VerifyTestAttest(make(map[[32]byte]struct{})), WrapTestOAEP([32]byte(keyA1)), ctA1, noopAuth); err != nil {
		t.Fatalf("Start: %v", err)
	}
	sr0, err := sess.Request(ctx, ex, "u1", "search", q0, noopAuth)
	if err != nil || len(sr0.Handles) != 1 {
		t.Fatalf("search 0: %v %v", sr0, err)
	}
	rr0, err := sess.Request(ctx, ex, "u1", "read", sr0.Handles[0], noopAuth)
	if err != nil || !bytes.Equal(rr0.Body, body0) {
		t.Fatalf("read 0 mismatch: %v", err)
	}
	sr15, err := sess.Request(ctx, ex, "u2", "search", q15, noopAuth)
	if err != nil || len(sr15.Handles) != 1 {
		t.Fatalf("search 15: %v %v", sr15, err)
	}
	rr15, err := sess.Request(ctx, ex, "u2", "read", sr15.Handles[0], noopAuth)
	if err != nil || !bytes.Equal(rr15.Body, body15) {
		t.Fatalf("read 15 mismatch: %v", err)
	}
	multi, err := sess.Request(ctx, ex, "u1", "search", "Sentinel", noopAuth)
	if err != nil || len(multi.Handles) != 16 {
		t.Fatalf("broad search expected 16 handles, got %d (%v)", len(multi.Handles), err)
	}
	cross, err := sess.Request(ctx, ex, "u1", "search", qBeta, noopAuth)
	if err != nil || len(cross.Handles) != 0 {
		t.Fatalf("cross-vault search expected 0 handles, got %v (%v)", cross.Handles, err)
	}

	var firstReq []byte
	for _, line := range captured {
		if bytes.Contains(line, []byte(`"op":"request"`)) && !bytes.Contains(line, []byte(`"ok":`)) {
			firstReq = bytes.TrimRight(line, "\r\n")
			break
		}
	}
	if len(firstReq) == 0 {
		t.Fatal("expected captured request frame")
	}
	replayRaw, err := ex(ctx, firstReq)
	if err != nil {
		t.Fatal(err)
	}
	var replayResp map[string]any
	_ = json.Unmarshal(replayRaw, &replayResp)
	if replayResp["ok"] != false || replayResp["code"] != confidential.CodeReplay {
		t.Fatalf("expected replay rejection, got %v", replayResp)
	}
	for _, frame := range captured {
		for _, canary := range [][]byte{
			[]byte(q0), []byte(q15), []byte("Synthetic Note 00000"),
			[]byte(sr0.Handles[0]), []byte(`"u1"`), []byte(`"u2"`),
		} {
			if bytes.Contains(frame, canary) {
				t.Fatalf("wire frame leaked canary %q", canary)
			}
		}
	}
	if stderr := proc.close(t); stderr != "" {
		t.Fatalf("expected clean empty guest stderr, got %q", stderr)
	}

	procSwap := spawnDirectDockerGuest(t, env.imageTag, "alpha", issuerHex)
	sessSwap, _ := NewSession(SessionConfig{Vault: "alpha", Revision: "r1", Run: "go-swap", Generation: 1, SigningKey: priv})
	err = sessSwap.Start(ctx, procSwap.exchange(nil), VerifyTestAttest(nil), WrapTestOAEP([32]byte(keyA1)), ctA2, noopAuth)
	var gErr *GuestError
	if !errors.As(err, &gErr) || gErr.Code != confidential.CodeSnapshotError {
		t.Fatalf("expected snapshot_error for swapped revision, got %v", err)
	}
	_ = procSwap.close(t)

	procA := spawnDirectDockerGuest(t, env.imageTag, "alpha", issuerHex)
	procB := spawnDirectDockerGuest(t, env.imageTag, "alpha", issuerHex)
	exA := procA.exchange(nil)
	exB := procB.exchange(nil)
	var wrapCalls [][]byte
	splitEx := func(ctx context.Context, req []byte) ([]byte, error) {
		if bytes.Contains(req, []byte(`"op":"attest"`)) {
			respA, err := exA(ctx, req)
			if err != nil {
				return nil, err
			}
			_, _ = exB(ctx, req)
			return respA, nil
		}
		return exB(ctx, req)
	}
	sessImp, _ := NewSession(SessionConfig{Vault: "alpha", Revision: "r1", Run: "go-imp", Generation: 1, SigningKey: priv})
	err = sessImp.Start(ctx, splitEx, VerifyTestAttest(nil), makeTestWrap([32]byte(keyA1), &wrapCalls), ctA1, noopAuth)
	if !errors.Is(err, ErrProtocol) {
		t.Fatalf("expected protocol failure on impersonation, got %v", err)
	}
	for _, c := range wrapCalls {
		if c == nil {
			t.Fatal("vault key wrap(doc, nil) must not be called on split-guest impersonation")
		}
	}
	_ = procA.close(t)
	_ = procB.close(t)

	proc1 := spawnDirectDockerGuest(t, env.imageTag, "alpha", issuerHex)
	proc2 := spawnDirectDockerGuest(t, env.imageTag, "alpha", issuerHex)
	ex1 := proc1.exchange(nil)
	ex2 := proc2.exchange(nil)
	sess1, _ := NewSession(SessionConfig{Vault: "alpha", Revision: "r1", Run: "go-stale", Generation: 1, SigningKey: priv})
	if err := sess1.Start(ctx, ex1, VerifyTestAttest(nil), WrapTestOAEP([32]byte(keyA1)), ctA1, noopAuth); err != nil {
		t.Fatal(err)
	}
	oldRes, err := sess1.Request(ctx, ex1, "u1", "search", q0, noopAuth)
	if err != nil || len(oldRes.Handles) != 1 {
		t.Fatal(err)
	}

	fakeNow := time.Now()
	sess2, _ := NewSession(SessionConfig{
		Vault: "alpha", Revision: "r1", Run: "go-stale", Generation: 2, SigningKey: priv,
		Clock: func() time.Time { return fakeNow },
	})
	if err := sess2.Start(ctx, ex2, VerifyTestAttest(nil), WrapTestOAEP([32]byte(keyA1)), ctA1, noopAuth); err != nil {
		t.Fatal(err)
	}
	if _, err := sess2.Request(ctx, ex2, "u1", "read", oldRes.Handles[0], noopAuth); !errors.Is(err, ErrStaleHandle) {
		t.Fatalf("expected ErrStaleHandle across guests, got %v", err)
	}
	fakeNow = time.Now().Add(-2 * time.Minute)
	if _, err := sess2.Request(ctx, ex2, "u1", "search", q0, noopAuth); !errors.Is(err, ErrGrantExpired) {
		t.Fatalf("expected ErrGrantExpired from real guest, got %v", err)
	}
	fakeNow = time.Now()
	freshRes, err := sess2.Request(ctx, ex2, "u1", "search", q0, noopAuth)
	if err != nil || len(freshRes.Handles) != 1 || freshRes.Handles[0] == oldRes.Handles[0] {
		t.Fatalf("expected fresh distinct handle after recovery, got %v (%v)", freshRes, err)
	}
	gotBody, err := sess2.Request(ctx, ex2, "u1", "read", freshRes.Handles[0], noopAuth)
	if err != nil || !bytes.Equal(gotBody.Body, body0) {
		t.Fatalf("expected exact body after recovery, got len=%d err=%v", len(gotBody.Body), err)
	}
	_ = proc1.close(t)
	_ = proc2.close(t)
}
