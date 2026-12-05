package cmd

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"strings"
	"sync"
)

// rzmPprofAddrEnv opts a serve process into Go's pprof handlers for local
// memory and CPU investigation. Only loopback addresses are accepted.
const rzmPprofAddrEnv = "RHIZOME_PPROF_ADDR"

func startPprofFromEnv(stderr io.Writer) func() {
	addr := strings.TrimSpace(os.Getenv(rzmPprofAddrEnv))
	if addr == "" {
		return func() {}
	}
	host, _, err := net.SplitHostPort(addr)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		fmt.Fprintf(stderr, "%s must be a loopback host:port, ignoring %q\n", rzmPprofAddrEnv, addr)
		return func() {}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintf(stderr, "pprof listen %s: %v\n", addr, err)
		return func() {}
	}
	srv := &http.Server{Handler: mux}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(ln)
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = srv.Close()
			<-done
		})
	}
}
