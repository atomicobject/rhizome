package validationrun

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/noteownership"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/ontology"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/skilloverlay"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/atomicobject/rhizome/pkg/vault/actiondef"
	"github.com/atomicobject/rhizome/pkg/vault/assetroots"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/atomicobject/rhizome/pkg/vault/taskdef"
	"github.com/atomicobject/rhizome/pkg/vault/version"
)

const validationFingerprintFormatVersion = "validation-input-fingerprint:v1"

// ErrValidationInputsChanged reports that one or more validation inputs changed
// while a validation run was executing, so its result must not be certified current.
var ErrValidationInputsChanged = errors.New("validation inputs changed during run")

// InputFingerprintOptions supplies the inputs needed to compute one canonical
// validation input fingerprint shared by indexing and live refresh.
type InputFingerprintOptions struct {
	VaultDef      obsidian.VaultDefinition
	Store         *semdb.Store
	Runtime       *ontology.Runtime
	RuntimeErr    error
	Selectors     []string
	SkillOverlays func() (skilloverlay.Manifest, error)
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
	SelectedChecks      []string
	MetadataReady       bool
	BuildVersionDigest  string
	ConfigDigest        string
	SchemaDigest        string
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
// build/checker version, effective checks and validation config, schema state,
// note content state, code-index revision, and internal files validation reads.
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
	local, err := LoadLocalConfig(root)
	if err != nil {
		return InputFingerprint{}, fmt.Errorf("load validation config: %w", err)
	}
	suiteCfg := SuiteConfigFromLocal(local.Validation)
	selection, err := validate.ResolveSelection(opts.Selectors, suiteCfg)
	if err != nil {
		return InputFingerprint{}, err
	}
	features, err := vaultFeatureFacts(root, local, slices.Contains(selection.Checks, validate.CheckQueryRecipes))
	if err != nil {
		return InputFingerprint{}, err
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

	schemaIdentity, schemaDigest, err := computeSchemaDigest(ctx, root, store, opts.Runtime, opts.RuntimeErr, metadataState)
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

	internalFilesDigest, err := computeInternalFilesDigest(ctx, root, local, selection.Checks)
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

	return InputFingerprint{
		Digest:              fmt.Sprintf("sha256:%x", combined.Sum(nil)),
		SchemaIdentity:      schemaIdentity,
		InputRevision:       metadataState.NotesHash,
		SelectedChecks:      slices.Clone(selection.Checks),
		MetadataReady:       metadataState.Ready,
		BuildVersionDigest:  buildVer,
		ConfigDigest:        configDigest,
		SchemaDigest:        schemaDigest,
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

// DiskNotesDigest hashes every note selected by vaultDef directly from disk
// without projecting notes. Callers use it to detect external note writes that
// occurred during a validation run.
func DiskNotesDigest(ctx context.Context, vaultDef obsidian.VaultDefinition, reader obsidian.NoteReader) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if reader == nil {
		reader = &obsidian.Note{}
	}
	if strings.TrimSpace(vaultDef.BasePath()) == "" {
		return "", nil
	}
	notePaths, err := obsidian.NotesListContext(ctx, vaultDef, reader)
	if err != nil {
		return "", err
	}
	sort.Strings(notePaths)
	h := sha256.New()
	_, _ = h.Write([]byte("disk-notes:v1\n"))
	for _, rel := range notePaths {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		content, err := reader.GetContents(vaultDef, rel)
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256([]byte(content))
		fmt.Fprintf(h, "%d:%s:%x\n", len(rel), rel, sum[:])
	}
	return fmt.Sprintf("sha256:%x", h.Sum(nil)), nil
}

// VerifyDiskNotesMatchStore checks that every note on disk still matches the
// persisted note content hashes in store (byte-hashed, zero projections).
// An mtime-only touch or symlink path alias with identical bytes still matches;
// any added, deleted, or byte-modified note returns false.
func VerifyDiskNotesMatchStore(ctx context.Context, noteMetadata notemeta.Indexer, vaultDef obsidian.VaultDefinition, reader obsidian.NoteReader, store *semdb.Store) (bool, error) {
	if store == nil {
		return false, nil
	}
	if reader == nil {
		reader = &obsidian.Note{}
	}
	state, err := store.GetNoteMetadataState(ctx)
	if err != nil {
		return false, err
	}
	if !state.Ready {
		return false, nil
	}
	dirty, err := noteMetadata.DiscoverDirtyPaths(ctx, vaultDef, reader, store)
	if err != nil {
		return false, err
	}
	if len(dirty.Deleted) > 0 {
		return false, nil
	}
	if len(dirty.Changed) == 0 {
		return true, nil
	}
	vaultPaths, err := paths.NewVaultPaths(vaultDef.BasePath())
	if err != nil || vaultPaths.Root() == "" {
		return false, err
	}
	persisted, err := store.CurrentNoteMetadataRowsByPaths(ctx, dirty.Changed)
	if err != nil {
		return false, err
	}
	for _, rel := range dirty.Changed {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		row, ok := persisted[rel]
		if !ok {
			return false, nil
		}
		data, readErr := os.ReadFile(filepath.Join(vaultPaths.Root(), filepath.FromSlash(rel)))
		if readErr != nil {
			return false, nil
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != row.ContentHash {
			return false, nil
		}
	}
	return true, nil
}

// VerifyCarriedPathsCurrent checks only the specific paths carried by a watcher
// invalidation event against persisted note content hashes in O(len(paths)).
// Returns false if any carried path is a new, deleted, or modified note on disk.
func VerifyCarriedPathsCurrent(ctx context.Context, noteMetadata notemeta.Indexer, vaultDef obsidian.VaultDefinition, store *semdb.Store, carriedPaths []string) (bool, error) {
	if len(carriedPaths) == 0 || store == nil {
		return true, nil
	}
	vaultPaths, err := paths.NewVaultPaths(vaultDef.BasePath())
	if err != nil || vaultPaths.Root() == "" {
		return false, err
	}
	rels := make([]string, 0, len(carriedPaths))
	seen := make(map[string]struct{}, len(carriedPaths))
	for _, raw := range carriedPaths {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		var rel string
		if filepath.IsAbs(trimmed) {
			r, relErr := vaultPaths.RelStrict(trimmed)
			if relErr != nil || r == "" {
				continue
			}
			rel = r.String()
		} else {
			r, relErr := paths.CleanRelPath(trimmed)
			if relErr != nil || r == "" {
				continue
			}
			rel = r.String()
		}
		if _, ok := seen[rel]; ok {
			continue
		}
		seen[rel] = struct{}{}
		rels = append(rels, rel)
	}
	if len(rels) == 0 {
		return true, nil
	}

	persisted, err := store.CurrentNoteMetadataRowsByPaths(ctx, rels)
	if err != nil {
		return false, err
	}
	var selector noteownership.Selector
	hasSelector := false
	if noteMetadata.Validate() == nil {
		if formats, fmtErr := noteMetadata.FormatRuntime(); fmtErr == nil {
			if compiled, selErr := noteownership.CompileSelector(noteownership.SelectorInput{
				VaultDefinition: vaultDef,
				Registry:        formats.Registry(),
			}); selErr == nil {
				selector = compiled
				hasSelector = true
			}
		}
	}

	for _, rel := range rels {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		abs := filepath.Join(vaultPaths.Root(), filepath.FromSlash(rel))
		row, isPersisted := persisted[rel]
		data, readErr := os.ReadFile(abs)
		if isPersisted {
			if readErr != nil {
				return false, nil
			}
			sum := sha256.Sum256(data)
			if hex.EncodeToString(sum[:]) != row.ContentHash {
				return false, nil
			}
			continue
		}
		if readErr != nil {
			if errors.Is(readErr, fs.ErrNotExist) {
				continue
			}
			return false, nil
		}
		// File exists on disk and is not in persisted notes; check if it is a selected note.
		if hasSelector {
			decision, selErr := selector.Select(paths.RelPath(rel))
			if selErr != nil || decision.Owner == notediscovery.Note {
				return false, nil
			}
		} else if strings.EqualFold(filepath.Ext(rel), ".md") {
			return false, nil
		}
	}
	return true, nil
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
	runtimeErr error,
	metadataState semdb.NoteMetadataState,
) (string, string, error) {
	var schemaState semdb.OntologySchemaState
	if store != nil {
		var err error
		schemaState, err = store.GetOntologySchemaState(ctx)
		if err != nil {
			return "", "", fmt.Errorf("read ontology schema state: %w", err)
		}
	}
	schemaIdentity := schemaState.SchemaHash
	if schemaIdentity == "" && runtime != nil && runtime.Schema != nil {
		schemaIdentity = runtime.Schema.Hash
	}
	syncedToNotes := schemaState.NotesHash != "" && schemaState.NotesHash == metadataState.NotesHash
	onDiskDigest, err := hashOntologySchemaFiles(root)
	if err != nil {
		return "", "", err
	}
	payload, err := json.Marshal(struct {
		SchemaHash             string `json:"schemaHash,omitempty"`
		Ready                  bool   `json:"ready"`
		MaterializationVersion int    `json:"materializationVersion"`
		ErrorJSON              string `json:"errorJson,omitempty"`
		SyncedToNotes          bool   `json:"syncedToNotes"`
		RuntimeError           bool   `json:"runtimeError"`
		OnDiskDigest           string `json:"onDiskDigest"`
	}{
		SchemaHash:             schemaIdentity,
		Ready:                  schemaState.Ready,
		MaterializationVersion: schemaState.MaterializationVersion,
		ErrorJSON:              schemaState.ErrorJSON,
		SyncedToNotes:          syncedToNotes,
		RuntimeError:           runtimeErr != nil,
		OnDiskDigest:           onDiskDigest,
	})
	if err != nil {
		return "", "", err
	}
	return schemaIdentity, sha256Hex(payload), nil
}

func hashOntologySchemaFiles(root string) (string, error) {
	h := sha256.New()
	_, _ = h.Write([]byte("ontology-files:v1\n"))
	roots, rootsErr := assetroots.Roots(root, assetroots.Ontology)
	if rootsErr != nil {
		writeFingerprintField(h, "roots-err", sanitizeRootError(root, rootsErr))
	}
	for _, assetRoot := range roots {
		writeFingerprintField(h, "root", assetRoot.Rel)
		if err := hashMatchingTree(h, root, assetRoot.Abs(root), func(rel string, d fs.DirEntry) (bool, error) {
			if d.IsDir() {
				if strings.HasPrefix(d.Name(), ".") {
					return false, filepath.SkipDir
				}
				return false, nil
			}
			return strings.EqualFold(filepath.Ext(d.Name()), ".graphql"), nil
		}); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("sha256:%x", h.Sum(nil)), nil
}

func computeInternalFilesDigest(ctx context.Context, root string, local *repoconfig.LocalConfig, selectedChecks []string) (string, error) {
	h := sha256.New()
	_, _ = h.Write([]byte("internal-files:v1\n"))

	// Core config and ignore files (matches classifyInternalChange).
	for _, rel := range []string{".rhizome/config.yml", ".rhizome/ignore", ".obsidianignore"} {
		hashSingleFile(h, root, rel)
	}

	// Pending repair journal evidence blocks ordinary validation.
	hashRepairJournalDir(h, root)

	// Module folder inventory (valid + invalid module names).
	validModules, invalidModules, modErr := assetroots.Modules(root)
	if modErr != nil {
		writeFingerprintField(h, "modules-err", sanitizeRootError(root, modErr))
	}
	writeFingerprintField(h, "modules-valid", strings.Join(validModules, "\x00"))
	writeFingerprintField(h, "modules-invalid", strings.Join(invalidModules, "\x00"))

	// Always hash flat + module recipe roots (matches classifyInternalChange).
	hashRecipeAssetRoots(h, root)

	hasCheck := func(id string) bool {
		return slices.Contains(selectedChecks, id)
	}

	if hasCheck(validate.CheckQueryRecipes) || hasCheck(validate.CheckViews) {
		hashExtraRecipeRoots(h, root)
	}
	if hasCheck(validate.CheckViews) {
		hashViewRoots(h, root)
	}
	if hasCheck(validate.CheckTasks) {
		hashTaskRoots(h, root)
	}
	if hasCheck(validate.CheckActions) {
		hashActionRoots(h, root)
	}
	if hasCheck(validate.CheckCompanionDocs) {
		hashCompanionDocTargets(h, root)
	}
	if (hasCheck(validate.CheckBrokenLinks) || hasCheck(validate.CheckPlaceholderLinks)) &&
		!strings.EqualFold(strings.TrimSpace(local.Validation.BrokenLinks.Placeholders), repoconfig.PlaceholderLinksStrict) {
		writeFingerprintField(h, "git-head", readGitHeadState(root))
	}

	if err := ctx.Err(); err != nil {
		return "", err
	}
	return fmt.Sprintf("sha256:%x", h.Sum(nil)), nil
}

func hashSingleFile(h interface{ Write([]byte) (int, error) }, root, rel string) {
	abs := filepath.Join(root, filepath.FromSlash(rel))
	data, err := os.ReadFile(abs)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			writeFingerprintField(h, "file-absent", rel)
			return
		}
		writeFingerprintField(h, "file-err", rel+":"+sanitizeRootError(root, err))
		return
	}
	sum := sha256.Sum256(data)
	writeFingerprintField(h, "file", fmt.Sprintf("%s:%x", rel, sum[:]))
}

func hashRepairJournalDir(h interface{ Write([]byte) (int, error) }, root string) {
	rel := ".rhizome/repair-journal/v1"
	abs := filepath.Join(root, filepath.FromSlash(rel))
	entries, err := os.ReadDir(abs)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			writeFingerprintField(h, "repair-journal", "absent")
			return
		}
		writeFingerprintField(h, "repair-journal-err", sanitizeRootError(root, err))
		return
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	writeFingerprintField(h, "repair-journal-entries", strings.Join(names, "\x00"))
	_ = hashMatchingTree(h, root, abs, func(_ string, d fs.DirEntry) (bool, error) {
		return !d.IsDir(), nil
	})
}

func hashRecipeAssetRoots(h interface{ Write([]byte) (int, error) }, root string) {
	roots, rootsErr := assetroots.Roots(root, assetroots.Recipes)
	if rootsErr != nil {
		writeFingerprintField(h, "recipe-roots-err", sanitizeRootError(root, rootsErr))
	}
	for _, assetRoot := range roots {
		writeFingerprintField(h, "recipe-root", assetRoot.Rel)
		_ = hashMatchingTree(h, root, assetRoot.Abs(root), func(_ string, d fs.DirEntry) (bool, error) {
			if d.IsDir() {
				if strings.HasPrefix(d.Name(), ".") {
					return false, filepath.SkipDir
				}
				return false, nil
			}
			return isRecipeExt(d.Name()), nil
		})
	}
}

func hashExtraRecipeRoots(h interface{ Write([]byte) (int, error) }, root string) {
	for _, relRoot := range []string{"docs/query-recipes", "docs/rhizome-md-templates", ".agents/skills"} {
		abs := filepath.Join(root, filepath.FromSlash(relRoot))
		info, err := os.Stat(abs)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				if _, lerr := os.Lstat(abs); !errors.Is(lerr, fs.ErrNotExist) {
					writeFingerprintField(h, "extra-recipe-broken-link", relRoot)
				}
				continue
			}
			writeFingerprintField(h, "extra-recipe-err", relRoot+":"+sanitizeRootError(root, err))
			continue
		}
		if !info.IsDir() {
			writeFingerprintField(h, "extra-recipe-nondir", relRoot)
			continue
		}
		isAgentSkills := relRoot == ".agents/skills"
		_ = hashMatchingTree(h, root, abs, func(rel string, d fs.DirEntry) (bool, error) {
			if d.IsDir() {
				if strings.HasPrefix(d.Name(), ".") {
					return false, filepath.SkipDir
				}
				if isAgentSkills && d.Name() == "agents" {
					return false, filepath.SkipDir
				}
				return false, nil
			}
			return isRecipeExt(d.Name()), nil
		})
	}
}

func hashViewRoots(h interface{ Write([]byte) (int, error) }, root string) {
	roots, rootsErr := assetroots.Roots(root, assetroots.Views)
	if rootsErr != nil {
		writeFingerprintField(h, "view-roots-err", sanitizeRootError(root, rootsErr))
	}
	for _, assetRoot := range roots {
		writeFingerprintField(h, "view-root", assetRoot.Rel)
		_ = hashMatchingTree(h, root, assetRoot.Abs(root), func(rel string, d fs.DirEntry) (bool, error) {
			if d.IsDir() {
				if strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "_") || d.Name() == "node_modules" || d.Name() == "__fixtures__" {
					return false, filepath.SkipDir
				}
				return false, nil
			}
			if strings.Contains(d.Name(), ".test.") {
				return false, nil
			}
			return true, nil
		})
	}
}

func hashTaskRoots(h interface{ Write([]byte) (int, error) }, root string) {
	roots, rootsErr := assetroots.Roots(root, assetroots.Tasks)
	if rootsErr != nil {
		writeFingerprintField(h, "task-roots-err", sanitizeRootError(root, rootsErr))
	}
	for _, assetRoot := range roots {
		writeFingerprintField(h, "task-root", assetRoot.Rel)
		entries, err := os.ReadDir(assetRoot.Abs(root))
		if err != nil {
			writeFingerprintField(h, "task-root-err", assetRoot.Rel+":"+sanitizeRootError(root, err))
			continue
		}
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			rel := path.Join(assetRoot.Rel, entry.Name())
			if taskdef.IsTaskFile(rel) {
				names = append(names, rel)
			}
		}
		sort.Strings(names)
		for _, rel := range names {
			hashSingleFile(h, root, rel)
		}
	}
}

func hashActionRoots(h interface{ Write([]byte) (int, error) }, root string) {
	roots, rootsErr := assetroots.Roots(root, assetroots.Actions)
	if rootsErr != nil {
		writeFingerprintField(h, "action-roots-err", sanitizeRootError(root, rootsErr))
	}
	for _, assetRoot := range roots {
		writeFingerprintField(h, "action-root", assetRoot.Rel)
		entries, err := os.ReadDir(assetRoot.Abs(root))
		if err != nil {
			writeFingerprintField(h, "action-root-err", assetRoot.Rel+":"+sanitizeRootError(root, err))
			continue
		}
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			rel := path.Join(assetRoot.Rel, entry.Name())
			if actiondef.IsActionFile(rel) {
				names = append(names, rel)
			}
		}
		sort.Strings(names)
		for _, rel := range names {
			hashSingleFile(h, root, rel)
		}
	}
	actions, _, loadErr := actiondef.Load(root)
	if loadErr != nil {
		writeFingerprintField(h, "actions-load-err", sanitizeRootError(root, loadErr))
		return
	}
	for _, a := range actions {
		missing := actiondef.MissingPaths(root, a)
		sort.Strings(missing)
		writeFingerprintField(h, "action-missing", a.Path+":"+strings.Join(missing, ","))
	}
}

func hashCompanionDocTargets(h interface{ Write([]byte) (int, error) }, root string) {
	schema, err := ontoschema.LoadSchema(root)
	if err != nil || schema == nil {
		return
	}
	vaultPaths, err := paths.NewVaultPaths(root)
	if err != nil {
		return
	}
	seen := make(map[string]struct{})
	var docPaths []string
	addDocs := func(docs []ontoschema.CompanionDocRef) {
		for _, doc := range docs {
			p := filepath.ToSlash(strings.TrimSpace(doc.Path))
			if p == "" {
				continue
			}
			if _, ok := seen[p]; ok {
				continue
			}
			seen[p] = struct{}{}
			docPaths = append(docPaths, p)
		}
	}
	for _, noteType := range schema.Types {
		addDocs(noteType.CompanionDocs)
		for _, field := range noteType.Fields {
			addDocs(field.CompanionDocs)
		}
	}
	for _, iface := range schema.Interfaces {
		addDocs(iface.CompanionDocs)
		for _, field := range iface.Fields {
			addDocs(field.CompanionDocs)
		}
	}
	sort.Strings(docPaths)
	for _, docPath := range docPaths {
		rel, relErr := vaultPaths.RelStrict(docPath)
		if relErr != nil || rel == "" {
			writeFingerprintField(h, "companion-doc", docPath+":outside")
			continue
		}
		abs, absErr := vaultPaths.Abs(rel)
		if absErr != nil || abs == "" {
			writeFingerprintField(h, "companion-doc", docPath+":invalid")
			continue
		}
		info, statErr := os.Stat(abs.String())
		if statErr != nil {
			if errors.Is(statErr, fs.ErrNotExist) {
				writeFingerprintField(h, "companion-doc", rel.String()+":missing")
			} else {
				writeFingerprintField(h, "companion-doc", rel.String()+":err")
			}
			continue
		}
		if info.IsDir() {
			writeFingerprintField(h, "companion-doc", rel.String()+":dir")
		} else {
			writeFingerprintField(h, "companion-doc", rel.String()+":file")
		}
	}
}

// readGitHeadState reads the repository's HEAD commit without spawning git.
func readGitHeadState(root string) string {
	gitDir := resolveGitDir(root)
	if gitDir == "" {
		return ""
	}
	headBytes, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return ""
	}
	head := strings.TrimSpace(string(headBytes))
	if ref, ok := strings.CutPrefix(head, "ref:"); ok {
		ref = strings.TrimSpace(ref)
		if target := resolveGitRef(gitDir, ref); target != "" {
			return ref + "=" + target
		}
	}
	return head
}

func resolveGitDir(root string) string {
	dotGit := filepath.Join(root, ".git")
	info, err := os.Stat(dotGit)
	if err != nil {
		return ""
	}
	if info.IsDir() {
		return dotGit
	}
	data, err := os.ReadFile(dotGit)
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(data))
	target, ok := strings.CutPrefix(line, "gitdir:")
	if !ok {
		return ""
	}
	target = strings.TrimSpace(target)
	if !filepath.IsAbs(target) {
		target = filepath.Join(root, target)
	}
	return filepath.Clean(target)
}

func resolveGitRef(gitDir, ref string) string {
	for _, base := range []string{gitDir, gitCommonDir(gitDir)} {
		if base == "" {
			continue
		}
		if raw, err := os.ReadFile(filepath.Join(base, filepath.FromSlash(ref))); err == nil {
			return strings.TrimSpace(string(raw))
		}
		if raw, err := os.ReadFile(filepath.Join(base, "packed-refs")); err == nil {
			for _, line := range bytes.Split(raw, []byte{'\n'}) {
				trimmed := strings.TrimSpace(string(line))
				if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "^") {
					continue
				}
				fields := strings.Fields(trimmed)
				if len(fields) >= 2 && fields[1] == ref {
					return fields[0]
				}
			}
		}
	}
	return ""
}

func gitCommonDir(gitDir string) string {
	raw, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
	if err != nil {
		return ""
	}
	rel := strings.TrimSpace(string(raw))
	if rel == "" {
		return ""
	}
	if filepath.IsAbs(rel) {
		return filepath.Clean(rel)
	}
	return filepath.Clean(filepath.Join(gitDir, rel))
}

func hashMatchingTree(h interface{ Write([]byte) (int, error) }, vaultRoot, dirAbs string, include func(rel string, d fs.DirEntry) (bool, error)) error {
	var files []string
	var errs []string
	walkErr := filepath.WalkDir(dirAbs, func(p string, d fs.DirEntry, err error) error {
		rel, relErr := filepath.Rel(vaultRoot, p)
		if relErr != nil {
			rel = filepath.Base(p)
		}
		rel = filepath.ToSlash(rel)
		if err != nil {
			errs = append(errs, rel+":"+sanitizeRootError(vaultRoot, err))
			return nil
		}
		if p == dirAbs {
			return nil
		}
		keep, decisionErr := include(rel, d)
		if decisionErr != nil {
			return decisionErr
		}
		if keep {
			files = append(files, rel)
		}
		return nil
	})
	if walkErr != nil {
		errs = append(errs, sanitizeRootError(vaultRoot, walkErr))
	}
	sort.Strings(errs)
	for _, msg := range errs {
		writeFingerprintField(h, "walk-err", msg)
	}
	sort.Strings(files)
	for _, rel := range files {
		hashSingleFile(h, vaultRoot, rel)
	}
	return nil
}

func isRecipeExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".markdown", ".yaml", ".yml":
		return true
	default:
		return false
	}
}

func sanitizeRootError(root string, err error) string {
	if err == nil {
		return ""
	}
	return strings.ReplaceAll(err.Error(), root, "<vault>")
}

func writeFingerprintField(h interface{ Write([]byte) (int, error) }, key, value string) {
	fmt.Fprintf(h, "%s=%d:%s\n", key, len(value), value)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return fmt.Sprintf("sha256:%x", sum[:])
}
