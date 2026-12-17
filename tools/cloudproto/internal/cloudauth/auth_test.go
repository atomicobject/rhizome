package cloudauth_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudauth"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudauth/authtest"
)

func request(cfg cloudauth.Config, c *http.Cookie) *http.Request {
	r := httptest.NewRequest("GET", cfg.Origin+"/", nil)
	r.AddCookie(c)
	return r
}

func session(t *testing.T, a *cloudauth.Auth, cfg cloudauth.Config, c *http.Cookie) cloudauth.Session {
	t.Helper()
	r := request(cfg, c)
	s, err := a.Session(r)
	again, _ := a.Session(r)
	if err != nil || s.ID == "" || s.ID == c.Value || s != again || s.Done == nil || !s.Expires.After(time.Now()) {
		t.Fatal("missing or unstable session")
	}
	if _, err = a.Session(request(cfg, &http.Cookie{Name: c.Name, Value: s.ID})); err == nil {
		t.Fatal("session ID accepted as bearer")
	}
	return s
}

func revoked(t *testing.T, a *cloudauth.Auth, cfg cloudauth.Config, c *http.Cookie, s cloudauth.Session) {
	t.Helper()
	if _, err := a.Session(request(cfg, c)); err == nil {
		t.Fatal("revoked session accepted")
	}
	select {
	case <-s.Done:
	default:
		t.Fatal("inflight access still open")
	}
}

func denied(t *testing.T, a *cloudauth.Auth, r *http.Request) {
	t.Helper()
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code < 400 || w.Body.Len() != 0 || w.Header().Get("Location") != "" || w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("expected empty denial, got %d", w.Code)
	}
}

func logout(cfg cloudauth.Config, c *http.Cookie) *http.Request {
	r := httptest.NewRequest("POST", cfg.Origin+"/auth/logout", nil)
	r.Header.Set("Origin", cfg.Origin)
	r.AddCookie(c)
	return r
}

func TestSignInLinkRestart(t *testing.T) {
	cfg := authtest.Config(t)
	a, p := authtest.New(t, cfg)
	c := p.SignIn(t, a, "123", "one@atomicobject.com", "", 0)
	s := session(t, a, cfg, c)
	if s.Subject != "123" || s.Email != "one@atomicobject.com" || s.GitHubID != 0 {
		t.Fatal("incorrect initial identity")
	}
	if _, err := a.Link(s.Subject); err == nil {
		t.Fatal("Google sign-in granted access")
	}
	p.GitHubID, p.Login = 42, "one"
	cb := p.Start(t, a, "github", c)
	linked := p.Complete(t, a, cb)
	denied(t, a, cb)
	revoked(t, a, cfg, c, s)
	full := session(t, a, cfg, linked)
	if full.Login != "one" || full.GitHubID != 42 || full.ID == s.ID || linked.Value == c.Value {
		t.Fatal("link did not rotate session")
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	revoked(t, a, cfg, linked, full)
	path := filepath.Join(cfg.Dir, "links.enc")
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 || bytes.Contains(raw, []byte(p.Token)) {
		t.Fatal("missing or unprotected link")
	}
	wrong := cfg
	wrong.Key[0] ^= 1
	if other, err := cloudauth.New(wrong); err == nil {
		other.Close()
		t.Fatal("wrong wrapping key accepted")
	}
	a, p = authtest.New(t, cfg)
	if other, err := cloudauth.New(cfg); err == nil {
		other.Close()
		t.Fatal("second writer accepted")
	}
	revoked(t, a, cfg, linked, full)
	fresh := p.SignIn(t, a, "123", "renamed@atomicobject.com", "", 0)
	if session(t, a, cfg, fresh).GitHubID != 42 {
		t.Fatal("lost link across restart")
	}
	link, err := a.Link(s.Subject)
	if err != nil || link.UserToken != p.Token || link.GitHubUserID != 42 || link.Subject != "123" || !link.ExpiresAt.After(time.Now()) {
		t.Fatal("invalid link")
	}
	a.Close()
	raw[0] ^= 1
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if other, err := cloudauth.New(cfg); err == nil {
		other.Close()
		t.Fatal("corrupt link accepted")
	}
}

func TestWorkspaceIdentity(t *testing.T) {
	cfg := authtest.Config(t)
	a, p := authtest.New(t, cfg)
	p.Email, p.Subject = "two@atomicobject.com", "234"
	for field, value := range map[string]any{"hd": "sub.atomicobject.com", "email_verified": false, "email": "two@example.org", "iss": "evil", "sub": "", "nonce": "wrong", "aud": "other", "azp": "other", "exp": time.Now().Unix() - 1, "iat": time.Now().Unix() + 300} {
		t.Run(field, func(t *testing.T) {
			p.Claims = map[string]any{field: value}
			cb := p.Start(t, a, "google", nil)
			denied(t, a, cb)
			p.Claims = nil
			denied(t, a, cb)
		})
	}
	p.Tamper = true
	denied(t, a, p.Start(t, a, "google", nil))
}

func TestBrowserBindingAndOrigins(t *testing.T) {
	cfg := authtest.Config(t)
	a, p := authtest.New(t, cfg)
	p.Subject, p.Email = "345", "three@atomicobject.com"
	foreign := p.Start(t, a, "google", nil)
	cb := p.Start(t, a, "google", nil)
	swapped := cb.Clone(t.Context())
	swapped.Header.Set("Cookie", foreign.Header.Get("Cookie"))
	denied(t, a, swapped)
	duplicate := cb.Clone(t.Context())
	duplicate.URL.RawQuery += "&state=other"
	denied(t, a, duplicate)
	c := p.Complete(t, a, cb)
	s := session(t, a, cfg, c)
	denied(t, a, cb)
	for _, origin := range []string{"", "null", "https://evil.example", cfg.Origin + ".evil"} {
		r := logout(cfg, c)
		r.Header.Del("Origin")
		if origin != "" {
			r.Header.Add("Origin", origin)
		}
		denied(t, a, r)
	}
	r := logout(cfg, c)
	r.Header.Add("Origin", cfg.Origin)
	denied(t, a, r)
	r = logout(cfg, c)
	r.Host = "evil.example"
	denied(t, a, r)
	for _, path := range []string{"/auth/google", "/auth/github"} {
		r := httptest.NewRequest("GET", cfg.Origin+path, nil)
		r.AddCookie(c)
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		denied(t, a, r)
	}
	if s != session(t, a, cfg, c) {
		t.Fatal("forged logout changed session")
	}
}

func TestRelinkAndPeerIsolation(t *testing.T) {
	cfg := authtest.Config(t)
	a, p := authtest.New(t, cfg)
	c := p.SignIn(t, a, "123", "one@atomicobject.com", "one", 42)
	peer := p.SignIn(t, a, "123", "one@atomicobject.com", "", 0)
	other := p.SignIn(t, a, "234", "two@atomicobject.com", "", 0)
	s, sp, so := session(t, a, cfg, c), session(t, a, cfg, peer), session(t, a, cfg, other)
	if s.ID == sp.ID {
		t.Fatal("session shared between browsers")
	}
	p.Token, p.Login, p.GitHubID = "gho_synthetic", "two", 43
	denied(t, a, p.Start(t, a, "github", other))
	p.Token = "ghu_synthetic"
	for _, id := range []int64{0, -1, 42} {
		p.Login, p.GitHubID = "one", id
		denied(t, a, p.Start(t, a, "github", other))
	}
	if _, err := a.Link("234"); err == nil {
		t.Fatal("duplicate mapping persisted")
	}
	p.Token, p.Login, p.GitHubID = "ghu_replacement", "new", 43
	updated := p.Complete(t, a, p.Start(t, a, "github", peer))
	revoked(t, a, cfg, c, s)
	revoked(t, a, cfg, peer, sp)
	if session(t, a, cfg, other) != so || session(t, a, cfg, updated).GitHubID != 43 {
		t.Fatal("relink isolation")
	}
	another := p.SignIn(t, a, "123", "one@atomicobject.com", "", 0)
	w := httptest.NewRecorder()
	a.ServeHTTP(w, logout(cfg, updated))
	if w.Code != 303 || authtest.Cookie(t, w).MaxAge >= 0 {
		t.Fatal("logout failed")
	}
	session(t, a, cfg, another)
}

func TestLogoutDuringExchange(t *testing.T) {
	cfg := authtest.Config(t)
	a, p := authtest.New(t, cfg)
	c := p.SignIn(t, a, "123", "one@atomicobject.com", "", 0)
	s := session(t, a, cfg, c)
	p.Login, p.GitHubID = "one", 42
	started := make(chan struct{})
	p.BeforeUser = func(r *http.Request) {
		close(started)
		<-r.Context().Done()
	}
	cb := p.Start(t, a, "github", c)
	done := make(chan int, 1)
	go func() {
		w := httptest.NewRecorder()
		a.ServeHTTP(w, cb)
		done <- w.Code
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("no provider call")
	}
	denied(t, a, cb.Clone(t.Context()))
	a.ServeHTTP(httptest.NewRecorder(), logout(cfg, c))
	revoked(t, a, cfg, c, s)
	select {
	case status := <-done:
		if status != 403 {
			t.Fatal("late callback succeeded")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("exchange not canceled")
	}
	if _, err := a.Link(s.Subject); err == nil {
		t.Fatal("late link persisted")
	}
}

func TestUnsafeConfig(t *testing.T) {
	cfg := authtest.Config(t)
	for _, origin := range []string{"http://localhost", "https://example.org/path", "https://user@host", "https://host?", "https://host#"} {
		cfg.Origin = origin
		if other, err := cloudauth.New(cfg); err == nil {
			other.Close()
			t.Fatal("unsafe origin accepted")
		}
	}
	cfg.Origin = "https://127.0.0.1"
	cfg.Key = [32]byte{}
	if _, err := cloudauth.New(cfg); err == nil || strings.Contains(err.Error(), cfg.GoogleClientSecret) {
		t.Fatal("unsafe key or secret in error")
	}
}

func TestExpiredGrantRequiresRelink(t *testing.T) {
	cfg := authtest.Config(t)
	a, p := authtest.New(t, cfg)
	p.TokenSeconds = 1
	c := p.SignIn(t, a, "123", "one@atomicobject.com", "one", 42)
	s := session(t, a, cfg, c)
	select {
	case <-s.Done:
	case <-time.After(3 * time.Second):
		t.Fatal("grant outlived its token")
	}
	revoked(t, a, cfg, c, s)
	if _, err := a.Link("123"); err == nil {
		t.Fatal("expired grant returned")
	}
	c = p.SignIn(t, a, "123", "one@atomicobject.com", "", 0)
	if session(t, a, cfg, c).GitHubID != 0 {
		t.Fatal("expired identity still active")
	}
	p.TokenSeconds = 0
	p.Login, p.GitHubID = "one", 42
	denied(t, a, p.Start(t, a, "github", c))
	p.TokenSeconds = 3600
	c = p.Complete(t, a, p.Start(t, a, "github", c))
	if session(t, a, cfg, c).GitHubID != 42 {
		t.Fatal("fresh authorization failed")
	}
}

func TestLoopbackApplication(t *testing.T) {
	mux := http.NewServeMux()
	server := httptest.NewUnstartedServer(mux)
	defer server.Close()
	cfg := authtest.Config(t)
	cfg.Origin = "https://" + server.Listener.Addr().String()
	a, p := authtest.New(t, cfg)
	mux.Handle("/auth/", a)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		s, err := a.Session(r)
		if err != nil || s.GitHubID != 42 {
			w.WriteHeader(401)
			return
		}
		w.WriteHeader(204)
	})
	server.StartTLS()
	cookie := p.SignIn(t, mux, "123", "one@atomicobject.com", "one", 42)
	check := func(want int) {
		t.Helper()
		req, err := http.NewRequest("GET", server.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(cookie)
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("application status %d, want %d", res.StatusCode, want)
		}
	}
	check(204)
	mux.ServeHTTP(httptest.NewRecorder(), logout(cfg, cookie))
	check(401)
}
