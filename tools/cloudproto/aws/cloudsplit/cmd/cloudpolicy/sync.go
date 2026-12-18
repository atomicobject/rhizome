package main

import (
	"bytes"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/store"
)

func isStateMutatingRequest(r *http.Request) bool {
	p := r.URL.Path
	if strings.HasPrefix(p, "/auth/") {
		return true
	}
	if r.Method != http.MethodPost {
		return false
	}
	return p == "/api/vaults" || strings.HasSuffix(p, "/consent") || strings.HasSuffix(p, "/remove")
}

// isExternalRPCRoute identifies routes that call external services (router/VM/broker)
// and therefore MUST NOT hold rwMu.RLock across their entire HTTP handler so
// revocations (logout, remove, consent withdrawal) can execute immediately while
// an external RPC is in flight (S42).
func isExternalRPCRoute(r *http.Request) bool {
	p := r.URL.Path
	return p == "/healthz" ||
		strings.HasSuffix(p, "/chat") ||
		strings.HasSuffix(p, "/status") ||
		strings.HasSuffix(p, "/permit") ||
		strings.HasSuffix(p, "/deliver")
}

type bufferedResponse struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func newBufferedResponse() *bufferedResponse {
	return &bufferedResponse{header: make(http.Header)}
}

func (b *bufferedResponse) Header() http.Header         { return b.header }
func (b *bufferedResponse) WriteHeader(code int)        { b.code = code }
func (b *bufferedResponse) Write(p []byte) (int, error) { return b.body.Write(p) }

// stateSyncGuard coordinates local-state reads, state mutations + DynamoDB commits,
// and fail-closed task quarantine without blocking concurrent revocations during
// external VM/broker RPCs (S9/S42/S43).
type stateSyncGuard struct {
	rwMu        sync.RWMutex
	quarantined atomic.Bool
	stateSync   *store.PolicyStateStore
	stateDir    string
	onFatal     func(error)
}

func newStateSyncGuard(stateSync *store.PolicyStateStore, stateDir string, onFatal func(error)) *stateSyncGuard {
	return &stateSyncGuard{stateSync: stateSync, stateDir: stateDir, onFatal: onFatal}
}

func (g *stateSyncGuard) IsQuarantined() bool {
	return g.quarantined.Load()
}

// BeforeGate briefly acquires rwMu.RLock (panic-safely) to wait for any in-flight
// local mutation commit and reject if the task was quarantined.
func (g *stateSyncGuard) BeforeGate() error {
	g.rwMu.RLock()
	defer g.rwMu.RUnlock()
	if g.quarantined.Load() {
		return errors.New("policy task quarantined after persistence failure")
	}
	return nil
}

func (g *stateSyncGuard) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if g.quarantined.Load() {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
		if isStateMutatingRequest(r) {
			g.rwMu.Lock()
			defer g.rwMu.Unlock()
			if g.quarantined.Load() {
				http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
				return
			}
			rec := newBufferedResponse()
			next.ServeHTTP(rec, r)
			code := rec.code
			if code == 0 {
				code = http.StatusOK
			}
			if code < 500 {
				if err := g.stateSync.Sync(r.Context(), g.stateDir); err != nil {
					g.quarantined.Store(true)
					if g.onFatal != nil {
						g.onFatal(err)
					}
					http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
					return
				}
			}
			for k, vals := range rec.header {
				for _, v := range vals {
					w.Header().Add(k, v)
				}
			}
			w.WriteHeader(code)
			_, _ = w.Write(rec.body.Bytes())
			return
		}
		if isExternalRPCRoute(r) {
			// Do not hold rwMu across external RPCs so revocations never block (S42).
			// Brief pre-check ensures we don't observe uncommitted local mutations.
			if r.URL.Path != "/healthz" {
				if err := g.BeforeGate(); err != nil {
					http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
					return
				}
			}
			next.ServeHTTP(w, r)
			return
		}
		// Pure local-read route: defer RUnlock immediately so handler panics
		// can never leak the read lock (S43).
		g.rwMu.RLock()
		defer g.rwMu.RUnlock()
		if g.quarantined.Load() {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func newSyncingHandler(next http.Handler, stateSync *store.PolicyStateStore, stateDir string, onFatal func(error)) http.Handler {
	return newStateSyncGuard(stateSync, stateDir, onFatal).Wrap(next)
}
