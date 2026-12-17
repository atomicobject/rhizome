package cloudauth

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
)

const (
	domain      = "atomicobject.com"
	googleToken = "https://oauth2.googleapis.com/token"
	googleKeys  = "https://www.googleapis.com/oauth2/v3/certs"
	githubToken = "https://github.com/login/oauth/access_token"
	githubUser  = "https://api.github.com/user"
)

func (a *Auth) request(ctx context.Context, endpoint string, form url.Values, access string, out any) error {
	var req *http.Request
	var err error
	if form != nil {
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	} else {
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	}
	if err != nil {
		return errDenied
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if access != "" {
		req.Header.Set("Authorization", "Bearer "+access)
	}
	req.Header.Set("Accept", "application/json")
	res, err := a.client.Do(req)
	if err != nil {
		return errDenied
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errDenied
	}
	for _, scope := range res.Header.Values("X-OAuth-Scopes") {
		if strings.TrimSpace(scope) != "" {
			return errDenied
		}
	}
	const limit = 128 << 10
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(data) > limit || json.Unmarshal(data, out) != nil {
		return errDenied
	}
	return nil
}

func (a *Auth) exchange(ctx context.Context, f *flow, code string, out any) error {
	form := url.Values{"redirect_uri": {a.cfg.Origin + f.provider + callback}, "code": {code}, "code_verifier": {f.verifier}}
	if f.provider == google {
		form.Set("client_id", a.cfg.GoogleClientID)
		form.Set("client_secret", a.cfg.GoogleClientSecret)
		form.Set("grant_type", "authorization_code")
		return a.request(ctx, googleToken, form, "", out)
	}
	form.Set("client_id", a.cfg.GitHubClientID)
	form.Set("client_secret", a.cfg.GitHubClientSecret)
	return a.request(ctx, githubToken, form, "", out)
}

func (a *Auth) githubAccount(ctx context.Context, f *flow, code, subject string) (account, error) {
	var token struct {
		Access       string `json:"access_token"`
		Type         string `json:"token_type"`
		Seconds      *int64 `json:"expires_in"`
		Scope, Error string
	}
	start := time.Now()
	if a.exchange(ctx, f, code, &token) != nil || token.Error != "" || token.Scope != "" || !strings.EqualFold(token.Type, "bearer") || !strings.HasPrefix(token.Access, "ghu_") || len(token.Access) == 4 {
		return account{}, errDenied
	}
	// Require fresh authorization at least every eight hours, even for non-expiring App tokens.
	seconds := int64(8 * 60 * 60)
	if token.Seconds != nil {
		seconds = min(seconds, *token.Seconds)
	}
	if seconds <= 0 {
		return account{}, errDenied
	}
	expires := start.Add(time.Duration(seconds) * time.Second)
	var user struct {
		ID        int64
		Login     string
		Suspended any `json:"suspended_at"`
	}
	if a.request(ctx, githubUser, nil, token.Access, &user) != nil || user.Suspended != nil || strings.TrimSpace(user.Login) == "" || !time.Now().Before(expires) {
		return account{}, errDenied
	}
	link := ghsource.UserLink{Subject: subject, GitHubUserID: user.ID, UserToken: token.Access, ExpiresAt: expires}
	if link.Validate() != nil {
		return account{}, errDenied
	}
	return account{UserLink: link, Login: user.Login}, nil
}

func decodePart(part string, out any) bool {
	data, err := base64.RawURLEncoding.Strict().DecodeString(part)
	return err == nil && json.Unmarshal(data, out) == nil
}

func (a *Auth) googleIdentity(ctx context.Context, f *flow, code string) (Session, error) {
	var token struct {
		ID    string `json:"id_token"`
		Error string
	}
	if a.exchange(ctx, f, code, &token) != nil || token.Error != "" {
		return Session{}, errDenied
	}
	parts := strings.Split(token.ID, ".")
	var header struct {
		Alg, Kid string
		Crit     []string
	}
	if len(parts) != 3 || !decodePart(parts[0], &header) || header.Alg != "RS256" || header.Kid == "" || len(header.Crit) != 0 {
		return Session{}, errDenied
	}
	sig, err := base64.RawURLEncoding.Strict().DecodeString(parts[2])
	if err != nil {
		return Session{}, errDenied
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !a.verifyGoogle(ctx, header.Kid, digest, sig) {
		return Session{}, errDenied
	}

	var c struct {
		Iss, Sub, Aud, Azp, Nonce, Email, HD string
		Exp, Iat                             int64
		Verified                             bool `json:"email_verified"`
	}
	now := time.Now()
	if !decodePart(parts[1], &c) || (c.Iss != "https://accounts.google.com" && c.Iss != "accounts.google.com") ||
		c.Aud != a.cfg.GoogleClientID || (c.Azp != "" && c.Azp != c.Aud) || c.Nonce != f.nonce ||
		c.Exp <= now.Unix() || c.Iat <= 0 || c.Iat > now.Unix()+60 || c.Iat >= c.Exp ||
		c.Sub == "" || len(c.Sub) > 255 || strings.ContainsAny(c.Sub, " \t\n\r\x00") ||
		!c.Verified || c.HD != domain {
		return Session{}, errDenied
	}
	name, host, _ := strings.Cut(c.Email, "@")
	if name == "" || !strings.EqualFold(host, domain) || strings.ContainsAny(name, " \t\r\n\x00") {
		return Session{}, errDenied
	}
	return Session{Subject: c.Sub, Email: c.Email, Expires: time.Unix(min(c.Exp, now.Add(time.Hour).Unix()), 0)}, nil
}

func (a *Auth) verifyGoogle(ctx context.Context, kid string, digest [32]byte, sig []byte) bool {
	var jwks struct {
		Keys []struct{ Kty, Use, Alg, Kid, N, E string }
	}
	if a.request(ctx, googleKeys, nil, "", &jwks) != nil {
		return false
	}
	for _, key := range jwks.Keys {
		if key.Kid != kid || key.Kty != "RSA" || key.Use != "sig" || key.Alg != "RS256" || key.E != "AQAB" {
			continue
		}
		n, err := base64.RawURLEncoding.Strict().DecodeString(key.N)
		if err != nil || len(n) > 1024 {
			return false
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: 65537}
		return pub.N.BitLen() >= 2048 && rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig) == nil
	}
	return false
}
