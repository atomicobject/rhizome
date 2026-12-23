package indexcore

import (
	"context"

	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/indexprogress"
)

// countCandidates enters step for total candidates and returns next extended to
// count each completed one. next may be nil.
func countCandidates(ctx context.Context, step indexprogress.Step, total int, next *codeintel.ProgressCallbacks) *codeintel.ProgressCallbacks {
	counter := indexprogress.Count(ctx, step, total)
	if counter == nil {
		return next
	}
	var callbacks codeintel.ProgressCallbacks
	if next != nil {
		callbacks = *next
	}
	completed := callbacks.OnCompleted
	callbacks.OnCompleted = func(candidate codeintel.FileCandidate) {
		counter.Add(1)
		if completed != nil {
			completed(candidate)
		}
	}
	return &callbacks
}
