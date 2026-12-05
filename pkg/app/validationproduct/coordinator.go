package validationproduct

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/validationrun"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/skilloverlay"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

var (
	ErrRefreshSuperseded       = errors.New("validation refresh superseded")
	ErrValidationInputsChanged = validationrun.ErrValidationInputsChanged
)

type RefreshRun func(context.Context) (AuthoritativeRun, error)

type RefreshCoordinatorOptions struct {
	Context       context.Context
	Store         *semdb.Store
	VaultDef      obsidian.VaultDefinition
	VaultDefFunc  func() obsidian.VaultDefinition
	NoteMetadata  notemeta.Indexer
	RepairStore   *validate.RepairReviewStore
	Run           RefreshRun
	MaxIssues     int
	SkillOverlays func() (skilloverlay.Manifest, error)
	ApplyOptions  validate.ApplyOptions
	// BuildVersion overrides validationrun.DefaultBuildVersion when non-empty (for tests).
	BuildVersion string
}

type validationAuthority struct {
	generation int64
	snapshot   semdb.ValidationSnapshot
	run        AuthoritativeRun
}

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

// RefreshCoordinator serializes publication identity while allowing a newer
// request to cancel and supersede an older validation run.
type RefreshCoordinator struct {
	ctx           context.Context
	store         *semdb.Store
	vaultDef      obsidian.VaultDefinition
	vaultDefFunc  func() obsidian.VaultDefinition
	noteMetadata  notemeta.Indexer
	skillOverlays func() (skilloverlay.Manifest, error)
	buildVersion  string
	repairStore   *validate.RepairReviewStore
	run           RefreshRun
	applyOptions  validate.ApplyOptions

	startMu sync.Mutex
	cancel  context.CancelFunc
	// inflight tracks an active non-forced RefreshIfStale run so concurrent
	// startup or background triggers for the same fingerprint coalesce into one run.
	inflight atomic.Pointer[inflightRefresh]
	// generationMu prevents a repair apply from passing its generation check
	// while a refresh advances the durable current generation.
	generationMu sync.Mutex
	// hydrateMu serializes on-demand repair authority creation after a restart
	// that skipped the startup validation suite. It is only acquired while
	// generationMu is not held.
	hydrateMu sync.Mutex

	authorityMu  sync.RWMutex
	authority    *validationAuthority
	afterPublish func(int64)
}

func NewRefreshCoordinator(opts RefreshCoordinatorOptions) *RefreshCoordinator {
	ctx := opts.Context
	if ctx == nil {
		ctx = context.Background()
	}
	repairStore := opts.RepairStore
	if repairStore == nil {
		repairStore = validate.NewRepairReviewStore(validate.RepairReviewStoreOptions{})
	}
	c := &RefreshCoordinator{
		ctx:           ctx,
		store:         opts.Store,
		vaultDef:      opts.VaultDef,
		vaultDefFunc:  opts.VaultDefFunc,
		noteMetadata:  opts.NoteMetadata,
		skillOverlays: opts.SkillOverlays,
		buildVersion:  opts.BuildVersion,
		repairStore:   repairStore,
		run:           opts.Run,
		applyOptions:  opts.ApplyOptions,
	}
	if c.run == nil {
		c.run = func(ctx context.Context) (AuthoritativeRun, error) {
			return RunLive(ctx, opts.NoteMetadata, c.currentVaultDef(), opts.MaxIssues, opts.SkillOverlays)
		}
	}
	return c
}

func (c *RefreshCoordinator) currentVaultDef() obsidian.VaultDefinition {
	if c.vaultDefFunc != nil {
		def := c.vaultDefFunc()
		if strings.TrimSpace(def.BasePath()) != "" {
			return def
		}
	}
	return c.vaultDef
}

// CurrentFingerprint computes the canonical validation input fingerprint for
// the coordinator's current vault and store state.
func (c *RefreshCoordinator) CurrentFingerprint(ctx context.Context) (validationrun.InputFingerprint, error) {
	if c == nil || c.store == nil {
		return validationrun.InputFingerprint{}, fmt.Errorf("validation refresh coordinator is unavailable")
	}
	if ctx == nil {
		ctx = c.ctx
	}
	return validationrun.ComputeInputFingerprint(ctx, validationrun.InputFingerprintOptions{
		VaultDef:      c.currentVaultDef(),
		Store:         c.store,
		SkillOverlays: c.skillOverlays,
		BuildVersion:  c.buildVersion,
	})
}

// MatchesInflight reports whether an active non-forced RefreshIfStale run is
// already computing currentGeneration for the exact same input fingerprint.
func (c *RefreshCoordinator) MatchesInflight(fp validationrun.InputFingerprint, currentGeneration int64) bool {
	if c == nil {
		return false
	}
	active := c.inflight.Load()
	return active != nil && active.generation == currentGeneration && active.matches(fp)
}

// Refresh forces a full validation run and publishes one generation regardless
// of whether the persisted snapshot already matches the current inputs.
// Manual refresh triggers (POST /api/v2/validate/refresh and post-edit saves)
// use this path. Only the generation accepted by the durable store becomes
// repair authority.
func (c *RefreshCoordinator) Refresh(ctx context.Context) error {
	if c == nil || c.store == nil || c.run == nil {
		return fmt.Errorf("validation refresh coordinator is unavailable")
	}
	if ctx == nil {
		ctx = c.ctx
	}
	preFP, preFPErr := c.CurrentFingerprint(ctx)
	hasPreFP := preFPErr == nil
	preDiskDigest, hasPreDisk := c.capturePreRunDiskNotes(ctx, preFP, hasPreFP)

	c.generationMu.Lock()
	c.startMu.Lock()
	runCtx, cancel := context.WithCancel(ctx)
	generation, err := c.store.SetValidationRunning(ctx)
	if err == nil {
		// Advance the durable generation before cancellation lets the old run
		// finish. Failed admission must leave that run in control.
		c.inflight.Store(nil)
		if c.cancel != nil {
			c.cancel()
		}
		c.cancel = cancel
	}
	c.startMu.Unlock()
	c.generationMu.Unlock()
	if err != nil {
		cancel()
		return err
	}
	defer cancel()

	return c.executeAndPublish(ctx, runCtx, generation, preFP, hasPreFP, preDiskDigest, hasPreDisk)
}

// RefreshIfStale reuses a matching, complete, OK published snapshot when all
// validation inputs are unchanged, and coalesces concurrent non-forced requests
// for the same input fingerprint so at most one suite run executes.
func (c *RefreshCoordinator) RefreshIfStale(ctx context.Context) (bool, error) {
	if c == nil || c.store == nil || c.run == nil {
		return false, fmt.Errorf("validation refresh coordinator is unavailable")
	}
	if ctx == nil {
		ctx = c.ctx
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}

	preFP, preFPErr := c.CurrentFingerprint(ctx)
	hasPreFP := preFPErr == nil
	if hasPreFP {
		read, readErr := c.store.GetValidationStateSnapshot(ctx)
		if readErr == nil && validationrun.SnapshotReusable(read, preFP) {
			return false, nil
		}
	}
	preDiskDigest, hasPreDisk := c.capturePreRunDiskNotes(ctx, preFP, hasPreFP)

	c.generationMu.Lock()
	c.startMu.Lock()
	read, readErr := c.store.GetValidationStateSnapshot(ctx)
	if hasPreFP && readErr == nil && validationrun.SnapshotReusable(read, preFP) {
		c.startMu.Unlock()
		c.generationMu.Unlock()
		return false, nil
	}
	if hasPreFP && readErr == nil {
		if active := c.inflight.Load(); active != nil && active.matches(preFP) && read.State.Generation == active.generation {
			if detach, ok := active.tryAttachWaiter(ctx); ok {
				c.startMu.Unlock()
				c.generationMu.Unlock()
				defer detach()
				select {
				case <-active.done:
					return false, active.err
				case <-ctx.Done():
					return false, ctx.Err()
				}
			}
		}
	}

	generation, err := c.store.SetValidationRunning(ctx)
	var inflight *inflightRefresh
	var runCtx context.Context
	var detach func()
	if err == nil {
		baseCtx := c.ctx
		if baseCtx == nil {
			baseCtx = context.Background()
		}
		inflight, runCtx = newInflightRefresh(baseCtx, generation, preFP)
		var attached bool
		detach, attached = inflight.tryAttachWaiter(ctx)
		if !attached {
			detach = func() {}
		}
		c.inflight.Store(inflight)
		if c.cancel != nil {
			c.cancel()
		}
		c.cancel = inflight.cancel
	}
	c.startMu.Unlock()
	c.generationMu.Unlock()
	if err != nil {
		return false, err
	}
	defer detach()

	runErr := c.executeAndPublish(ctx, runCtx, generation, preFP, hasPreFP, preDiskDigest, hasPreDisk)
	c.inflight.CompareAndSwap(inflight, nil)
	inflight.finish(runErr)
	return true, runErr
}

func (c *RefreshCoordinator) capturePreRunDiskNotes(ctx context.Context, preFP validationrun.InputFingerprint, hasPreFP bool) (string, bool) {
	vaultDef := c.currentVaultDef()
	if strings.TrimSpace(vaultDef.BasePath()) == "" {
		return "", false
	}
	if c.noteMetadata.Validate() == nil && hasPreFP && preFP.MetadataReady {
		return "", false
	}
	digest, err := validationrun.DiskNotesDigest(ctx, vaultDef, &obsidian.Note{})
	if err != nil {
		return "", false
	}
	return digest, true
}

func (c *RefreshCoordinator) executeAndPublish(
	callerCtx context.Context,
	runCtx context.Context,
	generation int64,
	preFP validationrun.InputFingerprint,
	hasPreFP bool,
	preDiskDigest string,
	hasPreDisk bool,
) error {
	started := time.Now()
	run, runErr := c.run(runCtx)
	duration := time.Since(started).Milliseconds()
	if runErr == nil {
		runErr = runCtx.Err()
	}
	if runErr != nil {
		return c.finishError(callerCtx, generation, duration, runErr)
	}

	publishCtx := context.WithoutCancel(callerCtx)
	postFP, hasPostFP, drifted, verifyErr := c.verifyNoInputDrift(publishCtx, preFP, hasPreFP, preDiskDigest, hasPreDisk, run)
	if verifyErr != nil {
		return c.finishError(callerCtx, generation, duration, verifyErr)
	}
	if drifted {
		c.generationMu.Lock()
		state, stateErr := c.store.GetValidationState(publishCtx)
		if stateErr == nil && state.Generation == generation {
			_, _ = c.store.MarkPublishedValidationStale(publishCtx, "validation inputs changed during run")
		}
		c.generationMu.Unlock()
		return fmt.Errorf("%w: %w", ErrRefreshSuperseded, ErrValidationInputsChanged)
	}

	snapshot, err := c.buildSnapshot(publishCtx, generation, started, duration, run, postFP, hasPostFP)
	if err != nil {
		return c.finishError(callerCtx, generation, duration, err)
	}
	published, err := c.store.PublishValidationSnapshot(publishCtx, snapshot)
	if err != nil {
		return c.finishError(callerCtx, generation, duration, err)
	}
	if !published {
		return ErrRefreshSuperseded
	}
	if c.afterPublish != nil {
		c.afterPublish(generation)
	}

	// Publication and authority installation are distinct stores. Recheck the
	// durable winner while holding the same admission lock used by refresh
	// starts and repair applies so a delayed older publisher cannot replace a
	// newer in-memory authority.
	c.generationMu.Lock()
	defer c.generationMu.Unlock()
	state, err := c.store.GetValidationState(publishCtx)
	if err != nil {
		return err
	}
	if state.Status != semdb.ValidationStatusOK || state.Generation != generation || state.PublishedGeneration != generation {
		return ErrRefreshSuperseded
	}
	c.authorityMu.Lock()
	c.authority = &validationAuthority{generation: generation, snapshot: snapshot, run: run}
	c.authorityMu.Unlock()
	c.repairStore.MarkVaultStale(snapshot.VaultIdentity, generation, "a newer validation generation was published")
	return nil
}

func (c *RefreshCoordinator) verifyNoInputDrift(
	ctx context.Context,
	preFP validationrun.InputFingerprint,
	hasPreFP bool,
	preDiskDigest string,
	hasPreDisk bool,
	run AuthoritativeRun,
) (validationrun.InputFingerprint, bool, bool, error) {
	if run.InputsDrifted {
		return validationrun.InputFingerprint{}, false, true, nil
	}
	vaultDef := c.currentVaultDef()
	if strings.TrimSpace(vaultDef.BasePath()) == "" {
		return validationrun.InputFingerprint{}, false, false, nil
	}
	postFP, err := c.CurrentFingerprint(ctx)
	if err != nil {
		return validationrun.InputFingerprint{}, false, false, err
	}
	if run.PreSuiteFingerprint.Digest != "" {
		// RunLiveOnLane verified drift against its own projection store inside
		// afterSuite. If c.store is the same indexed store, also verify no
		// change occurred between RunLiveOnLane returning and publication.
		if postFP.MetadataReady && !fingerprintsMatchMutableInputs(run.PreSuiteFingerprint, postFP) {
			return postFP, true, true, nil
		}
	} else if hasPreFP && !fingerprintsMatchMutableInputs(preFP, postFP) {
		return postFP, true, true, nil
	}

	noteMeta := run.RunContext.NoteMetadata
	if noteMeta.Validate() != nil {
		noteMeta = c.noteMetadata
	}
	reader := run.RunContext.NoteReader
	if reader == nil {
		reader = &obsidian.Note{}
	}
	if noteMeta.Validate() == nil && postFP.MetadataReady {
		match, verifyErr := validationrun.VerifyDiskNotesMatchStore(ctx, noteMeta, vaultDef, reader, c.store)
		if verifyErr != nil {
			return postFP, true, false, verifyErr
		}
		if !match {
			return postFP, true, true, nil
		}
	} else if hasPreDisk {
		postDiskDigest, verifyErr := validationrun.DiskNotesDigest(ctx, vaultDef, reader)
		if verifyErr != nil {
			return postFP, true, false, verifyErr
		}
		if postDiskDigest != preDiskDigest {
			return postFP, true, true, nil
		}
	}
	return postFP, true, false, nil
}

func fingerprintsMatchMutableInputs(before, after validationrun.InputFingerprint) bool {
	return before.ConfigDigest == after.ConfigDigest &&
		before.SchemaDigest == after.SchemaDigest &&
		before.NoteStateDigest == after.NoteStateDigest &&
		before.CodeIndexDigest == after.CodeIndexDigest &&
		before.InternalFilesDigest == after.InternalFilesDigest &&
		before.SchemaIdentity == after.SchemaIdentity &&
		before.InputRevision == after.InputRevision
}

func (c *RefreshCoordinator) finishError(ctx context.Context, generation, duration int64, runErr error) error {
	updated, stateErr := c.store.SetValidationError(context.WithoutCancel(ctx), generation, runErr.Error(), duration)
	if stateErr != nil {
		return errors.Join(runErr, stateErr)
	}
	if !updated {
		return ErrRefreshSuperseded
	}
	return runErr
}

func (c *RefreshCoordinator) buildSnapshot(
	ctx context.Context,
	generation int64,
	started time.Time,
	duration int64,
	run AuthoritativeRun,
	fp validationrun.InputFingerprint,
	hasFP bool,
) (semdb.ValidationSnapshot, error) {
	completion := semdb.ValidationCompletionComplete
	staleReason := ""
	for _, outcome := range run.Result.Outcomes {
		if outcome.Outcome == validate.CheckOutcomeBlocked {
			completion = semdb.ValidationCompletionIncomplete
			staleReason = "selected checks were blocked"
			break
		}
	}
	vaultDef := c.currentVaultDef()
	vaultIdentity := strings.TrimSpace(vaultDef.Name)
	if vaultIdentity == "" {
		vaultIdentity = strings.TrimSpace(vaultDef.BasePath())
	}
	schemaIdentity, configIdentity, inputRevision := "", "", ""
	if hasFP {
		schemaIdentity = fp.SchemaIdentity
		configIdentity = fp.Digest
		inputRevision = fp.InputRevision
	} else {
		configBytes, _ := json.Marshal(run.Result.EffectiveChecks)
		configHash := sha256.Sum256(configBytes)
		configIdentity = fmt.Sprintf("sha256:%x", configHash[:])
		if state, err := c.store.GetOntologySchemaState(ctx); err == nil {
			schemaIdentity = state.SchemaHash
		}
		if state, err := c.store.GetNoteMetadataState(ctx); err == nil {
			inputRevision = state.NotesHash
		}
	}
	return validationrun.BuildDiagnosticSnapshot(run.Result, validate.DiagnosticSnapshotContext{
		VaultIdentity: vaultIdentity, Scope: "default", Generation: generation,
		SchemaIdentity: schemaIdentity, ConfigIdentity: configIdentity,
		InputRevision: inputRevision, StartedAt: started.Unix(), FinishedAt: time.Now().Unix(),
		DurationMs: duration, Completion: completion, StaleReason: staleReason, NotePaths: run.NotePaths,
	})
}

// CreateRepairReview stages actions only from the latest successfully
// published generation. If no in-memory authority exists (for example after a
// restart that skipped startup validation), it creates authority on demand by
// running the suite under current generation, fingerprint, and source checks.
func (c *RefreshCoordinator) CreateRepairReview(ctx context.Context, generation int64, planFingerprint string, actionIDs []string) (validate.RepairReview, error) {
	if c == nil || c.store == nil || c.repairStore == nil {
		return validate.RepairReview{}, &validate.RepairReviewError{Code: validate.RepairReviewErrorAuthorityUnavailable, Message: "repair authority is unavailable"}
	}
	if ctx == nil {
		ctx = c.ctx
	}
	c.generationMu.Lock()
	read, err := c.store.GetValidationStateSnapshot(ctx)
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
		preFP, fpErr := c.CurrentFingerprint(ctx)
		if fpErr != nil {
			c.generationMu.Unlock()
			return validate.RepairReview{}, &validate.RepairReviewError{Code: validate.RepairReviewErrorRevalidationRequired, Message: fpErr.Error()}
		}
		if !validationrun.SnapshotReusable(read, preFP) {
			c.generationMu.Unlock()
			return validate.RepairReview{}, &validate.RepairReviewError{Code: validate.RepairReviewErrorRevalidationRequired, Message: "validation inputs changed since this generation was published; revalidate before repairing"}
		}
		c.generationMu.Unlock()

		var hydrateErr error
		authority, hydrateErr = c.hydrateAuthorityOnDemand(ctx, generation, planFingerprint)
		if hydrateErr != nil {
			return validate.RepairReview{}, hydrateErr
		}
		c.generationMu.Lock()
		// Re-check durable generation after hydration before staging the review.
		afterRead, err := c.store.GetValidationStateSnapshot(ctx)
		if err != nil {
			c.generationMu.Unlock()
			return validate.RepairReview{}, err
		}
		if !validationGenerationCurrent(afterRead, generation) {
			c.generationMu.Unlock()
			return validate.RepairReview{}, &validate.RepairReviewError{Code: validate.RepairReviewErrorGenerationMismatch, Message: "validation generation no longer has live repair authority"}
		}
	}
	defer c.generationMu.Unlock()

	request := validate.RepairReviewCreateRequest{
		VaultIdentity: authority.snapshot.VaultIdentity, Generation: generation,
		PlanFingerprint: planFingerprint, ActionIDs: append([]string(nil), actionIDs...),
		Result: authority.run.Result.Result, RunContext: authority.run.RunContext,
	}
	if request.Result.FixPlan == nil {
		return validate.RepairReview{}, &validate.RepairReviewError{Code: validate.RepairReviewErrorAuthorityUnavailable, Message: "validation result has no repair plan"}
	}
	if strings.TrimSpace(planFingerprint) != request.Result.FixPlan.Fingerprint {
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

func (c *RefreshCoordinator) hydrateAuthorityOnDemand(ctx context.Context, generation int64, planFingerprint string) (*validationAuthority, error) {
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
	preDiskDigest, hasPreDisk := c.capturePreRunDiskNotes(ctx, preFP, true)

	run, runErr := c.run(ctx)
	if runErr != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &validate.RepairReviewError{Code: validate.RepairReviewErrorRevalidationRequired, Message: runErr.Error()}
	}
	postFP, hasPostFP, drifted, verifyErr := c.verifyNoInputDrift(ctx, preFP, true, preDiskDigest, hasPreDisk, run)
	if verifyErr != nil {
		return nil, &validate.RepairReviewError{Code: validate.RepairReviewErrorRevalidationRequired, Message: verifyErr.Error()}
	}
	if drifted {
		return nil, &validate.RepairReviewError{Code: validate.RepairReviewErrorRevalidationRequired, Message: "validation inputs changed while preparing repair authority; revalidate before repairing"}
	}

	c.generationMu.Lock()
	defer c.generationMu.Unlock()
	read, err := c.store.GetValidationStateSnapshot(ctx)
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
	if run.Result.Result.FixPlan.Fingerprint != trimmedPlan || strings.TrimSpace(read.Snapshot.RepairPlanFingerprint) != trimmedPlan {
		return nil, &validate.RepairReviewError{Code: validate.RepairReviewErrorRevalidationRequired, Message: "vault sources changed since this generation was published; revalidate before repairing"}
	}

	c.authorityMu.Lock()
	if c.authority != nil && c.authority.generation == generation {
		installed := c.authority
		c.authorityMu.Unlock()
		return installed, nil
	}
	installed := &validationAuthority{generation: generation, snapshot: read.Snapshot, run: run}
	c.authority = installed
	c.authorityMu.Unlock()
	return installed, nil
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
	if c == nil || c.store == nil || c.repairStore == nil {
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
	state, err := c.store.GetValidationState(ctx)
	if err != nil {
		return validate.Result{}, nil, err
	}
	if state.Status != semdb.ValidationStatusOK || state.Generation != request.Generation || state.PublishedGeneration != request.Generation {
		return validate.Result{}, nil, &validate.RepairReviewError{Code: validate.RepairReviewErrorGenerationMismatch, Message: "validation generation no longer has live repair authority"}
	}
	return c.repairStore.Apply(ctx, id, request)
}
