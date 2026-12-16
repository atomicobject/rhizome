package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

type selection struct {
	Vault, Revision, Object string
	Key                     [32]byte
}

func opaqueID() string {
	var b [32]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type source interface {
	Get(context.Context, string) ([]byte, error)
}
type objects interface {
	source
	Put(context.Context, string, []byte) error
	Counts() (int64, int64)
}

type readIndex interface {
	Search(context.Context, string) ([]string, error)
	Note(string) ([]byte, error)
	Close() error
}

type restoreTimes struct {
	Fetch               time.Duration
	Verify, Write, Open time.Duration
}

type restoreFn func(context.Context, selection) (readIndex, restoreTimes, error)

// A request holds a shared lease through the last use of the database and
// note bytes. A switch or eviction takes the exclusive lease, draining readers.
type vault struct {
	mu      sync.RWMutex
	current selection
	index   readIndex
	restore restoreFn
}

func (v *vault) publish(ctx context.Context, dst objects, revision string, key [32]byte, data []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if revision == "" || revision == v.current.Revision {
		return errors.New("expected a new revision")
	}
	candidate := selection{v.current.Vault, revision, opaqueID(), key}
	if err := dst.Put(ctx, candidate.Object, data); err != nil {
		return errors.New("upload failed")
	}
	next, _, err := v.restore(ctx, candidate)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(err, next.Close())
	}
	old := v.index
	v.current, v.index = candidate, next
	if old != nil {
		return old.Close()
	}
	return nil
}

func (v *vault) evict() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.index == nil {
		return nil
	}
	old := v.index
	v.index = nil
	return old.Close()
}

var errStale = errors.New("revision changed")

type request struct {
	Vault    string
	Query    string
	ID       string
	Revision string
}
type response struct {
	Revision                   string
	IDs                        []string
	Body                       []byte
	Queue, Decision, QueryTime time.Duration
	Restore                    restoreTimes
}

func (v *vault) read(ctx context.Context, op string, r request) (response, error) {
	var result response
	for {
		v.mu.RLock()
		if op == "read" && (v.index == nil || r.Revision != v.current.Revision) {
			v.mu.RUnlock()
			return result, errStale
		}
		if v.index != nil {
			break
		}
		v.mu.RUnlock()
		v.mu.Lock()
		var err error
		if v.index == nil && ctx.Err() == nil {
			v.index, result.Restore, err = v.restore(ctx, v.current)
		}
		v.mu.Unlock()
		if err != nil {
			return result, err
		}
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
	}
	defer v.mu.RUnlock()
	result.Revision = v.current.Revision
	if err := ctx.Err(); err != nil {
		return result, err
	}
	switch op {
	case "search":
		start := time.Now()
		ids, err := v.index.Search(ctx, r.Query)
		result.QueryTime = time.Since(start)
		if err != nil {
			return result, err
		}
		result.IDs = ids
	case "read":
		body, err := v.index.Note(r.ID)
		if err != nil {
			// Eviction expires every opaque handle even if the revision is unchanged.
			return result, errStale
		}
		result.Body = body
	default:
		return result, errors.New("bad operation")
	}
	return result, nil
}

type decisionClient interface {
	Decide(ctx context.Context, subject, vault, operation string) (bool, time.Duration, time.Duration, error)
}
type grant struct {
	Subject, Vault string
	Read           bool
	Expires        time.Time
}

type service struct {
	helper            decisionClient
	vaults            map[string]*vault
	mu                sync.RWMutex
	grants            map[string]grant
	decisions, allows atomic.Int64
}

func (s *service) revoke(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.grants, token)
}

var errForbidden = errors.New("access denied")

func (s *service) serve(ctx context.Context, token, op string, r request) (response, error) {
	s.mu.RLock()
	g, ok := s.grants[token]
	s.mu.RUnlock()
	if !ok || !time.Now().Before(g.Expires) {
		return response{}, errForbidden
	}
	s.decisions.Add(1)
	allow, q, rt, err := s.helper.Decide(ctx, g.Subject, r.Vault, op)
	if err != nil || !allow {
		return response{}, errForbidden
	}
	s.allows.Add(1)
	// Revocation waits for admitted reads. Never trust an allow on its own.
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.grants[token] != g || !time.Now().Before(g.Expires) || g.Vault != r.Vault || !(op == "search" || op == "read" && g.Read) || ctx.Err() != nil {
		return response{}, errForbidden
	}
	v := s.vaults[r.Vault]
	if v == nil {
		return response{}, errForbidden
	}
	out, err := v.read(ctx, op, r)
	out.Queue, out.Decision = q, rt
	return out, err
}
