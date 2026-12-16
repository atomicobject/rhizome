package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/decision"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

func build(ctx context.Context, store objects, v *vault, cli, revision string, n int) (int, error) {
	key, data, err := snapshot.Build(ctx, cli, v.current.Vault, revision, n)
	if err != nil {
		return 0, fmt.Errorf("build synthetic snapshot: %w", err)
	}
	return len(data), v.publish(ctx, store, revision, key, data)
}

func exercise(ctx context.Context, store objects, cli, image, hostile string) (err error) {
	a := &vault{current: selection{Vault: "alpha"}, restore: fromStore(store)}
	b := &vault{current: selection{Vault: "beta"}, restore: fromStore(store)}
	defer func() { err = errors.Join(err, a.evict(), b.evict()) }()
	for _, v := range []*vault{a, b} {
		if _, err := build(ctx, store, v, cli, "r1", 16); err != nil {
			return err
		}
		if err := v.evict(); err != nil {
			return err
		}
	}
	token, other, limited := opaqueID(), opaqueID(), opaqueID()
	expires := time.Now().Add(5 * time.Minute)
	s := &service{vaults: map[string]*vault{"alpha": a, "beta": b},
		grants: map[string]grant{token: {"u1", "alpha", true, expires}, other: {"u2", "beta", true, expires}, limited: {"u3", "alpha", false, expires}}}
	if err := checkIndependent(ctx, s, store, hostile, token, other, limited); err != nil {
		return err
	}
	helper, err := decision.Start(ctx, image)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, helper.Close()) }()
	s.helper = helper
	l, err := listen(s)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, l.close()) }()
	first, err := checkNote(ctx, l, token, "alpha", "r1")
	if err != nil {
		return err
	}
	if _, err := checkNote(ctx, l, other, "beta", "r1"); err != nil {
		return err
	}
	_, before := store.Counts()
	if _, code, err := l.call(ctx, other, "read", first); err != nil || code != 403 {
		return errors.New("cross-vault read not denied")
	}
	if _, after := store.Counts(); after != before {
		return errors.New("denied read fetched object")
	}
	if err := rejectReplacement(ctx, store, a, b.current); err != nil {
		return err
	}
	if _, code, err := l.call(ctx, token, "read", first); err != nil || code != 409 {
		return errors.New("expired handle not rejected after eviction")
	}
	if _, err := checkNote(ctx, l, token, "alpha", "r1"); err != nil {
		return err
	}
	if _, err := build(ctx, store, a, cli, "r2", 16); err != nil {
		return err
	}
	if _, code, err := l.call(ctx, token, "read", first); err != nil || code != 409 {
		return errors.New("stale revision not rejected")
	}
	if _, err := checkNote(ctx, l, token, "alpha", "r2"); err != nil {
		return err
	}
	s.revoke(token)
	if _, code, err := l.call(ctx, token, "search", request{Vault: "alpha", Query: "test"}); err != nil || code != 403 {
		return errors.New("revoked token still accepted")
	}
	return nil
}

func checkIndependent(ctx context.Context, s *service, store objects, image, token, other, limited string) (err error) {
	helper, err := decision.Start(ctx, image)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, helper.Close()) }()
	s.helper = helper
	l, err := listen(s)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, l.close()) }()
	for _, warm := range []bool{false, true} {
		if warm {
			if _, err := checkNote(ctx, l, other, "beta", "r1"); err != nil {
				return err
			}
		}
		allowed := s.allows.Load()
		_, gets := store.Counts()
		_, code, err := l.call(ctx, token, "search", request{Vault: "beta", Query: "test"})
		_, after := store.Counts()
		if err != nil || code != 403 || after != gets || s.allows.Load() != allowed+1 {
			return errors.New("independent denial failed")
		}
	}
	q, _ := snapshot.Fixture("alpha", "r1", 0)
	hit, err := l.ok(ctx, limited, "search", request{Vault: "alpha", Query: q})
	if err != nil || len(hit.IDs) != 1 {
		return errors.New("limited search failed")
	}
	allowed := s.allows.Load()
	_, gets := store.Counts()
	_, code, err := l.call(ctx, limited, "read", request{Vault: "alpha", Revision: hit.Revision, ID: hit.IDs[0]})
	_, after := store.Counts()
	if err != nil || code != 403 || after != gets || s.allows.Load() != allowed+1 {
		return errors.New("read allowed on search-only grant")
	}
	return errors.Join(s.vaults["alpha"].evict(), s.vaults["beta"].evict())
}

func checkNote(ctx context.Context, l *loopback, token, vault, rev string) (request, error) {
	q, want := snapshot.Fixture(vault, rev, 0)
	hit, err := l.ok(ctx, token, "search", request{Vault: vault, Query: q})
	if err != nil {
		return request{}, err
	}
	if hit.Revision != rev || len(hit.IDs) != 1 {
		return request{}, errors.New("wrong search hit")
	}
	r := request{Vault: vault, Revision: rev, ID: hit.IDs[0]}
	note, err := l.ok(ctx, token, "read", r)
	if err != nil {
		return request{}, err
	}
	if note.Revision != rev || !bytes.Equal(note.Body, want) {
		return request{}, errors.New("wrong note bytes")
	}
	return r, nil
}

func benchmark(ctx context.Context, store objects, cli, image string, n int) error {
	v := &vault{current: selection{Vault: "alpha"}, restore: fromStore(store)}
	size, err := build(ctx, store, v, cli, "r1", n)
	if err != nil {
		return err
	}
	if err = v.evict(); err != nil {
		return err
	}
	cfg := config{Selected: v.current, Image: image, Notes: n, Size: size}
	var trials []trial
	for i := 1; i <= 5; i++ {
		cfg.Run = i
		t, err := launch(ctx, cfg, store)
		if err != nil {
			return fmt.Errorf("trial %d: %w", i, err)
		}
		trials = append(trials, t)
		report(t)
	}
	aggregate(trials)
	return nil
}

// A valid object and key for another vault must not pass as this vault's next revision.
func rejectReplacement(ctx context.Context, store objects, v *vault, other selection) error {
	previous := v.current
	data, err := store.Get(ctx, other.Object)
	if err != nil {
		return errors.New("failed to fetch substitution fixture")
	}
	if err := v.publish(ctx, store, "r2", other.Key, data); err == nil || v.current != previous {
		return errors.New("substituted object displaced active revision")
	}
	return v.evict()
}
