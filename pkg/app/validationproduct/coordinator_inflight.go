package validationproduct

import (
	"context"
	"strings"
	"sync"

	"github.com/atomicobject/rhizome/pkg/app/validationrun"
)

type inflightRefresh struct {
	generation  int64
	fingerprint validationrun.InputFingerprint
	cancel      context.CancelFunc
	done        chan struct{}
	err         error

	waitMu  sync.Mutex
	waiters int
	closed  bool
}

func newInflightRefresh(baseCtx context.Context, generation int64, fp validationrun.InputFingerprint) (*inflightRefresh, context.Context) {
	runCtx, cancel := context.WithCancel(baseCtx)
	return &inflightRefresh{
		generation:  generation,
		fingerprint: fp,
		cancel:      cancel,
		done:        make(chan struct{}),
	}, runCtx
}

func (r *inflightRefresh) matches(fp validationrun.InputFingerprint) bool {
	if r == nil || strings.TrimSpace(r.fingerprint.Digest) == "" || strings.TrimSpace(fp.Digest) == "" {
		return false
	}
	return r.fingerprint.Digest == fp.Digest &&
		r.fingerprint.SchemaIdentity == fp.SchemaIdentity &&
		r.fingerprint.InputRevision == fp.InputRevision
}

func (r *inflightRefresh) tryAttachWaiter(ctx context.Context) (func(), bool) {
	r.waitMu.Lock()
	if r.closed {
		r.waitMu.Unlock()
		return nil, false
	}
	r.waiters++
	r.waitMu.Unlock()

	var once sync.Once
	release := func() {
		once.Do(func() {
			r.waitMu.Lock()
			r.waiters--
			shouldCancel := !r.closed && r.waiters == 0
			r.waitMu.Unlock()
			if shouldCancel {
				r.cancel()
			}
		})
	}
	stop := context.AfterFunc(ctx, release)
	if ctx.Err() != nil {
		release()
	}
	return func() {
		stop()
		release()
	}, true
}

func (r *inflightRefresh) finish(err error) {
	r.waitMu.Lock()
	r.err = err
	r.closed = true
	r.waitMu.Unlock()
	r.cancel()
	close(r.done)
}
