package validationrun

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/ontology/queryrecipe"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/skilloverlay"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/atomicobject/rhizome/pkg/vault/assetroots"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

// ApplicabilitySnapshot captures the exact selection and feature facts used
// when a validation run decides check applicability.
type ApplicabilitySnapshot struct {
	SelectedChecks []string                   `json:"selectedChecks"`
	Features       validate.VaultFeatureFacts `json:"features"`
}

// Equal reports whether two applicability snapshots match across selected
// checks and all vault feature facts.
func (a ApplicabilitySnapshot) Equal(other ApplicabilitySnapshot) bool {
	return slices.Equal(a.SelectedChecks, other.SelectedChecks) && a.Features == other.Features
}

// Prepared holds the configured selection, feature facts, and live source reader
// shared by command, live, and already-indexed validation producers.
type Prepared struct {
	Request       ValidationRunRequest
	RunContext    validate.RunContext
	LocalConfig   *repoconfig.LocalConfig
	Selection     validate.Selection
	Applicability ApplicabilitySnapshot
}

// Prepare reads only the selected vault's configuration. Projection acquisition
// belongs to the caller; this step never opens an index or refreshes a runtime.
func Prepare(vaultDef obsidian.VaultDefinition, noteMetadata notemeta.Indexer, selectors []string, maxIssues int, skillOverlays func() (skilloverlay.Manifest, error)) (Prepared, error) {
	if err := noteMetadata.Validate(); err != nil {
		return Prepared{}, fmt.Errorf("validation note metadata indexer: %w", err)
	}
	vaultPaths, err := paths.NewVaultPaths(vaultDef.BasePath())
	if err != nil || vaultPaths.Root() == "" {
		return Prepared{}, fmt.Errorf("validation vault root is required: %v", err)
	}
	root := vaultPaths.Root()
	if vaultDef.IsCollection() {
		vaultDef.Root = root
		vaultDef.Path = ""
	} else {
		vaultDef.Path = root
	}
	local, err := LoadLocalConfig(root)
	if err != nil {
		return Prepared{}, fmt.Errorf("load validation config: %w", err)
	}
	config := SuiteConfigFromLocal(local.Validation)
	selection, err := validate.ResolveSelection(selectors, config)
	if err != nil {
		return Prepared{}, err
	}
	features, err := vaultFeatureFacts(root, local, slices.Contains(selection.Checks, validate.CheckQueryRecipes))
	if err != nil {
		return Prepared{}, err
	}
	if maxIssues <= 0 {
		maxIssues = 20
	}
	applicability := ApplicabilitySnapshot{
		SelectedChecks: slices.Clone(selection.Checks),
		Features:       features,
	}
	return Prepared{
		Request:       ValidationRunRequest{Selectors: slices.Clone(selectors), Config: config, Features: features, selection: &selection},
		LocalConfig:   local,
		Selection:     selection,
		Applicability: applicability,
		RunContext: validate.RunContext{
			VaultDef: vaultDef, VaultPath: root, NoteReader: &obsidian.Note{}, NoteMetadata: noteMetadata, MaxIssues: maxIssues,
			SkillOverlays: skillOverlays,
		},
	}, nil
}

func LoadLocalConfig(root string) (*repoconfig.LocalConfig, error) {
	local, err := repoconfig.LoadLocalConfig(root)
	if errors.Is(err, repoconfig.ErrNoLocalConfig) {
		return &repoconfig.LocalConfig{}, nil
	}
	return local, err
}

func SuiteConfigFromLocal(local repoconfig.LocalValidationConfig) validate.SuiteConfig {
	return validate.SuiteConfig{
		Default: validate.SuiteOverlay{Add: slices.Clone(local.Default.Add), Skip: slices.Clone(local.Default.Skip)},
		All:     validate.SuiteOverlay{Add: slices.Clone(local.All.Add), Skip: slices.Clone(local.All.Skip)},
	}
}

func vaultFeatureFacts(root string, local *repoconfig.LocalConfig, includeQueryRecipes bool) (validate.VaultFeatureFacts, error) {
	present := func(parts ...string) (bool, error) {
		_, err := os.Stat(filepath.Join(append([]string{root}, parts...)...))
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return err == nil, err
	}
	// An asset kind is present when its flat folder or any module's folder
	// for it exists. A folder the locator cannot read counts as present, so
	// the check that owns it reports the problem and unrelated checks still
	// run.
	assetsPresent := func(kind assetroots.Kind) bool {
		roots, err := assetroots.Roots(root, kind)
		return len(roots) > 0 || err != nil
	}
	ontologyConfigured := assetsPresent(assetroots.Ontology)
	viewsConfigured := assetsPresent(assetroots.Views)
	tasksPresent := assetsPresent(assetroots.Tasks)
	modulesPresent, err := present(filepath.FromSlash(assetroots.ModulesDir))
	if err != nil {
		return validate.VaultFeatureFacts{}, fmt.Errorf("inspect module folders: %w", err)
	}
	effortsPresent, err := present("docs", "efforts")
	if err != nil {
		return validate.VaultFeatureFacts{}, fmt.Errorf("inspect effort configuration: %w", err)
	}
	code := local.Code
	codeConfigured := code.Enabled || len(code.Scan) > 0 || code.Python != nil || code.Go != nil || code.TypeScript != nil || code.JavaScript != nil || code.CSharp != nil || code.PHP != nil
	facts := validate.VaultFeatureFacts{
		OntologyConfigured: ontologyConfigured, CodeConfigured: codeConfigured,
		CodeAnchorRootsConfigured: repoconfig.CodeAnchorRootsConfigured(code),
		QueryRecipesConfigured:    includeQueryRecipes && queryrecipe.HasDefaultSources(root),
		ViewsConfigured:           viewsConfigured, TasksPresent: tasksPresent, ModulesPresent: modulesPresent, EffortsPresent: effortsPresent,
	}
	if codeConfigured {
		facts.RequiredCodeIndexerVersion = codeanchor.IndexerVersion
		facts.RequiredCodeScopeHash = strings.TrimSpace(local.ScopeConfigHash())
	}
	return facts, nil
}
