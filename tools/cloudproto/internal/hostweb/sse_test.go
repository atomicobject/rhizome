package hostweb

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

type sseClient struct {
	conn net.Conn
	resp *http.Response
	br   *bufio.Reader
}

func openSSE(t *testing.T, srv *Server, token string, extraHeaders []headerPair) *sseClient {
	t.Helper()
	hostPort := serverHostPort(t, srv)
	conn, err := net.DialTimeout("tcp4", hostPort, 5*time.Second)
	if err != nil {
		t.Fatalf("dial SSE %s: %v", hostPort, err)
	}
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	var req strings.Builder
	fmt.Fprintf(&req, "GET /events HTTP/1.1\r\nHost: %s\r\n", hostPort)
	if token != "" {
		fmt.Fprintf(&req, "Cookie: %s=%s\r\n", SessionCookieName, token)
	}
	for _, h := range extraHeaders {
		fmt.Fprintf(&req, "%s: %s\r\n", h.name, h.value)
	}
	req.WriteString("\r\n")
	if _, err := conn.Write([]byte(req.String())); err != nil {
		conn.Close()
		t.Fatalf("write SSE request: %v", err)
	}

	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		conn.Close()
		t.Fatalf("read SSE response: %v", err)
	}
	return &sseClient{conn: conn, resp: resp, br: bufio.NewReader(resp.Body)}
}

func (c *sseClient) close() {
	if c.conn != nil {
		_ = c.conn.Close()
	}
	if c.resp != nil {
		_ = c.resp.Body.Close()
	}
}

func (c *sseClient) readEvent(t *testing.T, includeComments bool) (map[string]string, bool) {
	t.Helper()
	_ = c.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	event := make(map[string]string)
	var dataLines []string
	for {
		line, err := c.br.ReadString('\n')
		if len(line) == 0 && err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				t.Fatalf("timed out waiting for SSE event or EOF: %v", err)
			}
			return nil, false
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			if len(event) > 0 || len(dataLines) > 0 {
				event["data"] = strings.Join(dataLines, "\n")
				return event, true
			}
			if err != nil {
				return nil, false
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			if includeComments {
				event["comment"] = strings.TrimSpace(line[1:])
				return event, true
			}
			continue
		}
		field, val, _ := strings.Cut(line, ":")
		val = strings.TrimPrefix(val, " ")
		if field == "data" {
			dataLines = append(dataLines, val)
		} else {
			event[field] = val
		}
	}
}

func TestSSEInvalidationReconnectAndPerSubscriberRevocation(t *testing.T) {
	backend := newFakeBackend()
	srv := newTestServer(t, backend, map[string]string{
		"tok-alice-001": "alice",
		"tok-bob-002":   "bob",
	}, nil, Config{})

	status, _, _ := rawHTTP(t, srv, http.MethodGet, "/events", nil, nil, true)
	if status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /events = %d, want 401", status)
	}

	alice := openSSE(t, srv, "tok-alice-001", nil)
	defer alice.close()
	bob := openSSE(t, srv, "tok-bob-002", nil)
	defer bob.close()

	if alice.resp.StatusCode != http.StatusOK || !strings.Contains(alice.resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("alice /events status=%d ct=%q", alice.resp.StatusCode, alice.resp.Header.Get("Content-Type"))
	}
	if bob.resp.StatusCode != http.StatusOK {
		t.Fatalf("bob /events status=%d", bob.resp.StatusCode)
	}

	evA0, okA := alice.readEvent(t, false)
	evB0, okB := bob.readEvent(t, false)
	if !okA || !okB {
		t.Fatalf("missing initial SSE frames: okA=%v okB=%v", okA, okB)
	}
	if evA0["event"] != "status" || evA0["id"] != "1" || evA0["retry"] != "500" {
		t.Fatalf("unexpected initial alice event: %v", evA0)
	}
	if evB0["event"] != "status" || evB0["id"] != "1" {
		t.Fatalf("unexpected initial bob event: %v", evB0)
	}
	var payloadA0 map[string]any
	if err := json.Unmarshal([]byte(evA0["data"]), &payloadA0); err != nil {
		t.Fatalf("unmarshal SSE data: %v", err)
	}
	if len(payloadA0) != 4 {
		t.Fatalf("expected 4 status keys in SSE data, got %v", payloadA0)
	}
	for _, forbiddenLeak := range []string{"alpha.md", "First published"} {
		if strings.Contains(evA0["data"], forbiddenLeak) {
			t.Fatalf("SSE data leaked %q: %s", forbiddenLeak, evA0["data"])
		}
	}

	backend.setStale(true, "indexer busy")
	evA1, okA := alice.readEvent(t, false)
	evB1, okB := bob.readEvent(t, false)
	if !okA || !okB {
		t.Fatalf("missing stale SSE frames: okA=%v okB=%v", okA, okB)
	}
	if evA1["event"] != "revision" {
		t.Fatalf("stale transition event = %q, want revision", evA1["event"])
	}
	var staleA, staleB map[string]any
	_ = json.Unmarshal([]byte(evA1["data"]), &staleA)
	_ = json.Unmarshal([]byte(evB1["data"]), &staleB)
	if staleA["stale"] != true || staleA["reason"] != "indexer busy" || staleB["stale"] != true {
		t.Fatalf("unexpected stale SSE data: a=%v b=%v", staleA, staleB)
	}

	backend.revoke("bob")
	backend.advance("rev-0002", false, "")

	evA2, okA := alice.readEvent(t, false)
	if !okA || evA2["event"] != "revision" || evA2["id"] != "2" {
		t.Fatalf("alice gen 2 event = %v ok=%v", evA2, okA)
	}
	var gen2A map[string]any
	_ = json.Unmarshal([]byte(evA2["data"]), &gen2A)
	if gen2A["generation"] != float64(2) {
		t.Fatalf("alice gen 2 data = %v", gen2A)
	}

	if evBAfter, okB := bob.readEvent(t, false); okB {
		t.Fatalf("revoked bob received post-revocation event: %v", evBAfter)
	}

	recon := openSSE(t, srv, "tok-alice-001", []headerPair{{name: "Last-Event-ID", value: "1"}})
	defer recon.close()
	if recon.resp.StatusCode != http.StatusOK {
		t.Fatalf("reconnect status = %d", recon.resp.StatusCode)
	}
	evR, okR := recon.readEvent(t, false)
	if !okR || evR["event"] != "revision" || evR["id"] != "2" {
		t.Fatalf("reconnect event = %v ok=%v, want revision id=2", evR, okR)
	}

	status, _, errResp := jsonHTTP(t, srv, http.MethodGet, "/events", "tok-bob-002", nil, nil)
	if status != http.StatusForbidden || errResp["code"] != "FORBIDDEN" {
		t.Fatalf("revoked /events = %d %v, want 403 FORBIDDEN", status, errResp)
	}
}

func TestSSEHeartbeatRecheckAndSessionRevocation(t *testing.T) {
	backend := newFakeBackend()
	srv := newTestServer(t, backend, map[string]string{
		"tok-alice-001": "alice",
		"tok-bob-002":   "bob",
	}, nil, Config{
		PollInterval:      25 * time.Millisecond,
		HeartbeatInterval: 90 * time.Millisecond,
	})

	alice := openSSE(t, srv, "tok-alice-001", nil)
	defer alice.close()
	bob := openSSE(t, srv, "tok-bob-002", nil)
	defer bob.close()

	if _, ok := alice.readEvent(t, false); !ok {
		t.Fatal("alice missing initial event")
	}
	if _, ok := bob.readEvent(t, false); !ok {
		t.Fatal("bob missing initial event")
	}

	hb, ok := alice.readEvent(t, true)
	if !ok || hb["comment"] != "heartbeat" {
		t.Fatalf("expected heartbeat comment, got %v ok=%v", hb, ok)
	}

	backend.mu.Lock()
	backend.suppressChanged = true
	backend.mu.Unlock()
	backend.revoke("bob")

	if ev, ok := bob.readEvent(t, false); ok {
		t.Fatalf("revoked bob received event during suppressed Changed: %v", ev)
	}

	srv.RevokeSession("tok-alice-001")
	if ev, ok := alice.readEvent(t, false); ok {
		t.Fatalf("logged-out alice received event: %v", ev)
	}
}

func TestSSESubscriberCapDisconnectReleaseAndShutdownDoesNotHang(t *testing.T) {
	backend := newFakeBackend()
	srv := newTestServer(t, backend, map[string]string{"tok": "alice"}, nil, Config{
		PollInterval:   30 * time.Millisecond,
		MaxSubscribers: 1,
	})

	sub1 := openSSE(t, srv, "tok", nil)
	if sub1.resp.StatusCode != http.StatusOK {
		sub1.close()
		t.Fatalf("sub1 status = %d, want 200", sub1.resp.StatusCode)
	}
	if _, ok := sub1.readEvent(t, false); !ok {
		sub1.close()
		t.Fatal("sub1 missing initial event")
	}

	status2, _, err2 := jsonHTTP(t, srv, http.MethodGet, "/events", "tok", nil, nil)
	if status2 != http.StatusServiceUnavailable || err2["code"] != "TOO_MANY_SUBSCRIBERS" {
		sub1.close()
		t.Fatalf("2nd subscriber = %d %v, want 503 TOO_MANY_SUBSCRIBERS", status2, err2)
	}

	sub1.close()
	var sub2 *sseClient
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cand := openSSE(t, srv, "tok", nil)
		if cand.resp.StatusCode == http.StatusOK {
			sub2 = cand
			break
		}
		cand.close()
		time.Sleep(25 * time.Millisecond)
	}
	if sub2 == nil {
		t.Fatal("subscriber slot was not released after disconnect")
	}
	defer sub2.close()
	if _, ok := sub2.readEvent(t, false); !ok {
		t.Fatal("sub2 missing initial event")
	}

	t0 := time.Now()
	if err := srv.Close(); err != nil {
		t.Fatalf("Close with active SSE failed: %v", err)
	}
	if elapsed := time.Since(t0); elapsed >= 2*time.Second {
		t.Fatalf("Close took %s with active SSE, want < 2s", elapsed)
	}
}

func TestSSEBackendPanicIsolatesSubscriberAndReleasesSlot(t *testing.T) {
	backend := newFakeBackend()
	srv := newTestServer(t, backend, map[string]string{"tok": "alice"}, nil, Config{
		PollInterval:   30 * time.Millisecond,
		MaxSubscribers: 1,
	})

	sub := openSSE(t, srv, "tok", nil)
	defer sub.close()
	if _, ok := sub.readEvent(t, false); !ok {
		t.Fatal("missing initial event")
	}

	backend.mu.Lock()
	backend.panicStatus = true
	backend.mu.Unlock()

	if ev, ok := sub.readEvent(t, false); ok {
		t.Fatalf("panicking backend emitted event: %v", ev)
	}

	backend.mu.Lock()
	backend.panicStatus = false
	backend.mu.Unlock()

	var sub2 *sseClient
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cand := openSSE(t, srv, "tok", nil)
		if cand.resp.StatusCode == http.StatusOK {
			sub2 = cand
			break
		}
		cand.close()
		time.Sleep(25 * time.Millisecond)
	}
	if sub2 == nil {
		t.Fatal("subscriber slot leaked after backend panic")
	}
	sub2.close()
}
