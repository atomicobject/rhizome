package hostweb

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	hostedui "github.com/atomicobject/rhizome/tools/cloudproto/aws/hosted_ui"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type Config struct {
	PollInterval      time.Duration
	HeartbeatInterval time.Duration
	MaxSubscribers    int
}

type staticAsset struct {
	body        []byte
	contentType string
}

var staticAssetSpecs = map[string]struct {
	filename    string
	contentType string
}{
	"/":                  {filename: "index.html", contentType: "text/html; charset=utf-8"},
	"/assets/styles.css": {filename: "styles.css", contentType: "text/css; charset=utf-8"},
	"/assets/app.js":     {filename: "app.js", contentType: "application/javascript; charset=utf-8"},
}

type session struct {
	subject string
	revoked chan struct{}
}

type sessionStore struct {
	mu       sync.RWMutex
	sessions map[string]*session
}

func newSessionStore(initial map[string]string) *sessionStore {
	copied := make(map[string]*session, len(initial))
	for tok, subj := range initial {
		if tok == "" || subj == "" {
			continue
		}
		copied[tok] = &session{subject: subj, revoked: make(chan struct{})}
	}
	return &sessionStore{sessions: copied}
}

func (st *sessionStore) resolve(token string) *session {
	if token == "" || len(token) > MaxTokenBytes {
		return nil
	}
	tokenBytes := []byte(token)
	st.mu.RLock()
	defer st.mu.RUnlock()

	var matched *session
	// Constant-time scan across all configured sessions without short-circuiting.
	for candTok, candidate := range st.sessions {
		if subtle.ConstantTimeCompare(tokenBytes, []byte(candTok)) == 1 {
			matched = candidate
		}
	}
	return matched
}

func (st *sessionStore) revoke(token string) {
	st.mu.Lock()
	if sess := st.sessions[token]; sess != nil {
		close(sess.revoked)
		delete(st.sessions, token)
	}
	st.mu.Unlock()
}

type responseTracker struct {
	http.ResponseWriter
	wroteHeader bool
}

func (rt *responseTracker) WriteHeader(code int) {
	rt.wroteHeader = true
	rt.ResponseWriter.WriteHeader(code)
}

func (rt *responseTracker) Write(b []byte) (int, error) {
	rt.wroteHeader = true
	return rt.ResponseWriter.Write(b)
}

func (rt *responseTracker) Unwrap() http.ResponseWriter {
	return rt.ResponseWriter
}

// Each authenticated response stays bound to the session that admitted it,
// even if the same cookie is later issued again. Check at each I/O boundary.
// An already admitted write cannot be retracted, and revocation must never
// wait for a blocked client or backend.
type sessionWriter struct {
	*responseTracker
	server  *Server
	session *session
}

func (w *sessionWriter) allowed() bool {
	select {
	case <-w.session.revoked:
		if !w.wroteHeader {
			w.Header().Del("X-Accel-Buffering")
			w.server.writeError(w.responseTracker, invalidSession())
		}
		return false
	default:
		return true
	}
}

func (w *sessionWriter) WriteHeader(code int) {
	if w.allowed() {
		w.responseTracker.WriteHeader(code)
	}
}

func (w *sessionWriter) Write(body []byte) (int, error) {
	if !w.allowed() {
		return 0, context.Canceled
	}
	return w.responseTracker.Write(body)
}

func (w *sessionWriter) FlushError() error {
	if !w.allowed() {
		return context.Canceled
	}
	return http.NewResponseController(w.responseTracker).Flush()
}

type Server struct {
	URL string

	backend           hosted.Backend
	sessions          *sessionStore
	webhook           http.Handler
	assets            map[string]staticAsset
	expectedHost      string
	expectedOrigin    string
	pollInterval      time.Duration
	heartbeatInterval time.Duration
	subscribers       chan struct{}

	httpServer *http.Server
	baseCtx    context.Context
	cancel     context.CancelFunc
	serveDone  chan struct{}
	closeOnce  sync.Once
	closeErr   error
}

func Serve(backend hosted.Backend, sessions map[string]string, webhook http.Handler) (*Server, error) {
	return ServeWithConfig(backend, sessions, webhook, Config{})
}

func ServeWithConfig(backend hosted.Backend, sessions map[string]string, webhook http.Handler, cfg Config) (*Server, error) {
	if backend == nil {
		return nil, errors.New("backend must not be nil")
	}
	pollInterval := cfg.PollInterval
	if pollInterval == 0 {
		pollInterval = DefaultPollInterval
	}
	if pollInterval < MinPollInterval || pollInterval > MaxPollInterval {
		return nil, fmt.Errorf("poll interval must be between %s and %s", MinPollInterval, MaxPollInterval)
	}
	heartbeatInterval := cfg.HeartbeatInterval
	if heartbeatInterval == 0 {
		heartbeatInterval = DefaultHeartbeatInterval
	}
	if heartbeatInterval <= 0 {
		return nil, errors.New("heartbeat interval must be positive")
	}
	maxSubscribers := cfg.MaxSubscribers
	if maxSubscribers == 0 {
		maxSubscribers = DefaultMaxSubscribers
	}
	if maxSubscribers < 1 {
		return nil, errors.New("max subscribers must be >= 1")
	}

	assets, err := loadStaticAssets(hostedui.Assets)
	if err != nil {
		return nil, err
	}

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	host := fmt.Sprintf("127.0.0.1:%d", port)
	origin := "http://" + host

	baseCtx, cancel := context.WithCancel(context.Background())
	srv := &Server{
		URL:               origin,
		backend:           backend,
		sessions:          newSessionStore(sessions),
		webhook:           webhook,
		assets:            assets,
		expectedHost:      host,
		expectedOrigin:    origin,
		pollInterval:      pollInterval,
		heartbeatInterval: heartbeatInterval,
		subscribers:       make(chan struct{}, maxSubscribers),
		baseCtx:           baseCtx,
		cancel:            cancel,
		serveDone:         make(chan struct{}),
	}

	srv.httpServer = &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          log.New(io.Discard, "", 0),
		BaseContext: func(net.Listener) context.Context {
			return baseCtx
		},
	}
	srv.httpServer.SetKeepAlivesEnabled(false)

	go func() {
		defer close(srv.serveDone)
		_ = srv.httpServer.Serve(ln)
	}()
	return srv, nil
}

func (s *Server) RevokeSession(token string) {
	s.sessions.revoke(token)
}

func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		s.cancel()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		err := s.httpServer.Shutdown(ctx)
		if err != nil {
			_ = s.httpServer.Close()
		}
		<-s.serveDone
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.closeErr = err
		}
	})
	return s.closeErr
}

func loadStaticAssets(src fs.FS) (map[string]staticAsset, error) {
	loaded := make(map[string]staticAsset, len(staticAssetSpecs))
	for route, spec := range staticAssetSpecs {
		data, err := fs.ReadFile(src, spec.filename)
		if err != nil {
			return nil, fmt.Errorf("missing hosted_ui asset %q: %w", spec.filename, err)
		}
		loaded[route] = staticAsset{body: data, contentType: spec.contentType}
	}
	return loaded, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rw := &responseTracker{ResponseWriter: w}
	defer func() {
		if recover() != nil && !rw.wroteHeader {
			s.writeError(rw, reject(http.StatusInternalServerError, "internal_error", "INTERNAL_ERROR", "Internal server error."))
		}
	}()

	if reqErr := s.checkPeerAndHost(r); reqErr != nil {
		s.writeError(rw, reqErr)
		return
	}

	path, reqErr := extractRawPath(r)
	if reqErr != nil {
		s.writeError(rw, reqErr)
		return
	}

	if path == "/webhook" {
		if s.webhook == nil {
			s.writeError(rw, reject(http.StatusNotFound, "not_found", "NOT_FOUND", "Route not found."))
			return
		}
		if r.Method != http.MethodPost {
			s.writeMethodNotAllowed(rw, []string{http.MethodPost})
			return
		}
		if reqErr := s.checkOrigin(r, false, true, true); reqErr != nil {
			s.writeError(rw, reqErr)
			return
		}
		s.handleWebhook(rw, r)
		return
	}

	if reqErr := checkForgedHeaders(r.Header); reqErr != nil {
		s.writeError(rw, reqErr)
		return
	}

	allowed := s.registeredMethods(path)
	if allowed == nil {
		s.writeError(rw, reject(http.StatusNotFound, "not_found", "NOT_FOUND", "Operation not registered."))
		return
	}
	if !containsMethod(allowed, r.Method) {
		s.writeMethodNotAllowed(rw, allowed)
		return
	}

	if asset, ok := s.assets[path]; ok {
		if reqErr := s.checkOrigin(r, false, false, false); reqErr != nil {
			s.writeError(rw, reqErr)
			return
		}
		s.writeStatic(rw, asset)
		return
	}

	if reqErr := s.checkOrigin(r, true, r.Method == http.MethodPost, false); reqErr != nil {
		s.writeError(rw, reqErr)
		return
	}

	sess, reqErr := s.authenticateCookie(r)
	if reqErr != nil {
		s.writeError(rw, reqErr)
		return
	}

	out := &sessionWriter{responseTracker: rw, server: s, session: sess}
	subject := sess.subject
	switch path {
	case "/status":
		s.handleStatus(out, r, subject)
	case "/capabilities":
		s.handleCapabilities(out, r, subject)
	case "/events":
		s.handleEvents(out, r)
	case "/search":
		s.handleSearch(out, r, subject)
	case "/read":
		s.handleRead(out, r, subject)
	case "/assistant/tools":
		s.handleAssistantTools(out, r, subject)
	case "/assistant/call":
		s.handleAssistantCall(out, r, subject)
	default:
		s.writeError(rw, reject(http.StatusNotFound, "not_found", "NOT_FOUND", "Operation not registered."))
	}
}

func (s *Server) writeSecurityHeaders(h http.Header, includeCSP bool) {
	h.Set("Cache-Control", "no-store")
	h.Set("Connection", "close")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	if includeCSP {
		h.Set("Content-Security-Policy", ContentSecurityPolicy)
	}
}

func (s *Server) writeStatic(w http.ResponseWriter, asset staticAsset) {
	h := w.Header()
	h.Set("Content-Type", asset.contentType)
	h.Set("Content-Length", strconv.Itoa(len(asset.body)))
	s.writeSecurityHeaders(h, true)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(asset.body)
}

func (s *Server) writeJSON(w http.ResponseWriter, status int, payload any) {
	body, err := json.Marshal(payload)
	if err != nil {
		body = []byte(`{"code":"INTERNAL_ERROR","error":"internal_error","message":"Internal server error."}`)
		status = http.StatusInternalServerError
	}
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	s.writeSecurityHeaders(h, false)
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func (s *Server) writeError(w http.ResponseWriter, reqErr *requestError) {
	s.writeJSON(w, reqErr.status, reqErr.payload())
}

func (s *Server) writeMethodNotAllowed(w http.ResponseWriter, allowed []string) {
	w.Header().Set("Allow", strings.Join(allowed, ", "))
	s.writeJSON(w, http.StatusMethodNotAllowed, map[string]any{
		"error":   "method_not_allowed",
		"code":    "METHOD_NOT_ALLOWED",
		"message": "HTTP method is not permitted for this operation.",
	})
}
