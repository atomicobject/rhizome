package validationrun

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/diagnostics"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/logging"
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
	return IndexValidationSnapshotWithFingerprint(ctx, noteMetadata, vaultDef, runtime, runtimeErr, maxIssues, skillOverlays, nil, nil)
}

// IndexValidationSnapshotWithFingerprint runs the configured default suite and
// returns the complete sanitized cache contract, optionally reusing a
// caller-supplied Prepared state and pre-run InputFingerprint (such as the
// cache-reuse probe computed immediately prior) to avoid redundant repo, git,
// and database fingerprinting.
func IndexValidationSnapshotWithFingerprint(
	ctx context.Context,
	noteMetadata notemeta.Indexer,
	vaultDef obsidian.VaultDefinition,
	runtime *ontology.Runtime,
	runtimeErr error,
	maxIssues int,
	skillOverlays func() (skilloverlay.Manifest, error),
	prepared *Prepared,
	preFP *InputFingerprint,
) (semdb.ValidationSnapshot, int64, error) {
	started := time.Now()
	perfCtx := indexingperf.WithPhase(ctx, "validation_snapshot")
	defer func() {
		indexingperf.ObserveLatency(perfCtx, indexingperf.ValidationSnapshotDuration, time.Since(started))
	}()
	if maxIssues <= 0 {
		maxIssues = 500
	}

	var (
		prep Prepared
		err  error
	)
	if prepared != nil && prepared.LocalConfig != nil {
		prep = *prepared
		prep.RunContext.MaxIssues = maxIssues
	} else {
		prep, err = Prepare(vaultDef, noteMetadata, nil, maxIssues, skillOverlays)
		if err != nil {
			durationMs := time.Since(started).Milliseconds()
			recordValidationSnapshotDiagnostic(ctx, "prepare", durationMs, nil, nil, err)
			return semdb.ValidationSnapshot{}, durationMs, err
		}
	}

	var store *semdb.Store
	if runtime != nil {
		store = runtime.Store
	}
	fpOpts := InputFingerprintOptions{
		VaultDef:      prep.RunContext.VaultDef,
		Store:         store,
		Runtime:       runtime,
		NoteMetadata:  noteMetadata,
		SkillOverlays: skillOverlays,
	}

	var initialFP InputFingerprint
	if preFP != nil && strings.TrimSpace(preFP.Digest) != "" {
		initialFP = *preFP
	} else {
		preOpts := fpOpts
		preOpts.Prepared = &prep
		fpStarted := time.Now()
		initialFP, err = ComputeInputFingerprint(ctx, preOpts)
		indexingperf.ObserveLatency(perfCtx, indexingperf.ValidationSnapshotFingerprint, time.Since(fpStarted))
		if err != nil {
			durationMs := time.Since(started).Milliseconds()
			recordValidationSnapshotDiagnostic(ctx, "pre_fingerprint", durationMs, nil, nil, err)
			return semdb.ValidationSnapshot{}, durationMs, err
		}
	}

	suiteStarted := time.Now()
	result, err := RunPrepared(ctx, prep, validate.ScanOptions{MaxIssues: maxIssues}, runtime, runtimeErr)
	indexingperf.ObserveLatency(perfCtx, indexingperf.ValidationSnapshotSuite, time.Since(suiteStarted))
	durationMs := time.Since(started).Milliseconds()
	if err != nil {
		recordValidationSnapshotDiagnostic(ctx, "run", durationMs, &result, nil, err)
		return semdb.ValidationSnapshot{}, durationMs, err
	}

	postFPStarted := time.Now()
	postFP, err := ComputeInputFingerprint(ctx, fpOpts)
	indexingperf.ObserveLatency(perfCtx, indexingperf.ValidationSnapshotFingerprint, time.Since(postFPStarted))
	if err != nil {
		durationMs = time.Since(started).Milliseconds()
		recordValidationSnapshotDiagnostic(ctx, "post_fingerprint", durationMs, &result, nil, err)
		return semdb.ValidationSnapshot{}, durationMs, err
	}
	if drifted := fingerprintDriftFields(initialFP, postFP); len(drifted) > 0 {
		durationMs = time.Since(started).Milliseconds()
		recordValidationSnapshotDiagnostic(ctx, "fingerprint_drift", durationMs, &result, drifted, ErrValidationInputsChanged)
		return semdb.ValidationSnapshot{}, durationMs, ErrValidationInputsChanged
	}
	if postFP.MetadataReady && store != nil && noteMetadata.Validate() == nil {
		diskStarted := time.Now()
		matched, diskErr := DiskNotesMatchStore(ctx, noteMetadata, prep.RunContext.VaultDef, prep.RunContext.NoteReader, store)
		indexingperf.ObserveLatency(perfCtx, indexingperf.ValidationSnapshotDiskMatch, time.Since(diskStarted))
		if diskErr != nil {
			durationMs = time.Since(started).Milliseconds()
			recordValidationSnapshotDiagnostic(ctx, "disk_notes_check", durationMs, &result, nil, diskErr)
			return semdb.ValidationSnapshot{}, durationMs, diskErr
		}
		if !matched {
			durationMs = time.Since(started).Milliseconds()
			recordValidationSnapshotDiagnostic(ctx, "disk_notes_drift", durationMs, &result, []string{"disk_notes"}, ErrValidationInputsChanged)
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
			durationMs = time.Since(started).Milliseconds()
			err = fmt.Errorf("read indexed note inventory: %w", err)
			recordValidationSnapshotDiagnostic(ctx, "note_inventory", durationMs, &result, nil, err)
			return semdb.ValidationSnapshot{}, durationMs, err
		}
	}
	durationMs = time.Since(started).Milliseconds()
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
	if err != nil {
		recordValidationSnapshotDiagnostic(ctx, "build_snapshot", durationMs, &result, nil, err)
	}
	return snapshot, durationMs, err
}

func fingerprintDriftFields(pre, post InputFingerprint) []string {
	var drifted []string
	if post.Digest != pre.Digest {
		if post.BuildVersionDigest != pre.BuildVersionDigest {
			drifted = append(drifted, "build")
		}
		if post.ConfigDigest != pre.ConfigDigest {
			drifted = append(drifted, "config")
		}
		if post.SchemaDigest != pre.SchemaDigest {
			drifted = append(drifted, "schema")
		}
		if post.NoteStateDigest != pre.NoteStateDigest {
			drifted = append(drifted, "notes")
		}
		if post.CodeIndexDigest != pre.CodeIndexDigest {
			drifted = append(drifted, "code")
		}
		if post.InternalFilesDigest != pre.InternalFilesDigest {
			drifted = append(drifted, "internal")
		}
		if len(drifted) == 0 {
			drifted = append(drifted, "digest")
		}
	}
	if post.SchemaIdentity != pre.SchemaIdentity {
		drifted = append(drifted, "schema_identity")
	}
	if post.InputRevision != pre.InputRevision {
		drifted = append(drifted, "input_revision")
	}
	if !post.Applicability.Equal(pre.Applicability) {
		drifted = append(drifted, "applicability")
	}
	return drifted
}

func recordValidationSnapshotDiagnostic(
	ctx context.Context,
	stage string,
	durationMs int64,
	result *ValidationResult,
	drifted []string,
	err error,
) {
	recorder := diagnostics.FromContext(ctx)
	if recorder == nil || err == nil {
		return
	}
	reason := logging.ClassifyError(err)
	if errors.Is(err, ErrValidationInputsChanged) {
		reason = "inputs_changed"
	}
	attrs := []slog.Attr{
		slog.String("stage", stage),
		slog.String("reason_code", reason),
		slog.Int64("duration_ms", durationMs),
	}
	if len(drifted) > 0 {
		attrs = append(attrs, slog.String("drift_fields", strings.Join(drifted, ",")))
	}
	if result != nil && len(result.Result.Checks) > 0 {
		entries := make([]string, 0, len(result.Result.Checks))
		for _, check := range result.Result.Checks {
			name := check.Name
			if canonical, ok := validate.CanonicalCheck(name); ok {
				name = canonical
			}
			entries = append(entries, fmt.Sprintf("%s:%d", name, check.DurationMs))
		}
		sort.Strings(entries)
		attrs = append(attrs, slog.String("check_durations_ms", strings.Join(entries, ",")))
	}
	recorder.EventQuiet(ctx, slog.LevelWarn, "validation", "validation_snapshot.failed", "", attrs...)
}
