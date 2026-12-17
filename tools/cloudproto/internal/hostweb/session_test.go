package hostweb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type resultHookBackend struct {
	*fakeBackend
	beforeReturn func()
}

func (b *resultHookBackend) Status(ctx context.Context, subject string) (hosted.Status, error) {
	result, err := b.fakeBackend.Status(ctx, subject)
	b.beforeReturn()
	return result, err
}

func (b *resultHookBackend) Read(ctx context.Context, subject string, generation int64, handle string) ([]byte, error) {
	result, err := b.fakeBackend.Read(ctx, subject, generation, handle)
	b.beforeReturn()
	return result, err
}

func (b *resultHookBackend) Search(ctx context.Context, subject string, generation int64, query string) ([]string, error) {
	result, err := b.fakeBackend.Search(ctx, subject, generation, query)
	b.beforeReturn()
	return result, err
}

func sessionTestServer(backend hosted.Backend) *Server {
	return &Server{
		backend:           backend,
		sessions:          newSessionStore(map[string]string{"first": "alice", "peer": "alice"}),
		expectedHost:      "127.0.0.1:8000",
		expectedOrigin:    "http://127.0.0.1:8000",
		subscribers:       make(chan struct{}, 1),
		pollInterval:      time.Millisecond,
		heartbeatInterval: time.Hour,
	}
}

func sessionRequest(s *Server, token, path, body string) *http.Request {
	method := http.MethodGet
	if body != "" {
		method = http.MethodPost
	}
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = s.expectedHost
	r.RemoteAddr = "127.0.0.1:50000"
	r.Header.Set("Cookie", SessionCookieName+"="+token)
	r.Header.Set("Origin", s.expectedOrigin)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Content-Length", strconv.Itoa(len(body)))
	return r
}

func TestRevocationBeforeResult(t *testing.T) {
	read := `{"generation":1,"handle":"` + newFakeBackend().stableHandleFor("stable-alpha") + `"}`
	search := `{"generation":1,"query":"Alpha"}`
	for _, tt := range []struct{ path, body string }{
		{"/status", ""},
		{"/capabilities", ""},
		{"/assistant/tools", ""},
		{"/events", ""},
		{"/read", read},
		{"/search", search},
		{"/assistant/call", `{"tool":"read","arguments":` + read + `}`},
		{"/assistant/call", `{"tool":"search","arguments":` + search + `}`},
	} {
		t.Run(tt.path, func(t *testing.T) {
			b := &resultHookBackend{fakeBackend: newFakeBackend()}
			s := sessionTestServer(b)
			b.beforeReturn = func() { s.RevokeSession("first") }
			got := httptest.NewRecorder()
			s.ServeHTTP(got, sessionRequest(s, "first", tt.path, tt.body))
			if len(b.snapshotCalls()) != 1 {
				t.Fatal("expected one backend call")
			}
			denied := httptest.NewRecorder()
			s.ServeHTTP(denied, sessionRequest(s, "first", "/status", ""))
			if denied.Code != http.StatusUnauthorized || got.Code != denied.Code || got.Body.String() != denied.Body.String() {
				t.Fatalf("in-flight response = %d %s, expected same denial as the next request", got.Code, got.Body.String())
			}
			peer := httptest.NewRecorder()
			s.ServeHTTP(peer, sessionRequest(s, "peer", "/status", ""))
			if peer.Code != http.StatusOK {
				t.Fatalf("other session for same subject = %d", peer.Code)
			}
		})
	}
}

// Stall after committing headers so logout lands between two HTTP operations.
type stalledHeaders struct {
	*httptest.ResponseRecorder
	started chan struct{}
	resume  chan struct{}
}

func (w *stalledHeaders) WriteHeader(code int) {
	w.ResponseRecorder.WriteHeader(code)
	close(w.started)
	<-w.resume
}

func TestRevocationDuringHeaders(t *testing.T) {
	for _, path := range []string{"/status", "/events"} {
		t.Run(path, func(t *testing.T) {
			s := sessionTestServer(newFakeBackend())
			w := &stalledHeaders{httptest.NewRecorder(), make(chan struct{}), make(chan struct{})}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			done := make(chan struct{})
			go func() {
				defer close(done)
				s.ServeHTTP(w, sessionRequest(s, "first", path, "").WithContext(ctx))
			}()
			select {
			case <-w.started:
			case <-ctx.Done():
				close(w.resume)
				t.Fatal("headers never started")
			}
			revoked := make(chan struct{})
			go func() {
				s.RevokeSession("first")
				close(revoked)
			}()
			select {
			case <-revoked:
				close(w.resume)
			case <-ctx.Done():
				close(w.resume)
				t.Fatal("logout blocked on response writer")
			}
			select {
			case <-done:
			case <-ctx.Done():
				t.Fatal("handler failed to return")
			}
			if w.Code != http.StatusOK || w.Body.Len() != 0 || w.Flushed {
				t.Fatalf("expected only committed headers, got %d %q flushed=%v", w.Code, w.Body.String(), w.Flushed)
			}
		})
	}
}

func TestRevocationDuringStreamRecheck(t *testing.T) {
	for _, event := range []string{"heartbeat", "revision"} {
		t.Run(event, func(t *testing.T) {
			b := &resultHookBackend{fakeBackend: newFakeBackend()}
			s := sessionTestServer(b)
			if event == "heartbeat" {
				s.heartbeatInterval = time.Nanosecond
			}
			calls := 0
			b.beforeReturn = func() {
				calls++
				switch calls {
				case 1:
					if event == "revision" {
						b.advance("next", false, "")
					}
				case 2:
					s.RevokeSession("first")
					// Simulate reissuing the same token to the same subject.
					s.sessions.mu.Lock()
					s.sessions.sessions["first"] = &session{subject: "alice", revoked: make(chan struct{})}
					s.sessions.mu.Unlock()
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			w := httptest.NewRecorder()
			s.ServeHTTP(w, sessionRequest(s, "first", "/events", "").WithContext(ctx))
			body := w.Body.String()
			if ctx.Err() != nil || calls != 2 || !strings.Contains(body, "event: status") || strings.Count(body, "\n\n") != 1 {
				t.Fatalf("expected only initial status, got %q after %d calls", body, calls)
			}
		})
	}
}
