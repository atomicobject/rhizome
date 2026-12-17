// Package authtest drives the actual OAuth callbacks with an offline provider.
// Only use it from serial tests. New temporarily replaces http.DefaultTransport
// during construction. Run it before starting the loopback server or any goroutines.
//
//	cfg := authtest.Config(t)
//	auth, provider := authtest.New(t, cfg)
//	cookie := provider.SignIn(t, auth, "123", "person@atomicobject.com", "person", 42)
//	req := httptest.NewRequest("GET", cfg.Origin+"/", nil)
//	req.AddCookie(cookie)
//
// Pass the application's handler in place of auth to exercise its router too.
// For a TLS loopback server set cfg.Origin to its HTTPS origin before New.
package authtest

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudauth"
)

func Config(t testing.TB) cloudauth.Config {
	cfg := cloudauth.Config{Origin: "https://127.0.0.1", Dir: t.TempDir(), GoogleClientID: "test-google", GoogleClientSecret: "test-g-secret", GitHubClientID: "test-github", GitHubClientSecret: "test-gh-secret"}
	rand.Read(cfg.Key[:])
	return cfg
}

type Provider struct {
	cfg                    cloudauth.Config
	key                    *rsa.PrivateKey
	params                 url.Values
	Subject, Email, Login  string
	GitHubID, TokenSeconds int64
	Token                  string
	Claims                 map[string]any
	Tamper                 bool
	BeforeUser             func(*http.Request)
}

func New(t testing.TB, cfg cloudauth.Config) (*cloudauth.Auth, *Provider) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &Provider{cfg: cfg, key: key, Token: "ghu_synthetic", TokenSeconds: 28800}
	previous := http.DefaultTransport
	http.DefaultTransport = p
	defer func() { http.DefaultTransport = previous }()
	a, err := cloudauth.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return a, p
}

func (p *Provider) SignIn(t testing.TB, h http.Handler, sub, email, login string, id int64) *http.Cookie {
	t.Helper()
	p.Subject, p.Email, p.Login, p.GitHubID = sub, email, login, id
	cookie := p.Complete(t, h, p.Start(t, h, "google", nil))
	if id != 0 {
		cookie = p.Complete(t, h, p.Start(t, h, "github", cookie))
	}
	return cookie
}

func (p *Provider) Start(t testing.TB, h http.Handler, provider string, cookie *http.Cookie) *http.Request {
	t.Helper()
	r := httptest.NewRequest("GET", p.cfg.Origin+"/auth/"+provider, nil)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	location, err := w.Result().Location()
	if err != nil || w.Code != 303 {
		t.Fatalf("start %s returned %d", provider, w.Code)
	}
	q := location.Query()
	if q.Get("state") == "" || q.Get("code_challenge_method") != "S256" || len(q.Get("code_challenge")) != 43 || q.Get("redirect_uri") != p.cfg.Origin+"/auth/"+provider+"/callback" {
		t.Fatal("invalid OAuth authorization parameters")
	}
	if provider == "google" {
		if location.Host != "accounts.google.com" || q.Get("nonce") == "" || q.Get("client_id") != p.cfg.GoogleClientID {
			t.Fatal("invalid Google redirect")
		}
		cookie = Cookie(t, w)
	} else if location.Host != "github.com" || q.Get("client_id") != p.cfg.GitHubClientID {
		t.Fatal("invalid GitHub redirect")
	}
	p.params = q
	cb := httptest.NewRequest("GET", q.Get("redirect_uri")+"?code=one-time&state="+url.QueryEscape(q.Get("state")), nil)
	cb.Header.Set("Sec-Fetch-Site", "cross-site")
	cb.AddCookie(cookie)
	return cb
}

func (p *Provider) Complete(t testing.TB, h http.Handler, r *http.Request) *http.Cookie {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 303 || w.Header().Get("Location") != "/" {
		t.Fatalf("callback returned %d", w.Code)
	}
	return Cookie(t, w)
}

func Cookie(t testing.TB, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if strings.HasPrefix(c.Name, "__Host-") && c.Domain == "" && c.HttpOnly && c.Secure && c.Path == "/" && c.SameSite == http.SameSiteLaxMode {
			return c
		}
	}
	t.Fatal("missing protected cookie")
	return nil
}

func part(v any) string {
	data, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(data)
}

func (p *Provider) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		defer r.Body.Close()
	}
	invalid := errors.New("unexpected provider request")
	if r.Method == "POST" {
		if r.ParseForm() != nil {
			return nil, invalid
		}
		verifier := r.PostForm.Get("code_verifier")
		digest := sha256.Sum256([]byte(verifier))
		if len(verifier) != 43 || base64.RawURLEncoding.EncodeToString(digest[:]) != p.params.Get("code_challenge") ||
			r.PostForm.Get("redirect_uri") != p.params.Get("redirect_uri") || r.PostForm.Get("code") != "one-time" ||
			r.PostForm.Get("client_id") != p.params.Get("client_id") {
			return nil, invalid
		}
	}
	var out any
	switch r.Method + " " + r.URL.String() {
	case "POST https://oauth2.googleapis.com/token":
		if r.PostForm.Get("client_secret") != p.cfg.GoogleClientSecret {
			return nil, invalid
		}
		now := time.Now().Unix()
		claims := map[string]any{"iss": "https://accounts.google.com", "aud": p.cfg.GoogleClientID, "nonce": p.params.Get("nonce"), "iat": now, "exp": now + 3600, "sub": p.Subject, "email": p.Email, "email_verified": true, "hd": "atomicobject.com"}
		for k, v := range p.Claims {
			claims[k] = v
		}
		payload := part(map[string]string{"alg": "RS256", "kid": "test"}) + "." + part(claims)
		digest := sha256.Sum256([]byte(payload))
		sig, err := rsa.SignPKCS1v15(rand.Reader, p.key, crypto.SHA256, digest[:])
		if err != nil {
			return nil, err
		}
		if p.Tamper {
			sig[0] ^= 1
		}
		out = map[string]string{"id_token": payload + "." + base64.RawURLEncoding.EncodeToString(sig)}
	case "GET https://www.googleapis.com/oauth2/v3/certs":
		out = map[string]any{"keys": []map[string]string{{"kty": "RSA", "use": "sig", "kid": "test", "alg": "RS256", "n": base64.RawURLEncoding.EncodeToString(p.key.N.Bytes()), "e": "AQAB"}}}
	case "POST https://github.com/login/oauth/access_token":
		if r.PostForm.Get("client_secret") != p.cfg.GitHubClientSecret {
			return nil, invalid
		}
		out = map[string]any{"access_token": p.Token, "token_type": "bearer", "expires_in": p.TokenSeconds}
	case "GET https://api.github.com/user":
		if r.Header.Get("Authorization") != "Bearer "+p.Token {
			return nil, invalid
		}
		if p.BeforeUser != nil {
			p.BeforeUser(r)
		}
		out = map[string]any{"id": p.GitHubID, "login": p.Login}
	default:
		return nil, invalid
	}
	data, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return &http.Response{Request: r, StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(data))}, nil
}
