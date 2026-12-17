package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseConfig(t *testing.T) {
	valid := []byte(`{"vault":"vault-1","issuer_hex":"0123456789abcdef","vsock_port":5000,"health_port":5001,"tmpfs_mib":128,"max_line_bytes":65536,"modules":["nsm.ko"]}`)
	cfg, err := ParseConfig(valid)
	if err != nil {
		t.Fatalf("expected valid config, got %v", err)
	}
	if cfg.Vault != "vault-1" || cfg.VsockPort != 5000 || cfg.HealthPort != 5001 {
		t.Fatalf("unexpected parsed config: %+v", cfg)
	}

	cases := []struct {
		name string
		raw  string
	}{
		{"empty_vault", `{"vault":"","issuer_hex":"abcd","vsock_port":5000,"health_port":5001,"tmpfs_mib":128,"max_line_bytes":1024}`},
		{"path_vault", `{"vault":"../a","issuer_hex":"abcd","vsock_port":5000,"health_port":5001,"tmpfs_mib":128,"max_line_bytes":1024}`},
		{"uppercase_issuer", `{"vault":"v1","issuer_hex":"ABCD","vsock_port":5000,"health_port":5001,"tmpfs_mib":128,"max_line_bytes":1024}`},
		{"odd_issuer", `{"vault":"v1","issuer_hex":"abc","vsock_port":5000,"health_port":5001,"tmpfs_mib":128,"max_line_bytes":1024}`},
		{"same_ports", `{"vault":"v1","issuer_hex":"abcd","vsock_port":5000,"health_port":5000,"tmpfs_mib":128,"max_line_bytes":1024}`},
		{"zero_tmpfs", `{"vault":"v1","issuer_hex":"abcd","vsock_port":5000,"health_port":5001,"tmpfs_mib":0,"max_line_bytes":1024}`},
		{"zero_bound", `{"vault":"v1","issuer_hex":"abcd","vsock_port":5000,"health_port":5001,"tmpfs_mib":128,"max_line_bytes":0}`},
	}
	for _, tc := range cases {
		if _, err := ParseConfig([]byte(tc.raw)); err == nil {
			t.Fatalf("case %s: expected error, got nil", tc.name)
		}
	}
}

func TestVerifyNoSwap(t *testing.T) {
	empty := []byte("Filename\t\t\t\tType\t\tSize\t\tUsed\t\tPriority\n")
	if err := VerifyNoSwap(empty); err != nil {
		t.Fatalf("expected empty swap to pass, got %v", err)
	}
	active := []byte("Filename\tType\tSize\tUsed\tPriority\n/swapfile\tfile\t1048576\t0\t-2\n")
	if err := VerifyNoSwap(active); err == nil {
		t.Fatal("expected active swap to be rejected")
	}
}

func TestBoundedLineCopy(t *testing.T) {
	var dst bytes.Buffer
	in := "{\"a\":1}\n{\"b\":2}\n"
	if err := BoundedLineCopy(&dst, strings.NewReader(in), 8); err != nil {
		t.Fatalf("expected exact-length lines to pass, got %v", err)
	}
	if dst.String() != in {
		t.Fatalf("got %q want %q", dst.String(), in)
	}

	dst.Reset()
	tooLong := "{\"payload\":\"0123456789\"}\n"
	err := BoundedLineCopy(&dst, strings.NewReader(tooLong), 16)
	if !errors.Is(err, ErrLineTooLong) {
		t.Fatalf("expected ErrLineTooLong, got %v", err)
	}
}

func TestHelperProcess(t *testing.T) {
	if os.Getenv("RHIZOME_GUESTINIT_HELPER") != "1" {
		return
	}
	args := os.Args
	idx := -1
	for i, a := range args {
		if a == "--" {
			idx = i
			break
		}
	}
	if idx < 0 {
		os.Exit(2)
	}
	passed := args[idx+1:]
	if len(passed) != 4 || passed[0] != "--vault" || passed[2] != "--issuer" {
		os.Exit(3)
	}
	if os.Getenv("TMPDIR") != "/tmp" || os.Getenv("SQLITE_TMPDIR") != "/tmp" ||
		os.Getenv("SSL_CERT_FILE") != "/etc/ssl/certs/ca-certificates.crt" {
		os.Exit(4)
	}
	fmt.Printf("{\"ready\":true,\"vault\":%q,\"issuer\":%q}\n", passed[1], passed[3])
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		fmt.Printf("{\"echo\":%q}\n", scanner.Text())
	}
	os.Exit(0)
}

func TestGuestSessionBridgeAndReconnect(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping subprocess test in short mode")
	}
	cfg := GuestConfig{
		Vault:        "vault-alpha",
		IssuerHex:    "0123456789abcdef0123456789abcdef",
		VsockPort:    5000,
		HealthPort:   5001,
		TmpfsMiB:     128,
		MaxLineBytes: 256,
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	wrapper := t.TempDir() + "/fake-cloudguest.sh"
	script := fmt.Sprintf("#!/bin/sh\nexec %q -test.run=^TestHelperProcess$ -- \"$@\"\n", exe)
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	sess, err := StartGuestSession(wrapper, cfg, []string{"RHIZOME_GUESTINIT_HELPER=1"})
	if err != nil {
		t.Fatalf("StartGuestSession failed: %v", err)
	}
	defer func() { _ = sess.Close() }()

	if !sess.Alive() {
		t.Fatal("expected child session alive")
	}

	c1, s1 := net.Pipe()
	ctx1, cancel1 := context.WithCancel(context.Background())
	done1 := make(chan error, 1)
	go func() { done1 <- sess.ServeStream(ctx1, s1) }()

	r1 := bufio.NewReader(c1)
	readyLine, err := r1.ReadString('\n')
	if err != nil {
		t.Fatalf("read ready line: %v", err)
	}
	if !strings.Contains(readyLine, `"vault":"vault-alpha"`) || !strings.Contains(readyLine, cfg.IssuerHex) {
		t.Fatalf("unexpected ready line: %s", readyLine)
	}

	if _, err := io.WriteString(c1, "{\"req\":1}\n"); err != nil {
		t.Fatal(err)
	}
	echo1, err := r1.ReadString('\n')
	if err != nil {
		t.Fatalf("read echo1: %v", err)
	}
	if !strings.Contains(echo1, `req`) {
		t.Fatalf("unexpected echo1: %s", echo1)
	}

	cancel1()
	_ = c1.Close()
	select {
	case <-done1:
	case <-time.After(2 * time.Second):
		t.Fatal("first stream did not exit")
	}

	c2, s2 := net.Pipe()
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	done2 := make(chan error, 1)
	go func() { done2 <- sess.ServeStream(ctx2, s2) }()

	if _, err := io.WriteString(c2, "{\"req\":2}\n"); err != nil {
		t.Fatal(err)
	}
	r2 := bufio.NewReader(c2)
	echo2, err := r2.ReadString('\n')
	if err != nil {
		t.Fatalf("read echo2: %v", err)
	}
	if !strings.Contains(echo2, `2`) {
		t.Fatalf("unexpected echo2: %s", echo2)
	}

	_, _ = io.WriteString(c2, strings.Repeat("x", 300)+"\n")
	select {
	case err := <-done2:
		if !errors.Is(err, ErrLineTooLong) {
			t.Fatalf("expected ErrLineTooLong on oversized line, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("oversized line did not close stream")
	}
	_ = c2.Close()
}

type netListenerAdapter struct {
	ln net.Listener
}

func (a netListenerAdapter) Accept() (io.ReadWriteCloser, error) {
	return a.ln.Accept()
}

func (a netListenerAdapter) Close() error {
	return a.ln.Close()
}

func encodeFramed(payload []byte) []byte {
	out := make([]byte, 4+len(payload))
	binary.BigEndian.PutUint32(out[:4], uint32(len(payload)))
	copy(out[4:], payload)
	return out
}

func readFramed(r io.Reader) ([]byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func TestParseConfigPooled(t *testing.T) {
	issuer := strings.Repeat("a", 64)
	valid := fmt.Sprintf(`{"pooled":true,"issuer_hex":%q,"vsock_port":5000,"health_port":5001,"tmpfs_mib":128,"modules":["nsm.ko"]}`, issuer)
	cfg, err := ParseConfig([]byte(valid))
	if err != nil {
		t.Fatalf("expected valid pooled config, got %v", err)
	}
	if !cfg.Pooled || cfg.Vault != "" || cfg.MaxInFrameBytes != DefaultPooledMaxInFrameBytes || cfg.MaxOutFrameBytes != DefaultPooledMaxOutFrameBytes {
		t.Fatalf("unexpected pooled defaults: %+v", cfg)
	}

	custom := fmt.Sprintf(`{"pooled":true,"issuer_hex":%q,"vsock_port":5000,"health_port":5001,"tmpfs_mib":128,"max_in_frame_bytes":65536,"max_out_frame_bytes":4096}`, issuer)
	cfg2, err := ParseConfig([]byte(custom))
	if err != nil || cfg2.MaxInFrameBytes != 65536 || cfg2.MaxOutFrameBytes != 4096 {
		t.Fatalf("unexpected custom pooled config: %+v err=%v", cfg2, err)
	}

	bad := []struct {
		name string
		raw  string
	}{
		{"vault_set_in_pooled", fmt.Sprintf(`{"pooled":true,"vault":"v1","issuer_hex":%q,"vsock_port":5000,"health_port":5001,"tmpfs_mib":128}`, issuer)},
		{"short_issuer", `{"pooled":true,"issuer_hex":"abcd","vsock_port":5000,"health_port":5001,"tmpfs_mib":128}`},
		{"uppercase_issuer", fmt.Sprintf(`{"pooled":true,"issuer_hex":%q,"vsock_port":5000,"health_port":5001,"tmpfs_mib":128}`, strings.Repeat("A", 64))},
		{"max_line_in_pooled", fmt.Sprintf(`{"pooled":true,"issuer_hex":%q,"vsock_port":5000,"health_port":5001,"tmpfs_mib":128,"max_line_bytes":1024}`, issuer)},
		{"in_frame_too_large", fmt.Sprintf(`{"pooled":true,"issuer_hex":%q,"vsock_port":5000,"health_port":5001,"tmpfs_mib":128,"max_in_frame_bytes":%d}`, issuer, DefaultPooledMaxInFrameBytes+1)},
		{"out_frame_too_large", fmt.Sprintf(`{"pooled":true,"issuer_hex":%q,"vsock_port":5000,"health_port":5001,"tmpfs_mib":128,"max_out_frame_bytes":%d}`, issuer, DefaultPooledMaxOutFrameBytes+1)},
		{"unknown_field", fmt.Sprintf(`{"pooled":true,"issuer_hex":%q,"vsock_port":5000,"health_port":5001,"tmpfs_mib":128,"extra":1}`, issuer)},
		{"v1_with_frame_bounds", fmt.Sprintf(`{"vault":"v1","issuer_hex":%q,"vsock_port":5000,"health_port":5001,"tmpfs_mib":128,"max_line_bytes":1024,"max_in_frame_bytes":1024}`, issuer)},
	}
	for _, tc := range bad {
		if _, err := ParseConfig([]byte(tc.raw)); err == nil {
			t.Fatalf("case %s: expected error, got nil", tc.name)
		}
	}
}

func TestBoundedFrameCopy(t *testing.T) {
	var dst bytes.Buffer
	in := append(encodeFramed([]byte(`{"a":1}`)), encodeFramed([]byte("raw-bytes-1234"))...)
	if err := BoundedFrameCopy(&dst, bytes.NewReader(in), 32); err != nil {
		t.Fatalf("expected valid framed copy, got %v", err)
	}
	if !bytes.Equal(dst.Bytes(), in) {
		t.Fatalf("copied frames mismatch")
	}

	if err := BoundedFrameCopy(&dst, bytes.NewReader([]byte{0, 0, 0, 0}), 32); !errors.Is(err, ErrMalformedFrame) {
		t.Fatalf("expected ErrMalformedFrame for zero length, got %v", err)
	}
	if err := BoundedFrameCopy(&dst, bytes.NewReader(encodeFramed(bytes.Repeat([]byte("a"), 33))), 32); !errors.Is(err, ErrFrameTooLong) {
		t.Fatalf("expected ErrFrameTooLong, got %v", err)
	}
	if err := BoundedFrameCopy(&dst, bytes.NewReader([]byte{0, 0, 1}), 32); !errors.Is(err, ErrMalformedFrame) {
		t.Fatalf("expected ErrMalformedFrame for truncated header, got %v", err)
	}
	if err := BoundedFrameCopy(&dst, bytes.NewReader([]byte{0, 0, 0, 5, 'a', 'b'}), 32); !errors.Is(err, ErrMalformedFrame) {
		t.Fatalf("expected ErrMalformedFrame for truncated payload, got %v", err)
	}
}

func TestPooledHelperProcess(t *testing.T) {
	if os.Getenv("RHIZOME_POOLED_GUESTINIT_HELPER") != "1" {
		return
	}
	args := os.Args
	idx := -1
	for i, a := range args {
		if a == "--" {
			idx = i
			break
		}
	}
	if idx < 0 {
		os.Exit(2)
	}
	passed := args[idx+1:]
	if len(passed) != 3 || passed[0] != "--pooled" || passed[1] != "--issuer" || len(passed[2]) != 64 {
		os.Exit(3)
	}
	if os.Getenv("TMPDIR") != "/tmp" || os.Getenv("SQLITE_TMPDIR") != "/tmp" ||
		os.Getenv("SSL_CERT_FILE") != "/etc/ssl/certs/ca-certificates.crt" {
		os.Exit(4)
	}
	_, _ = os.Stdout.Write(encodeFramed([]byte(fmt.Sprintf(`{"pooled":true,"issuer":%q}`, passed[2]))))
	for {
		frame, err := readFramed(os.Stdin)
		if err != nil {
			if errors.Is(err, io.EOF) {
				os.Exit(0)
			}
			os.Exit(5)
		}
		if string(frame) == "TRIGGER_OVERSIZED_REPLY" {
			_, _ = os.Stdout.Write(encodeFramed(bytes.Repeat([]byte("R"), 512)))
			continue
		}
		reply := append([]byte("ok:"), frame...)
		if _, err := os.Stdout.Write(encodeFramed(reply)); err != nil {
			os.Exit(6)
		}
	}
}

func buildPooledHelperWrapper(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(t.TempDir(), "fake-pooled-cloudguest.sh")
	script := fmt.Sprintf("#!/bin/sh\nexec %q -test.run=^TestPooledHelperProcess$ -- \"$@\"\n", exe)
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return wrapper
}

func listenTempUnix(t *testing.T) (string, net.Listener) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "rzm-ginit-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "data.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return sock, ln
}

func TestGuestSessionPooledSingleConnectionAndFailClosed(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping subprocess test in short mode")
	}
	issuer := strings.Repeat("b", 64)
	wrapper := buildPooledHelperWrapper(t)

	// 1. Happy path: single connection, multiple frames, clean disconnect retires guest (no reconnect).
	t.Run("single_connection_retires_on_disconnect", func(t *testing.T) {
		sock, ln := listenTempUnix(t)
		cfg := GuestConfig{
			Pooled:           true,
			IssuerHex:        issuer,
			VsockPort:        5000,
			HealthPort:       5001,
			TmpfsMiB:         128,
			MaxInFrameBytes:  4096,
			MaxOutFrameBytes: 256,
		}
		sess, err := StartGuestSession(wrapper, cfg, []string{"RHIZOME_POOLED_GUESTINIT_HELPER=1"})
		if err != nil {
			t.Fatalf("StartGuestSession pooled failed: %v", err)
		}
		if sess.Claimed() {
			t.Fatal("pooled session should not be claimed before first connection")
		}

		doneCh := make(chan error, 1)
		go func() {
			doneCh <- sess.ServePooled(context.Background(), netListenerAdapter{ln: ln})
		}()

		conn, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatalf("dial pooled data socket: %v", err)
		}
		readyFrame, err := readFramed(conn)
		if err != nil {
			t.Fatalf("read pooled ready frame: %v", err)
		}
		if !strings.Contains(string(readyFrame), `"pooled":true`) || !strings.Contains(string(readyFrame), issuer) {
			t.Fatalf("unexpected ready frame: %s", string(readyFrame))
		}
		if !sess.Claimed() {
			t.Fatal("expected Claimed()==true after first connection")
		}

		for i := 0; i < 4; i++ {
			payload := fmt.Sprintf(`{"seq":%d}`, i)
			if _, err := conn.Write(encodeFramed([]byte(payload))); err != nil {
				t.Fatalf("write frame %d: %v", i, err)
			}
			reply, err := readFramed(conn)
			if err != nil {
				t.Fatalf("read reply %d: %v", i, err)
			}
			if string(reply) != "ok:"+payload {
				t.Fatalf("unexpected reply %d: %q", i, string(reply))
			}
		}

		_ = conn.Close()
		select {
		case err := <-doneCh:
			if err != nil {
				t.Fatalf("ServePooled returned error on clean disconnect: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("ServePooled did not exit after disconnect")
		}
		if sess.Alive() {
			t.Fatal("expected pooled guest to be stopped after disconnect")
		}
		if c2, err := net.Dial("unix", sock); err == nil {
			_ = c2.Close()
			t.Fatal("expected reconnect after disconnect to fail")
		}
	})

	// 2. Second concurrent connection immediately kills active session and fails closed.
	t.Run("second_connection_fails_closed", func(t *testing.T) {
		sock, ln := listenTempUnix(t)
		cfg := GuestConfig{
			Pooled:           true,
			IssuerHex:        issuer,
			VsockPort:        5000,
			HealthPort:       5001,
			TmpfsMiB:         128,
			MaxInFrameBytes:  4096,
			MaxOutFrameBytes: 256,
		}
		sess, err := StartGuestSession(wrapper, cfg, []string{"RHIZOME_POOLED_GUESTINIT_HELPER=1"})
		if err != nil {
			t.Fatalf("StartGuestSession pooled failed: %v", err)
		}

		doneCh := make(chan error, 1)
		go func() {
			doneCh <- sess.ServePooled(context.Background(), netListenerAdapter{ln: ln})
		}()

		conn1, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatalf("dial conn1: %v", err)
		}
		defer conn1.Close()
		if _, err := readFramed(conn1); err != nil {
			t.Fatalf("read ready on conn1: %v", err)
		}

		conn2, err := net.Dial("unix", sock)
		if err == nil {
			defer conn2.Close()
		}

		select {
		case err := <-doneCh:
			if !errors.Is(err, ErrSecondConnection) {
				t.Fatalf("expected ErrSecondConnection, got %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("ServePooled did not fail closed on second connection")
		}
		if sess.Alive() {
			t.Fatal("expected guest process killed on second connection")
		}
	})

	// 3. Oversized inbound frame fails closed and kills guest.
	t.Run("oversized_inbound_frame_fails_closed", func(t *testing.T) {
		sock, ln := listenTempUnix(t)
		cfg := GuestConfig{
			Pooled:           true,
			IssuerHex:        issuer,
			VsockPort:        5000,
			HealthPort:       5001,
			TmpfsMiB:         128,
			MaxInFrameBytes:  128,
			MaxOutFrameBytes: 256,
		}
		sess, err := StartGuestSession(wrapper, cfg, []string{"RHIZOME_POOLED_GUESTINIT_HELPER=1"})
		if err != nil {
			t.Fatalf("StartGuestSession: %v", err)
		}
		doneCh := make(chan error, 1)
		go func() {
			doneCh <- sess.ServePooled(context.Background(), netListenerAdapter{ln: ln})
		}()

		conn, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		if _, err := readFramed(conn); err != nil {
			t.Fatalf("read ready: %v", err)
		}
		_, _ = conn.Write(encodeFramed(bytes.Repeat([]byte("X"), 200)))
		select {
		case err := <-doneCh:
			if !errors.Is(err, ErrFrameTooLong) {
				t.Fatalf("expected ErrFrameTooLong, got %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("ServePooled did not fail closed on oversized inbound frame")
		}
		if sess.Alive() {
			t.Fatal("expected guest killed on oversized inbound frame")
		}
	})

	// 4. Oversized outbound frame from guest fails closed and kills guest.
	t.Run("oversized_outbound_frame_fails_closed", func(t *testing.T) {
		sock, ln := listenTempUnix(t)
		cfg := GuestConfig{
			Pooled:           true,
			IssuerHex:        issuer,
			VsockPort:        5000,
			HealthPort:       5001,
			TmpfsMiB:         128,
			MaxInFrameBytes:  1024,
			MaxOutFrameBytes: 256,
		}
		sess, err := StartGuestSession(wrapper, cfg, []string{"RHIZOME_POOLED_GUESTINIT_HELPER=1"})
		if err != nil {
			t.Fatalf("StartGuestSession: %v", err)
		}
		doneCh := make(chan error, 1)
		go func() {
			doneCh <- sess.ServePooled(context.Background(), netListenerAdapter{ln: ln})
		}()

		conn, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		if _, err := readFramed(conn); err != nil {
			t.Fatalf("read ready: %v", err)
		}
		_, _ = conn.Write(encodeFramed([]byte("TRIGGER_OVERSIZED_REPLY")))
		select {
		case err := <-doneCh:
			if !errors.Is(err, ErrFrameTooLong) {
				t.Fatalf("expected ErrFrameTooLong on oversized reply, got %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("ServePooled did not fail closed on oversized outbound frame")
		}
		if sess.Alive() {
			t.Fatal("expected guest killed on oversized outbound frame")
		}
	})
}

func TestGuestInitStaticLinuxArm64Build(t *testing.T) {
	binPath := filepath.Join(t.TempDir(), "guestinit-linux-arm64")
	cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w -buildid=", "-o", binPath, ".")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH=arm64", "GOPROXY=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("linux/arm64 static build failed: %v\n%s", err, out)
	}
	hdr, err := os.ReadFile(binPath)
	if err != nil || len(hdr) < 20 {
		t.Fatalf("read built binary: %v", err)
	}
	if string(hdr[0:4]) != "\x7fELF" || hdr[4] != 2 || binary.LittleEndian.Uint16(hdr[18:20]) != 183 {
		t.Fatal("built guestinit binary is not 64-bit little-endian ARM64 ELF")
	}
}
