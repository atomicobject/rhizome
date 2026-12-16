package main

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type alwaysAllow struct{ entered, release chan struct{} }

func (a alwaysAllow) Decide(_ context.Context, _, _, _ string) (bool, time.Duration, time.Duration, error) {
	if a.entered != nil {
		close(a.entered)
		<-a.release
	}
	return true, 0, 0, nil
}

type testIndex struct {
	body             string
	started, release chan struct{}
	closed           atomic.Bool
}

func (i *testIndex) Close() error { i.closed.Store(true); return nil }
func (i *testIndex) Search(context.Context, string) ([]string, error) {
	if i.started != nil {
		close(i.started)
		<-i.release
	}
	if i.closed.Load() {
		return nil, errors.New("closed during search")
	}
	return []string{"one"}, nil
}
func (i *testIndex) Note(id string) ([]byte, error) {
	if id != "one" || i.closed.Load() {
		return nil, errors.New("unknown note")
	}
	return []byte(i.body), nil
}

type testObjects struct {
	store sync.Map
	gets  atomic.Int64
}

func (o *testObjects) Get(_ context.Context, k string) ([]byte, error) {
	o.gets.Add(1)
	b, ok := o.store.Load(k)
	if !ok {
		return nil, errors.New("missing object")
	}
	return b.([]byte), nil
}
func (o *testObjects) Put(_ context.Context, k string, b []byte) error {
	if b == nil {
		return errors.New("interrupted")
	}
	o.store.Store(k, b)
	return nil
}
func (o *testObjects) Counts() (int64, int64) { return 0, o.gets.Load() }

func testService(t *testing.T) (*service, string, *testObjects) {
	t.Helper()
	o := new(testObjects)
	v := &vault{current: selection{Vault: "alpha"}, restore: func(ctx context.Context, s selection) (readIndex, restoreTimes, error) {
		b, err := o.Get(ctx, s.Object)
		if err != nil || string(b) != s.Revision {
			return nil, restoreTimes{}, errors.New("corrupt")
		}
		return &testIndex{body: string(b)}, restoreTimes{}, nil
	}}
	t.Cleanup(func() { _ = v.evict() })
	if err := v.publish(t.Context(), o, "r1", [32]byte{}, []byte("r1")); err != nil {
		t.Fatal(err)
	}
	token := opaqueID()
	return &service{helper: alwaysAllow{}, vaults: map[string]*vault{"alpha": v},
		grants: map[string]grant{token: {"u1", "alpha", true, time.Now().Add(time.Hour)}}}, token, o
}

func TestReplacement(t *testing.T) {
	s, token, o := testService(t)
	ctx := t.Context()
	v := s.vaults["alpha"]
	old := v.index.(*testIndex)
	old.started, old.release = make(chan struct{}), make(chan struct{})
	done := make(chan response, 1)
	go func() {
		r, err := s.serve(ctx, token, "search", request{Vault: "alpha", Query: "term"})
		if err != nil {
			t.Error(err)
		}
		done <- r
	}()
	<-old.started
	replaced := make(chan error, 1)
	go func() { replaced <- v.publish(ctx, o, "r2", [32]byte{}, []byte("r2")) }()
	if v.mu.TryLock() {
		v.mu.Unlock()
		t.Error("unprotected active read")
	}
	close(old.release)
	hit := <-done
	if err := <-replaced; err != nil {
		t.Fatal(err)
	}
	if !old.closed.Load() || hit.Revision != "r1" || len(hit.IDs) != 1 {
		t.Fatal("did not preserve original hit")
	}
	r := request{Vault: "alpha", Revision: hit.Revision, ID: hit.IDs[0]}
	if _, err := s.serve(ctx, token, "read", r); !errors.Is(err, errStale) {
		t.Fatal("expected stale read")
	}
	for _, bad := range [][]byte{nil, []byte("mismatch")} {
		if err := v.publish(ctx, o, "r3", [32]byte{}, bad); err == nil {
			t.Fatal("published invalid revision")
		}
		if err := v.evict(); err != nil {
			t.Fatal(err)
		}
		before := o.gets.Load()
		r.Revision = "r2"
		if _, err := s.serve(ctx, token, "read", r); !errors.Is(err, errStale) || o.gets.Load() != before {
			t.Fatal("evicted handle triggered a fetch")
		}
		if _, err := s.serve(ctx, token, "search", request{Vault: "alpha", Query: "term"}); err != nil {
			t.Fatal(err)
		}
		got, err := s.serve(ctx, token, "read", r)
		if err != nil || string(got.Body) != "r2" {
			t.Fatal("lost previous revision")
		}
	}
}

func TestRevokedDuringDecision(t *testing.T) {
	s, token, o := testService(t)
	a := alwaysAllow{make(chan struct{}), make(chan struct{})}
	s.helper = a
	if err := s.vaults["alpha"].evict(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := s.serve(t.Context(), token, "search", request{Vault: "alpha"}); done <- err }()
	<-a.entered
	s.revoke(token)
	close(a.release)
	if !errors.Is(<-done, errForbidden) || o.gets.Load() != 1 || s.allows.Load() != 1 {
		t.Fatal("stale authorization")
	}
}

func TestReadDuringEviction(t *testing.T) {
	s, token, _ := testService(t)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 50 {
				out, err := s.serve(t.Context(), token, "read", request{Vault: "alpha", Revision: "r1", ID: "one"})
				if !errors.Is(err, errStale) && (err != nil || string(out.Body) != "r1") {
					t.Error("read failed during eviction")
					return
				}
			}
		})
	}
	for range 25 {
		if err := s.vaults["alpha"].evict(); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
}

func TestHTTPBoundary(t *testing.T) {
	s, token, o := testService(t)
	l, err := listen(s)
	if err != nil {
		t.Fatal(err)
	}
	defer l.close()
	expired, limited := opaqueID(), opaqueID()
	s.grants[expired] = grant{"u1", "alpha", true, time.Now().Add(-time.Second)}
	s.grants[limited] = grant{"u3", "alpha", false, time.Now().Add(time.Hour)}
	for _, tc := range []struct {
		token, vault, id string
		status           int
	}{
		{"", "alpha", "one", 403}, {opaqueID(), "alpha", "one", 403}, {expired, "alpha", "one", 403}, {limited, "alpha", "one", 403},
		{token, "beta", "one", 403}, {token, "alpha", "../one", 400}, {token, "alpha", "unknown", 409}, {token, "alpha", "one", 200},
	} {
		_, status, err := l.call(t.Context(), tc.token, "read", request{Vault: tc.vault, ID: tc.id, Revision: "r1"})
		if err != nil || status != tc.status {
			t.Fatalf("status %d want %d, error %v", status, tc.status, err)
		}
	}
	if o.gets.Load() != 1 {
		t.Fatal("unexpected fetch")
	}
}

type denyHelper struct{}

func (denyHelper) Decide(context.Context, string, string, string) (bool, time.Duration, time.Duration, error) {
	return false, 0, 0, nil
}

func TestHelperCanDenyButCannotGrant(t *testing.T) {
	s, token, _ := testService(t)
	s.helper = denyHelper{}
	_, err := s.serve(t.Context(), token, "read", request{Vault: "alpha", Revision: "r1", ID: "one"})
	if !errors.Is(err, errForbidden) || s.decisions.Load() != 1 {
		t.Fatal("helper denial ignored")
	}
}

func TestAdmittedReadRacesRevocation(t *testing.T) {
	s, token, _ := testService(t)
	idx := s.vaults["alpha"].index.(*testIndex)
	idx.started, idx.release = make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := s.serve(t.Context(), token, "search", request{Vault: "alpha", Query: "term"})
		done <- err
	}()
	<-idx.started
	revoked := make(chan struct{})
	go func() { s.revoke(token); close(revoked) }()
	close(idx.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	<-revoked
	if _, err := s.serve(t.Context(), token, "read", request{Vault: "alpha", Revision: "r1", ID: "one"}); !errors.Is(err, errForbidden) {
		t.Fatal("revoked read succeeded")
	}
}
