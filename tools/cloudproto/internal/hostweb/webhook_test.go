package hostweb

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestOptionalWebhookReceivesExactRawBodyAndHeaders(t *testing.T) {
	backend := newFakeBackend()
	secret := []byte("test-webhook-secret")

	type delivery struct {
		headers http.Header
		body    []byte
	}
	var mu sync.Mutex
	var received []delivery
	panicNext := false

	webhook := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		shouldPanic := panicNext
		panicNext = false
		mu.Unlock()
		if shouldPanic {
			panic("secret-webhook-panic-token")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		received = append(received, delivery{headers: r.Header.Clone(), body: body})
		mu.Unlock()

		mac := hmac.New(sha256.New, secret)
		mac.Write(body)
		expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		if !hmac.Equal([]byte(r.Header.Get("X-Hub-Signature-256")), []byte(expected)) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"status":403}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"status":202}`))
	})

	srv := newTestServer(t, backend, map[string]string{"tok": "alice"}, webhook, Config{})

	rawPayload := []byte(`{"ref":"refs/heads/main","after":"deadbeef"}`)
	mac := hmac.New(sha256.New, secret)
	mac.Write(rawPayload)
	goodSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	status, headers, body := rawHTTP(t, srv, http.MethodPost, "/webhook", []headerPair{
		{name: "Content-Type", value: "application/json"},
		{name: "X-GitHub-Event", value: "push"},
		{name: "X-GitHub-Delivery", value: "deliv-1"},
		{name: "x-hub-signature-256", value: goodSig},
	}, rawPayload, true)
	if status != http.StatusAccepted {
		t.Fatalf("valid webhook = %d %q, want 202", status, string(body))
	}
	if headers.Get("X-Frame-Options") != "DENY" || headers.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("webhook missing security headers: %v", headers)
	}
	var respObj map[string]any
	if err := json.Unmarshal(body, &respObj); err != nil || respObj["status"] != float64(202) {
		t.Fatalf("webhook body = %q", string(body))
	}
	mu.Lock()
	if len(received) != 1 {
		mu.Unlock()
		t.Fatalf("received len = %d, want 1", len(received))
	}
	got := received[0]
	mu.Unlock()
	if string(got.body) != string(rawPayload) {
		t.Fatalf("webhook raw body = %q, want %q", string(got.body), string(rawPayload))
	}
	if got.headers.Get("x-github-event") != "push" || got.headers.Get("X-GitHub-Delivery") != "deliv-1" {
		t.Fatalf("unexpected webhook headers: %v", got.headers)
	}

	status, _, _ = rawHTTP(t, srv, http.MethodPost, "/webhook", []headerPair{
		{name: "X-Hub-Signature-256", value: "sha256=bad"},
	}, rawPayload, true)
	if status != http.StatusForbidden {
		t.Fatalf("bad webhook signature = %d, want 403", status)
	}

	status, headers, _ = rawHTTP(t, srv, http.MethodGet, "/webhook", nil, nil, true)
	if status != http.StatusMethodNotAllowed || headers.Get("Allow") != "POST" {
		t.Fatalf("GET /webhook = %d Allow=%q, want 405 POST", status, headers.Get("Allow"))
	}

	mu.Lock()
	before := len(received)
	mu.Unlock()
	status, _, _ = rawHTTP(t, srv, http.MethodPost, "/webhook", []headerPair{
		{name: "Origin", value: "http://evil.example"},
		{name: "X-Hub-Signature-256", value: goodSig},
	}, rawPayload, true)
	if status != http.StatusForbidden {
		t.Fatalf("cross-origin webhook = %d, want 403", status)
	}

	status, _, _ = rawHTTP(t, srv, http.MethodPost, "/webhook", []headerPair{
		{name: "Content-Length", value: strconv.Itoa(MaxWebhookBodyBytes + 1)},
	}, nil, true)
	if status != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized webhook = %d, want 413", status)
	}

	status, _, _ = rawHTTP(t, srv, http.MethodPost, "/webhook", []headerPair{
		{name: "Transfer-Encoding", value: "chunked"},
	}, []byte("0\r\n\r\n"), true)
	if status != http.StatusBadRequest {
		t.Fatalf("chunked webhook = %d, want 400", status)
	}

	mu.Lock()
	after := len(received)
	panicNext = true
	mu.Unlock()
	if after != before {
		t.Fatalf("rejected webhooks still invoked handler: before=%d after=%d", before, after)
	}

	status, _, body = rawHTTP(t, srv, http.MethodPost, "/webhook", []headerPair{
		{name: "Content-Type", value: "application/json"},
	}, rawPayload, true)
	var errObj map[string]any
	_ = json.Unmarshal(body, &errObj)
	if status != http.StatusInternalServerError || errObj["code"] != "WEBHOOK_ERROR" || strings.Contains(string(body), "secret-webhook-panic-token") {
		t.Fatalf("webhook panic = %d %q, want 500 WEBHOOK_ERROR without leak", status, string(body))
	}
}
