package indexing

import (
	"context"
	"errors"
	"fmt"

	"github.com/atomicobject/rhizome/pkg/app/indexwriter"
	"github.com/atomicobject/rhizome/pkg/app/validationrun"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/ontology"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

func runUnifiedValidation(
	ctx context.Context,
	opts UnifiedOptions,
	progress *integratedProgress,
	intelStore *semdb.Store,
	writeQueue *indexwriter.Writer,
	finalizer *unifiedBatchFinalizer,
) error {
	// Run the configured default validation suite from the completed index state
	// and cache the result through the writer lane for instant API serving.
	runtime, runtimeErr := ontology.PublishedRuntimeWithStore(ctx, opts.NoteMetadata, opts.VaultDef, intelStore)
	if runtime != nil && runtime.Schema != nil {
		runtimeErr = nil
	}
	progress.SetStage("Validating index")
	if err := ctx.Err(); err != nil {
		return err
	}
	reusedValidation := false
	var (
		preparedValidation *validationrun.Prepared
		preValidationFP    *validationrun.InputFingerprint
	)
	fpOpts := validationrun.InputFingerprintOptions{
		VaultDef:      opts.VaultDef,
		Store:         intelStore,
		Runtime:       runtime,
		NoteMetadata:  opts.NoteMetadata,
		SkillOverlays: opts.SkillOverlays,
	}
	if prep, prepErr := validationrun.Prepare(opts.VaultDef, opts.NoteMetadata, nil, 500, opts.SkillOverlays); prepErr == nil {
		preparedValidation = &prep
		fpOpts.VaultDef = prep.RunContext.VaultDef
		fpOpts.Prepared = preparedValidation
	}
	if currentFP, fpErr := validationrun.ComputeInputFingerprint(ctx, fpOpts); fpErr == nil {
		if existingValidation, stateErr := intelStore.GetValidationStateSnapshot(ctx); stateErr == nil && validationrun.SnapshotReusable(existingValidation, currentFP) {
			reusedValidation = true
		} else if runtime != nil && runtime.Store == intelStore {
			// Only reuse preValidationFP when IndexValidationSnapshotWithFingerprint
			// will compute its post-run fingerprint against the same non-nil Store.
			fpCopy := currentFP
			preValidationFP = &fpCopy
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !reusedValidation {
		validationSpan := indexingperf.StartSpan(ctx, "validation_snapshot")
		validationSnapshot, validationDurationMs, validationErr := validationrun.IndexValidationSnapshotWithFingerprint(
			ctx,
			opts.NoteMetadata,
			opts.VaultDef,
			runtime,
			runtimeErr,
			500,
			opts.SkillOverlays,
			preparedValidation,
			preValidationFP,
		)
		validationSpan(validationErr)
		if err := ctx.Err(); err != nil {
			return err
		}
		if errors.Is(validationErr, validationrun.ErrValidationInputsChanged) {
			if err := finalizer.FlushQueue(ctx); err != nil {
				return fmt.Errorf("flush index state before validation stale mark: %w", err)
			}
			if _, err := intelStore.MarkPublishedValidationStale(ctx, "validation inputs changed during run"); err != nil {
				return fmt.Errorf("mark drifted validation state stale: %w", err)
			}
		} else {
			if validationErr != nil {
				progress.Println(fmt.Sprintf("[index] Validation: %v", validationErr))
			}
			if err := writeQueue.SubmitValidationSnapshot(ctx, validationSnapshot, validationErrorMessage(validationErr), validationDurationMs); err != nil {
				return fmt.Errorf("publish validation state: %w", err)
			}
		}
	}
	if err := finalizer.FlushQueue(ctx); err != nil {
		return fmt.Errorf("flush validation state: %w", err)
	}
	return nil
}
