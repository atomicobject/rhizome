// Machine-readable runs: `rzm init --check --json` reports what a first run
// would do and the choices it offers, and `rzm init --json` applies the
// choices it is given. On a configured folder both report and change its
// settings instead (settings_json.go). The desktop app's setup sheet and
// repository settings are built from these documents. Display text comes
// from the same functions the terminal prints with.
//
// Docs:
// - [[desktop-repository-setup#^SPEC-0118-US1]]
// - [[desktop-repository-setup#^SPEC-0118-US3]]
package init

import (
	"fmt"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"

	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/atomicobject/rhizome/pkg/vault/version"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"
)

// SetupSchema versions the JSON documents.
const SetupSchema = 1

// SetupPlan is what a first run would do with the choices it was given,
// and every choice it offers.
type SetupPlan struct {
	Schema     int           `json:"schema"`
	Root       string        `json:"root"`
	Name       string        `json:"name"`
	Configured bool          `json:"configured"`
	Findings   SetupFindings `json:"findings"`
	// Workflow is the id of the chosen workflow.
	Workflow  string           `json:"workflow"`
	Workflows []WorkflowOption `json:"workflows"`
	Addons    []AddonOption    `json:"addons"`
	Agents    []AgentOption    `json:"agents"`
	// AgentFiles distinguishes shared guidance without a named agent from --agents none.
	AgentFiles          bool                `json:"agentFiles"`
	Search              SearchOptions       `json:"search"`
	IgnoredRepositories []IgnoredRepository `json:"ignoredRepositories"`
	// Pin is the Rhizome version setup pins, or "" when none is pinned.
	Pin    string                 `json:"pin"`
	Writer *version.BuildIdentity `json:"writer,omitempty"`
	Scope  Scope                  `json:"scope"`
	Writes SetupWrites            `json:"writes"`
	// HooksBlocked says why hook entries will not be written though hooks
	// are on.
	HooksBlocked string `json:"hooksBlocked,omitempty"`
}

// SetupFindings are the findings rows the terminal prints.
type SetupFindings struct {
	Docs string `json:"docs"`
	Code string `json:"code"`
	Skip string `json:"skip,omitempty"`
}

// WorkflowOption is one workflow choice. Fit names the repository signals
// that suggest it, Cautions its credentials, spend, data egress, and
// prerequisites, and Types the schema type names it installs.
type WorkflowOption struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Description string   `json:"description"`
	Fit         string   `json:"fit,omitempty"`
	Cautions    string   `json:"cautions,omitempty"`
	Types       []string `json:"types"`
	Recommended bool     `json:"recommended"`
}

// AddonOption is a starter that workflows can activate by default, or an
// optional add-on, which is on only when chosen.
type AddonOption struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Description string   `json:"description"`
	Fit         string   `json:"fit,omitempty"`
	Cautions    string   `json:"cautions,omitempty"`
	Types       []string `json:"types"`
	// DefaultFor lists the workflow ids that activate it by default.
	DefaultFor []string `json:"defaultFor"`
	Optional   bool     `json:"optional,omitempty"`
	Enabled    bool     `json:"enabled"`
}

type AgentOption struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Enabled bool   `json:"enabled"`
	// Detected says why init recommends it: marker (the repository has its
	// files) or installed (its command is on PATH).
	Detected string `json:"detected,omitempty"`
}

type SearchOptions struct {
	// Provider is the chosen provider, and Ready whether semantic search
	// will be on: false for off and for a provider that needs a key.
	Provider  string           `json:"provider"`
	Ready     bool             `json:"ready"`
	Hint      string           `json:"hint,omitempty"`
	Providers []SearchProvider `json:"providers"`
}

type SearchProvider struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Ready bool   `json:"ready"`
	// Key names the environment variable the provider's key is saved under,
	// and KeyLabel describes it.
	Key      string `json:"key,omitempty"`
	KeyLabel string `json:"keyLabel,omitempty"`
	// TeamKey is true when the Atomic Object Rhizome key also unlocks it.
	TeamKey bool   `json:"teamKey,omitempty"`
	Hint    string `json:"hint,omitempty"`
}

// IgnoredRepository is a nested repository .gitignore excludes that init
// offers to index.
type IgnoredRepository struct {
	Path     string `json:"path"`
	Included bool   `json:"included"`
	Source   string `json:"source,omitempty"`
	Line     int    `json:"line,omitempty"`
	Pattern  string `json:"pattern,omitempty"`
}

// SetupWrites summarizes the writes, grouped as the terminal summary groups
// them, and lists every generated file.
type SetupWrites struct {
	Summary          []string        `json:"summary"`
	Files            []string        `json:"files"`
	Decisions        []SetupDecision `json:"decisions"`
	DecisionSnapshot string          `json:"decisionSnapshot,omitempty"`
	PlanDigest       string          `json:"planDigest,omitempty"`
	// Kept lists files someone edited that have a newer version; a run
	// without a terminal keeps them. Only configured folders report it.
	Kept []string `json:"kept,omitempty"`
}

func currentInitWriter() version.BuildIdentity {
	id := version.Current()
	if exe, err := runningExecutable(); err == nil && exe != "" {
		id.BuildID = appruntime.BuildID(id.Version, exe)
	}
	return id
}

// SetupResult is what a first run wrote.
type SetupResult struct {
	Schema    int             `json:"schema"`
	Root      string          `json:"root"`
	Created   []string        `json:"created"`
	Updated   []string        `json:"updated"`
	Kept      []string        `json:"kept"`
	Summary   []string        `json:"summary"`
	Commit    []string        `json:"commit"`
	Warnings  []string        `json:"warnings"`
	Decisions []SetupDecision `json:"decisions"`
	// SavedKey is the label of a key saved during setup, never its value.
	SavedKey   string    `json:"savedKey,omitempty"`
	SearchHint string    `json:"searchHint,omitempty"`
	Pin        PinResult `json:"pin"`
	// HooksBlocked says why no hook entries were written though hooks are
	// on.
	HooksBlocked string `json:"hooksBlocked,omitempty"`
}

// PinResult reports installing the pinned Rhizome executable.
type PinResult struct {
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Plan reports what a first run would do with opts' choices, and the
// choices it offers, without asking or writing. For a configured folder it
// reports the settings opts' choices would leave and what they would write.
func Plan(opts RunOptions) (SetupPlan, error) {
	opts.Check = true
	r, s, workflowChosen, err := startMachineRun(opts)
	if err != nil {
		return SetupPlan{}, err
	}
	if r.layout.HasExistingConfig {
		return r.settingsPlan(s)
	}
	s, res, outcome, err := r.prepareFirstRun(s, workflowChosen)
	if err != nil {
		return SetupPlan{}, err
	}
	return r.setupPlan(s, res, outcome)
}

// Apply sets up a first run with opts' choices without asking. The result
// carries a saved key's label even with an error. A failed install of the
// pinned executable is reported in the result, because setup was written.
// For a configured folder it applies opts' choices as a rerun without a
// terminal does.
func Apply(opts RunOptions) (SetupResult, error) {
	result := SetupResult{Schema: SetupSchema, Decisions: []SetupDecision{}}
	r, s, workflowChosen, err := startMachineRun(opts)
	if err != nil {
		return result, err
	}
	if r.layout.HasExistingConfig {
		return r.applySettings(s)
	}
	result.Root = r.layout.ProjectRoot
	s, res, outcome, err := r.prepareFirstRun(s, workflowChosen)
	result.SavedKey = outcome.savedKey
	if err != nil {
		return result, err
	}
	created, updated, err := r.supportWrites(s, res)
	if err != nil {
		return result, err
	}
	report, err := r.apply(s, res)
	if err != nil {
		return result, err
	}
	result.Created = append(created, report.Created...)
	result.Updated = append(updated, report.Updated...)
	result.Kept = orEmpty(report.Kept)
	result.Warnings = orEmpty(report.Warnings)
	result.Summary = setupSummaryLines(report, res.effective, s.skips, outcome.savedKey)
	result.Commit = commitPaths(report)
	result.Decisions, err = res.files.remainingDecisions()
	if err != nil {
		return result, err
	}
	if len(result.Decisions) > 0 {
		result.Summary = append(result.Summary, pendingSummary(result.Decisions))
	}
	result.SearchHint = searchHint(outcome.provider, outcome.ready)
	result.Pin.Version = pinVersion(res.cfg)
	result.HooksBlocked = hooksBlockedReason(res)
	if err := ensurePinnedBinary(r.layout.ProjectRoot, res.cfg, r.opts); err != nil {
		result.Pin.Error = err.Error()
	}
	return result, nil
}

// startMachineRun starts a run that never asks or prints. start rejects
// first-run options on a configured folder with ErrNotFirstRun.
func startMachineRun(opts RunOptions) (*initRun, setup, bool, error) {
	opts.Interactive = false
	opts.AcceptSuggestions = false
	opts.Stdin = strings.NewReader("")
	opts.Stdout, opts.Stderr = io.Discard, io.Discard
	return start(opts)
}

func (r *initRun) setupPlan(s setup, res resolved, outcome firstRunOutcome) (SetupPlan, error) {
	root := r.layout.ProjectRoot
	registry, err := loadStarterTemplateMetadataRegistry()
	if err != nil {
		return SetupPlan{}, err
	}
	scope, err := plannedScope(root, s)
	if err != nil {
		return SetupPlan{}, err
	}
	workflows, err := workflowOptions(registry)
	if err != nil {
		return SetupPlan{}, err
	}
	addons, err := allAddonOptions(registry, res.effective)
	if err != nil {
		return SetupPlan{}, err
	}
	writer := currentInitWriter()
	agents := res.harnesses
	plan := SetupPlan{
		Schema:              SetupSchema,
		Root:                root,
		Name:                filepath.Base(root),
		Findings:            SetupFindings{Docs: docsFinding(s.cfg.Notes, r.layout), Code: codeFinding(r.layout)},
		Workflow:            workflowChoiceFor(s.workflows).id,
		Workflows:           workflows,
		Addons:              addons,
		Agents:              r.agentOptions(agents),
		AgentFiles:          agents.sharedGuidance(),
		Search:              r.searchOptions(outcome),
		IgnoredRepositories: []IgnoredRepository{},
		Pin:                 pinVersion(res.cfg),
		Writer:              &writer,
		Scope:               scope,
		HooksBlocked:        hooksBlockedReason(res),
	}
	if len(s.skips) > 0 {
		plan.Findings.Skip = skipSummary(s.skips)
	}
	for _, candidate := range r.layout.IgnoredRepoCandidates {
		repo := IgnoredRepository{Path: candidate.Rel, Included: contains(s.includeIgnored, candidate.Rel)}
		if candidate.Rule != nil {
			repo.Source, repo.Line, repo.Pattern = candidate.Rule.Source, candidate.Rule.Line, candidate.Rule.Pattern
		}
		plan.IgnoredRepositories = append(plan.IgnoredRepositories, repo)
	}
	created, updated, err := r.supportWrites(s, res)
	if err != nil {
		return SetupPlan{}, err
	}
	pending := res.files.pending()
	plan.Writes = SetupWrites{
		Decisions: res.files.decisions(),
		Summary:   setupSummaryLines(syncReport{Created: pending.Create, Updated: pending.Update}, res.effective, s.skips, ""),
		Files:     append(append(append(created, updated...), pending.Create...), pending.Update...),
	}
	return plan, nil
}

// supportWrites lists the Rhizome support files a first run creates or
// updates besides its generated files: the configuration, workflow state,
// and ignore files when they change.
func (r *initRun) supportWrites(s setup, res resolved) (created, updated []string, err error) {
	root := r.layout.ProjectRoot
	created = []string{".rhizome/config.yml"}
	if slices.Contains(r.configFiles(res.cfg), ".rhizome/workflows.yml") {
		created = append(created, ".rhizome/workflows.yml")
	}
	planned, current, exists, err := plannedIgnore(root, s)
	switch {
	case err != nil:
		return nil, nil, err
	case !exists:
		created = append(created, ".rhizome/ignore")
	case planned != current:
		updated = append(updated, ".rhizome/ignore")
	}
	created, updated = gitIgnoreWrites(root, created, updated)
	return created, orEmpty(updated), nil
}

// workflowOptions lists the workflow choices. A choice that installs a
// starter takes its fit and cautions from that starter's metadata, so the
// two never drift.
func workflowOptions(registry map[string]starterTemplateMetadata) ([]WorkflowOption, error) {
	out := make([]WorkflowOption, 0, len(workflowChoices))
	for i, choice := range workflowChoices {
		fit, cautions := choice.fit, choice.cautions
		if len(choice.starters) > 0 {
			meta := registry[choice.starters[0]]
			fit, cautions = meta.Fit, meta.Cautions
		}
		types, err := installedTypes(choice.starters, registry)
		if err != nil {
			return nil, err
		}
		out = append(out, WorkflowOption{ID: choice.id, Label: choice.label, Description: choice.description, Fit: fit, Cautions: cautions, Types: types, Recommended: i == 0})
	}
	return out, nil
}

// allAddonOptions lists every add-on, optional ones included and on only
// when chosen, so the setup sheet can offer them and a configured folder's
// settings never hide an installed one.
func allAddonOptions(registry map[string]starterTemplateMetadata, effective []string) ([]AddonOption, error) {
	out := []AddonOption{}
	for _, id := range addonIDs(registry) {
		meta := registry[id]
		types, err := installedTypes([]string{id}, registry)
		if err != nil {
			return nil, err
		}
		out = append(out, AddonOption{ID: id, Label: firstNonEmpty(meta.Name, id), Description: meta.Description, Fit: meta.Fit, Cautions: meta.Cautions, Types: types, DefaultFor: defaultForWorkflows(id, registry), Optional: meta.OptionalAddon, Enabled: contains(effective, id)})
	}
	return out, nil
}

// installedTypes lists, sorted, the top-level type names that the embedded
// module ontologies of starters and the starters they require declare, so
// an agent can check them against a repository's own schema.
func installedTypes(starters []string, registry map[string]starterTemplateMetadata) ([]string, error) {
	installed := map[string]bool{}
	var visit func(id string)
	visit = func(id string) {
		if !installed[id] {
			installed[id] = true
			for _, dep := range registry[id].Requires {
				visit(dep)
			}
		}
	}
	for _, id := range starters {
		visit(id)
	}
	names := map[string]bool{}
	for _, id := range sortedStringSet(installed) {
		files, err := fs.Glob(agentHelperTemplates, path.Join("templates", "starters", id, "module", "ontology", "*.graphql"))
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			content, err := fs.ReadFile(agentHelperTemplates, file)
			if err != nil {
				return nil, err
			}
			// Masking empty bodies as scalars keeps every name.
			input, err := identifierOntologyParserInput(file, content)
			if err != nil {
				return nil, fmt.Errorf("parse %s: %w", file, err)
			}
			doc, err := parser.ParseSchema(&ast.Source{Name: file, Input: input})
			if err != nil {
				return nil, fmt.Errorf("parse %s: %w", file, err)
			}
			for _, definition := range doc.Definitions {
				names[definition.Name] = true
			}
		}
	}
	return orEmpty(sortedStringSet(names)), nil
}

// defaultForWorkflows lists the workflow choices that turn an add-on on by
// default.
func defaultForWorkflows(id string, registry map[string]starterTemplateMetadata) []string {
	out := []string{}
	for _, choice := range workflowChoices {
		set, err := resolveTemplateSet(choice.starters, repoconfig.WorkflowTemplateAddons{}, registry)
		if err == nil && set.Causes[id] == templateCauseDefaultAddon {
			out = append(out, choice.id)
		}
	}
	return out
}

func (h AgentHarnesses) sharedGuidance() bool {
	return !h.AgentsMdDisabled || h.HasAgentSkills
}

func (r *initRun) agentOptions(enabled AgentHarnesses) []AgentOption {
	agents := []struct {
		id, label         string
		detected, enabled bool
	}{
		{"claude", "Claude Code", r.detectedAgents.HasClaude, enabled.HasClaude},
		{"codex", "Codex", r.detectedAgents.HasCodex, enabled.HasCodex},
		{"cursor", "Cursor", r.detectedAgents.HasCursor, enabled.HasCursor},
	}
	out := make([]AgentOption, 0, len(agents))
	for _, agent := range agents {
		option := AgentOption{ID: agent.id, Label: agent.label, Enabled: agent.enabled}
		if agent.detected {
			option.Detected = "marker"
		} else if _, err := installedAgentCommand(agent.id); err == nil {
			option.Detected = "installed"
		}
		out = append(out, option)
	}
	return out
}

func (r *initRun) searchOptions(outcome firstRunOutcome) SearchOptions {
	options := SearchOptions{Provider: outcome.provider, Ready: outcome.ready, Hint: searchHint(outcome.provider, outcome.ready)}
	for _, id := range []string{searchVoyage, searchOpenAI, searchOllama, searchOff} {
		provider := SearchProvider{ID: id, Label: providerDisplayName(id), Ready: searchReady(id, r.session, nil)}
		if need, ok := searchNeed(id); ok {
			provider.Key, provider.KeyLabel, provider.TeamKey = need.Key, need.Label, r.session.OffersTeamKey(need)
		}
		switch {
		case id == searchOff:
			provider.Label, provider.Ready = "Off", true
		case id == searchOllama && !provider.Ready:
			provider.Hint = embeddings.OllamaInstallHint()
		}
		options.Providers = append(options.Providers, provider)
	}
	return options
}

func pinVersion(cfg repoconfig.LocalConfig) string {
	if external, _ := cfg.Rhizome.UsesExternalBinaryManager(); external {
		return ""
	}
	return strings.TrimSpace(cfg.Rhizome.Version)
}

func orEmpty(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
