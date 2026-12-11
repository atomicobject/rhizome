package indexing

import (
	"context"
	"errors"
	"sync"

	"github.com/atomicobject/rhizome/pkg/embeddings"
)

type errCollector struct {
	mu  sync.Mutex
	err error
}

func (c *errCollector) capture(err error) {
	if err == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err == nil || (isCancelErr(c.err) && !isCancelErr(err)) {
		c.err = err
	}
}

func (c *errCollector) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func isCancelErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func effectiveMaxConcurrent(explicit int, provider embeddings.Provider) int {
	if explicit > 0 {
		return explicit
	}
	if provider == nil {
		return embeddings.DefaultMaxConcurrent
	}
	if d, ok := provider.(interface{ DefaultMaxConcurrency() int }); ok {
		if v := d.DefaultMaxConcurrency(); v > 0 {
			return v
		}
	}
	return embeddings.DefaultMaxConcurrent
}
