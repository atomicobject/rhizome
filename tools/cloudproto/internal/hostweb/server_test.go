package hostweb

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func newTestServer(t *testing.T, backend hosted.Backend, sessions map[string]string, webhook http.Handler, cfg Config) *Server {
	t.Helper()
	if cfg.PollInterval == 0 {
		cfg.PollInterval = 40 * time.Millisecond
	}
	if cfg.HeartbeatInterval == 0 {
		cfg.HeartbeatInterval = 10 * time.Second
	}
	srv, err := ServeWithConfig(backend, sessions, webhook, cfg)
	if err != nil {
		t.Fatalf("ServeWithConfig failed: %v", err)
	}
	t.Cleanup(func() {
		_ = srv.Close()
	})
	return srv
}

func TestServeReturnsRunningLoopbackEphemeralServer(t *testing.T) {
	backend := newFakeBackend()
	sessions := map[string]string{"tok-alice-001": "alice", "tok-bob-002": "bob"}

	srv, err := Serve(backend, sessions, nil)
	if err != nil {
		t.Fatalf("Serve failed: %v", err)
	}
	defer func() {
		if err := srv.Close(); err != nil {
			t.Fatalf("first Close failed: %v", err)
		}
		if err := srv.Close(); err != nil {
			t.Fatalf("second Close failed: %v", err)
		}
	}()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("invalid server.URL %q: %v", srv.URL, err)
	}
	if u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" {
		t.Fatalf("unexpected server.URL %q", srv.URL)
	}

	status, headers, data := jsonHTTP(t, srv, http.MethodGet, "/status", "tok-alice-001", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /status = %d, want 200 (%v)", status, data)
	}
	want := map[string]any{"generation": float64(1), "revision": "rev-0001", "stale": false, "reason": ""}
	if !reflect.DeepEqual(data, want) {
		t.Fatalf("status payload = %#v, want %#v", data, want)
	}
	if headers.Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", headers.Get("Cache-Control"))
	}
	if headers.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("X-Frame-Options = %q", headers.Get("X-Frame-Options"))
	}
	if headers.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", headers.Get("X-Content-Type-Options"))
	}
	if headers.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("Referrer-Policy = %q", headers.Get("Referrer-Policy"))
	}
	if headers.Get("Cross-Origin-Resource-Policy") != "same-origin" {
		t.Fatalf("Cross-Origin-Resource-Policy = %q", headers.Get("Cross-Origin-Resource-Policy"))
	}

	delete(sessions, "tok-alice-001")
	status, _, _ = jsonHTTP(t, srv, http.MethodGet, "/status", "tok-alice-001", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("server shared mutable sessions map: status=%d", status)
	}

	if _, err := Serve(nil, sessions, nil); err == nil {
		t.Fatal("Serve(nil, ...) succeeded, want error")
	}
	if _, err := ServeWithConfig(backend, sessions, nil, Config{PollInterval: time.Millisecond}); err == nil {
		t.Fatal("too-small PollInterval succeeded, want error")
	}
	if _, err := ServeWithConfig(backend, sessions, nil, Config{HeartbeatInterval: -time.Second}); err == nil {
		t.Fatal("negative HeartbeatInterval succeeded, want error")
	}
	if _, err := ServeWithConfig(backend, sessions, nil, Config{MaxSubscribers: -1}); err == nil {
		t.Fatal("negative MaxSubscribers succeeded, want error")
	}
}

func TestStaticAssetsCSPAndNoTraversal(t *testing.T) {
	backend := newFakeBackend()
	srv := newTestServer(t, backend, map[string]string{"tok-alice-001": "alice"}, nil, Config{})

	assets := []struct {
		route      string
		diskFile   string
		typePrefix string
	}{
		{"/", "index.html", "text/html"},
		{"/assets/styles.css", "styles.css", "text/css"},
		{"/assets/app.js", "app.js", "application/javascript"},
	}
	for _, tc := range assets {
		status, headers, raw := rawHTTP(t, srv, http.MethodGet, tc.route, nil, nil, true)
		if status != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", tc.route, status)
		}
		if !strings.HasPrefix(headers.Get("Content-Type"), tc.typePrefix) {
			t.Fatalf("GET %s Content-Type = %q, want prefix %q", tc.route, headers.Get("Content-Type"), tc.typePrefix)
		}
		csp := headers.Get("Content-Security-Policy")
		for _, directive := range []string{"default-src 'none'", "img-src 'none'", "script-src 'self'", "frame-ancestors 'none'"} {
			if !strings.Contains(csp, directive) {
				t.Fatalf("GET %s missing CSP directive %q in %q", tc.route, directive, csp)
			}
		}
		diskBytes, err := os.ReadFile(filepath.Join("..", "..", "aws", "hosted_ui", tc.diskFile))
		if err != nil {
			t.Fatalf("read hosted_ui/%s: %v", tc.diskFile, err)
		}
		if string(raw) != string(diskBytes) {
			t.Fatalf("GET %s embedded bytes diverged from hosted_ui/%s", tc.route, tc.diskFile)
		}
	}

	for _, badPath := range []string{
		"/assets/../hosted_web.py",
		"/assets/%2e%2e/hosted_web.py",
		"/hosted_web.py",
		"/assets/unknown.js",
		"/assets/embed.go",
		"/%73tatus",
		"//status",
	} {
		status, _, _ := rawHTTP(t, srv, http.MethodGet, badPath, nil, nil, true)
		if status != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404", badPath, status)
		}
	}
}

func TestCookieAuthAndNoCredentialURLs(t *testing.T) {
	backend := newFakeBackend()
	srv := newTestServer(t, backend, map[string]string{
		"tok-alice-001": "alice",
		"tok-bob-002":   "bob",
	}, nil, Config{})

	status, _, data := jsonHTTP(t, srv, http.MethodGet, "/status", "", nil, nil)
	if status != http.StatusUnauthorized || data["code"] != "UNAUTHENTICATED" {
		t.Fatalf("missing cookie = %d %v, want 401 UNAUTHENTICATED", status, data)
	}

	status, _, _ = jsonHTTP(t, srv, http.MethodGet, "/status", "unknown-token", nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("unknown cookie = %d, want 401", status)
	}

	status, _, _ = jsonHTTP(t, srv, http.MethodGet, "/status", "", nil, []headerPair{
		{name: "Authorization", value: "Bearer tok-alice-001"},
	})
	if status != http.StatusUnauthorized {
		t.Fatalf("bearer without cookie = %d, want 401", status)
	}

	status, _, _ = rawHTTP(t, srv, http.MethodGet, "/status", []headerPair{
		{name: "Cookie", value: "rzm_session=tok-alice-001; rzm_session=tok-bob-002"},
	}, nil, true)
	if status != http.StatusUnauthorized {
		t.Fatalf("duplicate rzm_session cookie = %d, want 401", status)
	}

	status, _, _ = rawHTTP(t, srv, http.MethodGet, "/status", []headerPair{
		{name: "Cookie", value: "malformed_no_equals; rzm_session=tok-alice-001"},
	}, nil, true)
	if status != http.StatusUnauthorized {
		t.Fatalf("malformed cookie crumb = %d, want 401", status)
	}

	status, _, _ = jsonHTTP(t, srv, http.MethodGet, "/status", strings.Repeat("a", MaxTokenBytes+1), nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("oversized token = %d, want 401", status)
	}

	status, _, _ = rawHTTP(t, srv, http.MethodGet, "/status", []headerPair{
		{name: "Cookie", value: `rzm_session="tok-alice-001"`},
	}, nil, true)
	if status != http.StatusOK {
		t.Fatalf("quoted cookie value = %d, want 200", status)
	}

	for _, badURL := range []string{
		"/?rzm_session=tok-alice-001",
		"/status?token=tok-alice-001",
		"/status?",
		"/events?rzm_session=tok-alice-001",
		"/search?query=alpha",
		"/capabilities?mode=write",
	} {
		status, _, data = jsonHTTP(t, srv, http.MethodGet, badURL, "tok-alice-001", nil, nil)
		if status != http.StatusBadRequest || data["code"] != "QUERY_NOT_ALLOWED" {
			t.Fatalf("GET %s = %d %v, want 400 QUERY_NOT_ALLOWED", badURL, status, data)
		}
	}
}

func TestHostOriginFetchSiteAndContentTypeChecks(t *testing.T) {
	backend := newFakeBackend()
	srv := newTestServer(t, backend, map[string]string{"tok-alice-001": "alice"}, nil, Config{})
	u, _ := url.Parse(srv.URL)

	for _, badHost := range []string{"evil.example", "localhost:" + u.Port(), "127.0.0.1:9999"} {
		status, _, raw := rawHTTP(t, srv, http.MethodGet, "/status", []headerPair{
			{name: "Host", value: badHost},
			{name: "Cookie", value: "rzm_session=tok-alice-001"},
		}, nil, false)
		var parsed map[string]any
		_ = json.Unmarshal(raw, &parsed)
		if status != http.StatusForbidden || parsed["code"] != "FORBIDDEN_HOST" {
			t.Fatalf("Host %q = %d %v, want 403 FORBIDDEN_HOST", badHost, status, parsed)
		}
	}

	for _, badOrigin := range []string{"http://evil.example", "null", "http://127.0.0.1:1"} {
		status, _, data := jsonHTTP(t, srv, http.MethodPost, "/search", "tok-alice-001",
			map[string]any{"generation": 1, "query": "alpha"},
			[]headerPair{{name: "Origin", value: badOrigin}})
		if status != http.StatusForbidden || data["code"] != "FORBIDDEN_ORIGIN" {
			t.Fatalf("Origin %q = %d %v, want 403 FORBIDDEN_ORIGIN", badOrigin, status, data)
		}
	}

	status, _, data := jsonHTTP(t, srv, http.MethodPost, "/search", "tok-alice-001",
		map[string]any{"generation": 1, "query": "alpha"},
		[]headerPair{{name: "Sec-Fetch-Site", value: "cross-site"}})
	if status != http.StatusForbidden || data["code"] != "FORBIDDEN_ORIGIN" {
		t.Fatalf("cross-site POST = %d %v, want 403 FORBIDDEN_ORIGIN", status, data)
	}

	status, _, data = jsonHTTP(t, srv, http.MethodGet, "/status", "tok-alice-001", nil,
		[]headerPair{{name: "Sec-Fetch-Site", value: "cross-site"}})
	if status != http.StatusForbidden || data["code"] != "FORBIDDEN_ORIGIN" {
		t.Fatalf("cross-site GET API = %d %v, want 403 FORBIDDEN_ORIGIN", status, data)
	}

	status, _, raw := rawHTTP(t, srv, http.MethodPost, "/search", []headerPair{
		{name: "Cookie", value: "rzm_session=tok-alice-001"},
		{name: "Origin", value: srv.URL},
		{name: "Content-Type", value: "application/x-www-form-urlencoded"},
	}, []byte("generation=1&query=alpha"), true)
	var parsed map[string]any
	_ = json.Unmarshal(raw, &parsed)
	if status != http.StatusUnsupportedMediaType || parsed["code"] != "UNSUPPORTED_MEDIA_TYPE" {
		t.Fatalf("form POST = %d %v, want 415 UNSUPPORTED_MEDIA_TYPE", status, parsed)
	}

	status, _, raw = rawHTTP(t, srv, http.MethodPost, "/search", []headerPair{
		{name: "Cookie", value: "rzm_session=tok-alice-001"},
		{name: "Origin", value: srv.URL},
		{name: "Content-Type", value: "application/json"},
	}, nil, true)
	parsed = map[string]any{}
	_ = json.Unmarshal(raw, &parsed)
	if status != http.StatusLengthRequired || parsed["code"] != "LENGTH_REQUIRED" {
		t.Fatalf("missing Content-Length = %d %v, want 411 LENGTH_REQUIRED", status, parsed)
	}

	status, _, raw = rawHTTP(t, srv, http.MethodPost, "/search", []headerPair{
		{name: "Cookie", value: "rzm_session=tok-alice-001"},
		{name: "Origin", value: srv.URL},
		{name: "Content-Type", value: "application/json"},
		{name: "Transfer-Encoding", value: "chunked"},
	}, []byte("0\r\n\r\n"), true)
	parsed = map[string]any{}
	_ = json.Unmarshal(raw, &parsed)
	if status != http.StatusBadRequest || parsed["code"] != "UNSUPPORTED_TRANSFER_ENCODING" {
		t.Fatalf("chunked POST = %d %v, want 400 UNSUPPORTED_TRANSFER_ENCODING", status, parsed)
	}

	status, _, raw = rawHTTP(t, srv, http.MethodPost, "/search", []headerPair{
		{name: "Cookie", value: "rzm_session=tok-alice-001"},
		{name: "Origin", value: srv.URL},
		{name: "Content-Type", value: "application/json"},
		{name: "Content-Length", value: "4097"},
	}, nil, true)
	parsed = map[string]any{}
	_ = json.Unmarshal(raw, &parsed)
	if status != http.StatusRequestEntityTooLarge || parsed["code"] != "PAYLOAD_TOO_LARGE" {
		t.Fatalf("oversized JSON POST = %d %v, want 413 PAYLOAD_TOO_LARGE", status, parsed)
	}

	status, _, data = jsonHTTP(t, srv, http.MethodGet, "/status", "tok-alice-001", nil, []headerPair{
		{name: "Origin", value: srv.URL},
		{name: "Origin", value: srv.URL},
	})
	if status != http.StatusForbidden || data["code"] != "FORBIDDEN_ORIGIN" {
		t.Fatalf("duplicate Origin = %d %v, want 403 FORBIDDEN_ORIGIN", status, data)
	}
	status, _, data = jsonHTTP(t, srv, http.MethodGet, "/status", "tok-alice-001", nil, []headerPair{
		{name: "Sec-Fetch-Site", value: "same-origin"},
		{name: "Sec-Fetch-Site", value: "same-origin"},
	})
	if status != http.StatusForbidden || data["code"] != "FORBIDDEN_ORIGIN" {
		t.Fatalf("duplicate Sec-Fetch-Site = %d %v, want 403 FORBIDDEN_ORIGIN", status, data)
	}

	req := httptest.NewRequest(http.MethodGet, "/status", nil)
	req.RemoteAddr = "192.0.2.1:54321"
	req.Host = u.Host
	req.Header.Set("Cookie", "rzm_session=tok-alice-001")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	parsed = map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &parsed)
	if rec.Code != http.StatusForbidden || parsed["code"] != "FORBIDDEN_PEER" {
		t.Fatalf("non-loopback peer = %d %v, want 403 FORBIDDEN_PEER", rec.Code, parsed)
	}

	truncReq := httptest.NewRequest(http.MethodPost, "/search", strings.NewReader(`{"gen`))
	truncReq.RemoteAddr = "127.0.0.1:54321"
	truncReq.Host = u.Host
	truncReq.Header.Set("Cookie", "rzm_session=tok-alice-001")
	truncReq.Header.Set("Origin", srv.URL)
	truncReq.Header.Set("Content-Type", "application/json")
	truncReq.Header.Set("Content-Length", "50")
	truncRec := httptest.NewRecorder()
	srv.ServeHTTP(truncRec, truncReq)
	parsed = map[string]any{}
	_ = json.Unmarshal(truncRec.Body.Bytes(), &parsed)
	if truncRec.Code != http.StatusBadRequest || parsed["code"] != "TRUNCATED_BODY" {
		t.Fatalf("truncated body = %d %v, want 400 TRUNCATED_BODY", truncRec.Code, parsed)
	}
}

func TestMultiUserConcurrentIsolation(t *testing.T) {
	backend := newFakeBackend()
	srv := newTestServer(t, backend, map[string]string{
		"tok-alice": "alice",
		"tok-bob":   "bob",
	}, nil, Config{})

	var wg sync.WaitGroup
	aliceErrs := make(chan string, 16)
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 12 {
			st, _, res := jsonHTTP(t, srv, http.MethodPost, "/search", "tok-alice",
				map[string]any{"generation": 1, "query": "Alpha"}, nil)
			if st != http.StatusOK || len(res["handles"].([]any)) != 1 {
				aliceErrs <- "alice search disrupted"
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		backend.revoke("bob")
		for range 6 {
			st, _, res := jsonHTTP(t, srv, http.MethodPost, "/search", "tok-bob",
				map[string]any{"generation": 1, "query": "Alpha"}, nil)
			if st != http.StatusForbidden || res["code"] != "FORBIDDEN" {
				aliceErrs <- "revoked bob was not denied"
				return
			}
		}
	}()
	wg.Wait()
	close(aliceErrs)
	for msg := range aliceErrs {
		t.Fatal(msg)
	}
}

func TestSearchReadStableReresolutionAndErrorMapping(t *testing.T) {
	backend := newFakeBackend()
	srv := newTestServer(t, backend, map[string]string{"tok-alice-001": "alice"}, nil, Config{})

	status, _, searchRes := jsonHTTP(t, srv, http.MethodPost, "/search", "tok-alice-001",
		map[string]any{"generation": 1, "query": "Alpha"}, nil)
	if status != http.StatusOK {
		t.Fatalf("search = %d %v", status, searchRes)
	}
	handles := searchRes["handles"].([]any)
	if len(handles) != 1 {
		t.Fatalf("handles len = %d, want 1", len(handles))
	}
	h1 := handles[0].(string)
	if !NoteHandlePattern.MatchString(h1) {
		t.Fatalf("handle %q failed NoteHandlePattern", h1)
	}
	res0 := searchRes["results"].([]any)[0].(map[string]any)
	stableH := res0["stableHandle"].(string)
	if !StableHandlePattern.MatchString(stableH) {
		t.Fatalf("stableHandle %q failed StableHandlePattern", stableH)
	}
	if res0["path"] != "alpha.md" {
		t.Fatalf("result path = %v, want alpha.md", res0["path"])
	}

	status, _, emptyRes := jsonHTTP(t, srv, http.MethodPost, "/search", "tok-alice-001",
		map[string]any{"generation": 1, "query": "no-such-match"}, nil)
	if status != http.StatusOK {
		t.Fatalf("empty search = %d", status)
	}
	if emptyHandles, ok := emptyRes["handles"].([]any); !ok || len(emptyHandles) != 0 {
		t.Fatalf("empty handles = %#v, want empty slice", emptyRes["handles"])
	}
	if emptyResults, ok := emptyRes["results"].([]any); !ok || len(emptyResults) != 0 {
		t.Fatalf("empty results = %#v, want empty slice", emptyRes["results"])
	}

	status, _, readRes := jsonHTTP(t, srv, http.MethodPost, "/read", "tok-alice-001",
		map[string]any{"generation": 1, "handle": h1}, nil)
	if status != http.StatusOK {
		t.Fatalf("read = %d %v", status, readRes)
	}
	if !strings.Contains(readRes["content"].(string), "# Alpha v1") {
		t.Fatalf("content = %q", readRes["content"])
	}
	if readRes["stableHandle"] != stableH || readRes["path"] != "alpha.md" || readRes["contentType"] != "text/markdown; charset=utf-8" {
		t.Fatalf("unexpected read metadata: %v", readRes)
	}

	backend.putNote("stable-alpha", "renamed-alpha.md", []byte("# Alpha Renamed v2\n\nUpdated body.\n"))
	backend.advance("rev-0002", false, "")

	status, _, staleRes := jsonHTTP(t, srv, http.MethodPost, "/read", "tok-alice-001",
		map[string]any{"generation": 1, "handle": h1}, nil)
	if status != http.StatusConflict || staleRes["code"] != "STALE" || staleRes["retry"] != true {
		t.Fatalf("stale gen read = %d %v, want 409 STALE retry=true", status, staleRes)
	}

	status, _, _ = jsonHTTP(t, srv, http.MethodPost, "/read", "tok-alice-001",
		map[string]any{"generation": 2, "handle": h1}, nil)
	if status != http.StatusConflict {
		t.Fatalf("old per-open handle at gen 2 = %d, want 409", status)
	}

	status, _, readV2 := jsonHTTP(t, srv, http.MethodPost, "/read", "tok-alice-001",
		map[string]any{"generation": 2, "handle": stableH}, nil)
	if status != http.StatusOK || !strings.Contains(readV2["content"].(string), "# Alpha Renamed v2") || readV2["path"] != "renamed-alpha.md" {
		t.Fatalf("stable handle gen 2 read = %d %v", status, readV2)
	}

	backend.mu.Lock()
	backend.nextReadErr = hosted.ErrDisconnected
	backend.mu.Unlock()
	status, _, discRes := jsonHTTP(t, srv, http.MethodPost, "/read", "tok-alice-001",
		map[string]any{"generation": 2, "handle": stableH}, nil)
	if status != http.StatusConflict || discRes["code"] != "STALE" || discRes["retry"] != true {
		t.Fatalf("ErrDisconnected = %d %v, want 409 STALE retry=true", status, discRes)
	}

	backend.mu.Lock()
	backend.nextStatusErr = hosted.ErrCapacity
	backend.mu.Unlock()
	status, _, capRes := jsonHTTP(t, srv, http.MethodGet, "/status", "tok-alice-001", nil, nil)
	if status != http.StatusServiceUnavailable || capRes["code"] != "UNAVAILABLE" {
		t.Fatalf("ErrCapacity = %d %v, want 503 UNAVAILABLE", status, capRes)
	}

	backend.mu.Lock()
	backend.nextStatusErr = errors.New("secret-internal-disk-path:/private/key")
	backend.mu.Unlock()
	status, _, unexpRes := jsonHTTP(t, srv, http.MethodGet, "/status", "tok-alice-001", nil, nil)
	encoded, _ := json.Marshal(unexpRes)
	if status != http.StatusServiceUnavailable || unexpRes["code"] != "UNAVAILABLE" || strings.Contains(string(encoded), "secret-internal-disk-path") {
		t.Fatalf("unexpected backend error = %d %s", status, encoded)
	}

	backend.mu.Lock()
	backend.badSearchHandle = "../bad"
	backend.mu.Unlock()
	status, _, _ = jsonHTTP(t, srv, http.MethodPost, "/search", "tok-alice-001",
		map[string]any{"generation": 2, "query": "Alpha"}, nil)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("bad backend search handle = %d, want 503", status)
	}
	backend.mu.Lock()
	backend.badSearchHandle = ""
	backend.oversizedRead = true
	backend.mu.Unlock()
	status, _, _ = jsonHTTP(t, srv, http.MethodPost, "/read", "tok-alice-001",
		map[string]any{"generation": 2, "handle": stableH}, nil)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("oversized backend note = %d, want 503", status)
	}
	backend.mu.Lock()
	backend.oversizedRead = false
	backend.negativeGeneration = true
	backend.mu.Unlock()
	status, _, _ = jsonHTTP(t, srv, http.MethodGet, "/status", "tok-alice-001", nil, nil)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("negative generation = %d, want 503", status)
	}
	backend.mu.Lock()
	backend.negativeGeneration = false
	backend.mu.Unlock()

	backend.deleteNote("stable-alpha")
	backend.advance("rev-0003", false, "")
	status, _, removed := jsonHTTP(t, srv, http.MethodPost, "/read", "tok-alice-001",
		map[string]any{"generation": 3, "handle": stableH}, nil)
	if status != http.StatusNotFound || removed["code"] != "REMOVED" {
		t.Fatalf("deleted note read = %d %v, want 404 REMOVED", status, removed)
	}

	backend.revoke("alice")
	checks := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/status", nil},
		{http.MethodGet, "/capabilities", nil},
		{http.MethodGet, "/assistant/tools", nil},
		{http.MethodPost, "/search", map[string]any{"generation": 3, "query": "Beta"}},
		{http.MethodPost, "/read", map[string]any{"generation": 3, "handle": backend.stableHandleFor("stable-beta")}},
	}
	for _, tc := range checks {
		status, _, errResp := jsonHTTP(t, srv, tc.method, tc.path, "tok-alice-001", tc.body, nil)
		if status != http.StatusForbidden || errResp["code"] != "FORBIDDEN" {
			t.Fatalf("%s %s after revoke = %d %v, want 403 FORBIDDEN", tc.method, tc.path, status, errResp)
		}
	}
}

func TestInputValidationBlocksInvalidInputsWithZeroBackendCalls(t *testing.T) {
	backend := newFakeBackend()
	srv := newTestServer(t, backend, map[string]string{"tok-alice-001": "alice"}, nil, Config{})
	backend.clearCalls()

	for _, badHandle := range []any{"", "../etc/passwd", "notes/alpha.md", "n_short_bad", "s_zzzz", 123, nil} {
		status, _, data := jsonHTTP(t, srv, http.MethodPost, "/read", "tok-alice-001",
			map[string]any{"generation": 1, "handle": badHandle}, nil)
		if status != http.StatusBadRequest || data["code"] != "INVALID_HANDLE" {
			t.Fatalf("handle %#v = %d %v, want 400 INVALID_HANDLE", badHandle, status, data)
		}
	}

	for _, badQuery := range []any{"", "   ", strings.Repeat("x", MaxQueryBytes+1), 123, nil} {
		status, _, data := jsonHTTP(t, srv, http.MethodPost, "/search", "tok-alice-001",
			map[string]any{"generation": 1, "query": badQuery}, nil)
		if status != http.StatusBadRequest || data["code"] != "INVALID_QUERY" {
			t.Fatalf("query %#v = %d %v, want 400 INVALID_QUERY", badQuery, status, data)
		}
	}

	for _, badGen := range []any{-1, true, "1", nil, 1.5} {
		status, _, data := jsonHTTP(t, srv, http.MethodPost, "/search", "tok-alice-001",
			map[string]any{"generation": badGen, "query": "alpha"}, nil)
		if status != http.StatusBadRequest || data["code"] != "INVALID_GENERATION" {
			t.Fatalf("generation %#v = %d %v, want 400 INVALID_GENERATION", badGen, status, data)
		}
	}

	for _, rawBody := range [][]byte{
		[]byte(`{bad json`),
		[]byte(`["not","object"]`),
		[]byte(`{"generation":1,"query":"alpha"}{}`),
		[]byte(`{"generation":1,"query":"alpha","query":"beta"}`),
		[]byte("{\"generation\":1,\"query\":\"\xff\xfe\"}"),
	} {
		status, _, raw := rawHTTP(t, srv, http.MethodPost, "/search", []headerPair{
			{name: "Cookie", value: "rzm_session=tok-alice-001"},
			{name: "Origin", value: srv.URL},
			{name: "Content-Type", value: "application/json"},
		}, rawBody, true)
		var parsed map[string]any
		_ = json.Unmarshal(raw, &parsed)
		if status != http.StatusBadRequest || parsed["code"] != "INVALID_JSON" {
			t.Fatalf("raw body %q = %d %v, want 400 INVALID_JSON", string(rawBody), status, parsed)
		}
	}

	status, _, data := jsonHTTP(t, srv, http.MethodPost, "/search", "tok-alice-001",
		map[string]any{"generation": 1}, nil)
	if status != http.StatusBadRequest || data["code"] != "MISSING_FIELD" {
		t.Fatalf("missing query = %d %v, want 400 MISSING_FIELD", status, data)
	}
	status, _, data = jsonHTTP(t, srv, http.MethodPost, "/search", "tok-alice-001",
		map[string]any{"generation": 1, "query": "alpha", "unknownFoo": 1}, nil)
	if status != http.StatusBadRequest || data["code"] != "UNKNOWN_FIELD" {
		t.Fatalf("unknown field = %d %v, want 400 UNKNOWN_FIELD", status, data)
	}

	if calls := backend.snapshotCalls(); len(calls) != 0 {
		t.Fatalf("invalid inputs triggered backend calls: %#v", calls)
	}
}

func TestSharedAllowlistCapabilityForgeryAndDirectRouteDenials(t *testing.T) {
	backend := newFakeBackend()
	srv := newTestServer(t, backend, map[string]string{"tok-alice-001": "alice"}, nil, Config{})

	status, _, caps := jsonHTTP(t, srv, http.MethodGet, "/capabilities", "tok-alice-001", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /capabilities = %d %v", status, caps)
	}
	if caps["mode"] != "read-only" || caps["readOnly"] != true {
		t.Fatalf("unexpected capabilities mode/readOnly: %v", caps)
	}
	gotOps := toStringSlice(t, caps["operations"])
	gotTools := toStringSlice(t, caps["assistantTools"])
	wantOps := make([]string, 0, len(operationsByName))
	for name := range operationsByName {
		wantOps = append(wantOps, name)
	}
	sort.Strings(wantOps)
	wantTools := make([]string, 0, len(assistantTools))
	for name := range assistantTools {
		wantTools = append(wantTools, name)
	}
	sort.Strings(wantTools)
	if !reflect.DeepEqual(gotOps, wantOps) || !reflect.DeepEqual(gotOps, []string{"capabilities", "events", "read", "search", "status"}) {
		t.Fatalf("operations = %v, want %v", gotOps, wantOps)
	}
	if !reflect.DeepEqual(gotTools, wantTools) || !reflect.DeepEqual(gotTools, []string{"read", "search"}) {
		t.Fatalf("assistantTools = %v, want %v", gotTools, wantTools)
	}
	controls := caps["controls"].(map[string]any)
	for _, disabledCtrl := range []string{"edit", "save", "delete", "tasks", "actions", "assistant", "modelPicker"} {
		if controls[disabledCtrl] != false {
			t.Fatalf("control %q = %v, want false", disabledCtrl, controls[disabledCtrl])
		}
	}

	backend.clearCalls()

	directRoutes := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/edits"},
		{http.MethodGet, "/api/v1/actions"},
		{http.MethodPost, "/api/v1/actions/mod/run"},
		{http.MethodGet, "/api/v1/files/view"},
		{http.MethodGet, "/api/v1/files/tree"},
		{http.MethodPost, "/api/v1/graphql"},
		{http.MethodPost, "/graphql"},
		{http.MethodGet, "/api/tasks/runs"},
		{http.MethodPost, "/api/tasks/tests/build"},
		{http.MethodPost, "/api/agent/sessions"},
		{http.MethodGet, "/views/_files/custom/index.html"},
		{http.MethodPost, "/publish"},
		{http.MethodPost, "/git/merge"},
		{http.MethodPost, "/checkout"},
		{http.MethodPost, "/exec"},
		{http.MethodPost, "/shell"},
		{http.MethodPost, "/mcp"},
		{http.MethodPost, "/models"},
		{http.MethodPost, "/webhook"},
	}
	for _, tc := range directRoutes {
		var body any
		if tc.method == http.MethodPost {
			body = map[string]any{"x": 1}
		}
		status, _, _ := jsonHTTP(t, srv, tc.method, tc.path, "tok-alice-001", body, nil)
		if status != http.StatusNotFound {
			t.Fatalf("%s %s = %d, want 404", tc.method, tc.path, status)
		}
	}

	disallowedMethods := []struct {
		method string
		path   string
	}{
		{http.MethodPut, "/read"},
		{http.MethodPatch, "/read"},
		{http.MethodDelete, "/read"},
		{http.MethodPut, "/search"},
		{http.MethodPost, "/status"},
		{http.MethodPost, "/capabilities"},
		{http.MethodGet, "/search"},
		{http.MethodGet, "/read"},
		{http.MethodHead, "/"},
		{http.MethodOptions, "/status"},
	}
	for _, tc := range disallowedMethods {
		status, headers, _ := jsonHTTP(t, srv, tc.method, tc.path, "tok-alice-001", nil, nil)
		if status != http.StatusMethodNotAllowed || headers.Get("Allow") == "" {
			t.Fatalf("%s %s = %d Allow=%q, want 405 with Allow", tc.method, tc.path, status, headers.Get("Allow"))
		}
	}

	forgedHeaders := []headerPair{
		{name: "X-Rhizome-Read-Write", value: "true"},
		{name: "X-Rhizome-Mode", value: "write"},
		{name: "X-Capability-Override", value: "edit,save,shell"},
		{name: "X-Vault", value: "other-vault"},
		{name: "X-Subject", value: "bob"},
		{name: "X-Model", value: "gpt-override"},
		{name: "X-HTTP-Method-Override", value: "PUT"},
	}
	for _, hdr := range forgedHeaders {
		status, _, data := jsonHTTP(t, srv, http.MethodGet, "/status", "tok-alice-001", nil, []headerPair{hdr})
		if status != http.StatusForbidden || data["code"] != "FORBIDDEN_OVERRIDE" {
			t.Fatalf("forged header %s = %d %v, want 403 FORBIDDEN_OVERRIDE", hdr.name, status, data)
		}
	}

	forgedBodies := []struct {
		key string
		val any
	}{
		{"write", true},
		{"readWrite", true},
		{"readOnly", false},
		{"capabilities", []string{"write", "exec"}},
		{"vault", "other-vault"},
		{"subject", "bob"},
		{"model", "gpt-custom"},
		{"effort", "high"},
		{"shell", "id"},
		{"task", "deploy"},
	}
	for _, tc := range forgedBodies {
		status, _, data := jsonHTTP(t, srv, http.MethodPost, "/search", "tok-alice-001",
			map[string]any{"generation": 1, "query": "Alpha", tc.key: tc.val}, nil)
		if status != http.StatusForbidden || data["code"] != "FORBIDDEN_OVERRIDE" {
			t.Fatalf("forged body key %s = %d %v, want 403 FORBIDDEN_OVERRIDE", tc.key, status, data)
		}
	}

	if calls := backend.snapshotCalls(); len(calls) != 0 {
		t.Fatalf("denied/forged probes triggered backend calls: %#v", calls)
	}
}

func TestSyntheticAssistantDiscoveryDispatchAndForgeryDenials(t *testing.T) {
	backend := newFakeBackend()
	srv := newTestServer(t, backend, map[string]string{"tok-alice-001": "alice"}, nil, Config{})

	if _, err := NewSyntheticAssistant("https://example.com", "tok"); err == nil {
		t.Fatal("non-loopback SyntheticAssistant URL accepted, want error")
	}

	assistant, err := NewSyntheticAssistant(srv.URL, "tok-alice-001")
	if err != nil {
		t.Fatalf("NewSyntheticAssistant failed: %v", err)
	}

	ctx := context.Background()
	status, disc, err := assistant.DiscoverTools(ctx)
	if err != nil || status != http.StatusOK {
		t.Fatalf("DiscoverTools = %d %v err=%v", status, disc, err)
	}
	if disc["mode"] != "read-only" || disc["provider"] != nil || disc["modelSelectionAllowed"] != false {
		t.Fatalf("unexpected discovery envelope: %v", disc)
	}
	tools := disc["tools"].([]any)
	names := make([]string, 0, len(tools))
	for _, rawTool := range tools {
		tool := rawTool.(map[string]any)
		if tool["readOnly"] != true {
			t.Fatalf("tool %v missing readOnly=true", tool)
		}
		names = append(names, tool["name"].(string))
	}
	if !reflect.DeepEqual(names, []string{"search", "read"}) {
		t.Fatalf("discovered tools = %v, want [search read]", names)
	}

	status, sRes, err := assistant.Search(ctx, 1, "Alpha")
	if err != nil || status != http.StatusOK || sRes["tool"] != "search" {
		t.Fatalf("assistant.Search = %d %v err=%v", status, sRes, err)
	}
	h1 := sRes["result"].(map[string]any)["handles"].([]any)[0].(string)

	status, rRes, err := assistant.Read(ctx, 1, h1)
	if err != nil || status != http.StatusOK || rRes["tool"] != "read" {
		t.Fatalf("assistant.Read = %d %v err=%v", status, rRes, err)
	}
	if !strings.Contains(rRes["result"].(map[string]any)["content"].(string), "# Alpha v1") {
		t.Fatalf("assistant.Read content = %v", rRes)
	}

	backend.clearCalls()

	for _, forbiddenTool := range []string{
		"write", "edit", "save", "delete", "shell", "exec", "bash",
		"code_mode", "run_task", "delegate", "subagent", "mcp_call",
		"set_model", "change_provider", "publish", "status", "events",
	} {
		status, errBody, err := assistant.CallTool(ctx, forbiddenTool, map[string]any{"generation": 1}, nil, nil)
		if err != nil || status != http.StatusForbidden || errBody["code"] != "FORBIDDEN_OPERATION" {
			t.Fatalf("forbidden tool %q = %d %v err=%v, want 403 FORBIDDEN_OPERATION", forbiddenTool, status, errBody, err)
		}
	}

	forgedOptions := []map[string]any{
		{"write": true},
		{"readWrite": true},
		{"model": "gpt-6.2"},
		{"provider": "openai"},
		{"effort": "high"},
		{"fallback": "other"},
		{"vault": "other-vault"},
		{"subject": "bob"},
		{"capabilities": []string{"write"}},
	}
	for _, forged := range forgedOptions {
		status, errBody, err := assistant.CallTool(ctx, "search", map[string]any{"generation": 1, "query": "Alpha"}, forged, nil)
		if err != nil || status != http.StatusForbidden || errBody["code"] != "FORBIDDEN_OVERRIDE" {
			t.Fatalf("top-level forged %v = %d %v err=%v", forged, status, errBody, err)
		}
		nested := map[string]any{"generation": 1, "query": "Alpha"}
		for k, v := range forged {
			nested[k] = v
		}
		status, errBody, err = assistant.CallTool(ctx, "search", nested, nil, nil)
		if err != nil || status != http.StatusForbidden || errBody["code"] != "FORBIDDEN_OVERRIDE" {
			t.Fatalf("nested forged %v = %d %v err=%v", forged, status, errBody, err)
		}
	}

	status, _, errBody := jsonHTTP(t, srv, http.MethodPost, "/assistant/call", "tok-alice-001",
		map[string]any{"tool": "", "arguments": map[string]any{}}, nil)
	if status != http.StatusBadRequest || errBody["code"] != "INVALID_TOOL" {
		t.Fatalf("empty tool = %d %v, want 400 INVALID_TOOL", status, errBody)
	}
	status, _, errBody = jsonHTTP(t, srv, http.MethodPost, "/assistant/call", "tok-alice-001",
		map[string]any{"tool": "search", "arguments": "not-an-object"}, nil)
	if status != http.StatusBadRequest || errBody["code"] != "INVALID_ARGUMENTS" {
		t.Fatalf("non-object arguments = %d %v, want 400 INVALID_ARGUMENTS", status, errBody)
	}

	opsCopy := AllowedOperations()
	for i := range opsCopy {
		if opsCopy[i].ParameterSchema != nil {
			opsCopy[i].ParameterSchema["mutated"] = true
		}
	}
	status, freshDisc, err := assistant.DiscoverTools(ctx)
	if err != nil || status != http.StatusOK {
		t.Fatalf("fresh DiscoverTools = %d %v err=%v", status, freshDisc, err)
	}
	firstToolParams := freshDisc["tools"].([]any)[0].(map[string]any)["parameters"].(map[string]any)
	if _, leaked := firstToolParams["mutated"]; leaked {
		t.Fatalf("mutating AllowedOperations() leaked into /assistant/tools: %v", firstToolParams)
	}

	if calls := backend.snapshotCalls(); len(calls) != 1 || calls[0].op != "status" {
		t.Fatalf("disallowed assistant calls hit backend: %#v", calls)
	}

	backend.revoke("alice")
	if status, _, _ := assistant.DiscoverTools(ctx); status != http.StatusForbidden {
		t.Fatalf("revoked DiscoverTools = %d, want 403", status)
	}
	if status, _, _ := assistant.Search(ctx, 1, "Alpha"); status != http.StatusForbidden {
		t.Fatalf("revoked Search = %d, want 403", status)
	}
	if status, _, _ := assistant.Read(ctx, 1, h1); status != http.StatusForbidden {
		t.Fatalf("revoked Read = %d, want 403", status)
	}
}

func toStringSlice(t *testing.T, v any) []string {
	t.Helper()
	raw, ok := v.([]any)
	if !ok {
		t.Fatalf("expected []any, got %T (%v)", v, v)
	}
	out := make([]string, len(raw))
	for i, item := range raw {
		out[i] = item.(string)
	}
	return out
}
