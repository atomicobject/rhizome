package fixture

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func (f *Fixture) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/git/") {
		f.serveGitHTTP(w, r)
		return
	}
	f.serveAPI(w, r)
}

func (f *Fixture) serveAPI(w http.ResponseWriter, r *http.Request) {
	f.invokeHook(r.Method, r.URL.Path)

	body, _ := io.ReadAll(io.LimitReader(r.Body, 4*1024*1024))
	_ = r.Body.Close()

	f.mu.Lock()
	outage := f.outage
	var fault *activeFault
	if !outage {
		fault = f.checkFaultLocked(r.URL.Path)
	}
	f.mu.Unlock()

	if fault != nil && fault.delay > 0 {
		time.Sleep(fault.delay)
	}

	f.mu.Lock()
	var resp apiResp
	switch {
	case outage:
		f.requestLog = append(f.requestLog, RequestRecord{r.Method, r.URL.Path, "outage", http.StatusServiceUnavailable})
		resp = f.jsonRespLocked(http.StatusServiceUnavailable, map[string]any{"message": "service unavailable"}, nil)
	case fault != nil:
		hdr := f.baseHeadersLocked()
		for k, v := range fault.headers {
			hdr[k] = v
		}
		f.requestLog = append(f.requestLog, RequestRecord{r.Method, r.URL.Path, "fault", fault.status})
		resp = apiResp{status: fault.status, headers: hdr, body: fault.body}
	case f.rateLimitRemaining <= 0:
		f.requestLog = append(f.requestLog, RequestRecord{r.Method, r.URL.Path, "rate_limited", http.StatusTooManyRequests})
		resp = f.jsonRespLocked(http.StatusTooManyRequests, map[string]any{"message": "API rate limit exceeded"}, map[string]string{"retry-after": "60"})
	default:
		f.rateLimitRemaining--
		authKind, principal := f.authenticateBearerLocked(r.Header.Get("Authorization"))
		if authKind == "none" {
			f.requestLog = append(f.requestLog, RequestRecord{r.Method, r.URL.Path, "unauthenticated", http.StatusUnauthorized})
			resp = f.jsonRespLocked(http.StatusUnauthorized, map[string]any{"message": "Bad credentials"}, nil)
		} else {
			resp = f.routeAPILocked(r.Method, r.URL.Path, r.URL.Query(), body, authKind, principal)
			f.requestLog = append(f.requestLog, RequestRecord{r.Method, r.URL.Path, authKind, resp.status})
		}
	}
	f.mu.Unlock()

	writeAPIResp(w, resp)
}

func (f *Fixture) invokeHook(method, path string) {
	f.mu.Lock()
	hook := f.requestHook
	f.mu.Unlock()
	if hook != nil {
		hook(method, path)
	}
}

func (f *Fixture) baseHeadersLocked() map[string]string {
	rem := f.rateLimitRemaining
	if rem < 0 {
		rem = 0
	}
	return map[string]string{
		"content-type":          "application/json",
		"x-ratelimit-limit":     strconv.Itoa(f.rateLimitLimit),
		"x-ratelimit-remaining": strconv.Itoa(rem),
		"x-ratelimit-reset":     strconv.FormatInt(f.rateLimitReset, 10),
	}
}

func (f *Fixture) jsonRespLocked(status int, payload any, extra map[string]string) apiResp {
	hdr := f.baseHeadersLocked()
	for k, v := range extra {
		hdr[strings.ToLower(k)] = v
	}
	raw, _ := json.Marshal(payload)
	return apiResp{status: status, headers: hdr, body: raw}
}

func writeAPIResp(w http.ResponseWriter, resp apiResp) {
	for k, v := range resp.headers {
		w.Header().Set(k, v)
	}
	w.WriteHeader(resp.status)
	_, _ = w.Write(resp.body)
}

func (f *Fixture) authenticateBearerLocked(authHeader string) (string, any) {
	if !strings.HasPrefix(authHeader, "Bearer ") {
		return "none", nil
	}
	token := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
	if token == "" {
		return "none", nil
	}
	if strings.Count(token, ".") == 2 {
		if f.verifyAppJWTLocked(token) == nil {
			return "app_jwt", f.appID
		}
		return "none", nil
	}
	if inst, ok := f.instTokens[token]; ok {
		if inst.revoked || !f.clock().Before(inst.expiresAt) {
			return "none", nil
		}
		return "installation", inst
	}
	if u, ok := f.usersByToken[token]; ok {
		if u.tokenRevoked || u.tokenExpired {
			return "none", nil
		}
		return "user", u
	}
	return "none", nil
}

func (f *Fixture) verifyAppJWTLocked(jwtStr string) error {
	parts := strings.Split(jwtStr, ".")
	if len(parts) != 3 {
		return errInvalidJWT
	}
	headBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return errInvalidJWT
	}
	payBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return errInvalidJWT
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return errInvalidJWT
	}
	var header struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
	}
	if err := json.Unmarshal(headBytes, &header); err != nil || header.Alg != "RS256" || header.Typ != "JWT" {
		return errInvalidJWT
	}
	var payload struct {
		Iss any    `json:"iss"`
		Iat *int64 `json:"iat"`
		Exp *int64 `json:"exp"`
	}
	if err := json.Unmarshal(payBytes, &payload); err != nil || payload.Iat == nil || payload.Exp == nil {
		return errInvalidJWT
	}
	if fmt.Sprint(payload.Iss) != strconv.FormatInt(f.appID, 10) {
		return errInvalidJWT
	}
	now := f.clock().Unix()
	if *payload.Iat > now+60 || *payload.Exp <= now || (*payload.Exp-*payload.Iat) > 660 {
		return errInvalidJWT
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(f.rsaPub, crypto.SHA256, digest[:], sigBytes); err != nil {
		return errInvalidJWT
	}
	return nil
}

func (f *Fixture) installationPayloadLocked(permsOverride map[string]string) map[string]any {
	var perms map[string]string
	if permsOverride != nil {
		perms = cloneStringMap(permsOverride)
	} else {
		perms = map[string]string{"metadata": "read"}
		if f.hasInstContents {
			perms["contents"] = f.installationContents
		}
	}
	var suspended any
	if f.installationSuspended {
		suspended = f.clock().UTC().Format(time.RFC3339)
	}
	return map[string]any{
		"id":           f.binding.InstallationID,
		"app_id":       f.appID,
		"account":      map[string]any{"id": f.binding.OwnerID, "login": f.ownerLogin},
		"suspended_at": suspended,
		"permissions":  perms,
	}
}

func (f *Fixture) routeAPILocked(
	method string,
	path string,
	query url.Values,
	body []byte,
	authKind string,
	principal any,
) apiResp {
	if strings.HasPrefix(path, "/app/installations/") {
		rest := strings.TrimPrefix(path, "/app/installations/")
		if method == http.MethodGet && !strings.Contains(rest, "/") {
			if authKind != "app_jwt" {
				return f.jsonRespLocked(http.StatusForbidden, map[string]any{"message": "App JWT required"}, nil)
			}
			if rest != strconv.FormatInt(f.binding.InstallationID, 10) || f.installationDeleted {
				return f.jsonRespLocked(http.StatusNotFound, map[string]any{"message": "Not Found"}, nil)
			}
			return f.jsonRespLocked(http.StatusOK, f.installationPayloadLocked(nil), nil)
		}
		if method == http.MethodPost && strings.HasSuffix(rest, "/access_tokens") {
			if authKind != "app_jwt" {
				return f.jsonRespLocked(http.StatusForbidden, map[string]any{"message": "App JWT required"}, nil)
			}
			reqID := strings.TrimSuffix(rest, "/access_tokens")
			return f.handleMintInstTokenLocked(reqID, body)
		}
		return f.jsonRespLocked(http.StatusNotFound, map[string]any{"message": "Not Found"}, nil)
	}

	if method == http.MethodGet && path == "/user" {
		if authKind != "user" {
			return f.jsonRespLocked(http.StatusForbidden, map[string]any{"message": "User token required"}, nil)
		}
		u := principal.(*fixtureUser)
		var extra map[string]string
		if u.oauthScopes != "" {
			extra = map[string]string{"x-oauth-scopes": u.oauthScopes}
		}
		var suspended any
		if u.suspended {
			suspended = f.clock().UTC().Format(time.RFC3339)
		}
		return f.jsonRespLocked(http.StatusOK, map[string]any{
			"id":           u.actualGitHubUserID,
			"login":        u.login,
			"suspended_at": suspended,
		}, extra)
	}

	if method == http.MethodGet && path == "/user/installations" {
		if authKind != "user" {
			return f.jsonRespLocked(http.StatusForbidden, map[string]any{"message": "User token required"}, nil)
		}
		u := principal.(*fixtureUser)
		if u.oauthScopes != "" {
			return f.jsonRespLocked(http.StatusForbidden, map[string]any{"message": "GitHub App user token required"}, nil)
		}
		return f.handleUserInstallationsLocked(u, query)
	}

	if method == http.MethodGet && path == fmt.Sprintf("/user/installations/%d/repositories", f.binding.InstallationID) {
		if authKind != "user" {
			return f.jsonRespLocked(http.StatusForbidden, nil, nil)
		}
		repos := []any{}
		if f.checkRepoAccessLocked(strconv.FormatInt(f.binding.RepoID, 10), authKind, principal, false) == nil {
			repos = append(repos, f.repoPayloadLocked(true))
		}
		return f.jsonRespLocked(http.StatusOK, map[string]any{"repositories": repos, "total_count": len(repos)}, nil)
	}

	if method == http.MethodGet && strings.HasPrefix(path, "/repositories/") {
		return f.handleRepoRoutesLocked(strings.TrimPrefix(path, "/repositories/"), authKind, principal)
	}

	return f.jsonRespLocked(http.StatusNotFound, map[string]any{"message": "Not Found"}, nil)
}
