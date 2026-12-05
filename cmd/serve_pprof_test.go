package cmd

import (
	"bytes"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestStartPprofFromEnvRejectsNonLoopback(t *testing.T) {
	t.Setenv(rzmPprofAddrEnv, "0.0.0.0:0")
	var stderr bytes.Buffer
	t.Cleanup(startPprofFromEnv(&stderr))
	if !strings.Contains(stderr.String(), "must be a loopback") {
		t.Fatalf("expected loopback rejection, got %q", stderr.String())
	}
}

func TestStartPprofFromEnvServesHeapOnLoopback(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	t.Setenv(rzmPprofAddrEnv, addr)
	var stderr bytes.Buffer
	stop := startPprofFromEnv(&stderr)
	t.Cleanup(stop)
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %q", stderr.String())
	}
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Get("http://" + addr + "/debug/pprof/heap?debug=1")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("heap profile status %d", resp.StatusCode)
	}
	stop()
	stop() // idempotent
	if conn, dialErr := net.DialTimeout("tcp", addr, 100*time.Millisecond); dialErr == nil {
		_ = conn.Close()
		t.Fatalf("expected pprof listener at %s to be closed after stop", addr)
	}
}
