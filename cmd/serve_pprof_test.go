package cmd

import (
	"bytes"
	"net"
	"net/http"
	"strings"
	"testing"
)

func TestStartPprofFromEnvRejectsNonLoopback(t *testing.T) {
	t.Setenv(rzmPprofAddrEnv, "0.0.0.0:0")
	var stderr bytes.Buffer
	startPprofFromEnv(&stderr)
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
	startPprofFromEnv(&stderr)
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %q", stderr.String())
	}
	resp, err := http.Get("http://" + addr + "/debug/pprof/heap?debug=1")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("heap profile status %d", resp.StatusCode)
	}
}
