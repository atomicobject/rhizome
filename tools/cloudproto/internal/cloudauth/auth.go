// Package cloudauth owns browser sessions and GitHub App user links for the cloud reader.
package cloudauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
)

// SAML is supplied by the split policy service. Legacy servers use Google OIDC.
type SAML interface {
	Issuer() string
	Start(relayState string) (location, requestID string, err error)
	Verify(requestID, response string) (Session, error)
}

type Config struct {
	SAML                               SAML
	Transport                          http.RoundTripper
	Origin, Dir                        string
	GoogleClientID, GoogleClientSecret string
	GitHubClientID, GitHubClientSecret string
	Key                                [32]byte
}

func (Config) String() string     { return "cloudauth.Config(redacted)" }
func (c Config) GoString() string { return c.String() }

// ID identifies an isolated browser peer. Stop in-flight work on Done and
// recheck Session before releasing results. Only the cookie authenticates.
type Session struct {
	Subject, ID, Email, Login string
	GitHubID                  int64
	Expires                   time.Time
	Done                      <-chan struct{}
}

const (
	SAMLACS     = "/auth/saml/acs"
	cookieName  = "__Host-rzm-cloud"
	google      = "/auth/google"
	github      = "/auth/github"
	callback    = "/callback"
	flowTTL     = 10 * time.Minute
	maxSessions = 8192
)

var errDenied = errors.New("authentication required")

type flow struct {
	provider, state, verifier, nonce, requestID string
	expires                                     time.Time
}

type browser struct {
	Session
	ctx     context.Context
	cancel  context.CancelFunc
	pending *flow
}

type Auth struct {
	cfg      Config
	client   http.Client
	mu       sync.Mutex
	sessions map[string]*browser
	store    *store
}

func (*Auth) String() string     { return "cloudauth.Auth(redacted)" }
func (a *Auth) GoString() string { return a.String() }

func New(cfg Config) (*Auth, error) {
	u, err := url.Parse(cfg.Origin)
	oidc := strings.TrimSpace(cfg.GoogleClientID) != "" && strings.TrimSpace(cfg.GoogleClientSecret) != ""
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || cfg.Origin != "https://"+u.Host || cfg.Key == [32]byte{} ||
		(cfg.SAML == nil && !oidc) || (cfg.SAML != nil && (cfg.GoogleClientID != "" || cfg.GoogleClientSecret != "")) ||
		strings.TrimSpace(cfg.GitHubClientID) == "" || strings.TrimSpace(cfg.GitHubClientSecret) == "" {
		return nil, errors.New("invalid cloud authentication configuration")
	}
	s, err := openStore(cfg)
	if err != nil {
		return nil, err
	}
	transport := cfg.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	return &Auth{cfg: cfg, store: s, sessions: make(map[string]*browser), client: http.Client{
		Transport: transport, Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (a *Auth) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sessions == nil {
		return nil
	}
	for key := range a.sessions {
		a.revoke(key)
	}
	a.sessions = nil
	return a.store.dir.Close()
}

func (a *Auth) revoke(key string) {
	if b := a.sessions[key]; b != nil {
		b.cancel()
		delete(a.sessions, key)
	}
}

func bearer(r *http.Request) string {
	cookies := r.CookiesNamed(cookieName)
	if len(cookies) != 1 {
		return ""
	}
	return cookies[0].Value
}

func (a *Auth) validOrigin(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	return "https://"+r.Host == a.cfg.Origin && (len(origins) == 1 && origins[0] == a.cfg.Origin ||
		len(origins) == 0 && (r.Method == http.MethodGet || r.Method == http.MethodHead))
}

func crossSite(r *http.Request) bool {
	sites := r.Header.Values("Sec-Fetch-Site")
	return len(sites) > 1 || len(sites) == 1 && sites[0] != "same-origin" && sites[0] != "none"
}

func (a *Auth) Session(r *http.Request) (Session, error) {
	// The final provider redirect can still carry cross-site fetch metadata.
	navigation := r.Method == http.MethodGet && r.Header.Get("Sec-Fetch-Mode") == "navigate"
	if !a.validOrigin(r) || crossSite(r) && !navigation {
		return Session{}, errDenied
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	b := a.sessions[bearer(r)]
	if b == nil || b.Subject == "" || !time.Now().Before(b.Expires) {
		return Session{}, errDenied
	}
	return b.Session, nil
}

// Link resolves the durable GitHub grant. Callers must authenticate the
// browser separately. Logout revokes only that browser's session.
func (a *Auth) Link(subject string) (ghsource.UserLink, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	link, ok := a.store.accounts[subject]
	if a.sessions == nil || !ok || !time.Now().Before(link.ExpiresAt) {
		return ghsource.UserLink{}, errDenied
	}
	return link.UserLink, nil
}

func random() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func setCookie(w http.ResponseWriter, key string, expires time.Time, sameSite http.SameSite) {
	c := &http.Cookie{Name: cookieName, Value: key, Expires: expires, Path: "/", Secure: true, HttpOnly: true, SameSite: sameSite}
	if key == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func (a *Auth) issue(w http.ResponseWriter, s Session) *browser {
	key := random()
	s.ID = random()
	ctx, cancel := context.WithDeadline(context.Background(), s.Expires)
	s.Done = ctx.Done()
	b := &browser{Session: s, ctx: ctx, cancel: cancel}
	a.sessions[key] = b
	context.AfterFunc(ctx, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(a.sessions, key)
	})
	sameSite := http.SameSiteLaxMode
	// Only an unauthenticated, short-lived SAML request crosses sites by POST.
	if s.Subject == "" && a.cfg.SAML != nil {
		sameSite = http.SameSiteNoneMode
	}
	setCookie(w, key, s.Expires, sameSite)
	return b
}

func (a *Auth) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	path := r.URL.EscapedPath()
	if path == SAMLACS && a.cfg.SAML != nil && r.Method == http.MethodPost {
		if a.finishSAML(w, r) {
			redirect(w, "/")
			return
		}
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if !a.validOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if r.Method == http.MethodGet && (path == google+callback && a.cfg.SAML == nil || path == github+callback) {
		if a.finish(w, r, strings.TrimSuffix(path, callback)) {
			redirect(w, "/")
			return
		}
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if crossSite(r) || r.URL.RawQuery != "" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sessions == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	key := bearer(r)
	switch {
	case r.Method == http.MethodPost && path == "/auth/logout":
		a.revoke(key)
		setCookie(w, "", time.Time{}, http.SameSiteLaxMode)
		redirect(w, "/")
	case r.Method == http.MethodGet && (path == google || path == github):
		b := a.sessions[key]
		if path == google {
			if b == nil && len(a.sessions) >= maxSessions {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			a.revoke(key)
			if a.cfg.SAML != nil {
				state := random()
				location, id, err := a.cfg.SAML.Start(state)
				if err != nil {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				expires := time.Now().Add(flowTTL)
				b = a.issue(w, Session{Expires: expires})
				b.pending = &flow{provider: SAMLACS, state: state, requestID: id, expires: expires}
				redirect(w, location)
				return
			}
			b = a.issue(w, Session{Expires: time.Now().Add(flowTTL)})
		} else if b == nil || b.Subject == "" || !time.Now().Before(b.Expires) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f := &flow{provider: path, state: random(), verifier: random(), nonce: random(), expires: time.Now().Add(flowTTL)}
		b.pending = f
		redirect(w, a.authorizeURL(f))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func redirect(w http.ResponseWriter, location string) {
	w.Header().Set("Location", location)
	w.WriteHeader(http.StatusSeeOther)
}

func (a *Auth) authorizeURL(f *flow) string {
	sum := sha256.Sum256([]byte(f.verifier))
	q := url.Values{"state": {f.state}, "redirect_uri": {a.cfg.Origin + f.provider + callback},
		"code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}}
	if f.provider == google {
		q.Set("client_id", a.cfg.GoogleClientID)
		q.Set("response_type", "code")
		q.Set("scope", "openid email")
		q.Set("hd", domain)
		q.Set("nonce", f.nonce)
		return "https://accounts.google.com/o/oauth2/v2/auth?" + q.Encode()
	}
	q.Set("client_id", a.cfg.GitHubClientID)
	return "https://github.com/login/oauth/authorize?" + q.Encode()
}

func (a *Auth) finishSAML(w http.ResponseWriter, r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if "https://"+r.Host != a.cfg.Origin || r.URL.RawQuery != "" || len(origins) > 1 ||
		(len(origins) == 1 && origins[0] != "https://accounts.google.com" && origins[0] != "null") ||
		r.ParseForm() != nil || len(r.PostForm) != 2 || len(r.PostForm["RelayState"]) != 1 || len(r.PostForm["SAMLResponse"]) != 1 {
		return false
	}
	key := bearer(r)
	b, f := a.claim(key, SAMLACS, r.PostForm.Get("RelayState"))
	if f == nil {
		return false
	}
	s, err := a.cfg.SAML.Verify(f.requestID, r.PostForm.Get("SAMLResponse"))
	return err == nil && a.complete(r.Context(), w, key, b, f, s, account{})
}

func (a *Auth) claim(key, provider, state string) (*browser, *flow) {
	a.mu.Lock()
	defer a.mu.Unlock()
	b := a.sessions[key]
	if state == "" || b == nil || b.pending == nil || b.pending.provider != provider ||
		b.pending.state != state || !time.Now().Before(b.pending.expires) {
		return nil, nil
	}
	b.pending.state = ""
	return b, b.pending
}

func (a *Auth) finish(w http.ResponseWriter, r *http.Request, provider string) bool {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q["state"]) != 1 {
		return false
	}
	key := bearer(r)
	b, f := a.claim(key, provider, q.Get("state"))
	if f == nil {
		return false
	}
	if q.Has("error") || len(q["code"]) != 1 || q.Get("code") == "" {
		return false
	}
	ctx, cancel := context.WithDeadline(r.Context(), f.expires)
	defer cancel()
	stop := context.AfterFunc(b.ctx, cancel)
	defer stop()
	s := b.Session
	var link account
	if provider == google {
		s, err = a.googleIdentity(ctx, f, q.Get("code"))
	} else {
		link, err = a.githubAccount(ctx, f, q.Get("code"), s.Subject)
	}
	return err == nil && a.complete(ctx, w, key, b, f, s, link)
}

func (a *Auth) complete(ctx context.Context, w http.ResponseWriter, key string, b *browser, f *flow, s Session, link account) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sessions[key] != b || b.pending != f || ctx.Err() != nil || !time.Now().Before(b.Expires) || !time.Now().Before(s.Expires) {
		return false
	}
	if f.provider == github {
		if !time.Now().Before(link.ExpiresAt) || a.store.save(link) != nil {
			return false
		}
		for k, peer := range a.sessions {
			if peer.Subject == s.Subject {
				a.revoke(k)
			}
		}
		// The rename has committed. Even on a directory sync failure, no
		// session tied to the previous GitHub identity can survive.
		if a.store.dir.Sync() != nil {
			return false
		}
	} else {
		a.revoke(key)
	}
	s.GitHubID, s.Login = 0, ""
	if current, ok := a.store.accounts[s.Subject]; ok && time.Now().Before(current.ExpiresAt) {
		s.GitHubID = current.GitHubUserID
		s.Login = current.Login
		if current.ExpiresAt.Before(s.Expires) {
			s.Expires = current.ExpiresAt
		}
	}
	a.issue(w, s)
	return true
}
