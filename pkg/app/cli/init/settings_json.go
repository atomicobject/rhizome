// Machine reruns: on a configured folder, `rzm init --check --json` reports
// the repository's settings as the given options would leave them, and
// `rzm init --json` applies those options the way a run without a terminal
// does. The desktop app's repository settings are built from these documents.
//
// Docs: [[desktop-repository-setup#^SPEC-0118-US3]]
package init

import (
	"os"
	"path/filepath"
)

// settingsPlan reports a configured folder's settings with the run's options
// applied, and what applying them would write.
func (r *initRun) settingsPlan(s setup) (SetupPlan, error) {
	plan, err := r.planSettings(s)
	if err != nil {
		return SetupPlan{}, err
	}
	registry, err := loadStarterTemplateMetadataRegistry()
	if err != nil {
		return SetupPlan{}, err
	}
	root := r.layout.ProjectRoot
	cfg := plan.res.cfg
	workflows, err := workflowOptions(registry)
	if err != nil {
		return SetupPlan{}, err
	}
	addons, err := allAddonOptions(registry, plan.res.effective)
	if err != nil {
		return SetupPlan{}, err
	}
	provider, ready := currentSearch(r, plan.setup)
	writer := currentInitWriter()
	writes := r.settingsWrites(plan)
	writes.PlanDigest = computePlanDigest(plan, writer)
	agents := plan.res.harnesses
	doc := SetupPlan{
		Schema:              SetupSchema,
		Root:                root,
		Name:                filepath.Base(root),
		Configured:          true,
		Findings:            SetupFindings{Docs: docsFinding(cfg.Notes, r.layout), Code: codeStatus(cfg.Code, r.layout)},
		Workflow:            workflowChoiceFor(plan.setup.workflows).id,
		Workflows:           workflows,
		Addons:              addons,
		Agents:              r.agentOptions(agents),
		AgentFiles:          agents.sharedGuidance(),
		Search:              r.searchOptions(firstRunOutcome{provider: provider, ready: ready}),
		IgnoredRepositories: []IgnoredRepository{},
		Pin:                 pinVersion(cfg),
		Writer:              &writer,
		HooksBlocked:        hooksBlockedReason(plan.res),
		Writes:              writes,
	}
	// The current provider's readiness counts its saved settings, such as a
	// remote Ollama endpoint.
	for i := range doc.Search.Providers {
		if doc.Search.Providers[i].ID == provider && provider != searchOff {
			doc.Search.Providers[i].Ready = ready
		}
	}
	return doc, nil
}

// applySettings applies a configured folder's options without asking: edited
// files are kept and opt-in suggestions are left for a terminal.
func (r *initRun) applySettings(s setup) (SetupResult, error) {
	result := SetupResult{Schema: SetupSchema, Root: r.layout.ProjectRoot, Created: []string{}, Updated: []string{}, Kept: []string{}, Commit: []string{}, Warnings: []string{}, Decisions: []SetupDecision{}}
	plan, err := r.planSettings(s)
	if err != nil {
		return result, err
	}
	result.Pin.Version = pinVersion(plan.res.cfg)
	if !plan.pending() {
		result.Decisions = plan.res.files.decisions()
		result.Summary = []string{"Everything is up to date."}
		if len(result.Decisions) > 0 {
			result.Summary = []string{pendingSummary(result.Decisions)}
		}
		// Edited files with newer versions are kept, as on any apply.
		for _, line := range plan.decisions {
			result.Kept = append(result.Kept, line.paths...)
		}
		return result, nil
	}
	created, updated := r.settingsSupportFiles(plan)
	report, err := r.apply(plan.setup, plan.res)
	if err != nil {
		return result, err
	}
	result.Created = append(created, report.Created...)
	result.Updated = append(updated, report.Updated...)
	result.Kept = orEmpty(report.Kept)
	result.Warnings = orEmpty(report.Warnings)
	result.Summary = orEmpty(rerunDoneLines(plan, report))
	result.Commit = commitPaths(report)
	result.Decisions, err = plan.res.files.remainingDecisions()
	if err != nil {
		return result, err
	}
	if len(result.Decisions) > 0 {
		result.Summary = append(result.Summary, pendingSummary(result.Decisions))
	}
	result.HooksBlocked = hooksBlockedReason(plan.res)
	if err := ensurePinnedBinary(r.layout.ProjectRoot, plan.res.cfg, r.opts); err != nil {
		result.Pin.Error = err.Error()
	}
	return result, nil
}

// planSettings applies the run's options and plans the rerun they make,
// leaving opt-in suggestions out.
func (r *initRun) planSettings(s setup) (rerunPlan, error) {
	before, s, err := r.applyRerunOptions(s)
	if err != nil {
		return rerunPlan{}, err
	}
	return r.planRerun(before, s, false)
}

// settingsWrites lists the change lines a terminal rerun prints, every file
// they touch, and the edited files a run without a terminal keeps.
func (r *initRun) settingsWrites(plan rerunPlan) SetupWrites {
	writes := SetupWrites{Summary: []string{}, Files: []string{}, Decisions: plan.res.files.decisions(), DecisionSnapshot: plan.res.files.decisionSnapshot()}
	seen := map[string]bool{}
	addFile := func(path string) {
		if !seen[path] {
			seen[path] = true
			writes.Files = append(writes.Files, path)
		}
	}
	for _, line := range append(append([]planLine{}, plan.settings...), plan.files...) {
		writes.Summary = append(writes.Summary, line.text)
		for _, path := range line.paths {
			addFile(path)
		}
	}
	created, updated := r.settingsSupportFiles(plan)
	for _, path := range append(created, updated...) {
		addFile(path)
	}
	for _, line := range plan.decisions {
		writes.Kept = append(writes.Kept, line.paths...)
	}
	return writes
}

// settingsSupportFiles lists the settings and support files applying plan
// writes besides its generated files, split into new and changed files.
func (r *initRun) settingsSupportFiles(plan rerunPlan) (created, updated []string) {
	created, updated = []string{}, []string{}
	if !plan.pending() {
		return created, updated
	}
	updated = append(updated, r.configFiles(plan.res.cfg)...)
	root := r.layout.ProjectRoot
	created, updated = gitIgnoreWrites(root, created, updated)
	if planned, current, exists, err := plannedIgnore(root, plan.setup); err == nil && !exists {
		created = append(created, ".rhizome/ignore")
	} else if err == nil && planned != current {
		updated = append(updated, ".rhizome/ignore")
	}
	return created, updated
}

// currentSearch is the provider a setup uses and whether it can run now.
// Without a search setting, search is off until a key is available.
func currentSearch(r *initRun, s setup) (string, bool) {
	if s.cfg.NoteEmbeddings == nil {
		return searchOff, false
	}
	provider := searchProviderOf(s.cfg)
	return provider, provider != searchOff && searchReady(provider, r.session, s.cfg.NoteEmbeddings)
}

func gitIgnoreWrites(root string, created, updated []string) ([]string, []string) {
	switch data, err := os.ReadFile(filepath.Join(root, ".rhizome", ".gitignore")); {
	case err != nil:
		created = append(created, ".rhizome/.gitignore")
	case string(data) != rhizomeGitIgnoreBody():
		updated = append(updated, ".rhizome/.gitignore")
	}
	return created, updated
}
