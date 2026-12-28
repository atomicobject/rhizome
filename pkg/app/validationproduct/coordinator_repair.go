package validationproduct

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	"github.com/atomicobject/rhizome/pkg/app/validationrun"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/validate"
)

// CreateRepairReview stages actions only from the latest successfully
// published generation. If no in-memory authority exists (for example after a
// restart that skipped startup validation), it creates authority on demand by
// running the suite under current generation, fingerprint, and source checks.
func (c *RefreshCoordinator) CreateRepairReview(ctx context.Context, generation int64, planFingerprint string, actionIDs []string) (validate.RepairReview, error) {
	store := c.currentStore()
	if c == nil || store == nil || c.repairStore == nil {
		return validate.RepairReview{}, &validate.RepairReviewError{Code: validate.RepairReviewErrorAuthorityUnavailable, Message: "repair authority is unavailable"}
	}
	if ctx == nil {
		ctx = c.ctx
	}
	c.generationMu.Lock()
	read, err := store.GetValidationStateSnapshot(ctx)
	if err != nil {
		c.generationMu.Unlock()
		return validate.RepairReview{}, err
	}
	if !validationGenerationCurrent(read, generation) {
		c.generationMu.Unlock()
		return validate.RepairReview{}, &validate.RepairReviewError{Code: validate.RepairReviewErrorGenerationMismatch, Message: "validation generation no longer has live repair authority"}
	}

	c.authorityMu.RLock()
	authority := c.authority
	c.authorityMu.RUnlock()

	if authority == nil || authority.generation != generation {
		if strings.TrimSpace(read.Snapshot.RepairPlanFingerprint) == "" {
			c.generationMu.Unlock()
			return validate.RepairReview{}, &validate.RepairReviewError{Code: validate.RepairReviewErrorAuthorityUnavailable, Message: "validation result has no repair plan"}
		}
		if strings.TrimSpace(planFingerprint) != strings.TrimSpace(read.Snapshot.RepairPlanFingerprint) {
			c.generationMu.Unlock()
			return validate.RepairReview{}, &validate.RepairReviewError{Code: validate.RepairReviewErrorPlanFingerprintMismatch, Message: "repair action summary does not match published validation authority"}
		}
		if c.run == nil {
			c.generationMu.Unlock()
			return validate.RepairReview{}, &validate.RepairReviewError{Code: validate.RepairReviewErrorAuthorityUnavailable, Message: "repair authority is unavailable"}
		}
		c.generationMu.Unlock()

		var hydrateErr error
		authority, hydrateErr = c.hydrateAuthorityOnDemand(ctx, generation, planFingerprint, read)
		if hydrateErr != nil {
			return validate.RepairReview{}, hydrateErr
		}
		c.generationMu.Lock()
		// Re-check durable generation after hydration before staging the review.
		store = c.currentStore()
		if store == nil {
			c.generationMu.Unlock()
			return validate.RepairReview{}, &validate.RepairReviewError{Code: validate.RepairReviewErrorAuthorityUnavailable, Message: "repair authority is unavailable"}
		}
		afterRead, err := store.GetValidationStateSnapshot(ctx)
		if err != nil {
			c.generationMu.Unlock()
			return validate.RepairReview{}, err
		}
		if !validationGenerationCurrent(afterRead, generation) {
			c.generationMu.Unlock()
			return validate.RepairReview{}, &validate.RepairReviewError{Code: validate.RepairReviewErrorGenerationMismatch, Message: "validation generation no longer has live repair authority"}
		}
		read = afterRead
	}
	defer c.generationMu.Unlock()

	// Rebind repair authority to the destination vault's current identity so a
	// copied index reused in a differently named worktree or directory stages
	// reviews that match the live server's vault identity.
	vaultIdentity := c.vaultIdentity()
	if vaultIdentity == "" {
		vaultIdentity = authority.snapshot.VaultIdentity
	}
	request := validate.RepairReviewCreateRequest{
		VaultIdentity:      vaultIdentity,
		Generation:         generation,
		SummaryFingerprint: strings.TrimSpace(read.Snapshot.RepairPlanFingerprint),
		ActionIDs:          append([]string(nil), actionIDs...),
		Result:             authority.run.Result.Result,
		RunContext:         authority.run.RunContext,
	}
	if request.Result.FixPlan == nil || request.SummaryFingerprint == "" {
		return validate.RepairReview{}, &validate.RepairReviewError{Code: validate.RepairReviewErrorAuthorityUnavailable, Message: "validation result has no repair plan"}
	}
	trimmedPlan := strings.TrimSpace(planFingerprint)
	expectedSummary := request.Result.FixPlan.Fingerprint
	if authority.reboundPlan {
		expectedSummary = strings.TrimSpace(authority.snapshot.RepairPlanFingerprint)
	}
	if trimmedPlan != request.SummaryFingerprint || trimmedPlan != expectedSummary {
		return validate.RepairReview{}, &validate.RepairReviewError{Code: validate.RepairReviewErrorPlanFingerprintMismatch, Message: "repair action summary does not match published validation authority"}
	}
	prepared, err := validate.PrepareRepair(ctx, request.Result, request.RunContext)
	if err != nil {
		return validate.RepairReview{}, &validate.RepairReviewError{Code: validate.RepairReviewErrorRevalidationRequired, Message: err.Error()}
	}
	if prepared.FixPlan == nil {
		return validate.RepairReview{}, &validate.RepairReviewError{Code: validate.RepairReviewErrorActionUnavailable, Message: "validation result has no repair actions"}
	}
	request.Result = prepared
	request.PlanFingerprint = prepared.FixPlan.Fingerprint
	return c.repairStore.Create(ctx, request)
}

func (c *RefreshCoordinator) hydrateAuthorityOnDemand(ctx context.Context, generation int64, planFingerprint string, initialRead semdb.ValidationStateSnapshot) (*validationAuthority, error) {
	c.hydrateMu.Lock()
	defer c.hydrateMu.Unlock()

	c.authorityMu.RLock()
	existing := c.authority
	c.authorityMu.RUnlock()
	if existing != nil && existing.generation == generation {
		return existing, nil
	}

	preFP, fpErr := c.CurrentFingerprint(ctx)
	if fpErr != nil {
		return nil, &validate.RepairReviewError{Code: validate.RepairReviewErrorRevalidationRequired, Message: fpErr.Error()}
	}
	if !validationrun.SnapshotReusable(initialRead, preFP) {
		return nil, &validate.RepairReviewError{Code: validate.RepairReviewErrorRevalidationRequired, Message: "validation inputs changed since this generation was published; revalidate before repairing"}
	}

	run, runErr := c.run(ctx)
	if runErr != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &validate.RepairReviewError{Code: validate.RepairReviewErrorRevalidationRequired, Message: runErr.Error()}
	}
	store := c.currentStore()
	if store == nil {
		return nil, &validate.RepairReviewError{Code: validate.RepairReviewErrorAuthorityUnavailable, Message: "repair authority is unavailable"}
	}
	postFP, hasPostFP, drifted, verifyErr := c.verifyNoInputDrift(ctx, store, preFP, true, run)
	if verifyErr != nil {
		return nil, &validate.RepairReviewError{Code: validate.RepairReviewErrorRevalidationRequired, Message: verifyErr.Error()}
	}
	if drifted {
		return nil, &validate.RepairReviewError{Code: validate.RepairReviewErrorRevalidationRequired, Message: "validation inputs changed while preparing repair authority; revalidate before repairing"}
	}

	c.generationMu.Lock()
	defer c.generationMu.Unlock()
	read, err := store.GetValidationStateSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	if !validationGenerationCurrent(read, generation) {
		return nil, &validate.RepairReviewError{Code: validate.RepairReviewErrorGenerationMismatch, Message: "validation generation no longer has live repair authority"}
	}
	if hasPostFP && !validationrun.SnapshotReusable(read, postFP) {
		return nil, &validate.RepairReviewError{Code: validate.RepairReviewErrorRevalidationRequired, Message: "validation inputs changed since this generation was published; revalidate before repairing"}
	}
	if run.Result.Result.FixPlan == nil {
		return nil, &validate.RepairReviewError{Code: validate.RepairReviewErrorRevalidationRequired, Message: "validation result no longer has a matching repair plan; revalidate before repairing"}
	}
	trimmedPlan := strings.TrimSpace(planFingerprint)
	if strings.TrimSpace(read.Snapshot.RepairPlanFingerprint) != trimmedPlan {
		return nil, &validate.RepairReviewError{Code: validate.RepairReviewErrorRevalidationRequired, Message: "vault sources changed since this generation was published; revalidate before repairing"}
	}
	reboundPlan := false
	if run.Result.Result.FixPlan.Fingerprint != trimmedPlan {
		// Copied vaults reuse path-independent validation snapshots, while
		// RepairPlanFingerprint's preparation authority includes the absolute
		// root path where the snapshot was first built. Allow rebinding only
		// when the hydrated action summary and counts match identically.
		if !hydratedPlanMatchesSnapshot(run, read.Snapshot) {
			return nil, &validate.RepairReviewError{Code: validate.RepairReviewErrorRevalidationRequired, Message: "vault sources changed since this generation was published; revalidate before repairing"}
		}
		reboundPlan = true
	}

	snapshot := read.Snapshot
	if currentID := c.vaultIdentity(); currentID != "" {
		snapshot.VaultIdentity = currentID
	}

	c.authorityMu.Lock()
	if c.authority != nil && c.authority.generation == generation {
		installed := c.authority
		c.authorityMu.Unlock()
		return installed, nil
	}
	installed := &validationAuthority{generation: generation, snapshot: snapshot, run: run, reboundPlan: reboundPlan}
	c.authority = installed
	c.authorityMu.Unlock()
	return installed, nil
}

func hydratedPlanMatchesSnapshot(run AuthoritativeRun, persisted semdb.ValidationSnapshot) bool {
	hydrated, err := validationrun.BuildDiagnosticSnapshot(run.Result, validate.DiagnosticSnapshotContext{
		VaultIdentity:  persisted.VaultIdentity,
		Scope:          persisted.Scope,
		Generation:     persisted.Generation,
		SchemaIdentity: persisted.SchemaIdentity,
		ConfigIdentity: persisted.ConfigIdentity,
		InputRevision:  persisted.InputRevision,
		NotePaths:      run.NotePaths,
	})
	if err != nil {
		return false
	}
	if hydrated.IssueCount != persisted.IssueCount ||
		hydrated.ErrorCount != persisted.ErrorCount ||
		hydrated.RepairActionCount != persisted.RepairActionCount {
		return false
	}
	hydratedActions, err := json.Marshal(hydrated.Actions)
	if err != nil {
		return false
	}
	persistedActions, err := json.Marshal(persisted.Actions)
	if err != nil {
		return false
	}
	return bytes.Equal(hydratedActions, persistedActions)
}

func validationGenerationCurrent(read semdb.ValidationStateSnapshot, generation int64) bool {
	return read.HasSnapshot &&
		read.State.Status == semdb.ValidationStatusOK &&
		read.State.Generation == generation &&
		read.State.PublishedGeneration == generation &&
		read.Snapshot.Generation == generation &&
		strings.TrimSpace(read.Snapshot.StaleReason) == ""
}

func (c *RefreshCoordinator) GetRepairReview(id string) (validate.RepairReview, error) {
	if c == nil || c.repairStore == nil {
		return validate.RepairReview{}, &validate.RepairReviewError{Code: validate.RepairReviewErrorAuthorityUnavailable, Message: "repair authority is unavailable"}
	}
	return c.repairStore.Get(id)
}

// ApplyRepairReview holds the generation admission boundary through apply so
// a refresh cannot invalidate the review between its current-generation check
// and canonical repair execution.
func (c *RefreshCoordinator) ApplyRepairReview(ctx context.Context, id string, request validate.RepairReviewApplyRequest) (validate.Result, *validate.FixExecution, error) {
	store := c.currentStore()
	if c == nil || store == nil || c.repairStore == nil {
		return validate.Result{}, nil, &validate.RepairReviewError{Code: validate.RepairReviewErrorAuthorityUnavailable, Message: "repair authority is unavailable"}
	}
	if c.applyOptions.PostApplyRefresher != nil {
		request.Options.PostApplyRefresher = c.applyOptions.PostApplyRefresher
	}
	request.Options.AllowHistorical = c.applyOptions.AllowHistorical
	if c.applyOptions.ReplanCommand != "" {
		request.Options.ReplanCommand = c.applyOptions.ReplanCommand
	}
	review, err := c.repairStore.Get(id)
	if err != nil {
		return validate.Result{}, nil, err
	}
	// Terminal retries are retrieval of a recorded outcome, not new mutation
	// authority. Preserve their idempotent result after later refreshes.
	if review.State == validate.RepairReviewApplied || review.State == validate.RepairReviewFailed {
		return c.repairStore.Apply(ctx, id, request)
	}
	if review.State != validate.RepairReviewPending && review.State != validate.RepairReviewApplying {
		return c.repairStore.Apply(ctx, id, request)
	}
	c.generationMu.Lock()
	defer c.generationMu.Unlock()
	review, err = c.repairStore.Get(id)
	if err != nil {
		return validate.Result{}, nil, err
	}
	if review.State != validate.RepairReviewPending && review.State != validate.RepairReviewApplying {
		return c.repairStore.Apply(ctx, id, request)
	}
	summary, current, err := store.CurrentValidationRepairFingerprint(ctx, request.Generation)
	if err != nil {
		return validate.Result{}, nil, err
	}
	if !current {
		return validate.Result{}, nil, &validate.RepairReviewError{Code: validate.RepairReviewErrorGenerationMismatch, Message: "validation generation no longer has live repair authority"}
	}
	if review.SummaryFingerprint == "" || review.SummaryFingerprint != strings.TrimSpace(summary) {
		return validate.Result{}, nil, &validate.RepairReviewError{Code: validate.RepairReviewErrorPlanFingerprintMismatch, Message: "repair action summary no longer matches published validation authority"}
	}
	return c.repairStore.Apply(ctx, id, request)
}
