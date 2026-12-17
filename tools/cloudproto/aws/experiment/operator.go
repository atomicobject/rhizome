package experiment

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct"
	guard "github.com/atomicobject/rhizome/tools/cloudproto/aws/guard_assets"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/managed"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/trials"
	"github.com/aws/aws-sdk-go-v2/aws"
)

type expiryGuard struct {
	*guard.Guard
	bootstrap string
	deadline  time.Time
}

func (g expiryGuard) Install(ctx context.Context) error {
	_, err := g.InstallWithDeadline(ctx, g.bootstrap, g.deadline)
	return err
}
func (g expiryGuard) Rehearse(ctx context.Context) (Inventory, error) {
	if err := g.Guard.Rehearse(ctx); err != nil {
		return Inventory{}, err
	}
	r := g.RehearsalReport()
	if r == nil || !r.GuardStillArmed || !r.FirstInventory.IsClean() || !r.RepeatCleanup.Inventory.IsClean() || len(r.RepeatCleanup.Errors) > 0 {
		return Inventory{}, ErrSafety
	}
	var result Inventory
	for _, k := range r.PendingDeletions() {
		result.Pending = append(result.Pending, k.DeletionDate)
	}
	if len(result.Pending) == 0 {
		return Inventory{}, ErrSafety
	}
	return result, nil
}
func (g expiryGuard) Close(ctx context.Context) (Inventory, error) {
	r, err := g.CloseWithReport(ctx)
	if r == nil {
		return Inventory{}, errors.Join(err, ErrSafety)
	}
	result := Inventory{Removed: r.GuardRemoved, Errors: len(r.Errors)}
	for _, item := range r.Inventory.Residual {
		result.Residual = append(result.Residual, item.Service+"/"+item.Kind+"/"+item.Identifier)
	}
	for _, key := range r.Inventory.PendingDeletions {
		result.Pending = append(result.Pending, key.DeletionDate)
	}
	if !result.Removed || len(result.Residual) > 0 || result.Errors > 0 {
		err = errors.Join(err, ErrSafety)
	}
	return result, err
}

func localCheck(o Options) error {
	if err := o.Validate(); err != nil {
		return err
	}
	if err := ValidateArtifacts(o.Artifacts); err != nil {
		return err
	}
	if _, err := guard.PackageCleanupLambda(filepath.Join(o.Artifacts, "cleanup-lambda")); err != nil {
		return err
	}
	if o.Runtime == "direct" {
		_, err := direct.ValidateLocalArtifacts(o.Artifacts)
		return err
	}
	if _, err := managed.ValidateArtifactsDir(o.Artifacts); err != nil {
		return err
	}
	bundle := os.Getenv("RZM_GENPOLICY_DIR")
	if bundle == "" {
		return ErrSafety
	}
	_, _, err := managed.VerifyGenpolicyBundle(bundle, nil)
	return err
}

// Operator is the explicit entry point for the legacy feasibility experiment.
// The local Docker reader does not link or call this module.
type Operator struct {
	Config aws.Config
	AWSDir string
	Record func(Event) error
	Emit   trials.EventFunc
}

func (op Operator) Execute(ctx context.Context, operation string, o Options, existing string) error {
	if operation == "clean" {
		if !runID.MatchString(existing) || op.Record == nil || o.AllowComputeRole {
			return ErrSafety
		}
		if _, err := trials.VerifyAccount(ctx, inventoryClient{op.Config, o.Account}, o.Account); err != nil {
			return err
		}
		g, err := guard.New(op.Config, existing, o.Account)
		if err != nil {
			return err
		}
		report, err := (expiryGuard{Guard: g}).Close(ctx)
		return errors.Join(err, op.Record(Event{Run: existing, At: time.Now(), Phase: "cleanup", Inventory: &report}))
	}
	if existing != "" || operation != "run" && operation != "check" {
		return ErrSafety
	}
	if err := ValidateAWSDir(op.AWSDir); err != nil {
		return err
	}
	if err := localCheck(o); err != nil {
		return err
	}
	if operation == "check" {
		_, err := Preflight(ctx, op.Config, o)
		return err
	}
	if op.Record == nil || op.Emit == nil {
		return ErrSafety
	}
	w := workload{cfg: op.Config, options: o, awsDir: op.AWSDir, emit: op.Emit}
	var g *guard.Guard
	t := Trial{Record: op.Record}
	t.Preflight = func(ctx context.Context, o Options, b *Budget) error {
		w.cfg.HTTPClient = b
		arn, err := Preflight(ctx, w.cfg, o)
		w.principal = arn
		return err
	}
	t.Guard = func(id string, b *Budget) (Guard, error) {
		var err error
		g, err = guard.New(w.cfg, id, o.Account)
		if err != nil {
			return nil, err
		}
		return expiryGuard{g, filepath.Join(o.Artifacts, "cleanup-lambda"), b.expires}, nil
	}
	t.Work = func(ctx context.Context, id string, b *Budget) error {
		w.run, w.budget, w.network, w.bucket = id, b, g.Network(), g.Bucket()
		w.reservation = func(task string) ([]byte, error) {
			event, err := g.ReservationEvent(ctx, task)
			if err != nil {
				return nil, err
			}
			return json.Marshal(event)
		}
		return w.exercise(ctx)
	}
	return t.Run(ctx, o)
}
