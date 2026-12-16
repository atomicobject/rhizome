//go:build cloudproto_docker

package emulator

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func buildRealS3Helper(t *testing.T) string {
	t.Helper()
	helperDir := filepath.Clean(filepath.Join("..", "..", "s3helper"))
	outPath := filepath.Join(t.TempDir(), "s3helper")
	cmd := exec.Command("go", "build", "-o", outPath, ".")
	cmd.Dir = helperDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("build s3helper failed: %v\n%s", err, out)
	}
	return outPath
}

func poisonAmbientHostEnv(t *testing.T) {
	t.Helper()
	t.Setenv("AWS_ACCESS_KEY_ID", "SYNTHETIC_POISONED_HOST_KEY")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "poisoned-host-secret-value-never-use")
	t.Setenv("AWS_SESSION_TOKEN", "poisoned-host-session-token")
	t.Setenv("AWS_PROFILE", "poisoned-profile")
	t.Setenv("AWS_ENDPOINT_URL", "https://s3.us-east-1.amazonaws.com")
	t.Setenv("AWS_CONFIG_FILE", "/nonexistent/poisoned/config")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "/nonexistent/poisoned/credentials")
	t.Setenv("AWS_CA_BUNDLE", "/nonexistent/poisoned/ca.pem")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("ALL_PROXY", "http://127.0.0.1:1")
}

func makeHexKey(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:])
}

func generateWrongCAPEM(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate wrong CA key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(99),
		Subject:               pkix.Name{CommonName: "wrong-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create wrong CA cert: %v", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

type dockerInspectRecord struct {
	HostConfig struct {
		Memory       int64 `json:"Memory"`
		MemorySwap   int64 `json:"MemorySwap"`
		PortBindings map[string][]struct {
			HostIP   string `json:"HostIp"`
			HostPort string `json:"HostPort"`
		} `json:"PortBindings"`
	} `json:"HostConfig"`
	Mounts []struct {
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
	} `json:"Mounts"`
	Config struct {
		Env []string `json:"Env"`
		Cmd []string `json:"Cmd"`
	} `json:"Config"`
}

func inspectContainer(t *testing.T, name string) dockerInspectRecord {
	t.Helper()
	cmd := exec.Command("docker", "inspect", name)
	cmd.Env = dockerCLIEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("docker inspect %s failed: %v\n%s", name, err, out)
	}
	var records []dockerInspectRecord
	if err := json.Unmarshal(out, &records); err != nil || len(records) != 1 {
		t.Fatalf("parse docker inspect output: err=%v len=%d", err, len(records))
	}
	return records[0]
}

func TestRealEmulatorRoundTripSecurityAndCleanup(t *testing.T) {
	poisonAmbientHostEnv(t)
	helperPath := buildRealS3Helper(t)

	startCtx, cancelStart := context.WithTimeout(context.Background(), 5*time.Minute)
	emu, err := Start(startCtx, helperPath)
	cancelStart()
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer func() {
		_ = emu.Close()
	}()

	containerName := emu.container.name
	runDir := emu.container.runDir
	portStr := strconv.Itoa(int(emu.container.port))

	rec := inspectContainer(t, containerName)
	if rec.HostConfig.Memory != 2<<30 || rec.HostConfig.MemorySwap != 2<<30 {
		t.Fatalf("expected 2 GiB memory limit with no swap, got mem=%d swap=%d", rec.HostConfig.Memory, rec.HostConfig.MemorySwap)
	}
	bindings := rec.HostConfig.PortBindings[portStr+"/tcp"]
	if len(rec.HostConfig.PortBindings) != 1 || len(bindings) != 1 || bindings[0].HostIP != "127.0.0.1" || bindings[0].HostPort != portStr {
		t.Fatalf("expected single 127.0.0.1:%s->%s binding, got %+v", portStr, portStr, rec.HostConfig.PortBindings)
	}
	homeAWS := filepath.Join(os.Getenv("HOME"), ".aws")
	if len(rec.Mounts) != 1 || rec.Mounts[0].Destination != "/home/emulator/.aws/emulator" {
		t.Fatalf("unexpected container mounts: %+v", rec.Mounts)
	}
	if strings.HasPrefix(rec.Mounts[0].Source, homeAWS) {
		t.Fatalf("container must never mount user AWS dir %q, mounted %q", homeAWS, rec.Mounts[0].Source)
	}
	joinedCmd := strings.Join(rec.Config.Cmd, " ")
	if !strings.Contains(joinedCmd, "--telemetry off") || !strings.Contains(joinedCmd, "--auth on") {
		t.Fatalf("expected --telemetry off and --auth on in container cmd, got %q", joinedCmd)
	}

	puts, gets := emu.Counts()
	if puts != 0 || gets != 0 {
		t.Fatalf("expected initial counts (0,0), got (%d,%d)", puts, gets)
	}

	opCtx, cancelOp := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelOp()

	emptyKey := makeHexKey("empty-payload")
	if err := emu.Put(opCtx, emptyKey, nil); err != nil {
		t.Fatalf("Put empty payload failed: %v", err)
	}
	gotEmpty, err := emu.Get(opCtx, emptyKey)
	if err != nil {
		t.Fatalf("Get empty payload failed: %v", err)
	}
	if len(gotEmpty) != 0 {
		t.Fatalf("expected empty bytes, got len=%d", len(gotEmpty))
	}

	opaquePayload := make([]byte, 256*1024+13)
	for i := range opaquePayload {
		opaquePayload[i] = byte((i*31 + 7) & 0xff)
	}
	opaqueKey := makeHexKey("opaque-blob-1")
	if err := emu.Put(opCtx, opaqueKey, opaquePayload); err != nil {
		t.Fatalf("Put opaque payload failed: %v", err)
	}
	gotOpaque, err := emu.Get(opCtx, opaqueKey)
	if err != nil {
		t.Fatalf("Get opaque payload failed: %v", err)
	}
	if !bytes.Equal(gotOpaque, opaquePayload) {
		t.Fatalf("opaque round trip mismatch")
	}

	puts, gets = emu.Counts()
	if puts != 2 || gets != 2 {
		t.Fatalf("expected counts (2,2), got (%d,%d)", puts, gets)
	}

	missingKey := makeHexKey("does-not-exist")
	if _, err := emu.Get(opCtx, missingKey); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing key, got %v", err)
	}
	puts, gets = emu.Counts()
	if puts != 2 || gets != 3 {
		t.Fatalf("expected counts (2,3) after missing Get, got (%d,%d)", puts, gets)
	}

	if err := emu.Put(opCtx, "NOT-VALID-KEY", []byte("x")); err == nil {
		t.Fatalf("expected invalid key error")
	}
	if err := emu.Put(opCtx, makeHexKey("too-big"), make([]byte, MaxCiphertextBytes+1)); err == nil {
		t.Fatalf("expected oversized ciphertext error")
	}
	puts, gets = emu.Counts()
	if puts != 2 || gets != 3 {
		t.Fatalf("rejected inputs must not trigger transport calls, got (%d,%d)", puts, gets)
	}

	canceledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if err := emu.Put(canceledCtx, opaqueKey, []byte("abc")); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on pre-canceled Put, got %v", err)
	}
	if _, err := emu.Get(canceledCtx, opaqueKey); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on pre-canceled Get, got %v", err)
	}
	puts, gets = emu.Counts()
	if puts != 2 || gets != 3 {
		t.Fatalf("pre-canceled calls must not trigger transport calls, got (%d,%d)", puts, gets)
	}

	wrongCA := generateWrongCAPEM(t)
	badCACfg := emu.initCfg
	badCACfg.caPEM = wrongCA
	if sess, err := startHelperSession(opCtx, helperPath, badCACfg, true); err == nil {
		_ = sess.abort()
		t.Fatalf("expected helper init with wrong CA to fail")
	} else if !strings.Contains(err.Error(), "tls_error") {
		t.Fatalf("expected tls_error with wrong CA, got %v", err)
	}

	nonLocalCfg := emu.initCfg
	nonLocalCfg.endpoint = "https://s3.us-east-1.amazonaws.com"
	if sess, err := startHelperSession(opCtx, helperPath, nonLocalCfg, true); err == nil {
		_ = sess.abort()
		t.Fatalf("expected helper init with non-local endpoint to fail")
	} else if !strings.Contains(err.Error(), "host_policy") {
		t.Fatalf("expected host_policy error with non-local endpoint, got %v", err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	for i := 0; i < 4; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			k := makeHexKey(fmt.Sprintf("concurrent-%d", i))
			want := bytes.Repeat([]byte{byte('a' + i)}, 4096)
			if err := emu.Put(opCtx, k, want); err != nil {
				errCh <- fmt.Errorf("concurrent put %d: %w", i, err)
				return
			}
			got, err := emu.Get(opCtx, k)
			if err != nil {
				errCh <- fmt.Errorf("concurrent get %d: %w", i, err)
				return
			}
			if !bytes.Equal(got, want) {
				errCh <- fmt.Errorf("concurrent mismatch %d", i)
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	puts, gets = emu.Counts()
	if puts != 6 || gets != 7 {
		t.Fatalf("expected counts (6,7) after concurrent ops, got (%d,%d)", puts, gets)
	}

	maxCtx, cancelMax := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancelMax()
	maxBuf := make([]byte, MaxCiphertextBytes)
	for i := 0; i < len(maxBuf); i += 4096 {
		maxBuf[i] = byte((i / 4096) & 0xff)
		maxBuf[i+4095] = byte(((i / 4096) ^ 0x5a) & 0xff)
	}
	wantSum := sha256.Sum256(maxBuf)
	maxKey := makeHexKey("max-128mib-payload")
	if err := emu.Put(maxCtx, maxKey, maxBuf); err != nil {
		t.Fatalf("Put 128 MiB payload failed: %v", err)
	}
	maxBuf = nil
	gotMax, err := emu.Get(maxCtx, maxKey)
	if err != nil {
		t.Fatalf("Get 128 MiB payload failed: %v", err)
	}
	if len(gotMax) != MaxCiphertextBytes {
		t.Fatalf("128 MiB length mismatch: got %d want %d", len(gotMax), MaxCiphertextBytes)
	}
	if gotSum := sha256.Sum256(gotMax); gotSum != wantSum {
		t.Fatalf("128 MiB sha256 mismatch: got %x want %x", gotSum, wantSum)
	}
	gotMax = nil
	puts, gets = emu.Counts()
	if puts != 22 || gets != 8 {
		t.Fatalf("expected counts (22,8) after 128 MiB 16-part multipart put and single get, got (%d,%d)", puts, gets)
	}

	containerLogs := emu.container.logs.String()
	for _, secret := range []string{
		emu.initCfg.accessKeyID,
		emu.initCfg.secretAccessKey,
		"SYNTHETIC_POISONED_HOST_KEY",
		"poisoned-host-secret-value-never-use",
	} {
		if secret != "" && strings.Contains(containerLogs, secret) {
			t.Fatalf("container logs leaked secret sentinel")
		}
	}

	if err := emu.Close(); err != nil {
		t.Fatalf("first Close failed: %v", err)
	}
	if err := emu.Close(); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}
	if _, err := emu.Get(opCtx, opaqueKey); !errors.Is(err, ErrClosed) {
		t.Fatalf("expected ErrClosed after Close, got %v", err)
	}
	if err := emu.Put(opCtx, opaqueKey, []byte("x")); !errors.Is(err, ErrClosed) {
		t.Fatalf("expected ErrClosed on Put after Close, got %v", err)
	}
	if _, err := os.Stat(runDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("runDir %q still exists after Close: %v", runDir, err)
	}
	checkCmd := exec.Command("docker", "inspect", containerName)
	checkCmd.Env = dockerCLIEnv()
	if out, err := checkCmd.CombinedOutput(); err == nil {
		t.Fatalf("container %s still exists after Close:\n%s", containerName, out)
	}
}

func TestRealEmulatorPortConflictRetriesWithFreshDir(t *testing.T) {
	poisonAmbientHostEnv(t)
	helperPath := buildRealS3Helper(t)

	busyLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("occupy loopback port: %v", err)
	}
	defer busyLn.Close()
	busyPort := uint16(busyLn.Addr().(*net.TCPAddr).Port)

	attempts := 0
	pickPort := func() (uint16, error) {
		attempts++
		if attempts == 1 {
			return busyPort, nil
		}
		return pickLoopbackPort()
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	emu, err := startWithOptions(ctx, helperPath, startOptions{
		pickPort:        pickPort,
		maxPortAttempts: 3,
	})
	if err != nil {
		t.Fatalf("startWithOptions failed to recover from port conflict: %v", err)
	}
	defer func() {
		if err := emu.Close(); err != nil {
			t.Errorf("Close failed: %v", err)
		}
	}()

	if attempts < 2 {
		t.Fatalf("expected retry after occupied port %d, got attempts=%d", busyPort, attempts)
	}
	if emu.container.port == busyPort {
		t.Fatalf("emulator should have bound a fresh port, got occupied port %d", busyPort)
	}

	key := makeHexKey("after-port-retry")
	want := []byte("recovered-after-port-conflict")
	if err := emu.Put(ctx, key, want); err != nil {
		t.Fatalf("Put after retry failed: %v", err)
	}
	got, err := emu.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get after retry failed: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("payload mismatch after port retry")
	}
}

func TestRealEmulatorRecoversAfterHelperReset(t *testing.T) {
	poisonAmbientHostEnv(t)
	helperPath := buildRealS3Helper(t)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	emu, err := Start(ctx, helperPath)
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer func() {
		if err := emu.Close(); err != nil {
			t.Errorf("Close failed: %v", err)
		}
	}()

	key := makeHexKey("recovery-blob")
	want := []byte("persisted-in-emulator-across-helper-respawn")
	if err := emu.Put(ctx, key, want); err != nil {
		t.Fatalf("Put failed: %v", err)
	}

	emu.helperMu.Lock()
	oldHelper := emu.helper
	emu.helperMu.Unlock()
	emu.discardHelper(oldHelper)

	got, err := emu.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get after helper respawn failed: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("payload mismatch after helper respawn")
	}
	puts, gets := emu.Counts()
	if puts != 1 || gets != 1 {
		t.Fatalf("expected counts (1,1) across helper respawn, got (%d,%d)", puts, gets)
	}
}

func TestRealEmulatorStartCancelCleansUpContainer(t *testing.T) {
	poisonAmbientHostEnv(t)
	helperPath := buildRealS3Helper(t)

	spec, err := hostArchSpec()
	if err != nil {
		t.Fatalf("hostArchSpec failed: %v", err)
	}
	if _, err := ensureImage(context.Background(), spec); err != nil {
		t.Fatalf("ensureImage failed: %v", err)
	}

	beforeNames := listEmulatorContainers(t)

	cancelCtx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	emu, err := Start(cancelCtx, helperPath)
	if err == nil {
		_ = emu.Close()
		t.Fatalf("expected Start to fail under 150ms cancellation timeout")
	}

	afterNames := listEmulatorContainers(t)
	for name := range afterNames {
		if !beforeNames[name] {
			t.Fatalf("canceled Start leaked container %s", name)
		}
	}
}

func listEmulatorContainers(t *testing.T) map[string]bool {
	t.Helper()
	cmd := exec.Command("docker", "ps", "-a", "--filter", "label=rhizome.cloudproto.emulator=true", "--format", "{{.Names}}")
	cmd.Env = dockerCLIEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("docker ps failed: %v\n%s", err, out)
	}
	names := make(map[string]bool)
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line != "" {
			names[line] = true
		}
	}
	return names
}
