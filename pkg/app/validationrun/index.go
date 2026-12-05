package validationrun

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/skilloverlay"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// IndexValidationSnapshot runs the configured default suite and returns the
// complete sanitized cache contract. Private repair authority and executable
// operation payloads remain only in the in-memory Result.
func IndexValidationSnapshot(ctx context.Context, noteMetadata notemeta.Indexer, vaultDef obsidian.VaultDefinition, runtime *ontology.Runtime, runtimeErr error, maxIssues int, skillOverlays func() (skilloverlay.Manifest, error)) (semdb.ValidationSnapshot, int64, error) {
	started := time.Now()
	if maxIssues <= 0 {
		maxIssues = 500
	}
	prepared, err := Prepare(vaultDef, noteMetadata, nil, maxIssues, skillOverlays)
	if err != nil {
		return semdb.ValidationSnapshot{}, time.Since(started).Milliseconds(), err
	}
	var store *semdb.Store
	if runtime != nil {
		store = runtime.Store
	}
	fpOpts := InputFingerprintOptions{
		VaultDef:      prepared.RunContext.VaultDef,
		Store:         store,
		Runtime:       runtime,
		RuntimeErr:    runtimeErr,
		SkillOverlays: skillOverlays,
	}
	preFP, err := ComputeInputFingerprint(ctx, fpOpts)
	if err != nil {
		return semdb.ValidationSnapshot{}, time.Since(started).Milliseconds(), err
	}
	var preDiskDigest string
	if store == nil || !preFP.MetadataReady {
		preDiskDigest, err = DiskNotesDigest(ctx, prepared.RunContext.VaultDef, prepared.RunContext.NoteReader)
		if err != nil {
			return semdb.ValidationSnapshot{}, time.Since(started).Milliseconds(), err
		}
	}

	result, err := RunPrepared(ctx, prepared, validate.ScanOptions{MaxIssues: maxIssues}, runtime, runtimeErr)
	durationMs := time.Since(started).Milliseconds()
	if err != nil {
		return semdb.ValidationSnapshot{}, durationMs, err
	}

	postFP, err := ComputeInputFingerprint(ctx, fpOpts)
	if err != nil {
		return semdb.ValidationSnapshot{}, durationMs, err
	}
	if postFP.Digest != preFP.Digest || postFP.SchemaIdentity != preFP.SchemaIdentity || postFP.InputRevision != preFP.InputRevision {
		return semdb.ValidationSnapshot{}, durationMs, ErrValidationInputsChanged
	}
	if store != nil && preFP.MetadataReady {
		match, verifyErr := VerifyDiskNotesMatchStore(ctx, noteMetadata, prepared.RunContext.VaultDef, prepared.RunContext.NoteReader, store)
		if verifyErr != nil {
			return semdb.ValidationSnapshot{}, durationMs, verifyErr
		}
		if !match {
			return semdb.ValidationSnapshot{}, durationMs, ErrValidationInputsChanged
		}
	} else {
		postDiskDigest, verifyErr := DiskNotesDigest(ctx, prepared.RunContext.VaultDef, prepared.RunContext.NoteReader)
		if verifyErr != nil {
			return semdb.ValidationSnapshot{}, durationMs, verifyErr
		}
		if postDiskDigest != preDiskDigest {
			return semdb.ValidationSnapshot{}, durationMs, ErrValidationInputsChanged
		}
	}

	vaultIdentity := strings.TrimSpace(vaultDef.Name)
	if vaultIdentity == "" {
		vaultIdentity = strings.TrimSpace(vaultDef.BasePath())
	}
	var notePaths []string
	if runtime != nil && runtime.Store != nil {
		notePaths, err = runtime.Store.NotePaths(ctx)
		if err != nil {
			return semdb.ValidationSnapshot{}, durationMs, fmt.Errorf("read indexed note inventory: %w", err)
		}
	}
	snapshot, err := BuildDiagnosticSnapshot(result, validate.DiagnosticSnapshotContext{
		VaultIdentity:  vaultIdentity,
		Scope:          "default",
		SchemaIdentity: postFP.SchemaIdentity,
		ConfigIdentity: postFP.Digest,
		InputRevision:  postFP.InputRevision,
		StartedAt:      started.Unix(),
		FinishedAt:     time.Now().Unix(),
		DurationMs:     durationMs,
		NotePaths:      notePaths,
	})
	return snapshot, durationMs, err
}
