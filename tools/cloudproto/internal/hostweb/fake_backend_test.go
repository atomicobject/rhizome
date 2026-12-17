package hostweb

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

var _ hosted.Backend = (*fakeBackend)(nil)

type fakeNote struct {
	path    string
	content []byte
}

type backendCall struct {
	op         string
	subject    string
	generation int64
	arg        string
}

type fakeBackend struct {
	mu                   sync.Mutex
	generation           int64
	revision             string
	stale                bool
	reason               string
	allowedSubjects      map[string]bool
	notes                map[string]fakeNote
	calls                []backendCall
	forceStaleNextRead   int
	forceStaleNextSearch int
	forceStaleStatus     int
	suppressChanged      bool
	nextStatusErr        error
	nextSearchErr        error
	nextReadErr          error
	badSearchHandle      string
	oversizedRead        bool
	negativeGeneration   bool
	panicStatus          bool
}

func hex32(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:])[:32]
}

func newFakeBackend() *fakeBackend {
	b := &fakeBackend{
		generation:      1,
		revision:        "rev-0001",
		allowedSubjects: map[string]bool{"alice": true, "bob": true},
		notes:           make(map[string]fakeNote),
	}
	b.putNote("stable-alpha", "alpha.md", []byte("# Alpha v1\n\nFirst published note.\n"))
	b.putNote("stable-beta", "beta.md", []byte("# Beta v1\n\nSecond published note.\n"))
	return b
}

func (b *fakeBackend) stableID(name string) string {
	return hex32("stable:" + name)
}

func (b *fakeBackend) handleFor(name string, gen int64) string {
	b.mu.Lock()
	if gen == 0 {
		gen = b.generation
	}
	b.mu.Unlock()
	sid := b.stableID(name)
	oid := hex32(fmt.Sprintf("open:%d:%s", gen, sid))
	return fmt.Sprintf("n_%s_%s", oid, sid)
}

func (b *fakeBackend) stableHandleFor(name string) string {
	return "s_" + b.stableID(name)
}

func (b *fakeBackend) putNote(name, path string, content []byte) string {
	sid := b.stableID(name)
	cp := append([]byte(nil), content...)
	b.mu.Lock()
	b.notes[sid] = fakeNote{path: path, content: cp}
	b.mu.Unlock()
	return sid
}

func (b *fakeBackend) deleteNote(name string) {
	sid := b.stableID(name)
	b.mu.Lock()
	delete(b.notes, sid)
	b.mu.Unlock()
}

func (b *fakeBackend) advance(revision string, stale bool, reason string) int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.generation++
	if revision == "" {
		revision = fmt.Sprintf("rev-%04d", b.generation)
	}
	b.revision = revision
	b.stale = stale
	b.reason = reason
	return b.generation
}

func (b *fakeBackend) setStale(stale bool, reason string) {
	b.mu.Lock()
	b.stale = stale
	b.reason = reason
	b.mu.Unlock()
}

func (b *fakeBackend) revoke(subject string) {
	b.mu.Lock()
	delete(b.allowedSubjects, subject)
	b.mu.Unlock()
}

func (b *fakeBackend) allow(subject string) {
	b.mu.Lock()
	b.allowedSubjects[subject] = true
	b.mu.Unlock()
}

func (b *fakeBackend) clearCalls() {
	b.mu.Lock()
	b.calls = nil
	b.mu.Unlock()
}

func (b *fakeBackend) snapshotCalls() []backendCall {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]backendCall, len(b.calls))
	copy(out, b.calls)
	return out
}

func (b *fakeBackend) Status(_ context.Context, subject string) (hosted.Status, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, backendCall{op: "status", subject: subject})
	if b.panicStatus {
		panic("synthetic backend panic with secret:/private/key")
	}
	if !b.allowedSubjects[subject] {
		return hosted.Status{}, fmt.Errorf("%w: subject %q", hosted.ErrDenied, subject)
	}
	if b.nextStatusErr != nil {
		err := b.nextStatusErr
		b.nextStatusErr = nil
		return hosted.Status{}, err
	}
	if b.forceStaleStatus > 0 {
		b.forceStaleStatus--
		return hosted.Status{}, fmt.Errorf("%w: status temporarily stale", hosted.ErrStale)
	}
	gen := b.generation
	if b.negativeGeneration {
		gen = -1
	}
	return hosted.Status{
		Generation: gen,
		Revision:   b.revision,
		Stale:      b.stale,
		Reason:     b.reason,
	}, nil
}

func (b *fakeBackend) Changed(subject string, previous hosted.Status) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.suppressChanged {
		return false
	}
	if !b.allowedSubjects[subject] || b.forceStaleStatus > 0 || b.nextStatusErr != nil || b.panicStatus {
		return true
	}
	cur := hosted.Status{
		Generation: b.generation,
		Revision:   b.revision,
		Stale:      b.stale,
		Reason:     b.reason,
	}
	return cur != previous
}

func (b *fakeBackend) Search(_ context.Context, subject string, generation int64, query string) ([]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, backendCall{op: "search", subject: subject, generation: generation, arg: query})
	if !b.allowedSubjects[subject] {
		return nil, fmt.Errorf("%w: subject %q", hosted.ErrDenied, subject)
	}
	if b.nextSearchErr != nil {
		err := b.nextSearchErr
		b.nextSearchErr = nil
		return nil, err
	}
	if b.forceStaleNextSearch > 0 {
		b.forceStaleNextSearch--
		return nil, fmt.Errorf("%w: search stale", hosted.ErrStale)
	}
	if generation != b.generation {
		return nil, fmt.Errorf("%w: generation %d != %d", hosted.ErrStale, generation, b.generation)
	}
	if b.badSearchHandle != "" {
		return []string{b.badSearchHandle}, nil
	}
	needle := strings.ToLower(strings.TrimSpace(query))
	sids := make([]string, 0, len(b.notes))
	for sid := range b.notes {
		sids = append(sids, sid)
	}
	sort.Strings(sids)
	hits := make([]string, 0)
	for _, sid := range sids {
		note := b.notes[sid]
		haystack := strings.ToLower(note.path + "\n" + string(note.content))
		if strings.Contains(haystack, needle) {
			oid := hex32(fmt.Sprintf("open:%d:%s", b.generation, sid))
			hits = append(hits, fmt.Sprintf("n_%s_%s", oid, sid))
		}
	}
	return hits, nil
}

func (b *fakeBackend) Read(_ context.Context, subject string, generation int64, handle string) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, backendCall{op: "read", subject: subject, generation: generation, arg: handle})
	if !b.allowedSubjects[subject] {
		return nil, fmt.Errorf("%w: subject %q", hosted.ErrDenied, subject)
	}
	if b.nextReadErr != nil {
		err := b.nextReadErr
		b.nextReadErr = nil
		return nil, err
	}
	if b.forceStaleNextRead > 0 {
		b.forceStaleNextRead--
		return nil, fmt.Errorf("%w: read stale", hosted.ErrStale)
	}
	if generation != b.generation {
		return nil, fmt.Errorf("%w: generation %d != %d", hosted.ErrStale, generation, b.generation)
	}
	if b.oversizedRead {
		return make([]byte, MaxNoteBytes+1), nil
	}
	var sid string
	switch {
	case strings.HasPrefix(handle, "s_"):
		sid = handle[2:]
	case strings.HasPrefix(handle, "n_"):
		parts := strings.Split(handle, "_")
		if len(parts) != 3 {
			return nil, fmt.Errorf("bad handle")
		}
		oid, gotSID := parts[1], parts[2]
		expectedOID := hex32(fmt.Sprintf("open:%d:%s", b.generation, gotSID))
		if oid != expectedOID {
			return nil, fmt.Errorf("%w: stale per-open handle", hosted.ErrStale)
		}
		sid = gotSID
	default:
		return nil, fmt.Errorf("bad handle")
	}
	note, ok := b.notes[sid]
	if !ok {
		return nil, hosted.ErrRemoved
	}
	return append([]byte(nil), note.content...), nil
}

func (b *fakeBackend) Label(generation int64, stable string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if generation != b.generation || !strings.HasPrefix(stable, "s_") {
		return ""
	}
	return b.notes[stable[2:]].path
}

type headerPair struct {
	name  string
	value string
}

func serverHostPort(t *testing.T, srv *Server) string {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse server URL %q: %v", srv.URL, err)
	}
	return u.Host
}

func rawHTTP(t *testing.T, srv *Server, method, target string, headers []headerPair, body []byte, sendDefaultHost bool) (int, http.Header, []byte) {
	t.Helper()
	hostPort := serverHostPort(t, srv)
	conn, err := net.DialTimeout("tcp4", hostPort, 5*time.Second)
	if err != nil {
		t.Fatalf("dial %s: %v", hostPort, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	var reqBuf bytes.Buffer
	fmt.Fprintf(&reqBuf, "%s %s HTTP/1.1\r\n", method, target)
	if sendDefaultHost {
		fmt.Fprintf(&reqBuf, "Host: %s\r\n", hostPort)
	}
	hasCL := false
	hasTE := false
	for _, h := range headers {
		fmt.Fprintf(&reqBuf, "%s: %s\r\n", h.name, h.value)
		if strings.EqualFold(h.name, "Content-Length") {
			hasCL = true
		}
		if strings.EqualFold(h.name, "Transfer-Encoding") {
			hasTE = true
		}
	}
	if body != nil && !hasCL && !hasTE {
		fmt.Fprintf(&reqBuf, "Content-Length: %d\r\n", len(body))
	}
	reqBuf.WriteString("\r\n")
	if len(body) > 0 {
		reqBuf.Write(body)
	}
	if _, err := conn.Write(reqBuf.Bytes()); err != nil {
		t.Fatalf("write raw request: %v", err)
	}

	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: method})
	if err != nil {
		t.Fatalf("read response for %s %s: %v", method, target, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response body for %s %s: %v", method, target, err)
	}
	return resp.StatusCode, resp.Header, data
}

func jsonHTTP(t *testing.T, srv *Server, method, target, token string, payload any, extra []headerPair) (int, http.Header, map[string]any) {
	t.Helper()
	headers := make([]headerPair, 0, len(extra)+3)
	hasOrigin := false
	for _, h := range extra {
		if strings.EqualFold(h.name, "Origin") {
			hasOrigin = true
		}
	}
	if !hasOrigin {
		headers = append(headers, headerPair{name: "Origin", value: srv.URL})
	}
	if token != "" {
		headers = append(headers, headerPair{name: "Cookie", value: SessionCookieName + "=" + token})
	}
	var body []byte
	if payload != nil {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal json payload: %v", err)
		}
		headers = append(headers, headerPair{name: "Content-Type", value: "application/json"})
	}
	headers = append(headers, extra...)
	status, respHeaders, raw := rawHTTP(t, srv, method, target, headers, body, true)
	parsed := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Fatalf("invalid json response (%d) for %s %s: %q: %v", status, method, target, string(raw), err)
		}
	}
	return status, respHeaders, parsed
}
