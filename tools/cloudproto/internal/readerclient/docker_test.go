//go:build cloudproto_docker

package readerclient

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/testcli"
)

type dockerFixture struct {
	artifactsDir string
	imageTag     string
	keyA1        [32]byte
	ctA1         []byte
	probesA1     []probeRecord
	ctA2         []byte
	probesB1     []probeRecord
}

var (
	sharedDockerOnce sync.Once
	sharedDockerFx   *dockerFixture
	sharedDockerErr  error
)

func buildDockerFixture(t *testing.T) *dockerFixture {
	t.Helper()
	sharedDockerOnce.Do(func() {
		if _, err := exec.LookPath("docker"); err != nil {
			sharedDockerErr = errors.New("docker unavailable")
			return
		}
		if err := exec.Command("docker", "info").Run(); err != nil {
			sharedDockerErr = errors.New("docker daemon unavailable")
			return
		}

		root, err := testcli.FindRepoRoot()
		if err != nil {
			sharedDockerErr = err
			return
		}
		workDir, err := os.MkdirTemp("", "rzm-readerclient-docker-*")
		if err != nil {
			sharedDockerErr = err
			return
		}
		registerTestMainCleanup(func() { _ = os.RemoveAll(workDir) })

		cli := buildTestCLI(t)
		relaySrc := buildTestRelay(t)
		artifactsDir := filepath.Join(workDir, "artifacts")
		if err := os.Mkdir(artifactsDir, 0o700); err != nil {
			sharedDockerErr = err
			return
		}
		copyTestFile(t, relaySrc, filepath.Join(artifactsDir, "relay"), 0o755)

		keyA1, ctA1, probesA1 := buildTestSnapshot(t, cli, "alpha", "r1", 16)
		_, ctA2, _ := buildTestSnapshot(t, cli, "alpha", "r2", 8)
		_, _, probesB1 := buildTestSnapshot(t, cli, "beta", "r1", 8)

		guestBin := filepath.Join(workDir, "cloudguest")
		recBin := filepath.Join(workDir, "testrecipient")
		buildScript := filepath.Join(root, "tools/cloudproto/cmd/cloudguest/build.sh")
		buildCmd := exec.Command(buildScript, "--test-recipient", recBin, guestBin)
		buildCmd.Dir = root
		if out, err := buildCmd.CombinedOutput(); err != nil {
			sharedDockerErr = fmt.Errorf("cloudguest/build.sh failed: %v\n%s", err, out)
			return
		}

		dockerCtx := filepath.Join(workDir, "docker-ctx")
		if err := os.Mkdir(dockerCtx, 0o700); err != nil {
			sharedDockerErr = err
			return
		}
		copyTestFile(t, guestBin, filepath.Join(dockerCtx, "cloudguest"), 0o555)
		copyTestFile(t, recBin, filepath.Join(dockerCtx, "recipient"), 0o555)
		dockerfile := "FROM scratch\n" +
			"COPY --chmod=0555 cloudguest /cloudguest\n" +
			"COPY --chmod=0555 recipient /recipient\n" +
			"USER 65532:65532\n" +
			"ENTRYPOINT [\"/cloudguest\"]\n"
		if err := os.WriteFile(filepath.Join(dockerCtx, "Dockerfile"), []byte(dockerfile), 0o600); err != nil {
			sharedDockerErr = err
			return
		}
		imageTag := fmt.Sprintf("rhizome-cloudproto-readerclient-test:%d", time.Now().UnixNano())
		imgCmd := exec.Command("docker", "build", "--platform", "linux/arm64", "-q", "-t", imageTag, dockerCtx)
		if out, err := imgCmd.CombinedOutput(); err != nil {
			sharedDockerErr = fmt.Errorf("docker build failed: %v\n%s", err, out)
			return
		}
		registerTestMainCleanup(func() {
			_ = exec.Command("docker", "image", "rm", "-f", imageTag).Run()
		})

		sharedDockerFx = &dockerFixture{
			artifactsDir: artifactsDir,
			imageTag:     imageTag,
			keyA1:        keyA1,
			ctA1:         ctA1,
			probesA1:     probesA1,
			ctA2:         ctA2,
			probesB1:     probesB1,
		}
	})
	if sharedDockerErr != nil {
		t.Fatal(sharedDockerErr)
	}
	return sharedDockerFx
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

func listReaderContainers(t *testing.T) map[string]bool {
	t.Helper()
	out, err := exec.Command("docker", "ps", "-a", "--filter", "name=rzm-local-reader-", "--format", "{{.Names}}").Output()
	if err != nil {
		t.Fatalf("docker ps: %v", err)
	}
	res := make(map[string]bool)
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line != "" {
			res[line] = true
		}
	}
	return res
}

func listReaderTempDirs(t *testing.T) map[string]bool {
	t.Helper()
	matches, err := filepath.Glob("/tmp/rzm-reader-*")
	if err != nil {
		t.Fatalf("glob /tmp/rzm-reader-*: %v", err)
	}
	res := make(map[string]bool, len(matches))
	for _, m := range matches {
		res[m] = true
	}
	return res
}

type procStream struct {
	cmd       *exec.Cmd
	in        io.WriteCloser
	out       io.ReadCloser
	stderr    bytes.Buffer
	closeOnce sync.Once
	waitOnce  sync.Once
	waitErr   error
}

func spawnDirectDockerGuest(t *testing.T, image, issuerHex string) *procStream {
	t.Helper()
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		_ = inR.Close()
		_ = inW.Close()
		t.Fatalf("stdout pipe: %v", err)
	}
	cmd := exec.Command(
		"docker", "run", "--rm", "-i", "--platform", "linux/arm64",
		"--read-only", "--network=none",
		"--memory=512m", "--memory-swap=512m",
		"--tmpfs", "/tmp:rw,noexec,nosuid,size=128m",
		"-e", "TMPDIR=/tmp",
		image, "--pooled", "--issuer", issuerHex,
	)
	ps := &procStream{cmd: cmd, in: inW, out: outR}
	cmd.Stdin = inR
	cmd.Stdout = outW
	cmd.Stderr = &ps.stderr
	if err := cmd.Start(); err != nil {
		_ = inR.Close()
		_ = inW.Close()
		_ = outR.Close()
		_ = outW.Close()
		t.Fatalf("start docker guest: %v", err)
	}
	_ = inR.Close()
	_ = outW.Close()
	return ps
}

func (p *procStream) Read(b []byte) (int, error)  { return p.out.Read(b) }
func (p *procStream) Write(b []byte) (int, error) { return p.in.Write(b) }
func (p *procStream) Close() error {
	p.closeOnce.Do(func() {
		_ = p.in.Close()
		_ = p.out.Close()
	})
	return nil
}

func (p *procStream) reap() (string, error) {
	_ = p.Close()
	p.waitOnce.Do(func() {
		done := make(chan error, 1)
		go func() { done <- p.cmd.Wait() }()
		select {
		case p.waitErr = <-done:
		case <-time.After(15 * time.Second):
			if p.cmd.Process != nil {
				_ = p.cmd.Process.Kill()
			}
			p.waitErr = <-done
		}
	})
	return p.stderr.String(), p.waitErr
}

func TestStartDockerRealScratchGuestMetricsConcurrencyAndCleanup(t *testing.T) {
	fx := buildDockerFixture(t)
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ed25519 keygen: %v", err)
	}

	beforeContainers := listReaderContainers(t)
	beforeDirs := listReaderTempDirs(t)

	cancelledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if _, err := StartDocker(cancelledCtx, fx.artifactsDir, fx.imageTag, priv); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled StartDocker: got %v, want context.Canceled", err)
	}
	if _, err := StartDocker(context.Background(), fx.artifactsDir, "rhizome-nonexistent-image:never", priv); err == nil {
		t.Fatal("StartDocker with missing image unexpectedly succeeded")
	}

	bootCtx, cancelBoot := context.WithTimeout(context.Background(), 30*time.Second)
	guest, err := StartDocker(bootCtx, fx.artifactsDir, fx.imageTag, priv)
	if err != nil {
		cancelBoot()
		t.Fatalf("StartDocker failed: %v", err)
	}
	cancelBoot()
	if !guest.Alive() {
		_ = guest.Close()
		t.Fatal("cancelling boot ctx after StartDocker succeeded must not kill guest")
	}

	fp, ch := guest.Recipient()
	if len(fp) != 64 || len(ch) != 64 {
		_ = guest.Close()
		t.Fatalf("unexpected recipient (%q, %q)", fp, ch)
	}

	if err := guest.Open(context.Background(), makeAssignment("docker-run-1", "alpha", "r1", "lease-0001", 1, fx.keyA1, fx.ctA1), noopAuthorize); err != nil {
		_ = guest.Close()
		t.Fatalf("Open via StartDocker failed: %v", err)
	}

	m := guest.Metrics()
	if m.Preboot <= 0 || m.Open <= 0 || m.PeakRSSKiB <= 0 || m.ObjectBytes != int64(len(fx.ctA1)) {
		_ = guest.Close()
		t.Fatalf("unexpected StartDocker metrics: %+v (want ObjectBytes=%d)", m, len(fx.ctA1))
	}

	p0 := fx.probesA1[0]
	p15 := fx.probesA1[15]
	ids0, err := guest.Request(context.Background(), "u1", "search", p0.query, noopAuthorize)
	if err != nil || len(ids0.Handles) != 1 {
		_ = guest.Close()
		t.Fatalf("search p0: rep=%+v err=%v", ids0, err)
	}
	read0, err := guest.Request(context.Background(), "u1", "read", ids0.Handles[0], noopAuthorize)
	if err != nil || !bytes.Equal(read0.Body, p0.body) {
		_ = guest.Close()
		t.Fatalf("read p0 mismatch: err=%v", err)
	}

	ids15, err := guest.Request(context.Background(), "u2", "search", p15.query, noopAuthorize)
	if err != nil || len(ids15.Handles) != 1 {
		_ = guest.Close()
		t.Fatalf("search p15: rep=%+v err=%v", ids15, err)
	}
	read15, err := guest.Request(context.Background(), "u2", "read", ids15.Handles[0], noopAuthorize)
	if err != nil || !bytes.Equal(read15.Body, p15.body) {
		_ = guest.Close()
		t.Fatalf("read p15 mismatch: err=%v", err)
	}

	broad, err := guest.Request(context.Background(), "u1", "search", "Sentinel", noopAuthorize)
	if err != nil || len(broad.Handles) != 16 {
		_ = guest.Close()
		t.Fatalf("broad search Sentinel: got %d handles, err=%v", len(broad.Handles), err)
	}
	crossVault, err := guest.Request(context.Background(), "u1", "search", fx.probesB1[0].query, noopAuthorize)
	if err != nil || len(crossVault.Handles) != 0 {
		_ = guest.Close()
		t.Fatalf("cross-vault probe leaked results: %+v err=%v", crossVault, err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for round := range 3 {
				p := fx.probesA1[(idx+round)%16]
				found, err := guest.Request(context.Background(), fmt.Sprintf("u%d", idx), "search", p.query, noopAuthorize)
				if err != nil || len(found.Handles) != 1 {
					errCh <- fmt.Errorf("worker %d round %d search: %+v %v", idx, round, found, err)
					return
				}
				body, err := guest.Request(context.Background(), fmt.Sprintf("u%d", idx), "read", found.Handles[0], noopAuthorize)
				if err != nil || !bytes.Equal(body.Body, p.body) {
					errCh <- fmt.Errorf("worker %d round %d read mismatch: %v", idx, round, err)
					return
				}
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		_ = guest.Close()
		t.Fatal(err)
	}

	if _, err := guest.Request(context.Background(), "u1", "read", "n_stale_from_old_reader", noopAuthorize); !errors.Is(err, hosted.ErrRemoved) || !errors.Is(err, ErrStaleHandle) {
		_ = guest.Close()
		t.Fatalf("stale handle: got %v, want ErrRemoved+ErrStaleHandle", err)
	}
	if _, err := guest.Request(context.Background(), "u_revoked", "search", p0.query, func(context.Context) error {
		return hosted.ErrDenied
	}); !errors.Is(err, hosted.ErrDenied) {
		_ = guest.Close()
		t.Fatalf("user denial: got %v, want ErrDenied", err)
	}
	afterErr, err := guest.Request(context.Background(), "u1", "read", ids0.Handles[0], noopAuthorize)
	if err != nil || !bytes.Equal(afterErr.Body, p0.body) {
		_ = guest.Close()
		t.Fatalf("read after isolated errors failed: err=%v", err)
	}

	if err := guest.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if guest.Alive() {
		t.Fatal("guest must report Alive()==false after Close")
	}

	afterContainers := listReaderContainers(t)
	for name := range afterContainers {
		if !beforeContainers[name] {
			t.Fatalf("leaked Docker container after Close: %s", name)
		}
	}
	afterDirs := listReaderTempDirs(t)
	for dir := range afterDirs {
		if !beforeDirs[dir] {
			t.Fatalf("leaked temp dir after Close: %s", dir)
		}
	}
}

func TestRealScratchDockerMaliciousRelayConcurrencyAndCanaryScan(t *testing.T) {
	fx := buildDockerFixture(t)
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ed25519 keygen: %v", err)
	}
	issuerHex := issuerPublicKeyHex(priv)

	t.Run("raw_streaming_canary_and_empty_stderr", func(t *testing.T) {
		proc := spawnDirectDockerGuest(t, fx.imageTag, issuerHex)
		proxy := startMaliciousRelayProxy(proc, nil, nil)
		guest, err := New(context.Background(), proxy.clientStream, priv)
		if err != nil {
			proxy.close()
			_, _ = proc.reap()
			t.Fatalf("New: %v", err)
		}
		if err := guest.Open(context.Background(), makeAssignment("docker-raw", "alpha", "r1", "lease-1", 1, fx.keyA1, fx.ctA1), noopAuthorize); err != nil {
			_ = guest.Close()
			proxy.close()
			_, _ = proc.reap()
			t.Fatalf("Open: %v", err)
		}
		rep0, err := guest.Request(context.Background(), "u1", "search", fx.probesA1[0].query, noopAuthorize)
		if err != nil || len(rep0.Handles) != 1 {
			t.Fatalf("search 0: %+v %v", rep0, err)
		}
		read0, err := guest.Request(context.Background(), "u1", "read", rep0.Handles[0], noopAuthorize)
		if err != nil || !bytes.Equal(read0.Body, fx.probesA1[0].body) {
			t.Fatalf("read 0 mismatch: %v", err)
		}
		c2g, g2c := proxy.snapshotCaptured()
		foundRaw := false
		for _, f := range c2g {
			if bytes.Equal(f, fx.ctA1) {
				foundRaw = true
				break
			}
		}
		if !foundRaw {
			t.Fatal("raw ciphertext frame was not sent verbatim")
		}
		canaries := [][]byte{[]byte(fx.probesA1[0].query), []byte(rep0.Handles[0]), []byte(`"u1"`), []byte("Synthetic Note 00000")}
		for _, f := range append(c2g, g2c...) {
			if bytes.Equal(f, fx.ctA1) {
				continue
			}
			for _, c := range canaries {
				if bytes.Contains(f, c) {
					t.Fatalf("plaintext canary %q leaked on wire", c)
				}
			}
		}
		_ = guest.Close()
		proxy.close()
		stderr, waitErr := proc.reap()
		if waitErr != nil || stderr != "" {
			t.Fatalf("healthy docker guest exit: err=%v stderr=%q", waitErr, stderr)
		}
	})

	t.Run("tampered_hello_challenge", func(t *testing.T) {
		proc := spawnDirectDockerGuest(t, fx.imageTag, issuerHex)
		proxy := startMaliciousRelayProxy(proc, nil, func(frame []byte) ([][]byte, bool) {
			var m map[string]any
			if json.Unmarshal(frame, &m) == nil && m["op"] == "hello" {
				ch := m["challenge"].(string)
				if ch[0] == '0' {
					m["challenge"] = "1" + ch[1:]
				} else {
					m["challenge"] = "0" + ch[1:]
				}
				b, _ := json.Marshal(m)
				return [][]byte{b}, true
			}
			return [][]byte{frame}, true
		})
		guest, err := New(context.Background(), proxy.clientStream, priv)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		defer func() {
			_ = guest.Close()
			proxy.close()
			_, _ = proc.reap()
		}()
		if err := guest.Open(context.Background(), makeAssignment("run-tamper", "alpha", "r1", "lease-1", 1, fx.keyA1, fx.ctA1), noopAuthorize); !errors.Is(err, ErrAuthentication) {
			t.Fatalf("tampered hello: got %v, want ErrAuthentication", err)
		}
	})

	t.Run("wrong_vault_binding", func(t *testing.T) {
		proc := spawnDirectDockerGuest(t, fx.imageTag, issuerHex)
		guest, err := New(context.Background(), proc, priv)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		defer func() {
			_ = guest.Close()
			_, _ = proc.reap()
		}()
		attestBeta, wrapBeta := TestEnvelopes("run-wv", "beta", fx.keyA1)
		assign := hosted.Assignment{
			Run: "run-wv", Vault: "alpha", Revision: "r1", Lease: "lease-1", Generation: 1,
			Ciphertext: fx.ctA1, Attest: attestBeta, Wrap: wrapBeta,
		}
		if err := guest.Open(context.Background(), assign, noopAuthorize); !errors.Is(err, ErrAuthentication) {
			t.Fatalf("wrong vault binding: got %v, want ErrAuthentication", err)
		}
	})

	t.Run("guest_swap_between_two_real_containers", func(t *testing.T) {
		procA := spawnDirectDockerGuest(t, fx.imageTag, issuerHex)
		procB := spawnDirectDockerGuest(t, fx.imageTag, issuerHex)
		defer func() {
			_, _ = procA.reap()
			_, _ = procB.reap()
		}()
		helloA, err := readFrame(procA, MaxControlFrameBytes)
		if err != nil {
			t.Fatalf("read helloA: %v", err)
		}
		if _, err := readFrame(procB, MaxControlFrameBytes); err != nil {
			t.Fatalf("read helloB: %v", err)
		}
		clientConn, proxyConn := net.Pipe()
		swapDone := make(chan struct{})
		go func() {
			defer close(swapDone)
			defer proxyConn.Close()
			if err := writeFrame(proxyConn, helloA); err != nil {
				return
			}
			assignFrame, err := readFrame(proxyConn, MaxControlFrameBytes)
			if err != nil {
				return
			}
			if err := writeFrame(procB, assignFrame); err != nil {
				return
			}
			reply, err := readFrame(procB, MaxControlFrameBytes)
			if err != nil {
				return
			}
			_ = writeFrame(proxyConn, reply)
		}()
		guest, err := New(context.Background(), clientConn, priv)
		if err != nil {
			t.Fatalf("New swap: %v", err)
		}
		baseAttest, baseWrap := TestEnvelopes("run-swap", "alpha", fx.keyA1)
		var wrapCalls int
		assign := hosted.Assignment{
			Run: "run-swap", Vault: "alpha", Revision: "r1", Lease: "lease-1", Generation: 1,
			Ciphertext: fx.ctA1,
			Attest:     baseAttest,
			Wrap: func(ctx context.Context, doc, chal []byte) ([]byte, error) {
				wrapCalls++
				return baseWrap(ctx, doc, chal)
			},
		}
		err = guest.Open(context.Background(), assign, noopAuthorize)
		_ = guest.Close()
		<-swapDone
		if !errors.Is(err, ErrAuthentication) || wrapCalls != 0 {
			t.Fatalf("guest swap: err=%v wrapCalls=%d", err, wrapCalls)
		}
	})

	t.Run("swapped_revision_and_tampered_raw_body", func(t *testing.T) {
		procSR := spawnDirectDockerGuest(t, fx.imageTag, issuerHex)
		guestSR, err := New(context.Background(), procSR, priv)
		if err != nil {
			t.Fatalf("New sr: %v", err)
		}
		var gerr *GuestError
		if err := guestSR.Open(context.Background(), makeAssignment("run-sr", "alpha", "r1", "lease-1", 1, fx.keyA1, fx.ctA2), noopAuthorize); !errors.As(err, &gerr) || gerr.Code != "snapshot_error" {
			t.Fatalf("swapped revision: got %v, want GuestError(snapshot_error)", err)
		}
		_ = guestSR.Close()
		_, _ = procSR.reap()

		procTB := spawnDirectDockerGuest(t, fx.imageTag, issuerHex)
		proxyTB := startMaliciousRelayProxy(procTB, func(frame []byte, isRaw bool) ([][]byte, bool) {
			if isRaw {
				mut := append([]byte(nil), frame...)
				mut[len(mut)/2] ^= 0xFF
				return [][]byte{mut}, true
			}
			return [][]byte{frame}, true
		}, nil)
		guestTB, err := New(context.Background(), proxyTB.clientStream, priv)
		if err != nil {
			t.Fatalf("New tb: %v", err)
		}
		if err := guestTB.Open(context.Background(), makeAssignment("run-tb", "alpha", "r1", "lease-1", 1, fx.keyA1, fx.ctA1), noopAuthorize); !errors.As(err, &gerr) || gerr.Code != "snapshot_error" {
			t.Fatalf("tampered raw body: got %v, want GuestError(snapshot_error)", err)
		}
		_ = guestTB.Close()
		proxyTB.close()
		_, _ = procTB.reap()
	})

	t.Run("reorder_replay_tamper_reply_and_eof", func(t *testing.T) {
		procOO := spawnDirectDockerGuest(t, fx.imageTag, issuerHex)
		var heldMu sync.Mutex
		var heldSeq1 []byte
		proxyOO := startMaliciousRelayProxy(procOO, nil, func(frame []byte) ([][]byte, bool) {
			if obj, err := parseStrictJSONObject(frame); err == nil {
				op, _ := obj.reqString("op")
				seq, _ := obj.reqUint64("seq")
				heldMu.Lock()
				defer heldMu.Unlock()
				if op == "request" && seq == 1 {
					heldSeq1 = append([]byte(nil), frame...)
					return nil, true
				}
				if op == "request" && seq == 2 && heldSeq1 != nil {
					out := [][]byte{frame, heldSeq1}
					heldSeq1 = nil
					return out, true
				}
			}
			return [][]byte{frame}, true
		})
		guestOO, err := New(context.Background(), proxyOO.clientStream, priv)
		if err != nil {
			t.Fatalf("New oo: %v", err)
		}
		if err := guestOO.Open(context.Background(), makeAssignment("run-oo", "alpha", "r1", "lease-1", 1, fx.keyA1, fx.ctA1), noopAuthorize); err != nil {
			t.Fatalf("Open oo: %v", err)
		}
		var wg sync.WaitGroup
		reps := make([]hosted.Reply, 2)
		errs := make([]error, 2)
		wg.Add(2)
		go func() {
			defer wg.Done()
			reps[0], errs[0] = guestOO.Request(context.Background(), "u0", "search", fx.probesA1[0].query, noopAuthorize)
		}()
		time.Sleep(50 * time.Millisecond)
		go func() {
			defer wg.Done()
			reps[1], errs[1] = guestOO.Request(context.Background(), "u1", "search", fx.probesA1[1].query, noopAuthorize)
		}()
		wg.Wait()
		if errs[0] != nil || errs[1] != nil || len(reps[0].Handles) != 1 || len(reps[1].Handles) != 1 || reps[0].Handles[0] == reps[1].Handles[0] {
			t.Fatalf("reordered docker replies failed: reps=%+v errs=%v", reps, errs)
		}

		c2g, _ := proxyOO.snapshotCaptured()
		var firstReq []byte
		for _, f := range c2g {
			if bytes.Equal(f, fx.ctA1) {
				continue
			}
			if obj, err := parseStrictJSONObject(f); err == nil {
				if op, _ := obj.reqString("op"); op == "request" {
					firstReq = f
					break
				}
			}
		}
		if firstReq == nil {
			t.Fatal("missing captured request frame for replay")
		}
		_ = proxyOO.injectToGuest(firstReq)
		deadline := time.Now().Add(3 * time.Second)
		for guestOO.Alive() && time.Now().Before(deadline) {
			time.Sleep(15 * time.Millisecond)
		}
		if guestOO.Alive() {
			t.Fatal("replayed seq=1 request did not fence real Docker guest")
		}
		_ = guestOO.Close()
		proxyOO.close()
		_, _ = procOO.reap()

		procTR := spawnDirectDockerGuest(t, fx.imageTag, issuerHex)
		proxyTR := startMaliciousRelayProxy(procTR, nil, func(frame []byte) ([][]byte, bool) {
			var m map[string]any
			if json.Unmarshal(frame, &m) == nil && m["op"] == "request" && m["ok"] == true {
				rawCT, _ := base64.StdEncoding.DecodeString(m["ciphertext"].(string))
				rawCT[len(rawCT)-1] ^= 0x01
				m["ciphertext"] = base64.StdEncoding.EncodeToString(rawCT)
				b, _ := json.Marshal(m)
				return [][]byte{b}, true
			}
			return [][]byte{frame}, true
		})
		guestTR, err := New(context.Background(), proxyTR.clientStream, priv)
		if err != nil {
			t.Fatalf("New tr: %v", err)
		}
		if err := guestTR.Open(context.Background(), makeAssignment("run-tr", "alpha", "r1", "lease-1", 1, fx.keyA1, fx.ctA1), noopAuthorize); err != nil {
			t.Fatalf("Open tr: %v", err)
		}
		if _, err := guestTR.Request(context.Background(), "u1", "search", fx.probesA1[0].query, noopAuthorize); !errors.Is(err, ErrStaleReply) || !errors.Is(err, hosted.ErrDisconnected) {
			t.Fatalf("tampered docker reply: got %v, want ErrStaleReply+ErrDisconnected", err)
		}
		if guestTR.Alive() {
			t.Fatal("tampered docker reply must fence client")
		}
		_ = guestTR.Close()
		proxyTR.close()
		_, _ = procTR.reap()

		procEOF := spawnDirectDockerGuest(t, fx.imageTag, issuerHex)
		proxyEOF := startMaliciousRelayProxy(procEOF, nil, nil)
		guestEOF, err := New(context.Background(), proxyEOF.clientStream, priv)
		if err != nil {
			t.Fatalf("New eof: %v", err)
		}
		if err := guestEOF.Open(context.Background(), makeAssignment("run-eof", "alpha", "r1", "lease-1", 1, fx.keyA1, fx.ctA1), noopAuthorize); err != nil {
			t.Fatalf("Open eof: %v", err)
		}
		proxyEOF.dropClientSide()
		deadline = time.Now().Add(2 * time.Second)
		for guestEOF.Alive() && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if guestEOF.Alive() {
			t.Fatal("EOF disconnect did not fence client")
		}
		_ = guestEOF.Close()
		proxyEOF.close()
		_, _ = procEOF.reap()
	})

	t.Run("concurrent_cancellation", func(t *testing.T) {
		proc := spawnDirectDockerGuest(t, fx.imageTag, issuerHex)
		seq1Held := make(chan []byte, 1)
		proxy := startMaliciousRelayProxy(proc, nil, func(frame []byte) ([][]byte, bool) {
			if obj, err := parseStrictJSONObject(frame); err == nil {
				op, _ := obj.reqString("op")
				seq, _ := obj.reqUint64("seq")
				if op == "request" && seq == 1 {
					seq1Held <- append([]byte(nil), frame...)
					return nil, true
				}
			}
			return [][]byte{frame}, true
		})
		guest, err := New(context.Background(), proxy.clientStream, priv)
		if err != nil {
			t.Fatalf("New cancel: %v", err)
		}
		defer func() {
			_ = guest.Close()
			proxy.close()
			_, _ = proc.reap()
		}()
		if err := guest.Open(context.Background(), makeAssignment("run-cancel", "alpha", "r1", "lease-1", 1, fx.keyA1, fx.ctA1), noopAuthorize); err != nil {
			t.Fatalf("Open cancel: %v", err)
		}

		c1Ctx, c1Cancel := context.WithCancel(context.Background())
		c1ErrCh := make(chan error, 1)
		go func() {
			_, err := guest.Request(c1Ctx, "u1", "search", fx.probesA1[0].query, noopAuthorize)
			c1ErrCh <- err
		}()
		var heldFrame []byte
		select {
		case heldFrame = <-seq1Held:
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for seq=1 reply at proxy")
		}

		var wg sync.WaitGroup
		sibErrs := make(chan error, 7)
		for i := range 7 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				p := fx.probesA1[idx+1]
				found, err := guest.Request(context.Background(), fmt.Sprintf("u%d", idx+2), "search", p.query, noopAuthorize)
				if err != nil || len(found.Handles) != 1 {
					sibErrs <- fmt.Errorf("sibling %d search: %+v %v", idx, found, err)
					return
				}
				body, err := guest.Request(context.Background(), fmt.Sprintf("u%d", idx+2), "read", found.Handles[0], noopAuthorize)
				if err != nil || !bytes.Equal(body.Body, p.body) {
					sibErrs <- fmt.Errorf("sibling %d read mismatch: %v", idx, err)
				}
			}(i)
		}

		c1Cancel()
		if err := <-c1ErrCh; !errors.Is(err, ErrCancelled) || !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled caller 1: got %v, want ErrCancelled+Canceled", err)
		}
		wg.Wait()
		close(sibErrs)
		for err := range sibErrs {
			t.Fatal(err)
		}

		if err := proxy.injectToClient(heldFrame); err != nil {
			t.Fatalf("inject held reply: %v", err)
		}
		after, err := guest.Request(context.Background(), "u1", "search", fx.probesA1[0].query, noopAuthorize)
		if err != nil || len(after.Handles) != 1 {
			t.Fatalf("follow-up search after cancelled seq=1 reply: %+v %v", after, err)
		}
		afterBody, err := guest.Request(context.Background(), "u1", "read", after.Handles[0], noopAuthorize)
		if err != nil || !bytes.Equal(afterBody.Body, fx.probesA1[0].body) {
			t.Fatalf("follow-up read mismatch: %v", err)
		}
	})
}

func (p *maliciousRelayProxy) injectToClient(payload []byte) error {
	p.clientMu.Lock()
	defer p.clientMu.Unlock()
	return writeFrame(p.clientPeer, payload)
}

func registerTestMainCleanup(fn func()) {
	testMainCleanupsMu.Lock()
	testMainCleanups = append(testMainCleanups, fn)
	testMainCleanupsMu.Unlock()
}
