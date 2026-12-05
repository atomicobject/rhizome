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
	generation  int64
	snapshot    semdb.ValidationSnapshot
	run         AuthoritativeRun
	reboundPlan bool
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
	// inflight tracks an active startup RefreshIfStale run so concurrent
	// startup triggers for the same fingerprint coalesce into one run.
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

func (c *RefreshCoordinator) vaultIdentity() string {
	vaultDef := c.currentVaultDef()
	if name := strings.TrimSpace(vaultDef.Name); name != "" {
		return name
	}
	return strings.TrimSpace(vaultDef.BasePath())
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
		NoteMetadata:  c.noteMetadata,
		SkillOverlays: c.skillOverlays,
		BuildVersion:  c.buildVersion,
	})
}

// Refresh forces a full validation run and publishes one generation regardless
// of whether the persisted snapshot already matches the current inputs.
// Manual refresh triggers and live invalidations use this path. Only the
// generation accepted by the durable store becomes repair authority.
func (c *RefreshCoordinator) Refresh(ctx context.Context) error {
	if c == nil || c.store == nil || c.run == nil {
		return fmt.Errorf("validation refresh coordinator is unavailable")
	}
	if ctx == nil {
		ctx = c.ctx
	}
	preFP, preFPErr := c.CurrentFingerprint(ctx)
	hasPreFP := preFPErr == nil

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

	return c.executeAndPublish(ctx, runCtx, generation, preFP, hasPreFP)
}

// RefreshIfStale reuses a matching, complete, OK published snapshot at startup
// when all validation inputs are unchanged, and coalesces concurrent startup
// requests for the same input fingerprint so at most one suite run executes.
// Callers must invoke this only after boot hash-first indexing has updated
// note_metadata_state.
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

	runErr := c.executeAndPublish(ctx, runCtx, generation, preFP, hasPreFP)
	c.inflight.CompareAndSwap(inflight, nil)
	inflight.finish(runErr)
	return true, runErr
}

func (c *RefreshCoordinator) executeAndPublish(
	callerCtx context.Context,
	runCtx context.Context,
	generation int64,
	preFP validationrun.InputFingerprint,
	hasPreFP bool,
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
	postFP, hasPostFP, drifted, verifyErr := c.verifyNoInputDrift(publishCtx, preFP, hasPreFP, run)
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
	run AuthoritativeRun,
) (validationrun.InputFingerprint, bool, bool, error) {
	vaultDef := c.currentVaultDef()
	if strings.TrimSpace(vaultDef.BasePath()) == "" {
		return validationrun.InputFingerprint{}, false, false, nil
	}
	postFP, err := c.CurrentFingerprint(ctx)
	if err != nil {
		return validationrun.InputFingerprint{}, false, false, err
	}
	if run.observed.hasApplicability && !run.observed.applicability.Equal(postFP.Applicability) {
		return postFP, true, true, nil
	}
	if hasPreFP {
		if preFP.ConfigDigest != postFP.ConfigDigest ||
			preFP.CodeIndexDigest != postFP.CodeIndexDigest ||
			preFP.InternalFilesDigest != postFP.InternalFilesDigest ||
			preFP.SchemaOnDiskDigest != postFP.SchemaOnDiskDigest {
			return postFP, true, true, nil
		}
	}
	if run.observed.projection.hasProjection && postFP.MetadataReady {
		if postFP.InputRevision != run.observed.projection.notesHash ||
			postFP.NoteRawHash != run.observed.projection.rawNotesHash ||
			postFP.SchemaIdentity != run.observed.projection.schemaHash {
			return postFP, true, true, nil
		}
	} else if hasPreFP {
		if preFP.NoteStateDigest != postFP.NoteStateDigest ||
			preFP.InputRevision != postFP.InputRevision ||
			preFP.SchemaDigest != postFP.SchemaDigest ||
			preFP.SchemaIdentity != postFP.SchemaIdentity {
			return postFP, true, true, nil
		}
	}
	// One cheap content-only disk check on runs that publish, catching external
	// note writes that raced between suite reads and publication before SQLite
	// absorbed them.
	if postFP.MetadataReady && c.noteMetadata.Validate() == nil {
		matched, diskErr := validationrun.DiskNotesMatchStore(ctx, c.noteMetadata, vaultDef, run.RunContext.NoteReader, c.store)
		if diskErr != nil {
			return postFP, true, false, diskErr
		}
		if !matched {
			return postFP, true, true, nil
		}
	}
	return postFP, true, false, nil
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
	vaultIdentity := c.vaultIdentity()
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
