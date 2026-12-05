package validationrun

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/skilloverlay"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/atomicobject/rhizome/pkg/vault/version"
)

const validationFingerprintFormatVersion = "validation-input-fingerprint:v2"

// ErrValidationInputsChanged reports that one or more validation inputs changed
// while a validation run was executing, so its result must not be certified current.
var ErrValidationInputsChanged = errors.New("validation inputs changed during run")

// InputFingerprintOptions supplies the inputs needed to compute one canonical
// validation input fingerprint shared by indexing and live refresh.
type InputFingerprintOptions struct {
	VaultDef      obsidian.VaultDefinition
	Store         *semdb.Store
	Runtime       *ontology.Runtime
	NoteMetadata  notemeta.Indexer
	Selectors     []string
	SkillOverlays func() (skilloverlay.Manifest, error)
	// Prepared optionally supplies the exact local config, selection, and
	// applicability feature facts already captured when applicability was
	// decided, preventing any drift window between Prepare and pre-run capture.
	Prepared *Prepared
	// BuildVersion overrides DefaultBuildVersion when non-empty (used in tests).
	BuildVersion string
}

// InputFingerprint captures the combined validation input fingerprint and its
// component digests. Digest is stored in ValidationSnapshot.ConfigIdentity;
// SchemaIdentity and InputRevision populate the matching snapshot columns.
type InputFingerprint struct {
	Digest              string
	SchemaIdentity      string
	InputRevision       string
	NoteRawHash         string
	SelectedChecks      []string
	Applicability       ApplicabilitySnapshot
	MetadataReady       bool
	BuildVersionDigest  string
	ConfigDigest        string
	SchemaDigest        string
	SchemaOnDiskDigest  string
	NoteStateDigest     string
	CodeIndexDigest     string
	InternalFilesDigest string
}

// DefaultBuildVersion returns a deterministic digest covering the binary build,
// ontology materialization version, code indexer version, and registered check
// catalog metadata. Development builds fold in executable size and mtime so a
// local rebuild forces revalidation.
func DefaultBuildVersion() string {
	id := version.Current()
	exeStamp := ""
	if id.IsDev() {
		if exe, err := os.Executable(); err == nil {
			if info, err := os.Stat(exe); err == nil {
				exeStamp = fmt.Sprintf("%d|%d", info.Size(), info.ModTime().UnixNano())
			}
		}
	}
	descriptors := validate.CheckDescriptors()
	payload, _ := json.Marshal(struct {
		Format         string                     `json:"format"`
		Version        string                     `json:"version"`
		Channel        string                     `json:"channel"`
		Commit         string                     `json:"commit,omitempty"`
		Dirty          bool                       `json:"dirty,omitempty"`
		Branch         string                     `json:"branch,omitempty"`
		ExeStamp       string                     `json:"exeStamp,omitempty"`
		OntologyMatVer int                        `json:"ontologyMaterializationVersion"`
		CodeIndexerVer string                     `json:"codeIndexerVersion"`
		Descriptors    []validate.CheckDescriptor `json:"descriptors"`
	}{
		Format:         validationFingerprintFormatVersion,
		Version:        id.Version,
		Channel:        id.Channel,
		Commit:         id.Commit,
		Dirty:          id.Dirty,
		Branch:         id.Branch,
		ExeStamp:       exeStamp,
		OntologyMatVer: ontology.OntologyMaterializationVersion,
		CodeIndexerVer: codeanchor.IndexerVersion,
		Descriptors:    descriptors,
	})
	return sha256Hex(payload)
}

// ComputeInputFingerprint hashes every input class the validation suite reads:
// build/checker version, effective checks and validation config, applicability
// feature facts, schema state and ontology readiness, note content state,
// code-index revision, and internal/non-note/git/code-scan files validation reads.
// The combined Digest excludes absolute vault paths and wall-clock timestamps so
// identical vaults at different paths produce the same ConfigIdentity.
func ComputeInputFingerprint(ctx context.Context, opts InputFingerprintOptions) (InputFingerprint, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return InputFingerprint{}, err
	}
	vaultPaths, err := paths.NewVaultPaths(opts.VaultDef.BasePath())
	if err != nil || vaultPaths.Root() == "" {
		return InputFingerprint{}, fmt.Errorf("validation vault root is required: %v", err)
	}
	root := vaultPaths.Root()

	var (
		local     *repoconfig.LocalConfig
		selection validate.Selection
		features  validate.VaultFeatureFacts
	)
	if opts.Prepared != nil && opts.Prepared.LocalConfig != nil {
		local = opts.Prepared.LocalConfig
		selection = opts.Prepared.Selection
		features = opts.Prepared.Applicability.Features
	} else {
		local, err = LoadLocalConfig(root)
		if err != nil {
			return InputFingerprint{}, fmt.Errorf("load validation config: %w", err)
		}
		suiteCfg := SuiteConfigFromLocal(local.Validation)
		selection, err = validate.ResolveSelection(opts.Selectors, suiteCfg)
		if err != nil {
			return InputFingerprint{}, err
		}
		features, err = vaultFeatureFacts(root, local, slices.Contains(selection.Checks, validate.CheckQueryRecipes))
		if err != nil {
			return InputFingerprint{}, err
		}
	}

	buildVer := strings.TrimSpace(opts.BuildVersion)
	if buildVer == "" {
		buildVer = DefaultBuildVersion()
	} else {
		buildVer = sha256Hex([]byte(validationFingerprintFormatVersion + "\x00custom-build:" + buildVer))
	}

	configDigest, err := computeConfigDigest(opts, local, selection, features)
	if err != nil {
		return InputFingerprint{}, err
	}

	store := opts.Store
	if store == nil && opts.Runtime != nil {
		store = opts.Runtime.Store
	}

	var metadataState semdb.NoteMetadataState
	if store != nil {
		metadataState, err = store.GetNoteMetadataState(ctx)
		if err != nil {
			return InputFingerprint{}, fmt.Errorf("read note metadata state: %w", err)
		}
	}
	noteStateDigest, err := computeNoteStateDigest(metadataState)
	if err != nil {
		return InputFingerprint{}, err
	}

	schemaIdentity, schemaDigest, schemaOnDiskDigest, err := computeSchemaDigest(ctx, root, store, opts.Runtime, opts.NoteMetadata, metadataState)
	if err != nil {
		return InputFingerprint{}, err
	}

	codeIndexDigest := "no-store"
	if store != nil {
		codeIndexDigest, err = store.ValidationCodeIndexRevision(ctx)
		if err != nil {
			return InputFingerprint{}, fmt.Errorf("read code index revision: %w", err)
		}
	}

	internalFilesDigest, err := computeInternalFilesDigest(ctx, root, opts.VaultDef, local, selection.Checks, opts.NoteMetadata)
	if err != nil {
		return InputFingerprint{}, err
	}

	combined := sha256.New()
	writeFingerprintField(combined, "format", validationFingerprintFormatVersion)
	writeFingerprintField(combined, "build", buildVer)
	writeFingerprintField(combined, "config", configDigest)
	writeFingerprintField(combined, "schema", schemaDigest)
	writeFingerprintField(combined, "notes", noteStateDigest)
	writeFingerprintField(combined, "code", codeIndexDigest)
	writeFingerprintField(combined, "internal", internalFilesDigest)

	selected := slices.Clone(selection.Checks)
	return InputFingerprint{
		Digest:         fmt.Sprintf("sha256:%x", combined.Sum(nil)),
		SchemaIdentity: schemaIdentity,
		InputRevision:  metadataState.NotesHash,
		NoteRawHash:    metadataState.RawNotesHash,
		SelectedChecks: selected,
		Applicability: ApplicabilitySnapshot{
			SelectedChecks: slices.Clone(selected),
			Features:       features,
		},
		MetadataReady:       metadataState.Ready,
		BuildVersionDigest:  buildVer,
		ConfigDigest:        configDigest,
		SchemaDigest:        schemaDigest,
		SchemaOnDiskDigest:  schemaOnDiskDigest,
		NoteStateDigest:     noteStateDigest,
		CodeIndexDigest:     codeIndexDigest,
		InternalFilesDigest: internalFilesDigest,
	}, nil
}

// SnapshotReusable reports whether a persisted validation snapshot is complete,
// current, error-free, and matches current across every recorded identity field.
func SnapshotReusable(read semdb.ValidationStateSnapshot, current InputFingerprint) bool {
	if !read.HasSnapshot {
		return false
	}
	if read.State.Status != semdb.ValidationStatusOK {
		return false
	}
	if read.State.Generation <= 0 || read.State.PublishedGeneration != read.State.Generation {
		return false
	}
	snapshot := read.Snapshot
	if snapshot.Generation != read.State.PublishedGeneration {
		return false
	}
	if snapshot.Completion != semdb.ValidationCompletionComplete {
		return false
	}
	if strings.TrimSpace(snapshot.StaleReason) != "" {
		return false
	}
	if snapshot.ErrorCount > 0 {
		return false
	}
	if len(snapshot.SelectedChecks) == 0 || len(snapshot.SelectedChecks) != len(snapshot.Checks) {
		return false
	}
	for _, check := range snapshot.Checks {
		if check.Outcome != semdb.ValidationCheckOutcomeCompleted && check.Outcome != semdb.ValidationCheckOutcomeNotApplicable {
			return false
		}
	}
	if strings.TrimSpace(current.Digest) == "" {
		return false
	}
	if snapshot.ConfigIdentity != current.Digest {
		return false
	}
	if snapshot.SchemaIdentity != current.SchemaIdentity {
		return false
	}
	if snapshot.InputRevision != current.InputRevision {
		return false
	}
	return slices.Equal(snapshot.SelectedChecks, current.SelectedChecks)
}

// DiskNotesMatchStore verifies with one streaming content-only pass via
// notemeta.DiscoverDirtyPaths (no provider projection) that selected on-disk
// note bytes still match the store's note_metadata_state.NotesHash and that no
// persisted note was deleted from disk. Mtime-only touches pass because
// DirtyPaths.NotesHash depends only on note paths, content bytes, and selected
// providers.
func DiskNotesMatchStore(
	ctx context.Context,
	noteMetadata notemeta.Indexer,
	vaultDef obsidian.VaultDefinition,
	reader obsidian.NoteReader,
	store *semdb.Store,
) (bool, error) {
	if store == nil || noteMetadata.Validate() != nil {
		return true, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	state, err := store.GetNoteMetadataState(ctx)
	if err != nil {
		return false, err
	}
	if !state.Ready {
		return false, nil
	}
	if reader == nil {
		reader = &obsidian.Note{}
	}
	dirty, err := noteMetadata.DiscoverDirtyPaths(ctx, vaultDef, reader, store)
	if err != nil {
		return false, err
	}
	return len(dirty.Deleted) == 0 && dirty.NotesHash == state.NotesHash, nil
}

func computeConfigDigest(opts InputFingerprintOptions, local *repoconfig.LocalConfig, selection validate.Selection, features validate.VaultFeatureFacts) (string, error) {
	skillOverlaysConfigured := false
	if slices.Contains(selection.Checks, validate.CheckSkillOverlays) {
		skillOverlaysConfigured = opts.SkillOverlays != nil
	}
	payload, err := json.Marshal(struct {
		Selector                string                     `json:"selector"`
		EffectiveChecks         []string                   `json:"effectiveChecks"`
		ValidationDefaultAdd    []string                   `json:"validationDefaultAdd,omitempty"`
		ValidationDefaultSkip   []string                   `json:"validationDefaultSkip,omitempty"`
		ValidationAllAdd        []string                   `json:"validationAllAdd,omitempty"`
		ValidationAllSkip       []string                   `json:"validationAllSkip,omitempty"`
		BrokenLinksPlaceholders string                     `json:"brokenLinksPlaceholders,omitempty"`
		VaultCollection         bool                       `json:"vaultCollection"`
		VaultIncludes           []string                   `json:"vaultIncludes,omitempty"`
		VaultExcludes           []string                   `json:"vaultExcludes,omitempty"`
		VaultLinks              string                     `json:"vaultLinks,omitempty"`
		LocalNotesIncludes      []string                   `json:"localNotesIncludes,omitempty"`
		LocalNotesExcludes      []string                   `json:"localNotesExcludes,omitempty"`
		LocalNotesLinks         string                     `json:"localNotesLinks,omitempty"`
		CodeEnabled             bool                       `json:"codeEnabled"`
		CodeScopeHash           string                     `json:"codeScopeHash,omitempty"`
		CodeDisabledLanguages   []string                   `json:"codeDisabledLanguages,omitempty"`
		CodeScan                []string                   `json:"codeScan,omitempty"`
		Features                validate.VaultFeatureFacts `json:"features"`
		SkillOverlaysConfigured bool                       `json:"skillOverlaysConfigured,omitempty"`
	}{
		Selector:                selection.Selector,
		EffectiveChecks:         selection.Checks,
		ValidationDefaultAdd:    local.Validation.Default.Add,
		ValidationDefaultSkip:   local.Validation.Default.Skip,
		ValidationAllAdd:        local.Validation.All.Add,
		ValidationAllSkip:       local.Validation.All.Skip,
		BrokenLinksPlaceholders: strings.ToLower(strings.TrimSpace(local.Validation.BrokenLinks.Placeholders)),
		VaultCollection:         opts.VaultDef.IsCollection(),
		VaultIncludes:           opts.VaultDef.Includes,
		VaultExcludes:           opts.VaultDef.Excludes,
		VaultLinks:              strings.ToLower(strings.TrimSpace(opts.VaultDef.Links)),
		LocalNotesIncludes:      local.Notes.Includes,
		LocalNotesExcludes:      local.Notes.Excludes,
		LocalNotesLinks:         strings.ToLower(strings.TrimSpace(local.Notes.Links)),
		CodeEnabled:             local.Code.Enabled,
		CodeScopeHash:           strings.TrimSpace(local.ScopeConfigHash()),
		CodeDisabledLanguages:   local.Code.DisabledLanguages,
		CodeScan:                local.Code.Scan,
		Features:                features,
		SkillOverlaysConfigured: skillOverlaysConfigured,
	})
	if err != nil {
		return "", err
	}
	return sha256Hex(payload), nil
}

func computeNoteStateDigest(state semdb.NoteMetadataState) (string, error) {
	payload, err := json.Marshal(struct {
		Ready        bool   `json:"ready"`
		RawNotesHash string `json:"rawNotesHash,omitempty"`
	}{
		Ready:        state.Ready,
		RawNotesHash: state.RawNotesHash,
	})
	if err != nil {
		return "", err
	}
	return sha256Hex(payload), nil
}

func computeSchemaDigest(
	ctx context.Context,
	root string,
	store *semdb.Store,
	runtime *ontology.Runtime,
	noteMetadata notemeta.Indexer,
	metadataState semdb.NoteMetadataState,
) (string, string, string, error) {
	var schemaState semdb.OntologySchemaState
	var readinessReady bool
	if store != nil {
		providerHash := ""
		if noteMetadata.Validate() == nil {
			if formats, err := noteMetadata.FormatRuntime(); err == nil {
				providerHash = ontology.OntologyProviderHash(formats)
			}
		}
		if providerHash != "" {
			readiness, err := store.GetOntologyReadiness(ctx, providerHash)
			if err != nil {
				return "", "", "", fmt.Errorf("read ontology readiness: %w", err)
			}
			schemaState = readiness.SchemaState
			readinessReady = readiness.Ready
		} else {
			var err error
			schemaState, err = store.GetOntologySchemaState(ctx)
			if err != nil {
				return "", "", "", fmt.Errorf("read ontology schema state: %w", err)
			}
		}
	}
	schemaIdentity := schemaState.SchemaHash
	if schemaIdentity == "" && runtime != nil && runtime.Schema != nil {
		schemaIdentity = runtime.Schema.Hash
	}
	syncedToNotes := schemaState.NotesHash != "" && schemaState.NotesHash == metadataState.NotesHash
	onDiskDigest, err := hashOntologySchemaFiles(root)
	if err != nil {
		return "", "", "", err
	}
	payload, err := json.Marshal(struct {
		SchemaHash             string `json:"schemaHash,omitempty"`
		Ready                  bool   `json:"ready"`
		ReadinessReady         bool   `json:"readinessReady"`
		MaterializationVersion int    `json:"materializationVersion"`
		ErrorJSON              string `json:"errorJson,omitempty"`
		SyncedToNotes          bool   `json:"syncedToNotes"`
		OnDiskDigest           string `json:"onDiskDigest"`
	}{
		SchemaHash:             schemaIdentity,
		Ready:                  schemaState.Ready,
		ReadinessReady:         readinessReady,
		MaterializationVersion: schemaState.MaterializationVersion,
		ErrorJSON:              schemaState.ErrorJSON,
		SyncedToNotes:          syncedToNotes,
		OnDiskDigest:           onDiskDigest,
	})
	if err != nil {
		return "", "", "", err
	}
	return schemaIdentity, sha256Hex(payload), onDiskDigest, nil
}
