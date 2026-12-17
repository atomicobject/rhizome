// Command cloudexperiment drives the disposable AWS experiment. Invoking it
// without an operation prints the budget without loading an AWS configuration.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/experiment"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/trials"
	"github.com/aws/aws-sdk-go-v2/config"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := execute(ctx, os.Args[1:], os.Stdout)
	stop()
	if err != nil {
		// SDK and subprocess errors can contain identifiers, headers or user input.
		reason := "operation_failed"
		switch {
		case errors.Is(err, context.Canceled):
			reason = "interrupted"
		case errors.Is(err, experiment.ErrSafety):
			reason = "prerequisite_or_cleanup_failed"
		case errors.Is(err, trials.ErrBudgetExceeded), errors.Is(err, experiment.ErrLimit):
			reason = "budget_exhausted"
		case errors.Is(err, context.DeadlineExceeded), errors.Is(err, trials.ErrDeadlineExceeded):
			reason = "deadline"
		}
		fmt.Fprintln(os.Stderr, reason)
		os.Exit(1)
	}
}

func execute(ctx context.Context, args []string, out io.Writer) error {
	op := "preview"
	if len(args) > 0 {
		op, args = args[0], args[1:]
	}
	if op != "preview" && op != "check" && op != "run" && op != "clean" {
		return experiment.ErrSafety
	}
	var o experiment.Options
	f := flag.NewFlagSet("cloudexperiment", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.StringVar(&o.Account, "account", "", "independently verified AWS account")
	f.StringVar(&o.Runtime, "runtime", "", "managed or direct")
	f.StringVar(&o.Artifacts, "artifacts", "", "private build directory")
	f.BoolVar(&o.AllowComputeRole, "allow-ecs-compute-role", false, "allow ECS to create its compute role")
	profile := f.String("profile", "rhizome", "operator profile")
	run := f.String("run-id", "", "existing run to clean")
	if err := f.Parse(args); err != nil || f.NArg() != 0 {
		return experiment.ErrSafety
	}
	enc := json.NewEncoder(out)
	if err := enc.Encode(map[string]any{"event": "forecast", "region": experiment.Region, "usd": trials.Forecast(), "comparison_cents": experiment.ComparisonCents()}); err != nil {
		return err
	}
	if op == "preview" {
		return nil
	}
	if o.Account == "" || *profile == "" || (op == "clean") != (*run != "") {
		return experiment.ErrSafety
	}
	if op != "clean" {
		if o.Validate() != nil || o.Artifacts == "" {
			return experiment.ErrSafety
		}
		abs, err := filepath.Abs(o.Artifacts)
		if err != nil {
			return err
		}
		o.Artifacts = abs
	} else if o.AllowComputeRole || o.Runtime != "" || o.Artifacts != "" {
		return experiment.ErrSafety
	}
	for key, val := range map[string]string{"AWS_EC2_METADATA_DISABLED": "true", "AWS_IGNORE_CONFIGURED_ENDPOINT_URLS": "true"} {
		if err := os.Setenv(key, val); err != nil {
			return err
		}
	}
	cfg, err := config.LoadDefaultConfig(ctx, config.WithSharedConfigProfile(*profile), config.WithRegion(experiment.Region))
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	journal := experiment.Journal(filepath.Join(home, ".local", "state", "rhizome", "cloudproto"))
	var mu sync.Mutex
	var writeErr error
	emit := func(phase string, fields map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		if writeErr == nil {
			writeErr = enc.Encode(map[string]any{"event": phase, "metrics": fields})
		}
	}
	operator := experiment.Operator{Config: cfg, AWSDir: filepath.Dir(root), Emit: emit, Record: func(e experiment.Event) error {
		if err := journal(e); err != nil {
			return err
		}
		summary := map[string]any{"run_id": e.Run, "usage": e.Usage}
		if i := e.Inventory; i != nil {
			summary["pending_key_dates"] = i.Pending
			summary["residual"] = len(i.Residual)
			summary["errors"] = i.Errors
			summary["guard_removed"] = i.Removed
		}
		emit(e.Phase, summary)
		return nil
	}}
	err = operator.Execute(ctx, op, o, *run)
	return errors.Join(err, writeErr)
}
