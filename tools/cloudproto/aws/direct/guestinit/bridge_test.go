package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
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
