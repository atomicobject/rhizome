package desktop

import (
	"context"

	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
)

type StopResult struct {
	Stopped bool `json:"stopped"`
}

// Stop shuts down the folder's runtime as `rzm stop` does: gracefully, then
// terminating a headless runtime that ignores shutdown. HeadlessOnly limits
// the request to headless runtimes, optionally matching a specific run ID.
// Stop runs no repository executable, so it needs no trust.
func (s *Service) Stop(ctx context.Context, req Request) (StopResult, error) {
	info, _, err := s.inspect(req.Folder)
	if err != nil {
		return StopResult{}, err
	}
	if err := checkRecordedRuntimeIdentity(ctx, info.Path); err != nil {
		return StopResult{}, err
	}
	stopped := true
	if req.HeadlessOnly {
		stopped, err = appruntime.StopVaultHeadless(ctx, info.Path, req.RunID, 0)
	} else {
		err = appruntime.StopVault(ctx, info.Path, 0)
	}
	if err != nil {
		return StopResult{}, problem("runtime_error", "Rhizome did not stop: "+err.Error())
	}
	return StopResult{Stopped: stopped}, nil
}
