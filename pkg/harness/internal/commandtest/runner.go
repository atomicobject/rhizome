package commandtest

import (
	"context"
	"sync"

	"github.com/atomicobject/rhizome/pkg/harness/internal/command"
)

// Runner records commands and returns queued results unless RunFunc is set.
type Runner struct {
	mu       sync.Mutex
	LookErr  error
	Results  []command.Result
	Errors   []error
	Commands []command.Spec
	RunFunc  func(context.Context, command.Spec) (command.Result, error)
}

func (r *Runner) LookPath(name string) (string, error) {
	if r.LookErr != nil {
		return "", r.LookErr
	}
	return "/fake/" + name, nil
}

func (r *Runner) Run(ctx context.Context, spec command.Spec) (command.Result, error) {
	r.mu.Lock()
	r.Commands = append(r.Commands, spec)
	if r.RunFunc != nil {
		run := r.RunFunc
		r.mu.Unlock()
		return run(ctx, spec)
	}
	var result command.Result
	var err error
	if len(r.Results) > 0 {
		result, r.Results = r.Results[0], r.Results[1:]
	}
	if len(r.Errors) > 0 {
		err, r.Errors = r.Errors[0], r.Errors[1:]
	}
	r.mu.Unlock()
	return result, err
}
