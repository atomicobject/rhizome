// Package cloudapp exposes the AO reader. It never mounts the local application,
// runtime controls, or the experiment's synthetic authentication endpoints.
package cloudapp

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudauth"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/modelcall"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/vaultcatalog"
)

type Accounts interface {
	http.Handler
	Session(*http.Request) (cloudauth.Session, error)
}
type Catalog interface {
	Repositories(context.Context, string) ([]vaultcatalog.Repository, error)
	Branches(context.Context, string, int64) ([]string, error)
	List(context.Context, string) ([]vaultcatalog.Vault, error)
	Add(context.Context, string, int64, string, string) (vaultcatalog.Vault, error)
	Get(context.Context, string, string) (vaultcatalog.Vault, error)
	Consent(context.Context, string, string, bool) (vaultcatalog.Vault, error)
	Remove(context.Context, string, string) error
}

type Config struct {
	Origin   string
	Assets   fs.FS
	Accounts Accounts
	Catalog  Catalog
	Readers  Readers
	Model    modelcall.Client
}

type Server struct {
	Config
	host  string
	slots chan struct{}
}

func New(cfg Config) (*Server, error) {
	origin, err := url.Parse(cfg.Origin)
	if err != nil || origin.Scheme != "https" || origin.Hostname() == "" || cfg.Origin != "https://"+origin.Host ||
		cfg.Assets == nil || cfg.Accounts == nil || cfg.Catalog == nil || cfg.Readers == nil {
		return nil, errors.New("invalid cloud server configuration")
	}
	if _, err = fs.Stat(cfg.Assets, "index.html"); err != nil {
		return nil, errors.New("missing cloud assets")
	}
	return &Server{Config: cfg, host: origin.Host, slots: make(chan struct{}, 64)}, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src 'self'; form-action 'self'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	h.Set("Strict-Transport-Security", "max-age=31536000")
	h.Set("X-Frame-Options", "DENY")
	if r.Host != s.host || r.TLS == nil || r.URL.RawPath != "" || path.Clean(r.URL.Path) != r.URL.Path {
		fail(w, hosted.ErrDenied)
		return
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		fail(w, hosted.ErrCapacity)
		return
	}
	p := r.URL.Path
	if p == "/webhook" {
		s.Readers.Webhook(w, r)
		return
	}
	if r.Method == http.MethodPost || strings.HasPrefix(p, "/api/") {
		if origins := r.Header.Values("Origin"); len(origins) > 1 || (len(origins) == 1 && origins[0] != s.Origin) || (len(origins) == 0 && r.Method == http.MethodPost) {
			fail(w, hosted.ErrDenied)
			return
		}
		if sites := r.Header.Values("Sec-Fetch-Site"); len(sites) > 1 || len(sites) == 1 && sites[0] != "same-origin" && sites[0] != "none" {
			fail(w, hosted.ErrDenied)
			return
		}
	}
	if strings.HasPrefix(p, "/auth/") {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		s.Accounts.ServeHTTP(w, r)
		return
	}
	if p == "/" || strings.HasPrefix(p, "/assets/") {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		file := strings.TrimPrefix(p, "/")
		if file == "" {
			file = "index.html"
		}
		if st, err := fs.Stat(s.Assets, file); !fs.ValidPath(file) || strings.HasSuffix(file, ".map") || err != nil || !st.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		http.ServeFileFS(w, r, s.Assets, file)
		return
	}
	if !strings.HasPrefix(p, "/api/") || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if r.Method == http.MethodPost {
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	}
	session, err := s.Accounts.Session(r)
	if err != nil || session.Subject == "" || session.ID == "" || session.Done == nil || !time.Now().Before(session.Expires) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	ctx, cancel := context.WithDeadline(r.Context(), minExpiry(session.Expires))
	defer cancel()
	go func() {
		select {
		case <-session.Done:
			cancel()
		case <-ctx.Done():
		}
	}()
	request := &call{Server: s, session: session, req: r}
	payload, err := request.route(r.WithContext(ctx))
	if !request.live(ctx) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	data, err := json.Marshal(payload)
	if err != nil {
		fail(w, err)
		return
	}
	if !request.live(ctx) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if request.delivery != nil {
		if err = request.delivery(ctx); err != nil {
			fail(w, err)
			return
		}
	}
	if !request.live(ctx) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	h.Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(data)
}

func minExpiry(t time.Time) time.Time {
	if bound := time.Now().Add(3 * time.Minute); bound.Before(t) {
		return bound
	}
	return t
}

type call struct {
	*Server
	req      *http.Request
	session  cloudauth.Session
	delivery func(context.Context) error
}

func (c *call) live(ctx context.Context) bool {
	now, err := c.Accounts.Session(c.req)
	if err != nil || now != c.session {
		return false
	}
	select {
	case <-c.session.Done:
		return false
	default:
		return ctx.Err() == nil && time.Now().Before(c.session.Expires)
	}
}

var errInput = errors.New("invalid request")

func fail(w http.ResponseWriter, err error) {
	code := http.StatusServiceUnavailable
	switch {
	case errors.Is(err, errInput):
		code = http.StatusBadRequest
	case errors.Is(err, hosted.ErrDenied):
		code = http.StatusForbidden
	case errors.Is(err, hosted.ErrRemoved):
		code = http.StatusNotFound
	case errors.Is(err, hosted.ErrStale), errors.Is(err, hosted.ErrDisconnected):
		code = http.StatusConflict
	case errors.Is(err, hosted.ErrCapacity):
		code = http.StatusTooManyRequests
	}
	http.Error(w, http.StatusText(code), code)
}
