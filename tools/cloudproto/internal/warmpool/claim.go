package warmpool

import (
	"fmt"
	"sync/atomic"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

var _ hosted.Claim = (*Claim)(nil)

type Claim struct {
	pool        *Pool
	id          string
	vault       string
	team        string
	releaseID   string
	hostID      string
	slot        int
	guest       hosted.Guest
	replacing   bool
	acquiredAt  time.Time
	lastUsedAt  time.Time
	costSettled bool

	released atomic.Bool
	expired  atomic.Bool
	hostLost atomic.Bool
}

func (c *Claim) ID() string            { return c.id }
func (c *Claim) Vault() string         { return c.vault }
func (c *Claim) Team() string          { return c.team }
func (c *Claim) ReleaseID() string     { return c.releaseID }
func (c *Claim) HostID() string        { return c.hostID }
func (c *Claim) Slot() int             { return c.slot }
func (c *Claim) Guest() hosted.Guest   { return c.guest }
func (c *Claim) Replacing() bool       { return c.replacing }
func (c *Claim) AcquiredAt() time.Time { return c.acquiredAt }
func (c *Claim) Released() bool        { return c.released.Load() }
func (c *Claim) Expired() bool         { return c.expired.Load() }
func (c *Claim) HostLost() bool        { return c.hostLost.Load() }

func (c *Claim) Healthy() bool {
	return !c.released.Load() && !c.hostLost.Load()
}

func (c *Claim) LastUsedAt() time.Time {
	c.pool.mu.Lock()
	defer c.pool.mu.Unlock()
	return c.lastUsedAt
}

// Activate holds pool ownership through the controller's local commit so
// concurrent host loss, expiry, or release cannot race publication handoff.
func (c *Claim) Activate(commit func() error) error {
	c.pool.mu.Lock()
	defer c.pool.mu.Unlock()

	if !c.Healthy() || c.pool.claims[c.id] != c {
		return fmt.Errorf("%w: replacement is no longer owned", ErrHostUnavailable)
	}
	if commit == nil {
		return nil
	}
	return commit()
}

func (c *Claim) Touch() {
	c.pool.mu.Lock()
	if !c.released.Load() {
		c.lastUsedAt = c.pool.now()
	}
	c.pool.mu.Unlock()
}

func (c *Claim) Release() error {
	return c.pool.releaseClaim(c)
}
