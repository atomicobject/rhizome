package hostagent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type fakeS3Downloader struct {
	mu      sync.Mutex
	objects map[string][]byte
	err     error
	calls   int
}

func (f *fakeS3Downloader) GetObject(_ context.Context, bucket, key, region string) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	b, ok := f.objects[bucket+"/"+key]
	if !ok {
		return nil, errors.New("NoSuchKey")
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func TestStartRedactsStageError(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	if err := os.WriteFile(cfgPath, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	rt := &Runtime{
		RunDir:   filepath.Join(tmp, "run"),
		StateDir: filepath.Join(tmp, "state"),
		PreflightFn: func(context.Context, HostConfig, bool) PreflightReport {
			return PreflightReport{OK: true, MempoolFreeBytes: 1 << 31, CPUPoolFree: 2}
		},
		S3Downloader: &fakeS3Downloader{err: errors.New("sensitive upstream error")},
	}
	var out bytes.Buffer
	rc := RunCLI(context.Background(), rt, []string{
		"start",
		"--host-config", cfgPath,
		"--handle", "handle",
		"--vault", "alpha",
		"--issuer", "aabb",
		"--eif-s3-key", "private-object",
		"--eif-sha256", strings.Repeat("a", 64),
		"--mem-mib", "1024",
		"--vcpu-count", "1",
		"--cpu-overcommit", "1",
		"--bucket", "private-bucket",
		"--region", "us-east-1",
	}, &out)
	if rc != 1 {
		t.Fatalf("expected rc=1, got %d (out=%q)", rc, out.String())
	}
	var got map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal stdout: %v (raw=%q)", err, out.String())
	}
	if got["ok"] != false || got["error"] != "image_fetch" {
		t.Fatalf("unexpected redacted response: %v", got)
	}
	if strings.Contains(out.String(), "sensitive") {
		t.Fatalf("upstream error leaked in stdout: %q", out.String())
	}
}

func TestFirecrackerConfigAndPreflight(t *testing.T) {
	cfg, err := BuildFirecrackerConfig(
		"/var/lib/rhizome-direct/images/abc.eif",
		"/run/rhizome-direct/h1/v.sock",
		1024,
		1,
		false,
		3,
		VsockDMBMiB,
	)
	if err != nil {
		t.Fatalf("BuildFirecrackerConfig: %v", err)
	}
	rawJSON, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(rawJSON, &decoded); err != nil {
		t.Fatal(err)
	}
	bs := decoded["boot-source"].(map[string]any)
	if bs["kernel_image_path"] != "/var/lib/rhizome-direct/images/abc.eif" {
		t.Fatalf("unexpected boot-source: %v", bs)
	}
	enclave := decoded["enclave"].(map[string]any)
	if enclave["debug_mode"] != false || enclave["direct_mode"] != false || enclave["cpu_overcommit"] != false {
		t.Fatalf("unexpected enclave config: %v", enclave)
	}
	vsock := decoded["vsock"].(map[string]any)
	if int(vsock["dmb_size_mib"].(float64)) != 16 {
		t.Fatalf("unexpected vsock dmb_size_mib: %v", vsock)
	}
	drives := decoded["drives"].([]any)
	if len(drives) != 0 {
		t.Fatalf("expected empty drives, got %v", drives)
	}
	if _, ok := decoded["network-interfaces"]; ok {
		t.Fatalf("unexpected network-interfaces key")
	}
	if _, ok := decoded["entropy"]; ok {
		t.Fatalf("unexpected entropy key")
	}

	tmp := t.TempDir()
	sysfs := filepath.Join(tmp, "sysfs")
	if err := os.MkdirAll(filepath.Join(sysfs, "mem_pool"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(sysfs, "cpu_pool"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeText := func(p, content string) {
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeText(filepath.Join(sysfs, "mem_pool", "total"), "6442450944")
	writeText(filepath.Join(sysfs, "mem_pool", "free"), "6442450944")
	writeText(filepath.Join(sysfs, "cpu_pool", "total"), "1")
	writeText(filepath.Join(sysfs, "cpu_pool", "free"), "1")
	writeText(filepath.Join(sysfs, "pcie_slots"), "4")
	writeText(filepath.Join(sysfs, "pcie_slots_total"), "16")
	writeText(filepath.Join(sysfs, "pcie_slots_in_use"), "0")

	fakeFC := filepath.Join(tmp, "firecracker")
	if err := os.WriteFile(fakeFC, []byte("#!/bin/sh\necho 'Firecracker v1.18.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeRelay := filepath.Join(tmp, "relay")
	if err := os.WriteFile(fakeRelay, []byte("relay"), 0o755); err != nil {
		t.Fatal(err)
	}
	fcSHA, _ := SHA256File(fakeFC)
	relaySHA, _ := SHA256File(fakeRelay)
	marker := filepath.Join(tmp, "mempool-rebooted")
	writeText(marker, "1700000000000")

	baseCfg := HostConfig{
		MinMempoolMiB:        1042,
		RequireCPUOvercommit: false,
		FirecrackerVersion:   "v1.18.0",
		FirecrackerSHA256:    fcSHA,
		RelaySHA256:          relaySHA,
	}
	cmdline := "root=/dev/nvme0n1p1 nitro_enclaves.mempool=6144M@0"
	readyPath := filepath.Join(tmp, "ready.json")
	rt := &Runtime{
		DevPath:          "/dev/null",
		SysfsDir:         sysfs,
		FirecrackerBin:   fakeFC,
		RelayBin:         fakeRelay,
		ReadyPath:        readyPath,
		RebootMarkerPath: marker,
		KernelRelease:    "6.18.65-133.195.amzn2023.aarch64",
		ProcCmdline:      &cmdline,
		FlagsQuerier:     func(string) (uint32, error) { return RequiredBaseFlags, nil },
	}
	report := rt.RunPreflight(context.Background(), baseCfg, true)
	if !report.OK {
		t.Fatalf("expected preflight OK, got errors: %v", report.Errors)
	}
	if report.CPUOvercommitSupported {
		t.Fatalf("expected cpu_overcommit_supported=false")
	}
	if report.RebootToPreflightMS == nil || *report.RebootToPreflightMS <= 0 {
		t.Fatalf("expected positive reboot_to_preflight_ms")
	}
	if _, err := os.Stat(readyPath); err != nil {
		t.Fatalf("expected ready.json written: %v", err)
	}

	rtOld := *rt
	rtOld.KernelRelease = "6.18.40-90.100.amzn2023.aarch64"
	badKernel := rtOld.RunPreflight(context.Background(), baseCfg, false)
	if badKernel.OK || badKernel.Error == nil || !strings.Contains(*badKernel.Error, "older than 6.18.51-120.162") {
		t.Fatalf("expected old kernel failure, got %+v", badKernel)
	}

	ocCfg := baseCfg
	ocCfg.RequireCPUOvercommit = true
	badOC := rt.RunPreflight(context.Background(), ocCfg, false)
	if badOC.OK || badOC.Error == nil || !strings.Contains(*badOC.Error, "NE_ENCLAVE_CPU_OVERCOMMIT_MODE") {
		t.Fatalf("expected overcommit failure, got %+v", badOC)
	}
}

func TestVsockUnixBridgeAndHealthProbe(t *testing.T) {
	sockDir, err := os.MkdirTemp("/tmp", "rzm-sock-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(sockDir) }()

	fcUDS := filepath.Join(sockDir, "v.sock")
	relaySock := filepath.Join(sockDir, "relay.sock")

	fcLn, err := net.Listen("unix", fcUDS)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fcLn.Close() }()

	var mu sync.Mutex
	var seenConnects []string

	go func() {
		for {
			conn, err := fcLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				line, err := RecvLineBounded(c, 128)
				if err != nil {
					return
				}
				trimmed := strings.TrimSpace(string(line))
				mu.Lock()
				seenConnects = append(seenConnects, trimmed)
				mu.Unlock()
				switch trimmed {
				case "CONNECT 5001":
					_, _ = io.WriteString(c, "OK 1073741825\n")
					_, _ = io.WriteString(c, `{"status":"ok","nsm":true,"cloudguest_alive":true}`+"\n")
				case "CONNECT 5000":
					_, _ = io.WriteString(c, "OK 1073741824\n")
					var buf []byte
					tmp := make([]byte, 4096)
					for {
						n, rErr := c.Read(tmp)
						if n > 0 {
							buf = append(buf, tmp[:n]...)
							for {
								idx := bytes.IndexByte(buf, '\n')
								if idx < 0 {
									break
								}
								one := buf[:idx]
								buf = buf[idx+1:]
								_, _ = c.Write(append(append([]byte(`{"echo":`), one...), '}', '\n'))
							}
						}
						if rErr != nil {
							return
						}
					}
				}
			}(conn)
		}
	}()

	ctx := context.Background()
	health, err := ProbeGuestHealth(ctx, fcUDS, VsockHealthPort, 2*time.Second)
	if err != nil {
		t.Fatalf("ProbeGuestHealth failed: %v", err)
	}
	if health.Status != "ok" || !health.NSM || !health.CloudguestAlive {
		t.Fatalf("unexpected health: %+v", health)
	}

	bridge := NewVsockUnixBridge(fcUDS, VsockDataPort, relaySock, 128, 2*time.Second)
	if err := bridge.Bind(); err != nil {
		t.Fatalf("bridge.Bind: %v", err)
	}
	bridgeCtx, cancelBridge := context.WithCancel(ctx)
	bridgeDone := make(chan error, 1)
	go func() { bridgeDone <- bridge.Serve(bridgeCtx) }()
	defer func() {
		cancelBridge()
		_ = bridge.Close()
		<-bridgeDone
	}()

	select {
	case err := <-bridgeDone:
		t.Fatalf("idle bridge exited prematurely: %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	client, err := net.DialTimeout("unix", relaySock, 2*time.Second)
	if err != nil {
		t.Fatalf("dial relay.sock: %v", err)
	}
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.WriteString(client, "{\"req\":1}\n{\"req\":2}\n"); err != nil {
		t.Fatal(err)
	}
	r1, err := RecvLineBounded(client, 256)
	if err != nil {
		t.Fatalf("read r1: %v", err)
	}
	r2, err := RecvLineBounded(client, 256)
	if err != nil {
		t.Fatalf("read r2: %v", err)
	}
	_ = client.Close()
	if string(r1) != "{\"echo\":{\"req\":1}}\n" || string(r2) != "{\"echo\":{\"req\":2}}\n" {
		t.Fatalf("unexpected echoes: %q %q", r1, r2)
	}

	client2, err := net.DialTimeout("unix", relaySock, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = client2.SetDeadline(time.Now().Add(2 * time.Second))
	_, _ = io.WriteString(client2, strings.Repeat("a", 200)+"\n")
	buf := make([]byte, 256)
	n, _ := client2.Read(buf)
	_ = client2.Close()
	if n != 0 {
		t.Fatalf("expected EOF on oversized line, read %d bytes", n)
	}

	mu.Lock()
	connects := append([]string(nil), seenConnects...)
	mu.Unlock()
	has5001, has5000 := false, false
	for _, c := range connects {
		if c == "CONNECT 5001" {
			has5001 = true
		}
		if c == "CONNECT 5000" {
			has5000 = true
		}
	}
	if !has5001 || !has5000 {
		t.Fatalf("expected both CONNECT 5001 and CONNECT 5000, saw %v", connects)
	}
}

func buildMockFirecrackerBinary(t *testing.T, dir string, pooled bool) string {
	t.Helper()
	srcDir := filepath.Join(dir, "mockfc_src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pooledLiteral := "false"
	if pooled {
		pooledLiteral = "true"
	}
	src := `package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/signal"
	"sync"
	"syscall"
)

type cfgDoc struct {
	Drives  []any ` + "`json:\"drives\"`" + `
	Vsock   struct{ UDSPath string ` + "`json:\"uds_path\"`" + ` } ` + "`json:\"vsock\"`" + `
	Enclave struct {
		DebugMode     bool ` + "`json:\"debug_mode\"`" + `
		DirectMode    bool ` + "`json:\"direct_mode\"`" + `
		CPUOvercommit bool ` + "`json:\"cpu_overcommit\"`" + `
	} ` + "`json:\"enclave\"`" + `
}

func recvLine(r io.Reader) ([]byte, error) {
	var buf []byte
	var b [1]byte
	for len(buf) < 128 {
		n, err := r.Read(b[:])
		if n > 0 {
			buf = append(buf, b[0])
			if b[0] == '\n' {
				return buf, nil
			}
		}
		if err != nil {
			return buf, err
		}
	}
	return buf, nil
}

func main() {
	cfgPath := ""
	for i := 1; i < len(os.Args)-1; i++ {
		if os.Args[i] == "--config-file" {
			cfgPath = os.Args[i+1]
		}
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		os.Exit(1)
	}
	var cfg cfgDoc
	if err := json.Unmarshal(raw, &cfg); err != nil {
		os.Exit(1)
	}
	if cfg.Enclave.DebugMode || cfg.Enclave.DirectMode || cfg.Enclave.CPUOvercommit || len(cfg.Drives) != 0 {
		os.Exit(2)
	}
	ln, err := net.Listen("unix", cfg.Vsock.UDSPath)
	if err != nil {
		os.Exit(3)
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-sig
		_ = ln.Close()
		os.Exit(0)
	}()

	var mu sync.Mutex
	claimed := false
	isPooled := ` + pooledLiteral + `

	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func(conn net.Conn) {
			defer func() { _ = conn.Close() }()
			line, err := recvLine(conn)
			if err != nil {
				return
			}
			switch string(line) {
			case "CONNECT 5001\n":
				_, _ = io.WriteString(conn, "OK 1073741825\n")
				mu.Lock()
				cNow := claimed
				mu.Unlock()
				doc := map[string]any{
					"status":           "ok",
					"nsm":              true,
					"cloudguest_alive": true,
				}
				if isPooled {
					doc["pooled"] = true
					doc["claimed"] = cNow
				}
				b, _ := json.Marshal(doc)
				_, _ = conn.Write(append(b, '\n'))
			case "CONNECT 5000\n":
				if isPooled {
					mu.Lock()
					if claimed {
						mu.Unlock()
						_, _ = io.WriteString(conn, "ERR already_claimed\n")
						return
					}
					claimed = true
					mu.Unlock()
					_, _ = io.WriteString(conn, "OK 1073741824\n")
					var hdr [4]byte
					for {
						if _, err := io.ReadFull(conn, hdr[:]); err != nil {
							return
						}
						n := binary.BigEndian.Uint32(hdr[:])
						payload := make([]byte, n)
						if _, err := io.ReadFull(conn, payload); err != nil {
							return
						}
						sum := sha256.Sum256(payload)
						reply, _ := json.Marshal(map[string]any{
							"len":    len(payload),
							"sha256": hex.EncodeToString(sum[:]),
						})
						var outHdr [4]byte
						binary.BigEndian.PutUint32(outHdr[:], uint32(len(reply)))
						_, _ = conn.Write(outHdr[:])
						_, _ = conn.Write(reply)
					}
				} else {
					_, _ = io.WriteString(conn, "OK 1073741824\n")
					var buf []byte
					tmp := make([]byte, 4096)
					for {
						n, rErr := conn.Read(tmp)
						if n > 0 {
							buf = append(buf, tmp[:n]...)
							for {
								idx := bytes.IndexByte(buf, '\n')
								if idx < 0 {
									break
								}
								one := buf[:idx]
								buf = buf[idx+1:]
								_, _ = conn.Write(append(append([]byte("{\"echo\":"), one...), '}', '\n'))
							}
						}
						if rErr != nil {
							return
						}
					}
				}
			default:
				_, _ = io.WriteString(conn, "ERR unknown_port\n")
			}
		}(c)
	}
}
`
	if err := os.WriteFile(filepath.Join(srcDir, "go.mod"), []byte("module mockfc\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "main.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	outBin := filepath.Join(dir, "mock-firecracker-"+pooledLiteral)
	cmd := exec.Command("go", "build", "-o", outBin, ".")
	cmd.Dir = srcDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build mock firecracker failed: %v\n%s", err, out)
	}
	return outBin
}

func TestStartPooledMockFirecrackerEndToEnd(t *testing.T) {
	tmp := t.TempDir()
	mockFC := buildMockFirecrackerBinary(t, tmp, true)

	eifPath := filepath.Join(tmp, "pool.eif")
	eifBytes := []byte(".eif-synthetic-pooled-image")
	if err := os.WriteFile(eifPath, eifBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(eifBytes)
	eifSHA := hex.EncodeToString(sum[:])

	hostCfg := filepath.Join(tmp, "host-config.json")
	if err := os.WriteFile(hostCfg, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	runDir, err := os.MkdirTemp("/tmp", "rzm-run-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(runDir) }()

	rt := &Runtime{
		RunDir:         runDir,
		StateDir:       filepath.Join(tmp, "state"),
		FirecrackerBin: mockFC,
		PreflightFn: func(context.Context, HostConfig, bool) PreflightReport {
			return PreflightReport{OK: true, MempoolFreeBytes: 4 << 30, CPUPoolFree: 2}
		},
	}

	ctx := context.Background()
	handle := "rzm-0123456789ab-p-01"
	defer func() { _, _ = rt.StopSandbox(handle) }()

	res, err := rt.StartPooledSandbox(ctx, StartPooledRequest{
		HostConfigPath: hostCfg,
		Handle:         handle,
		EIFPath:        eifPath,
		EIFSHA256:      eifSHA,
		MemMiB:         1024,
		VCPUCount:      1,
		BootTimeout:    5 * time.Second,
	})
	if err != nil {
		t.Fatalf("StartPooledSandbox failed: %v", err)
	}
	if !res.OK || !res.State.Pooled || res.State.Vault != "" || res.State.BridgePID != 0 || res.State.RelayPID != 0 {
		t.Fatalf("unexpected pooled state: %+v", res.State)
	}

	hBefore, err := rt.HealthSandbox(ctx, handle)
	if err != nil {
		t.Fatalf("HealthSandbox before claim: %v", err)
	}
	if !hBefore.Healthy || !hBefore.Pooled || hBefore.Claimed == nil || *hBefore.Claimed {
		t.Fatalf("expected healthy unclaimed pooled sandbox, got %+v", hBefore)
	}

	conn, err := DialFirecrackerVsock(ctx, res.State.VsockUDS, VsockDataPort, 2*time.Second)
	if err != nil {
		t.Fatalf("DialFirecrackerVsock CONNECT 5000 failed: %v", err)
	}
	defer func() { _ = conn.Close() }()

	snap := bytes.Repeat([]byte("RCSP\x01FIRECRACKER_VSOCK_SNAPSHOT"), 128)
	snapSum := sha256.Sum256(snap)
	snapSHA := hex.EncodeToString(snapSum[:])

	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(snap)))
	if _, err := conn.Write(hdr[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(snap); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		t.Fatal(err)
	}
	replyBuf := make([]byte, binary.BigEndian.Uint32(hdr[:]))
	if _, err := io.ReadFull(conn, replyBuf); err != nil {
		t.Fatal(err)
	}
	var reply map[string]any
	if err := json.Unmarshal(replyBuf, &reply); err != nil {
		t.Fatal(err)
	}
	if int(reply["len"].(float64)) != len(snap) || reply["sha256"] != snapSHA {
		t.Fatalf("unexpected frame reply: %v", reply)
	}

	hAfter, err := rt.HealthSandbox(ctx, handle)
	if err != nil {
		t.Fatal(err)
	}
	if !hAfter.Healthy || hAfter.Claimed == nil || !*hAfter.Claimed {
		t.Fatalf("expected healthy claimed=true, got %+v", hAfter)
	}

	if conn2, err := DialFirecrackerVsock(ctx, res.State.VsockUDS, VsockDataPort, 2*time.Second); err == nil {
		_ = conn2.Close()
		t.Fatalf("expected second CONNECT 5000 on claimed pooled sandbox to fail closed")
	}

	stopRes, err := rt.StopSandbox(handle)
	if err != nil || !stopRes.OK {
		t.Fatalf("StopSandbox failed: %v %+v", err, stopRes)
	}
	hStopped, err := rt.HealthSandbox(ctx, handle)
	if err != nil || hStopped.Healthy {
		t.Fatalf("expected unhealthy after stop, got %+v %v", hStopped, err)
	}
}

func TestStartLegacyMockFirecrackerBridgeRelayEndToEnd(t *testing.T) {
	tmp := t.TempDir()
	mockFC := buildMockFirecrackerBinary(t, tmp, false)

	hostAgentBin := filepath.Join(tmp, "hostagent-bin")
	buildCmd := exec.Command("go", "build", "-o", hostAgentBin, "../cmd/hostagent")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build hostagent binary failed: %v\n%s", err, out)
	}

	fakeRelay := filepath.Join(tmp, "fake-relay")
	if err := os.WriteFile(fakeRelay, []byte("#!/bin/sh\ntrap 'exit 0' TERM INT\nwhile true; do sleep 1; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	eifData := []byte(".eif-legacy-image")
	sum := sha256.Sum256(eifData)
	eifSHA := hex.EncodeToString(sum[:])

	hostCfg := filepath.Join(tmp, "host-config.json")
	if err := os.WriteFile(hostCfg, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	runDir, err := os.MkdirTemp("/tmp", "rzm-leg-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(runDir) }()

	rt := &Runtime{
		RunDir:         runDir,
		StateDir:       filepath.Join(tmp, "state"),
		FirecrackerBin: mockFC,
		RelayBin:       fakeRelay,
		SelfBin:        hostAgentBin,
		PreflightFn: func(context.Context, HostConfig, bool) PreflightReport {
			return PreflightReport{OK: true, MempoolFreeBytes: 4 << 30, CPUPoolFree: 2}
		},
		S3Downloader: &fakeS3Downloader{
			objects: map[string][]byte{"test-bucket/direct/run/images/v1.eif": eifData},
		},
	}

	ctx := context.Background()
	handle := "rzm-0123456789ab-leg1"
	defer func() { _, _ = rt.StopSandbox(handle) }()

	res, err := rt.StartSandbox(ctx, StartRequest{
		HostConfigPath: hostCfg,
		Handle:         handle,
		Vault:          "vault-a",
		Issuer:         strings.Repeat("ab", 32),
		EIFS3Key:       "direct/run/images/v1.eif",
		EIFSHA256:      eifSHA,
		MemMiB:         1024,
		VCPUCount:      1,
		Bucket:         "test-bucket",
		Region:         "us-east-1",
		BootTimeout:    5 * time.Second,
	})
	if err != nil {
		t.Fatalf("StartSandbox failed: %v", err)
	}
	if !res.OK || res.State.FirecrackerPID <= 0 || res.State.BridgePID <= 0 || res.State.RelayPID <= 0 {
		t.Fatalf("unexpected legacy state: %+v", res.State)
	}

	h, err := rt.HealthSandbox(ctx, handle)
	if err != nil || !h.Healthy || h.Pooled {
		t.Fatalf("expected healthy legacy sandbox, got %+v %v", h, err)
	}

	c, err := net.DialTimeout("unix", res.State.RelaySock, 2*time.Second)
	if err != nil {
		t.Fatalf("dial relay.sock: %v", err)
	}
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	_, _ = io.WriteString(c, `{"ping":1}`+"\n")
	echoed, err := RecvLineBounded(c, 256)
	_ = c.Close()
	if err != nil || string(echoed) != `{"echo":{"ping":1}}`+"\n" {
		t.Fatalf("unexpected bridged echo: %q %v", echoed, err)
	}

	stopRes, err := rt.StopSandbox(handle)
	if err != nil || !stopRes.OK {
		t.Fatalf("StopSandbox failed: %v %+v", err, stopRes)
	}
	hAfter, err := rt.HealthSandbox(ctx, handle)
	if err != nil || hAfter.Healthy {
		t.Fatalf("expected unhealthy after stop, got %+v %v", hAfter, err)
	}
}

func TestStartPooledRejectsBadDigestSymlinkAndVaultFlag(t *testing.T) {
	tmp := t.TempDir()
	cfg := filepath.Join(tmp, "host-config.json")
	if err := os.WriteFile(cfg, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	eifFile := filepath.Join(tmp, "pool.eif")
	if err := os.WriteFile(eifFile, []byte("actual-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	rt := &Runtime{
		RunDir:   filepath.Join(tmp, "run"),
		StateDir: filepath.Join(tmp, "state"),
		PreflightFn: func(context.Context, HostConfig, bool) PreflightReport {
			return PreflightReport{OK: true, MempoolFreeBytes: 4 << 30, CPUPoolFree: 2}
		},
	}

	var out bytes.Buffer
	rc := RunCLI(context.Background(), rt, []string{
		"start-pooled",
		"--host-config", cfg,
		"--handle", "rzm-0123456789ab-p-02",
		"--eif-path", eifFile,
		"--eif-sha256", strings.Repeat("0", 64),
		"--mem-mib", "1024",
		"--vcpu-count", "1",
	}, &out)
	if rc != 1 {
		t.Fatalf("expected rc=1 for bad digest, got %d", rc)
	}
	var got map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["ok"] != false || got["error"] != "image_digest" {
		t.Fatalf("expected image_digest, got %v", got)
	}

	symPath := filepath.Join(tmp, "sym.eif")
	if err := os.Symlink(eifFile, symPath); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("actual-bytes"))
	out.Reset()
	rc = RunCLI(context.Background(), rt, []string{
		"start-pooled",
		"--host-config", cfg,
		"--handle", "rzm-0123456789ab-p-04",
		"--eif-path", symPath,
		"--eif-sha256", hex.EncodeToString(sum[:]),
		"--mem-mib", "1024",
		"--vcpu-count", "1",
	}, &out)
	if rc != 1 || !strings.Contains(out.String(), `"image_fetch"`) {
		t.Fatalf("expected symlink rejected as image_fetch, got rc=%d out=%q", rc, out.String())
	}

	out.Reset()
	rc = RunCLI(context.Background(), rt, []string{
		"start-pooled",
		"--handle", "rzm-0123456789ab-p-03",
		"--vault", "vault-a",
		"--eif-sha256", strings.Repeat("0", 64),
		"--mem-mib", "1024",
		"--vcpu-count", "1",
	}, &out)
	if rc != 2 {
		t.Fatalf("expected rc=2 when --vault passed to start-pooled, got %d", rc)
	}
}

func TestFetchArtifactS3Verified(t *testing.T) {
	tmp := t.TempDir()
	payload := []byte("verified-relay-binary")
	sum := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sum[:])

	dl := &fakeS3Downloader{
		objects: map[string][]byte{"bkt/direct/run/bootstrap/relay": payload},
	}
	rt := &Runtime{S3Downloader: dl}
	dest := filepath.Join(tmp, "bin", "relay")

	var out bytes.Buffer
	rc := RunCLI(context.Background(), rt, []string{
		"fetch",
		"--region", "us-east-1",
		"--bucket", "bkt",
		"--key", "direct/run/bootstrap/relay",
		"--dest", dest,
		"--sha256", wantSHA,
		"--mode", "0755",
	}, &out)
	if rc != 0 {
		t.Fatalf("fetch failed rc=%d out=%q", rc, out.String())
	}
	st, err := os.Stat(dest)
	if err != nil || st.Mode().Perm() != 0o755 {
		t.Fatalf("unexpected file mode: %v %v", st, err)
	}

	callsBefore := dl.calls
	out.Reset()
	rc = RunCLI(context.Background(), rt, []string{
		"fetch",
		"--region", "us-east-1",
		"--bucket", "bkt",
		"--key", "direct/run/bootstrap/relay",
		"--dest", dest,
		"--sha256", wantSHA,
		"--mode", "0755",
	}, &out)
	if rc != 0 || dl.calls != callsBefore {
		t.Fatalf("expected cached fetch hit: rc=%d calls=%d->%d", rc, callsBefore, dl.calls)
	}

	badDest := filepath.Join(tmp, "bin", "bad")
	out.Reset()
	rc = RunCLI(context.Background(), rt, []string{
		"fetch",
		"--region", "us-east-1",
		"--bucket", "bkt",
		"--key", "direct/run/bootstrap/relay",
		"--dest", badDest,
		"--sha256", strings.Repeat("f", 64),
	}, &out)
	if rc != 1 || !strings.Contains(out.String(), `"image_digest"`) {
		t.Fatalf("expected image_digest error, got rc=%d out=%q", rc, out.String())
	}
	if _, err := os.Stat(badDest); !os.IsNotExist(err) {
		t.Fatalf("expected bad destination not to exist")
	}
}

func TestStartPooledPreBootVsPostSpawnEvidence(t *testing.T) {
	tmp := t.TempDir()
	cfg := filepath.Join(tmp, "host-config.json")
	if err := os.WriteFile(cfg, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	eifBytes := []byte(".eif-pooled-test")
	sum := sha256.Sum256(eifBytes)
	eifSHA := hex.EncodeToString(sum[:])

	t.Run("preflight_preboot", func(t *testing.T) {
		msg := "secret preflight detail"
		rt := &Runtime{
			RunDir:   filepath.Join(tmp, "run-preflight"),
			StateDir: filepath.Join(tmp, "state-preflight"),
			PreflightFn: func(context.Context, HostConfig, bool) PreflightReport {
				return PreflightReport{OK: false, Error: &msg}
			},
		}
		var out bytes.Buffer
		handle := "rzm-0123456789ab-p-pre1"
		rc := RunCLI(context.Background(), rt, []string{
			"start-pooled", "--host-config", cfg, "--handle", handle,
			"--eif-s3-key", "direct/r/images/p.eif", "--eif-sha256", eifSHA,
			"--mem-mib", "1024", "--vcpu-count", "1", "--bucket", "bkt", "--region", "us-east-1",
		}, &out)
		if rc != 1 {
			t.Fatalf("expected rc=1, got %d (%q)", rc, out.String())
		}
		if strings.Contains(out.String(), "secret") {
			t.Fatalf("redaction leaked: %q", out.String())
		}
		var got map[string]any
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got["ok"] != false || got["handle"] != handle || got["error"] != StagePreflight || got["firecracker_started"] != false {
			t.Fatalf("unexpected pre-boot response: %v", got)
		}
	})

	t.Run("image_fetch_and_spawn_preboot", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			dl     S3Downloader
			fcBin  string
			stage  string
			handle string
		}{
			{
				name:   "s3_fetch_error",
				dl:     &fakeS3Downloader{err: errors.New("sensitive s3 failure")},
				fcBin:  filepath.Join(tmp, "missing-fc"),
				stage:  StageImageFetch,
				handle: "rzm-0123456789ab-p-pre2",
			},
			{
				name:   "missing_firecracker_bin",
				dl:     &fakeS3Downloader{objects: map[string][]byte{"bkt/direct/r/images/p.eif": eifBytes}},
				fcBin:  filepath.Join(tmp, "missing-fc"),
				stage:  StageFirecrackerSpawn,
				handle: "rzm-0123456789ab-p-pre3",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rt := &Runtime{
					RunDir:         filepath.Join(tmp, "run-"+tc.name),
					StateDir:       filepath.Join(tmp, "state-"+tc.name),
					FirecrackerBin: tc.fcBin,
					S3Downloader:   tc.dl,
					PreflightFn: func(context.Context, HostConfig, bool) PreflightReport {
						return PreflightReport{OK: true, MempoolFreeBytes: 4 << 30, CPUPoolFree: 2}
					},
				}
				var out bytes.Buffer
				rc := RunCLI(context.Background(), rt, []string{
					"start-pooled", "--host-config", cfg, "--handle", tc.handle,
					"--eif-s3-key", "direct/r/images/p.eif", "--eif-sha256", eifSHA,
					"--mem-mib", "1024", "--vcpu-count", "1", "--bucket", "bkt", "--region", "us-east-1",
				}, &out)
				if rc != 1 {
					t.Fatalf("expected rc=1, got %d (%q)", rc, out.String())
				}
				var got map[string]any
				if err := json.Unmarshal(out.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if got["ok"] != false || got["handle"] != tc.handle || got["error"] != tc.stage || got["firecracker_started"] != false {
					t.Fatalf("unexpected pre-boot response: %v", got)
				}
			})
		}
	})

	t.Run("post_spawn_never_claims_not_started", func(t *testing.T) {
		exitFC := filepath.Join(tmp, "exit-fc")
		if err := os.WriteFile(exitFC, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		hangFC := filepath.Join(tmp, "hang-fc")
		if err := os.WriteFile(hangFC, []byte("#!/bin/sh\ntrap 'exit 0' TERM INT\nsleep 10\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name  string
			fcBin string
			stage string
		}{
			{name: "firecracker_exit", fcBin: exitFC, stage: "firecracker_exit"},
			{name: "guest_readiness_timeout", fcBin: hangFC, stage: "guest_readiness_timeout"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rt := &Runtime{
					RunDir:         filepath.Join(tmp, "run-"+tc.name),
					StateDir:       filepath.Join(tmp, "state-"+tc.name),
					FirecrackerBin: tc.fcBin,
					S3Downloader:   &fakeS3Downloader{objects: map[string][]byte{"bkt/direct/r/images/p.eif": eifBytes}},
					PreflightFn: func(context.Context, HostConfig, bool) PreflightReport {
						return PreflightReport{OK: true, MempoolFreeBytes: 4 << 30, CPUPoolFree: 2}
					},
				}
				var out bytes.Buffer
				rc := RunCLI(context.Background(), rt, []string{
					"start-pooled", "--host-config", cfg, "--handle", "rzm-0123456789ab-p-post",
					"--eif-s3-key", "direct/r/images/p.eif", "--eif-sha256", eifSHA,
					"--mem-mib", "1024", "--vcpu-count", "1", "--bucket", "bkt", "--region", "us-east-1",
					"--boot-timeout", "0.25",
				}, &out)
				if rc != 1 {
					t.Fatalf("expected rc=1, got %d (%q)", rc, out.String())
				}
				var got map[string]any
				if err := json.Unmarshal(out.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if got["ok"] != false || got["error"] != tc.stage {
					t.Fatalf("unexpected post-spawn response: %v", got)
				}
				if _, has := got["firecracker_started"]; has {
					t.Fatalf("post-spawn failure must not emit firecracker_started: %v", got)
				}
			})
		}
	})
}

func TestStartLegacyPreBootVsPostSpawnEvidence(t *testing.T) {
	tmp := t.TempDir()
	cfg := filepath.Join(tmp, "host-config.json")
	if err := os.WriteFile(cfg, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	eifBytes := []byte(".eif-legacy-evidence")
	sum := sha256.Sum256(eifBytes)
	eifSHA := hex.EncodeToString(sum[:])

	t.Run("preboot_stages_emit_not_started", func(t *testing.T) {
		msg := "secret preflight detail"
		for _, tc := range []struct {
			name      string
			preflight func(context.Context, HostConfig, bool) PreflightReport
			dl        S3Downloader
			fcBin     string
			stage     string
			handle    string
		}{
			{
				name: "preflight",
				preflight: func(context.Context, HostConfig, bool) PreflightReport {
					return PreflightReport{OK: false, Error: &msg}
				},
				stage:  StagePreflight,
				handle: "rzm-0123456789ab-legpre1",
			},
			{
				name: "image_fetch",
				preflight: func(context.Context, HostConfig, bool) PreflightReport {
					return PreflightReport{OK: true, MempoolFreeBytes: 4 << 30, CPUPoolFree: 2}
				},
				dl:     &fakeS3Downloader{err: errors.New("secret upstream s3 error")},
				stage:  StageImageFetch,
				handle: "rzm-0123456789ab-legpre2",
			},
			{
				name: "image_digest",
				preflight: func(context.Context, HostConfig, bool) PreflightReport {
					return PreflightReport{OK: true, MempoolFreeBytes: 4 << 30, CPUPoolFree: 2}
				},
				dl:     &fakeS3Downloader{objects: map[string][]byte{"bkt/direct/r/images/v.eif": []byte("corrupt")}},
				stage:  StageImageDigest,
				handle: "rzm-0123456789ab-legpre3",
			},
			{
				name: "firecracker_spawn",
				preflight: func(context.Context, HostConfig, bool) PreflightReport {
					return PreflightReport{OK: true, MempoolFreeBytes: 4 << 30, CPUPoolFree: 2}
				},
				dl:     &fakeS3Downloader{objects: map[string][]byte{"bkt/direct/r/images/v.eif": eifBytes}},
				fcBin:  filepath.Join(tmp, "missing-fc"),
				stage:  StageFirecrackerSpawn,
				handle: "rzm-0123456789ab-legpre4",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rt := &Runtime{
					RunDir:         filepath.Join(tmp, "run-"+tc.name),
					StateDir:       filepath.Join(tmp, "state-"+tc.name),
					FirecrackerBin: tc.fcBin,
					S3Downloader:   tc.dl,
					PreflightFn:    tc.preflight,
				}
				var out bytes.Buffer
				rc := RunCLI(context.Background(), rt, []string{
					"start", "--host-config", cfg, "--handle", tc.handle,
					"--vault", "vault-a", "--issuer", strings.Repeat("ab", 32),
					"--eif-s3-key", "direct/r/images/v.eif", "--eif-sha256", eifSHA,
					"--mem-mib", "1024", "--vcpu-count", "1", "--bucket", "bkt", "--region", "us-east-1",
				}, &out)
				if rc != 1 {
					t.Fatalf("expected rc=1, got %d (%q)", rc, out.String())
				}
				if strings.Contains(out.String(), "secret") {
					t.Fatalf("upstream detail leaked: %q", out.String())
				}
				var got map[string]any
				if err := json.Unmarshal(out.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if got["ok"] != false || got["handle"] != tc.handle || got["error"] != tc.stage || got["firecracker_started"] != false {
					t.Fatalf("unexpected pre-boot response: %v", got)
				}
			})
		}
	})

	t.Run("post_spawn_never_claims_not_started", func(t *testing.T) {
		exitFC := filepath.Join(tmp, "leg-exit-fc")
		if err := os.WriteFile(exitFC, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		hangFC := filepath.Join(tmp, "leg-hang-fc")
		if err := os.WriteFile(hangFC, []byte("#!/bin/sh\ntrap 'exit 0' TERM INT\nsleep 10\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name  string
			fcBin string
			stage string
		}{
			{name: "firecracker_exit", fcBin: exitFC, stage: "firecracker_exit"},
			{name: "guest_readiness_timeout", fcBin: hangFC, stage: "guest_readiness_timeout"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rt := &Runtime{
					RunDir:         filepath.Join(tmp, "run-post-"+tc.name),
					StateDir:       filepath.Join(tmp, "state-post-"+tc.name),
					FirecrackerBin: tc.fcBin,
					S3Downloader:   &fakeS3Downloader{objects: map[string][]byte{"bkt/direct/r/images/v.eif": eifBytes}},
					PreflightFn: func(context.Context, HostConfig, bool) PreflightReport {
						return PreflightReport{OK: true, MempoolFreeBytes: 4 << 30, CPUPoolFree: 2}
					},
				}
				var out bytes.Buffer
				rc := RunCLI(context.Background(), rt, []string{
					"start", "--host-config", cfg, "--handle", "rzm-0123456789ab-legpost",
					"--vault", "vault-a", "--issuer", strings.Repeat("ab", 32),
					"--eif-s3-key", "direct/r/images/v.eif", "--eif-sha256", eifSHA,
					"--mem-mib", "1024", "--vcpu-count", "1", "--bucket", "bkt", "--region", "us-east-1",
					"--boot-timeout", "0.25",
				}, &out)
				if rc != 1 {
					t.Fatalf("expected rc=1, got %d (%q)", rc, out.String())
				}
				var got map[string]any
				if err := json.Unmarshal(out.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if got["ok"] != false || got["error"] != tc.stage {
					t.Fatalf("unexpected post-spawn response: %v", got)
				}
				if _, has := got["firecracker_started"]; has {
					t.Fatalf("post-spawn failure must not emit firecracker_started: %v", got)
				}
			})
		}
	})
}

func TestStopSandboxFailClosedOwnershipAndRecovery(t *testing.T) {
	validSHA := strings.Repeat("a", 64)

	runStopCLIJSON := func(t *testing.T, rt *Runtime, cmd, handle string) (int, map[string]any) {
		t.Helper()
		var out bytes.Buffer
		rc := RunCLI(context.Background(), rt, []string{cmd, "--handle", handle}, &out)
		var got map[string]any
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatalf("%s stdout not JSON (%q): %v", cmd, out.String(), err)
		}
		return rc, got
	}

	t.Run("corrupt_state_refused_and_preserved", func(t *testing.T) {
		runDir := t.TempDir()
		handle := "rzm-0123456789ab-corrupt1"
		sbDir := filepath.Join(runDir, handle)
		if err := os.MkdirAll(sbDir, 0o700); err != nil {
			t.Fatal(err)
		}
		statePath := filepath.Join(sbDir, "state.json")
		cfgPath := filepath.Join(sbDir, "sandbox.json")
		if err := os.WriteFile(statePath, []byte(`{"handle": truncated`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfgPath, []byte(`{"evidence":true}`), 0o600); err != nil {
			t.Fatal(err)
		}

		rt := &Runtime{RunDir: runDir}
		rc, got := runStopCLIJSON(t, rt, "stop", handle)
		if rc != 1 || got["ok"] != false || got["error"] != StopStageStateCorrupt {
			t.Fatalf("expected stop_state_corrupt rc=1, got rc=%d %v", rc, got)
		}
		if _, err := os.Stat(statePath); err != nil {
			t.Fatalf("corrupt state.json must be preserved as recovery evidence: %v", err)
		}
		if _, err := os.Stat(cfgPath); err != nil {
			t.Fatalf("sandbox.json must be preserved as recovery evidence: %v", err)
		}
	})

	t.Run("unreadable_state_refused_and_preserved", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores 0000 file mode")
		}
		runDir := t.TempDir()
		handle := "rzm-0123456789ab-unread1"
		sbDir := filepath.Join(runDir, handle)
		if err := os.MkdirAll(sbDir, 0o700); err != nil {
			t.Fatal(err)
		}
		statePath := filepath.Join(sbDir, "state.json")
		if err := os.WriteFile(statePath, []byte(`{}`), 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(statePath, 0o600) })

		rt := &Runtime{RunDir: runDir}
		rc, got := runStopCLIJSON(t, rt, "stop", handle)
		if rc != 1 || got["ok"] != false || got["error"] != StopStageStateUnreadable {
			t.Fatalf("expected stop_state_unreadable rc=1, got rc=%d %v", rc, got)
		}
		if _, err := os.Lstat(statePath); err != nil {
			t.Fatalf("unreadable state.json must be preserved: %v", err)
		}
	})

	t.Run("missing_state_in_existing_dir_refused_and_preserved", func(t *testing.T) {
		runDir := t.TempDir()
		handle := "rzm-0123456789ab-missing1"
		sbDir := filepath.Join(runDir, handle)
		if err := os.MkdirAll(sbDir, 0o700); err != nil {
			t.Fatal(err)
		}
		cfgPath := filepath.Join(sbDir, "sandbox.json")
		if err := os.WriteFile(cfgPath, []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}

		rt := &Runtime{RunDir: runDir}
		rc, got := runStopCLIJSON(t, rt, "stop", handle)
		if rc != 1 || got["ok"] != false || got["error"] != StopStageStateMissing {
			t.Fatalf("expected stop_state_missing rc=1, got rc=%d %v", rc, got)
		}
		if _, err := os.Stat(cfgPath); err != nil {
			t.Fatalf("sandbox.json must be preserved when state.json is missing: %v", err)
		}
	})

	t.Run("state_ownership_and_symlink_mismatches_refused", func(t *testing.T) {
		cases := []struct {
			name  string
			setup func(t *testing.T, runDir, handle string)
		}{
			{
				name: "mismatched_handle",
				setup: func(t *testing.T, runDir, handle string) {
					sbDir := filepath.Join(runDir, handle)
					_ = os.MkdirAll(sbDir, 0o700)
					_ = atomicWriteJSON(filepath.Join(sbDir, "state.json"), SandboxState{
						Handle: "rzm-0123456789ab-other", Pooled: true, EIFSHA256: validSHA,
						FirecrackerPID: 999999, VsockUDS: filepath.Join(sbDir, "v.sock"),
					})
				},
			},
			{
				name: "vsock_outside_sbdir",
				setup: func(t *testing.T, runDir, handle string) {
					sbDir := filepath.Join(runDir, handle)
					_ = os.MkdirAll(sbDir, 0o700)
					_ = atomicWriteJSON(filepath.Join(sbDir, "state.json"), SandboxState{
						Handle: handle, Pooled: true, EIFSHA256: validSHA,
						FirecrackerPID: 999999, VsockUDS: filepath.Join(runDir, "other", "v.sock"),
					})
				},
			},
			{
				name: "pid_is_init_or_self",
				setup: func(t *testing.T, runDir, handle string) {
					sbDir := filepath.Join(runDir, handle)
					_ = os.MkdirAll(sbDir, 0o700)
					_ = atomicWriteJSON(filepath.Join(sbDir, "state.json"), SandboxState{
						Handle: handle, Pooled: true, EIFSHA256: validSHA,
						FirecrackerPID: os.Getpid(), VsockUDS: filepath.Join(sbDir, "v.sock"),
					})
				},
			},
			{
				name: "symlink_state_json",
				setup: func(t *testing.T, runDir, handle string) {
					sbDir := filepath.Join(runDir, handle)
					_ = os.MkdirAll(sbDir, 0o700)
					target := filepath.Join(runDir, "real-state.json")
					_ = atomicWriteJSON(target, SandboxState{
						Handle: handle, Pooled: true, EIFSHA256: validSHA,
						FirecrackerPID: 999999, VsockUDS: filepath.Join(sbDir, "v.sock"),
					})
					if err := os.Symlink(target, filepath.Join(sbDir, "state.json")); err != nil {
						t.Fatal(err)
					}
				},
			},
			{
				name: "symlink_sbdir",
				setup: func(t *testing.T, runDir, handle string) {
					target := filepath.Join(runDir, "real-dir")
					_ = os.MkdirAll(target, 0o700)
					if err := os.Symlink(target, filepath.Join(runDir, handle)); err != nil {
						t.Fatal(err)
					}
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				runDir := t.TempDir()
				handle := "rzm-0123456789ab-own1"
				tc.setup(t, runDir, handle)
				rt := &Runtime{RunDir: runDir}
				rc, got := runStopCLIJSON(t, rt, "stop", handle)
				if rc != 1 || got["ok"] != false || got["error"] != StopStageOwnershipMismatch {
					t.Fatalf("expected stop_ownership_mismatch rc=1, got rc=%d %v", rc, got)
				}
				if _, err := os.Lstat(filepath.Join(runDir, handle)); err != nil {
					t.Fatalf("sandbox dir must be preserved after ownership refusal: %v", err)
				}
			})
		}
	})

	t.Run("unrelated_live_pid_not_killed_and_preserved", func(t *testing.T) {
		runDir := t.TempDir()
		handle := "rzm-0123456789ab-recycled"
		sbDir := filepath.Join(runDir, handle)
		if err := os.MkdirAll(sbDir, 0o700); err != nil {
			t.Fatal(err)
		}
		unrelatedScript := filepath.Join(runDir, "unrelated-daemon.sh")
		if err := os.WriteFile(unrelatedScript, []byte("#!/bin/sh\ntrap 'exit 0' TERM INT\nwhile true; do sleep 1; done\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		unrelated, err := spawnDetached(unrelatedScript, "--not-a-sandbox")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = syscall.Kill(unrelated.pid, syscall.SIGKILL)
			<-unrelated.done
		})

		statePath := filepath.Join(sbDir, "state.json")
		if err := atomicWriteJSON(statePath, SandboxState{
			Handle: handle, Pooled: true, EIFSHA256: validSHA,
			FirecrackerPID: unrelated.pid, VsockUDS: filepath.Join(sbDir, "v.sock"),
		}); err != nil {
			t.Fatal(err)
		}

		rt := &Runtime{RunDir: runDir}
		rc, got := runStopCLIJSON(t, rt, "stop", handle)
		if rc != 1 || got["ok"] != false || got["error"] != StopStageOwnershipMismatch {
			t.Fatalf("expected stop_ownership_mismatch rc=1, got rc=%d %v", rc, got)
		}
		if !pidAlive(unrelated.pid) {
			t.Fatalf("StopSandbox must never kill an unrelated process")
		}
		if _, err := os.Stat(statePath); err != nil {
			t.Fatalf("state.json must be preserved on PID ownership mismatch: %v", err)
		}

		// Operator cleanup safely removes stale state without touching the unrelated process.
		rc, got = runStopCLIJSON(t, rt, "cleanup", handle)
		if rc != 0 || got["ok"] != true || got["handle"] != handle {
			t.Fatalf("expected operator cleanup to succeed for stale recycled PID, got rc=%d %v", rc, got)
		}
		if !pidAlive(unrelated.pid) {
			t.Fatalf("CleanupSandbox must never kill an unrelated process")
		}
		if _, err := os.Stat(sbDir); !os.IsNotExist(err) {
			t.Fatalf("expected sbDir removed by operator cleanup, got %v", err)
		}
	})

	t.Run("process_surviving_kill_refuses_and_preserves_state", func(t *testing.T) {
		runDir := t.TempDir()
		handle := "rzm-0123456789ab-unkillable"
		sbDir := filepath.Join(runDir, handle)
		if err := os.MkdirAll(sbDir, 0o700); err != nil {
			t.Fatal(err)
		}
		statePath := filepath.Join(sbDir, "state.json")
		const fakePID = 424242
		if err := atomicWriteJSON(statePath, SandboxState{
			Handle: handle, Pooled: true, EIFSHA256: validSHA,
			FirecrackerPID: fakePID, VsockUDS: filepath.Join(sbDir, "v.sock"),
		}); err != nil {
			t.Fatal(err)
		}

		var sigs []syscall.Signal
		rt := &Runtime{
			RunDir:           runDir,
			StopGraceTimeout: 60 * time.Millisecond,
			StopKillTimeout:  60 * time.Millisecond,
			signalPIDFn: func(pid int, sig syscall.Signal) error {
				if pid != fakePID {
					t.Fatalf("unexpected pid signaled: %d", pid)
				}
				sigs = append(sigs, sig)
				return nil
			},
			inspectPIDFn: func(pid int) (procInfo, error) {
				return procInfo{
					PID:       pid,
					Alive:     true,
					UID:       uint32(os.Geteuid()),
					UIDValid:  true,
					Args:      []string{"/usr/local/bin/firecracker", "--no-api", "--config-file", filepath.Join(sbDir, "sandbox.json")},
					StartTime: "12345",
				}, nil
			},
		}

		rc, got := runStopCLIJSON(t, rt, "stop", handle)
		if rc != 1 || got["ok"] != false || got["error"] != StopStageProcessStillRunning {
			t.Fatalf("expected stop_process_still_running rc=1, got rc=%d %v", rc, got)
		}
		if len(sigs) != 2 || sigs[0] != syscall.SIGTERM || sigs[1] != syscall.SIGKILL {
			t.Fatalf("expected SIGTERM then SIGKILL, got %v", sigs)
		}
		if _, err := os.Stat(statePath); err != nil {
			t.Fatalf("state.json must be preserved while process is still running: %v", err)
		}
	})

	t.Run("sigterm_ignored_escalates_to_sigkill_and_confirms_exit", func(t *testing.T) {
		runDir := t.TempDir()
		handle := "rzm-0123456789ab-stubborn"
		sbDir := filepath.Join(runDir, handle)
		if err := os.MkdirAll(sbDir, 0o700); err != nil {
			t.Fatal(err)
		}
		cfgPath := filepath.Join(sbDir, "sandbox.json")
		if err := os.WriteFile(cfgPath, []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
		readyFile := filepath.Join(runDir, "stubborn.ready")
		stubbornBin := filepath.Join(runDir, "stubborn-fc")
		if err := os.WriteFile(stubbornBin, []byte("#!/bin/sh\ntrap '' TERM\n: > '"+readyFile+"'\nwhile true; do sleep 1; done\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		proc, err := spawnDetached(stubbornBin, "--no-api", "--config-file", cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = syscall.Kill(proc.pid, syscall.SIGKILL)
			<-proc.done
		})
		waitReady := time.Now().Add(2 * time.Second)
		for time.Now().Before(waitReady) {
			if _, err := os.Stat(readyFile); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if _, err := os.Stat(readyFile); err != nil {
			t.Fatalf("stubborn process did not install SIGTERM trap in time: %v", err)
		}

		statePath := filepath.Join(sbDir, "state.json")
		if err := atomicWriteJSON(statePath, SandboxState{
			Handle: handle, Pooled: true, EIFSHA256: validSHA,
			FirecrackerPID: proc.pid, VsockUDS: filepath.Join(sbDir, "v.sock"),
		}); err != nil {
			t.Fatal(err)
		}

		rt := &Runtime{
			RunDir:           runDir,
			StopGraceTimeout: 120 * time.Millisecond,
			StopKillTimeout:  2 * time.Second,
		}
		startAt := time.Now()
		rc, got := runStopCLIJSON(t, rt, "stop", handle)
		elapsed := time.Since(startAt)
		if rc != 0 || got["ok"] != true || got["handle"] != handle {
			t.Fatalf("expected stop success after SIGKILL, got rc=%d %v", rc, got)
		}
		if elapsed < 100*time.Millisecond {
			t.Fatalf("expected StopSandbox to wait for SIGTERM grace before SIGKILL escalation, elapsed=%v", elapsed)
		}
		if pidAlive(proc.pid) {
			t.Fatalf("process must be stopped before confirming stop")
		}
		if _, err := os.Stat(sbDir); !os.IsNotExist(err) {
			t.Fatalf("expected sbDir removed after confirmed stop, got %v", err)
		}

		// Safe idempotence: stopping again succeeds cleanly.
		rc, got = runStopCLIJSON(t, rt, "stop", handle)
		if rc != 0 || got["ok"] != true || got["handle"] != handle {
			t.Fatalf("expected idempotent stop success, got rc=%d %v", rc, got)
		}
	})

	t.Run("safe_idempotence_for_absent_dir_and_already_exited_pid", func(t *testing.T) {
		runDir := t.TempDir()
		rt := &Runtime{RunDir: runDir}

		absentHandle := "rzm-0123456789ab-absent"
		rc, got := runStopCLIJSON(t, rt, "stop", absentHandle)
		if rc != 0 || got["ok"] != true || got["handle"] != absentHandle {
			t.Fatalf("expected idempotent stop on absent dir, got rc=%d %v", rc, got)
		}

		exitedHandle := "rzm-0123456789ab-exited"
		sbDir := filepath.Join(runDir, exitedHandle)
		if err := os.MkdirAll(sbDir, 0o700); err != nil {
			t.Fatal(err)
		}
		shortProc, err := spawnDetached("/bin/sh", "-c", "exit 0")
		if err != nil {
			t.Fatal(err)
		}
		<-shortProc.done
		if err := atomicWriteJSON(filepath.Join(sbDir, "state.json"), SandboxState{
			Handle: exitedHandle, Pooled: true, EIFSHA256: validSHA,
			FirecrackerPID: shortProc.pid, VsockUDS: filepath.Join(sbDir, "v.sock"),
		}); err != nil {
			t.Fatal(err)
		}
		rc, got = runStopCLIJSON(t, rt, "stop", exitedHandle)
		if rc != 0 || got["ok"] != true || got["handle"] != exitedHandle {
			t.Fatalf("expected stop success for already exited pid, got rc=%d %v", rc, got)
		}
		if _, err := os.Stat(sbDir); !os.IsNotExist(err) {
			t.Fatalf("expected sbDir removed after stopping exited sandbox, got %v", err)
		}
	})

	t.Run("operator_cleanup_refuses_live_sandbox_process_then_cleans_corrupt_dir", func(t *testing.T) {
		runDir := t.TempDir()
		handle := "rzm-0123456789ab-opclean"
		sbDir := filepath.Join(runDir, handle)
		if err := os.MkdirAll(sbDir, 0o700); err != nil {
			t.Fatal(err)
		}
		cfgPath := filepath.Join(sbDir, "sandbox.json")
		if err := os.WriteFile(cfgPath, []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
		statePath := filepath.Join(sbDir, "state.json")
		if err := os.WriteFile(statePath, []byte(`corrupt-json`), 0o600); err != nil {
			t.Fatal(err)
		}
		liveFC := filepath.Join(runDir, "live-fc")
		if err := os.WriteFile(liveFC, []byte("#!/bin/sh\ntrap 'exit 0' TERM INT\nwhile true; do sleep 1; done\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		proc, err := spawnDetached(liveFC, "--no-api", "--config-file", cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = syscall.Kill(proc.pid, syscall.SIGKILL)
			<-proc.done
		})

		rt := &Runtime{RunDir: runDir}
		// Cleanup must refuse while a process referencing sbDir is still alive.
		rc, got := runStopCLIJSON(t, rt, "cleanup", handle)
		if rc != 1 || got["ok"] != false || got["error"] != StopStageProcessStillRunning {
			t.Fatalf("expected cleanup refusal while sandbox process alive, got rc=%d %v", rc, got)
		}
		if _, err := os.Stat(statePath); err != nil {
			t.Fatalf("evidence must remain while process alive: %v", err)
		}

		// Operator stops the process, then reruns cleanup.
		_ = syscall.Kill(proc.pid, syscall.SIGTERM)
		<-proc.done

		rc, got = runStopCLIJSON(t, rt, "cleanup", handle)
		if rc != 0 || got["ok"] != true || got["handle"] != handle {
			t.Fatalf("expected cleanup success after process exited, got rc=%d %v", rc, got)
		}
		if _, err := os.Stat(sbDir); !os.IsNotExist(err) {
			t.Fatalf("expected sbDir removed by operator cleanup, got %v", err)
		}
		// Idempotent second cleanup.
		rc, got = runStopCLIJSON(t, rt, "cleanup", handle)
		if rc != 0 || got["ok"] != true || got["handle"] != handle {
			t.Fatalf("expected idempotent cleanup success, got rc=%d %v", rc, got)
		}
	})
}
