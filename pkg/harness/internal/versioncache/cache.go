package versioncache

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
)

// Cache belongs to one driver. A probe is either running or completed and reusable.
type Cache struct {
	mu      sync.Mutex
	current *probe
}

type probe struct {
	done      chan struct{}
	completed time.Time
	version   string
	err       error
}

func (c *Cache) Check(ctx context.Context, run func() (string, error)) (string, error) {
	for {
		c.mu.Lock()
		p := c.current
		if p != nil && !p.completed.IsZero() {
			if time.Since(p.completed) < 10*time.Minute {
				c.mu.Unlock()
				return p.version, p.err
			}
			p = nil
		}
		if p == nil {
			p = &probe{done: make(chan struct{})}
			c.current = p
			c.mu.Unlock()

			p.version, p.err = run()
			c.mu.Lock()
			p.completed = time.Now()
			if c.current == p && errors.Is(p.err, harness.ErrTimeout) {
				c.current = nil
			}
			c.mu.Unlock()
			close(p.done)
			return p.version, p.err
		}
		c.mu.Unlock()
		select {
		case <-p.done:
			// A different caller's deadline must not end this caller's check.
			if !errors.Is(p.err, harness.ErrTimeout) {
				return p.version, p.err
			}
		case <-ctx.Done():
			return "", harness.Phase(harness.ErrTimeout, ctx.Err())
		}
	}
}

// Forget detaches any running probe so it can finish only for its existing callers.
func (c *Cache) Forget() {
	c.mu.Lock()
	c.current = nil
	c.mu.Unlock()
}
