package controller

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"regexp"
	"sort"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type intent uint8

const (
	open intent = iota
	refresh
	offline
	relocate
	poll
)

var sha = regexp.MustCompile("^[a-f0-9]{40}$")

func (c *Controller) Refresh(ctx context.Context, subject string) error {
	return c.refresh(ctx, subject, refresh)
}

func (c *Controller) refresh(ctx context.Context, subject string, mode intent) (result error) {
	select {
	case c.build <- struct{}{}:
		defer func() { <-c.build }()
	case <-ctx.Done():
		return ctx.Err()
	}
	t, err := c.ticket(subject)
	if err != nil {
		return err
	}
	if mode == open && t.base.lease != "" {
		return nil
	}
	if c.policy(ctx, subject, c.vault, "read") != nil {
		return hosted.ErrDenied
	}
	var dirty int64
	if err = c.j.db.QueryRow("SELECT dirty FROM binding").Scan(&dirty); err != nil {
		return err
	}
	tip, err := c.source.Tip(ctx)
	if err != nil || !sha.MatchString(tip) {
		return errors.Join(hosted.ErrDenied, c.retire(c.currentClaim(), "source_unavailable", false))
	}
	unchanged := t.base.Revision == tip && !t.base.Stale && (mode == offline || t.base.lease != "")
	if !unchanged || mode != poll && mode != offline {
		if err = c.check(ctx, t, "read", tip, false); err != nil {
			return err
		}
	}
	c.mu.Lock()
	c.syncAt = c.now()
	c.mu.Unlock()
	if t.base.Revision != tip {
		// Until ancestry is known, an older revision may have been rewritten.
		// Require fresh proof of its reachability even if fetch fails.
		c.mu.Lock()
		clear(c.allowed)
		c.mu.Unlock()
		if err = c.source.Fetch(ctx, c.mirror, tip); err != nil {
			return c.abort(t.base, "fetch_failed", err)
		}
		if t.base.Revision != "" && t.base.Reason != "history_rewritten" {
			forward, e := c.publisher.Ancestor(ctx, t.base.Revision, tip)
			if e != nil {
				return c.abort(t.base, "lineage_failed", e)
			}
			if !forward {
				if err = c.retire(c.currentClaim(), "history_rewritten", true); err != nil {
					return err
				}
				// A rewrite changes the lineage and invalidates every old handle.
				c.mu.Lock()
				t.base = c.current
				c.mu.Unlock()
			}
		}
	}
	c.mu.Lock()
	if err = c.validLocked(t); err == nil {
		_, err = c.j.db.Exec("UPDATE binding SET desired=?", tip)
	}
	if err == nil && unchanged && mode != relocate {
		_, err = c.j.db.Exec("UPDATE binding SET dirty=dirty-? WHERE dirty>=?", dirty, dirty)
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()
	if err != nil {
		return err
	}
	// Keep the build lock until both publication and object cleanup finish.
	// Query the durable pointer even if the commit outcome was ambiguous.
	if tip != t.base.Revision {
		defer func() { result = errors.Join(result, c.j.pruneSnapshots()) }()
	}
	next, a, err := c.prepareSnapshot(ctx, t.base, tip)
	if err != nil {
		return c.abort(t.base, "refresh_failed", err)
	}
	defer clear(next.Key[:])
	var lease string
	var claim hosted.Claim
	if mode != offline || t.base.lease != "" {
		lease, claim, err = c.prepareReader(ctx, t, next)
	}
	if err == nil {
		err = c.check(ctx, t, "read", tip, false)
	}
	if err == nil {
		err = c.publish(ctx, t, next, a, lease, claim, dirty, mode)
	}
	if err != nil {
		if claim != nil {
			err = errors.Join(err, claim.Release())
		}
		return c.abort(t.base, "refresh_failed", err)
	}
	return nil
}

func (c *Controller) abort(v version, reason string, cause error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.current != v || c.closed {
		return cause
	}
	if v.Reason == "history_rewritten" {
		reason = v.Reason
	}
	c.current.Reason = reason
	c.current.Stale = true
	_, err := c.j.db.Exec("UPDATE binding SET pending='',reason=?,dirty=dirty+1", reason)
	return errors.Join(cause, err)
}

func (c *Controller) prepareSnapshot(ctx context.Context, base version, tip string) (hosted.Snapshot, artifact, error) {
	if base.Revision == tip {
		return c.j.load(base, true)
	}
	var previous hosted.Snapshot
	if base.Reason != "history_rewritten" {
		s, _, err := c.j.load(base, false)
		if err != nil {
			return hosted.Snapshot{}, artifact{}, err
		}
		previous = s
	}
	s, err := c.publisher.Build(ctx, tip, previous.Manifest)
	if err != nil {
		return hosted.Snapshot{}, artifact{}, err
	}
	if s.Revision != tip {
		return hosted.Snapshot{}, artifact{}, hosted.ErrDenied
	}
	a, err := c.j.stage(s)
	return s, a, err
}

func (c *Controller) prepareReader(ctx context.Context, t ticket, s hosted.Snapshot) (string, hosted.Claim, error) {
	id := make([]byte, 16)
	rand.Read(id)
	lease := hex.EncodeToString(id)
	claim, err := c.pool.Acquire(ctx, c.vault, t.base.lease != "")
	if err != nil {
		return "", nil, err
	}
	guest := claim.Guest()
	f, ch := guest.Recipient()
	c.mu.Lock()
	if err = c.validLocked(t); err == nil {
		err = c.j.register(ctx, t.base, lease, f, ch, s.Revision)
	}
	c.mu.Unlock()
	if err != nil {
		return "", claim, err
	}
	check := func(ctx context.Context) error { return c.check(ctx, t, "read", s.Revision, false) }
	a := hosted.Assignment{Run: c.run, Vault: c.vault, Revision: s.Revision, Lease: lease, Generation: t.base.Generation + 1, Ciphertext: s.Ciphertext}
	if err = check(ctx); err != nil {
		return "", claim, err
	}
	if err = c.envelopes(ctx, &a, s.Key); err != nil {
		return "", claim, err
	}
	if a.Attest == nil || a.Wrap == nil {
		return "", claim, hosted.ErrDenied
	}
	if err = guest.Open(ctx, a, check); err != nil {
		return "", claim, err
	}
	return lease, claim, nil
}

func (c *Controller) publish(ctx context.Context, t ticket, s hosted.Snapshot, a artifact, lease string, claim hosted.Claim, dirty int64, mode intent) error {
	labels := make(map[string]string, len(s.Manifest))
	for _, e := range s.Manifest {
		labels["s_"+e.ID] = e.Path
	}
	c.mu.Lock()
	var old hosted.Claim
	commit := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := c.validLocked(t); err != nil {
			return err
		}
		next, err := c.j.commit(t.base, a, lease, dirty)
		if err != nil {
			return err
		}
		old, c.active = c.active, claim
		c.current = next
		c.labels = labels
		// Status still needs a GitHub round trip. Maintenance must see the
		// opening visit at the same instant it sees the new reader.
		if mode == open {
			c.visits[t.subject] = c.now()
		}
		clear(c.allowed)
		return nil
	}
	var err error
	if claim != nil {
		err = claim.Activate(commit)
	} else {
		err = commit()
	}
	c.mu.Unlock()
	if old != nil {
		// The old lease is fenced. A failed destroy belongs to pool reconciliation.
		_ = old.Release()
	}
	return err
}

// Maintain is safe to drive with a fake clock. A dormant binding records
// pushes without opening a reader or downloading a repository.
func (c *Controller) Maintain(ctx context.Context) error {
	moves, err := c.pool.Maintain(ctx)
	if err != nil {
		return err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return hosted.ErrDenied
	}
	now := c.now()
	type visit struct {
		subject string
		last    time.Time
	}
	var users []visit
	for s, last := range c.visits {
		if now.Sub(last) >= c.recent {
			delete(c.visits, s)
		} else {
			users = append(users, visit{s, last})
		}
	}
	sort.Slice(users, func(i, j int) bool { return users[i].last.After(users[j].last) })
	active, at := c.active, c.syncAt
	c.mu.Unlock()
	resident := len(users) > 0 && now.Sub(users[0].last) < c.idle
	if active != nil && (!resident || !active.Healthy()) {
		if err = c.retire(active, "idle_or_lost", false); err != nil {
			return err
		}
	}
	if len(users) == 0 {
		return nil
	}
	mode := poll
	if !resident {
		mode = offline
	} else {
		for _, name := range moves {
			if name == c.vault {
				mode = relocate
			}
		}
	}
	var dirty int64
	if err = c.j.db.QueryRow("SELECT dirty FROM binding").Scan(&dirty); err != nil {
		return err
	}
	if mode != relocate && dirty == 0 && now.Sub(at) < c.interval {
		return nil
	}
	for _, user := range users {
		err = c.refresh(ctx, user.subject, mode)
		if !errors.Is(err, hosted.ErrDenied) {
			return err
		}
	}
	return err
}

func (c *Controller) Start(parent context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.stop != nil {
		return hosted.ErrDenied
	}
	ctx, stop := context.WithCancel(parent)
	c.stop = stop
	c.worker.Go(func() {
		tick := time.NewTicker(min(time.Second, c.interval))
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			case <-c.wake:
			}
			one, cancel := context.WithTimeout(ctx, 3*time.Minute)
			_ = c.Maintain(one)
			cancel()
		}
	})
	return nil
}
