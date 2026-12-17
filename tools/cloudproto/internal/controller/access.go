package controller

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

const permissionLife = time.Hour

// A ticket is immutable for the full request, including time spent queued
// for a guest. The same credential and publication must authorize delivery.
type ticket struct {
	subject string
	link    hosted.Link
	epoch   int64
	base    version
}

type permission struct {
	ticket ticket
	until  time.Time
}

func (p permission) valid(t ticket, now time.Time) bool {
	return p.ticket == t && now.Before(p.until) && now.UnixNano() < p.until.UnixNano()
}

func (c *Controller) ticket(subject string) (ticket, error) {
	if subject == "" {
		return ticket{}, hosted.ErrDenied
	}
	link, err := c.source.Link(subject)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.blocked[subject] {
		return ticket{}, hosted.ErrDenied
	}
	expected, known := c.users[subject]
	// The fingerprint includes the numeric ID. A changed ID alone is inconsistent.
	inconsistent := known && expected.UserID != link.UserID && expected.Fingerprint == link.Fingerprint
	if err != nil || link.UserID <= 0 || link.Fingerprint == [32]byte{} ||
		inconsistent || !link.Expires.IsZero() && !c.now().Before(link.Expires) {
		if known {
			c.invalidateUser(subject)
		}
		return ticket{}, hosted.ErrDenied
	}
	// A new linked credential must start with a fresh subject epoch, even
	// when the previous authorization is still running.
	if known && expected != link {
		// Keep the last successful visit at its original time. Removing it
		// lets idle maintenance retire the reader during the fresh proof.
		c.invalidatePermission(subject)
	}
	c.users[subject] = link
	return ticket{subject, link, c.epoch[subject], c.current}, nil
}

func (c *Controller) validLocked(t ticket) error {
	if c.closed || c.blocked[t.subject] || c.epoch[t.subject] != t.epoch || !t.link.Expires.IsZero() && !c.now().Before(t.link.Expires) {
		return hosted.ErrDenied
	}
	if c.current.Generation != t.base.Generation || c.current.fence != t.base.fence || c.current.lineage != t.base.lineage {
		return hosted.ErrStale
	}
	return nil
}

func (c *Controller) check(ctx context.Context, t ticket, op, revision string, warm bool) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if c.policy(ctx, t.subject, c.vault, op) != nil {
		return hosted.ErrDenied
	}
	for {
		link, err := c.source.Link(t.subject)
		if err != nil || link != t.link {
			c.mu.Lock()
			if c.epoch[t.subject] == t.epoch {
				c.invalidateUser(t.subject)
			}
			c.mu.Unlock()
			return hosted.ErrDenied
		}
		c.mu.Lock()
		if err = c.validLocked(t); err != nil {
			c.mu.Unlock()
			return err
		}
		start := c.now()
		if warm && c.allowed[t.subject].valid(t, start) {
			c.mu.Unlock()
			return ctx.Err()
		}
		if running := c.checking[t]; running != nil {
			c.mu.Unlock()
			select {
			case <-running:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		done := make(chan struct{})
		c.checking[t] = done
		c.mu.Unlock()

		err = c.source.Authorize(ctx, t.subject, revision, link)
		after, localErr := c.source.Link(t.subject)
		c.mu.Lock()
		delete(c.checking, t)
		close(done)
		defer c.mu.Unlock()
		if invalid := c.validLocked(t); invalid != nil {
			return invalid
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p := permission{t, start.Add(permissionLife)}
		if err != nil || localErr != nil || after != link || !p.valid(t, c.now()) {
			// A definitive denial found by refresh also fences earlier warm reads.
			delete(c.allowed, t.subject)
			c.epoch[t.subject]++
			return hosted.ErrDenied
		}
		if warm {
			c.allowed[t.subject] = p
		}
		return nil
	}
}

func (c *Controller) Revoke(subject string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return hosted.ErrDenied
	}
	c.blocked[subject] = true
	c.invalidateUser(subject)
	_, err := c.j.db.Exec("INSERT OR IGNORE INTO blocked(subject) VALUES(?)", subject)
	return err
}

func (c *Controller) invalidatePermission(subject string) {
	c.epoch[subject]++
	delete(c.allowed, subject)
}

func (c *Controller) invalidateUser(subject string) {
	c.invalidatePermission(subject)
	delete(c.visits, subject)
}

func (c *Controller) Enqueue(ctx context.Context, d hosted.Delivery) error {
	if d.ID == "" || len(d.ID) > 256 || d.Kind == "" || len(d.Kind) > 128 || d.Scope > hosted.InvalidateBinding || d.UserID < 0 {
		return hosted.ErrDenied
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return hosted.ErrDenied
	}
	added := false
	var affected []string
	if d.Scope == hosted.InvalidateUsers {
		for subject, link := range c.users {
			if d.UserID == 0 || d.UserID == link.UserID {
				affected = append(affected, subject)
			}
		}
	}
	err := c.j.write(func(tx *sql.Tx) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		var prior hosted.Delivery
		err := tx.QueryRow("SELECT kind,user_id,scope FROM deliveries WHERE id=?", d.ID).Scan(&prior.Kind, &prior.UserID, &prior.Scope)
		if err == nil {
			if prior.Kind != d.Kind || prior.UserID != d.UserID || prior.Scope != d.Scope {
				return hosted.ErrDenied
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		added = true
		if err = change(tx, "INSERT INTO deliveries VALUES(?,?,?,?)", d.ID, d.Kind, d.UserID, d.Scope); err != nil {
			return err
		}
		for _, subject := range affected {
			if err = change(tx, "INSERT INTO subjects VALUES(?,1) ON CONFLICT(subject) DO UPDATE SET epoch=epoch+1", subject); err != nil {
				return err
			}
		}
		if d.Scope == hosted.InvalidateBinding {
			return change(tx, "UPDATE binding SET fence=fence+1,pending='',lease='',reason='access_changed',dirty=dirty+1")
		}
		return change(tx, "UPDATE binding SET dirty=dirty+1")
	})
	if !added || err != nil {
		c.mu.Unlock()
		return err
	}
	for _, subject := range affected {
		c.invalidateUser(subject)
	}
	var old hosted.Claim
	if d.Scope == hosted.InvalidateBinding {
		old = c.detachLocked("access_changed", false)
	}
	c.mu.Unlock()
	if d.Scope == hosted.InvalidateBinding {
		c.source.InvalidateInstallationToken()
	}
	select {
	case c.wake <- struct{}{}:
	default:
	}
	if old != nil {
		return old.Release()
	}
	return nil
}
