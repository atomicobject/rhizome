package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type brokenHelper struct{ err error }

func (h brokenHelper) Decide(context.Context, string, string, string) (bool, time.Duration, time.Duration, error) {
	return true, 0, 0, h.err
}

func TestRejectionsHaveNoPayload(t *testing.T) {
	s, token, o := testService(t)
	canary := "synthetic_private_query"
	key := opaqueID()
	detail := fmt.Errorf("provider failure %s %s %s", canary, token, key)
	s.helper = brokenHelper{detail}
	for _, tc := range []struct {
		body   string
		status int
	}{
		{fmt.Sprintf(`{"Vault":"alpha","Query":"%s"}`, canary), 403},
		{`{"Vault":"alpha","Query":"test","subject":"u1"}`, 400},
		{`{"Vault":"alpha","Query":"test"}{}`, 400},
		{`{"Vault":"alpha","Query":"` + strings.Repeat("x", 5000) + `"}`, 400},
	} {
		r := httptest.NewRequest(http.MethodPost, "/search", strings.NewReader(tc.body))
		r.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, r)
		if rec.Code != tc.status || rec.Body.Len() != 0 {
			t.Fatalf("unexpected rejection %d (%d bytes)", rec.Code, rec.Body.Len())
		}
		for _, secret := range []string{canary, token, key} {
			if bytes.Contains([]byte(fmt.Sprint(rec.Header())), []byte(secret)) {
				t.Fatal("sensitive response header")
			}
		}
	}
	if o.gets.Load() != 1 || s.allows.Load() != 0 {
		t.Fatal("unexpected access")
	}
}

func TestFailedColdReadRemainsUnavailable(t *testing.T) {
	s, token, o := testService(t)
	v := s.vaults["alpha"]
	if err := v.evict(); err != nil {
		t.Fatal(err)
	}
	o.store.Delete(v.current.Object)
	l, err := listen(s)
	if err != nil {
		t.Fatal(err)
	}
	defer l.close()
	for range 2 {
		if _, status, err := l.call(t.Context(), token, "search", request{Vault: "alpha", Query: "word"}); err != nil || status != 503 {
			t.Fatal("expected unavailable")
		}
	}
	if v.index != nil {
		t.Fatal("failed restore installed reader")
	}
}

func TestDeniedRequestsCannotStartRestore(t *testing.T) {
	s, token, _ := testService(t)
	v := s.vaults["alpha"]
	if err := v.evict(); err != nil {
		t.Fatal(err)
	}
	var restores int
	v.restore = func(context.Context, selection) (readIndex, restoreTimes, error) {
		restores++
		return nil, restoreTimes{}, errors.New("unexpected restore")
	}
	v.current.Vault = "beta"
	s.vaults = map[string]*vault{"beta": v}
	_, err := s.serve(t.Context(), token, "search", request{Vault: "beta", Query: "x"})
	if !errors.Is(err, errForbidden) || s.allows.Load() != 1 || restores != 0 {
		t.Fatal("helper overrode the independent grant")
	}
}
