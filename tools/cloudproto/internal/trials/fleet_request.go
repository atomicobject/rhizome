package trials

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func (f *Fleet) Request(ctx context.Context, subject, vault, operation, value string) (hosted.Reply, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	lease, ok := f.leases[vault]
	if !ok || (operation != "search" && operation != "read") {
		return hosted.Reply{}, fmt.Errorf("%w: invalid request", hosted.ErrDenied)
	}

	started := f.clock()
	deadline := started.Add(f.timeout)
	var policyDur, launchDur time.Duration
	var generation int64

	checkLocked := func(gen int64) error {
		if _, revoked := f.revoked[subject]; revoked || lease.generation != gen {
			return fmt.Errorf("%w: invalidated request", hosted.ErrDenied)
		}
		if !f.clock().Before(deadline) || ctx.Err() != nil {
			return deadlineErr("reader")
		}
		return nil
	}

	authorize := func(authCtx context.Context) error {
		f.fence.Lock()
		err := checkLocked(generation)
		f.fence.Unlock()
		if err != nil {
			return err
		}
		before := f.clock()
		err = f.identity.Authorize(authCtx, subject, vault, operation)
		policyDur += f.clock().Sub(before)
		if err != nil {
			return err
		}
		f.fence.Lock()
		err = checkLocked(generation)
		f.fence.Unlock()
		return err
	}

	if err := lease.acquire(ctx, f.timeout); err != nil {
		return hosted.Reply{}, err
	}
	defer lease.release()
	queued := f.clock().Sub(started)

	f.fence.Lock()
	generation = lease.generation
	f.fence.Unlock()

	if err := authorize(ctx); err != nil {
		return hosted.Reply{}, err
	}

	f.fence.Lock()
	probeNeeded := lease.state == LeaseReady && f.clock().Sub(lease.lastUse) >= HealthProbeIdle && lease.hasHandle
	probeHandle := lease.handle
	f.fence.Unlock()

	if probeNeeded {
		healthy, err := f.backend.Healthy(ctx, probeHandle)
		if err != nil || !healthy {
			if stopErr := f.stopLocked(context.WithoutCancel(ctx), lease); stopErr != nil {
				return hosted.Reply{}, stopErr
			}
			if operation == "read" {
				return hosted.Reply{}, ErrStaleHandle
			}
			f.fence.Lock()
			generation = lease.generation
			f.fence.Unlock()
			if authErr := authorize(ctx); authErr != nil {
				return hosted.Reply{}, authErr
			}
		}
	}

	f.fence.Lock()
	if err := checkLocked(generation); err != nil {
		f.fence.Unlock()
		return hosted.Reply{}, err
	}
	launching := lease.state == LeaseAbsent
	if launching {
		if operation == "read" {
			f.fence.Unlock()
			return hosted.Reply{}, ErrStaleHandle
		}
		lease.state = LeaseStarting
		lease.generation++
		generation = lease.generation
	} else if lease.state != LeaseReady {
		f.fence.Unlock()
		return hosted.Reply{}, fmt.Errorf("%w: draining", hosted.ErrDenied)
	}
	f.fence.Unlock()

	if launching {
		launchTime, err := f.launchLocked(ctx, lease, vault, generation, authorize, checkLocked)
		if err != nil {
			_ = f.stopLocked(context.WithoutCancel(ctx), lease)
			return hosted.Reply{}, err
		}
		launchDur = launchTime
	}

	f.fence.Lock()
	reader := lease.reader
	f.fence.Unlock()
	if reader == nil {
		return hosted.Reply{}, fmt.Errorf("%w: reader unavailable", hosted.ErrDenied)
	}

	reply, err := reader.Request(ctx, subject, operation, value, authorize)
	if err != nil {
		if !errors.Is(err, hosted.ErrDenied) {
			f.Invalidate(vault)
		}
		return hosted.Reply{}, err
	}

	if f.emit != nil {
		f.emit("request_stages", map[string]any{
			"operation":        operation,
			"queue_ms":         durationMS(queued),
			"policy_ms":        durationMS(policyDur),
			"backend_start_ms": durationMS(launchDur),
		})
	}

	f.fence.Lock()
	if err := checkLocked(generation); err != nil {
		f.fence.Unlock()
		return hosted.Reply{}, err
	}
	lease.lastUse = f.clock()
	f.fence.Unlock()
	return reply, nil
}

func (f *Fleet) launchLocked(
	ctx context.Context,
	lease *fleetLease,
	vault string,
	generation int64,
	authorize hosted.Authorize,
	checkLocked func(int64) error,
) (time.Duration, error) {
	var launchDur time.Duration
	f.placement.Lock()
	err := authorize(ctx)
	if err == nil && f.beforeStart != nil {
		if err = f.beforeStart(ctx, vault); err == nil {
			err = authorize(ctx)
		}
	}
	if err == nil {
		before := f.clock()
		var handle string
		handle, err = f.backend.Start(ctx, vault)
		launchDur = f.clock().Sub(before)
		if err == nil {
			f.fence.Lock()
			lease.handle = handle
			lease.hasHandle = true
			f.fence.Unlock()
		}
	}
	f.placement.Unlock()
	if err != nil {
		return launchDur, err
	}

	if err := authorize(ctx); err != nil {
		return launchDur, err
	}
	reader, err := f.connect(ctx, vault, generation, authorize)
	if err != nil {
		return launchDur, err
	}
	if reader == nil {
		return launchDur, fmt.Errorf("%w: connector returned nil reader", ErrVerification)
	}

	f.fence.Lock()
	if err := checkLocked(generation); err != nil {
		f.fence.Unlock()
		return launchDur, err
	}
	lease.reader = reader
	lease.state = LeaseReady
	f.fence.Unlock()
	return launchDur, nil
}
