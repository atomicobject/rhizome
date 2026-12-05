package validationproduct

import (
	"context"
	"errors"

	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
)

const maxValidationProjectionLaneAttempts = 4

func refreshValidationProjectionOnLane(ctx context.Context, request ValidationProjectionRequest) (*ValidationProjectionResult, error) {
	for attempt := 0; attempt < maxValidationProjectionLaneAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var result *ValidationProjectionResult
		handle, _, err := request.Lane.Submit(ctx, lane.Request{
			Kind: lane.KindValidationRefresh,
			Run: func(jobCtx context.Context, lease *indexlock.Lease, _ lane.Reporter) error {
				runCtx, cancel := context.WithCancel(jobCtx)
				stop := context.AfterFunc(ctx, cancel)
				defer func() {
					stop()
					cancel()
				}()
				if err := ctx.Err(); err != nil {
					return err
				}
				if err := lease.Validate(request.VaultPath); err != nil {
					return err
				}
				if request.BeforeMutation != nil {
					if err := request.BeforeMutation(runCtx); err != nil {
						return err
					}
				}
				var err error
				result, err = refreshValidationProjectionWithHeldIndexLock(runCtx, lease, request)
				return err
			},
		})
		if err != nil {
			return nil, err
		}
		select {
		case <-ctx.Done():
			handle.Cancel()
			<-handle.Done()
		case <-handle.Done():
		}
		err = handle.Err()
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if err == nil {
			return result, nil
		}
		if result != nil {
			_ = result.Close()
		}
		displaced := errors.Is(err, lane.ErrPreempted) || errors.Is(err, lane.ErrExternalPriority)
		if ctx.Err() != nil || !displaced || attempt+1 >= maxValidationProjectionLaneAttempts {
			return nil, err
		}
		// Interactive indexing or an external priority writer displaced this
		// projection. Queue a bounded retry, retaining the caller's generation.
	}
	return nil, context.Canceled
}
