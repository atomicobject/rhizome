package init

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/atomicobject/rhizome/internal/testkit"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/atomicobject/rhizome/pkg/app/credentials"
	appupdate "github.com/atomicobject/rhizome/pkg/app/update"
	"github.com/atomicobject/rhizome/pkg/vault/ignore"

	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/atomicobject/rhizome/pkg/vault/version"
	"github.com/stretchr/testify/require"
)

func machineRunRepo(t *testing.T) string {
	t.Helper()
	root := firstRunRepo(t)
	writeFixtureFile(t, root, "testdata/case.go", "package testdata\n")
	return root
}

func planRule(scope Scope, pattern string) (ScopeRule, bool) {
	for _, rule := range scope.Rules {
		if rule.Layer == ignore.LayerRhizome && rule.Pattern == pattern {
			return rule, true
		}
	}
	return ScopeRule{}, false
}

func setTestChannel(t *testing.T, channel string) {
	t.Helper()
	prev := version.Channel
	version.Channel = channel
	t.Cleanup(func() { version.Channel = prev })
}

func TestSetupFileReviewMatchesSearchAndStarterFiles(t *testing.T) {
	t.Parallel()
	for _, addons := range []string{"none", "kb"} {
		t.Run(addons, func(t *testing.T) {
			env := testkit.Env(t)
			env.LookupEnv = os.LookupEnv
			root := machineRunRepo(t)
			opts := RunOptions{Env: env, Dir: root, Workflow: "none", Addons: addons, Agents: "none", Search: "off"}
			plan, err := Plan(opts)
			require.NoError(t, err)
			result, err := Apply(opts)
			require.NoError(t, err)
			require.ElementsMatch(t, plan.Writes.Files, result.Created)
			for _, file := range []string{".gitignore", "config.yml", "ignore", "workflows.yml", "generated-files.yml"} {
				rel := ".rhizome/" + file
				_, err := os.Stat(filepath.Join(root, rel))
				require.Equal(t, err == nil, slices.Contains(plan.Writes.Files, rel), rel)
			}
		})
	}
}

func TestSettingsWithoutAgentPreferencesReportsNoGuidance(t *testing.T) {
	t.Parallel()
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv
	root := machineRunRepo(t)
	writeProjectConfig(t, root, "notes:\n  includes: [\"**/*.md\"]\n", repoconfig.LocalWorkflowConfig{})
	opts := RunOptions{Env: env, Dir: root}
	plan, err := Plan(opts)
	require.NoError(t, err)
	require.True(t, plan.Configured)
	require.False(t, plan.AgentFiles)
	require.NotContains(t, plan.Writes.Files, "AGENTS.md")

	opts.Agents = "shared"
	plan, err = Plan(opts)
	require.NoError(t, err)
	require.True(t, plan.AgentFiles)
	require.Contains(t, plan.Writes.Files, "AGENTS.md")
}

func TestMachineReportsDistinguishSharedAgentFilesFromNoGuidance(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"none", "shared"} {
		t.Run(mode, func(t *testing.T) {
			env := testkit.Env(t)
			env.LookupEnv = os.LookupEnv
			root := machineRunRepo(t)
			opts := RunOptions{Env: env, Dir: root, Workflow: "none", Agents: mode, Search: "off"}
			check := func(opts RunOptions, want bool) SetupPlan {
				t.Helper()
				plan, err := Plan(opts)
				require.NoError(t, err)
				for _, agent := range plan.Agents {
					require.False(t, agent.Enabled)
				}
				raw, err := json.Marshal(plan)
				require.NoError(t, err)
				var report map[string]any
				require.NoError(t, json.Unmarshal(raw, &report))
				require.Equal(t, want, report["agentFiles"])
				return plan
			}
			plan := check(opts, mode == "shared")
			result, err := Apply(opts)
			require.NoError(t, err)
			for _, summary := range [][]string{plan.Writes.Summary, result.Summary} {
				require.NotContains(t, summary, "Schema, saved queries, and views in .rhizome/")
			}
			check(RunOptions{Env: env, Dir: root}, mode == "shared")
			if mode == "shared" {
				require.FileExists(t, filepath.Join(root, "AGENTS.md"))
			} else {
				require.NoFileExists(t, filepath.Join(root, "AGENTS.md"))
			}
		})
	}
}

func TestPlanReportsTheRecommendedSetupWithoutWriting(t *testing.T) {
	setTestChannel(t, "release")
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	root := machineRunRepo(t)

	plan, err := Plan(RunOptions{Env: env, Dir: root})
	require.NoError(t, err)

	require.Equal(t, SetupSchema, plan.Schema)
	require.False(t, plan.Configured)
	require.Equal(t, filepath.Base(root), plan.Name)
	require.Equal(t, "all Markdown (3 notes in docs/)", plan.Findings.Docs)
	require.Equal(t, "testdata/ (1 file)", plan.Findings.Skip)
	require.Equal(t, "agentic-engineering", plan.Workflow)
	require.Len(t, plan.Workflows, 3)
	require.True(t, plan.Workflows[0].Recommended)
	actionItems := addon(t, plan, templateActionItems)
	require.Equal(t, "Action items", actionItems.Label)
	require.Equal(t, []string{"agentic-engineering", "domain"}, actionItems.DefaultFor)
	require.True(t, actionItems.Enabled)
	require.False(t, actionItems.Optional)
	for _, id := range []string{"ao-kb", "kb", templateCompounding} {
		optional := addon(t, plan, id)
		require.True(t, optional.Optional, id)
		require.False(t, optional.Enabled, "%s is off until someone chooses it", id)
		require.Empty(t, optional.DefaultFor, id)
		require.NotEmpty(t, optional.Description, id)
	}
	require.Equal(t, searchVoyage, plan.Search.Provider)
	require.False(t, plan.Search.Ready)
	require.Equal(t, "VOYAGE_API_KEY", plan.Search.Providers[0].Key)
	require.Equal(t, version.Version, plan.Pin)
	require.Equal(t, ".rhizome/config.yml", plan.Writes.Summary[0])
	require.Equal(t, []string{".rhizome/config.yml", ".rhizome/workflows.yml", ".rhizome/ignore"}, plan.Writes.Files[:3])
	require.Contains(t, plan.Writes.Files, "AGENTS.md")

	rule, ok := planRule(plan.Scope, "/testdata/")
	require.True(t, ok)
	require.Equal(t, reasonFixtures, rule.Reason)
	require.True(t, rule.Planned)
	require.NoDirExists(t, filepath.Join(root, ".rhizome"))
}

func TestPlansDescribeEachChoiceForAnAgent(t *testing.T) {
	t.Parallel()
	configured, env := setUpRepo(t)
	for name, root := range map[string]string{"first run": machineRunRepo(t), "configured": configured} {
		plan, err := Plan(RunOptions{Env: env, Dir: root})
		require.NoError(t, err, name)
		data, err := json.Marshal(plan)
		require.NoError(t, err)
		var doc struct{ Workflows, Addons []map[string]any }
		require.NoError(t, json.Unmarshal(data, &doc))

		require.Len(t, doc.Workflows, 3, name)
		for _, entry := range append(doc.Workflows, doc.Addons...) {
			require.NotEmpty(t, entry["fit"], "%s: %v", name, entry["id"])
			require.Contains(t, entry, "types", "%s: %v", name, entry["id"])
		}
		optional := map[string]any{}
		for _, entry := range doc.Addons {
			optional[entry["id"].(string)] = entry["optional"]
			if entry["id"] == templateCompounding {
				require.Contains(t, entry["cautions"], "TypeSafe", name)
			}
		}
		require.Equal(t, map[string]any{templateActionItems: nil, "ao-kb": true, templateCompounding: true, "kb": true, "legacy-assessment": true}, optional, name)

		require.Subset(t, addon(t, plan, templateCompounding).Types, []string{"AgentFinding", "ContextShard", "ContextShardKind", "Person"}, name)
		workflows := map[string][]string{}
		for _, option := range plan.Workflows {
			require.True(t, slices.IsSorted(option.Types), "%s: %s", name, option.ID)
			workflows[option.ID] = option.Types
		}
		require.Subset(t, workflows["agentic-engineering"], []string{"Person", "EffortNote", "SpecStatus", "SpecLike", "NarrativeSection"}, name)
		require.NotContains(t, workflows["agentic-engineering"], "ActionItem", "%s: a default add-on reports its own types", name)
		require.Subset(t, workflows["domain"], []string{"Requirement", "EffortNote", "Person"}, name)
		require.Empty(t, workflows["none"], name)
	}
}

func TestEveryStarterAndWorkflowSaysWhatItFits(t *testing.T) {
	t.Parallel()
	registry, err := loadStarterTemplateMetadataRegistry()
	require.NoError(t, err)
	for id, meta := range registry {
		require.NotEmpty(t, meta.Fit, "starter %s needs a fit in its template.yaml", id)
	}
	options, err := workflowOptions(registry)
	require.NoError(t, err)
	for _, option := range options {
		require.NotEmpty(t, option.Fit, "workflow %s needs a fit", option.ID)
	}
}

func TestPlanFollowsTheChoicesItIsGiven(t *testing.T) {
	t.Parallel()
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	root := machineRunRepo(t)

	plan, err := Plan(RunOptions{Env: env, Dir: root, Workflow: "none", Addons: templateActionItems, Agents: "claude", Search: "off", Skip: []string{"cmd"}, KeepIndexed: []string{"testdata"}})
	require.NoError(t, err)

	require.Equal(t, "none", plan.Workflow)
	require.True(t, plan.Addons[0].Enabled, "an add-on can be chosen without a workflow")
	require.Equal(t, []AgentOption{{ID: "claude", Label: "Claude Code", Enabled: true}, {ID: "codex", Label: "Codex"}, {ID: "cursor", Label: "Cursor"}}, plan.Agents)
	require.Equal(t, searchOff, plan.Search.Provider)
	_, skipsCmd := planRule(plan.Scope, "/cmd/")
	_, skipsFixtures := planRule(plan.Scope, "/testdata/")
	require.True(t, skipsCmd)
	require.False(t, skipsFixtures)
	require.Equal(t, []string{"testdata"}, plan.Scope.KeepIndexed)
	require.NotContains(t, plan.Writes.Files, "docs/engineering/README.md")
}

func TestApplyWritesTheChoicesAndReportsThem(t *testing.T) {
	setTestChannel(t, "release")
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	root := machineRunRepo(t)

	result, err := Apply(RunOptions{Env: env, Dir: root, Workflow: "agentic-engineering", Addons: "none", Search: "off", Skip: []string{"cmd"}})
	require.NoError(t, err)

	canonical, err := filepath.EvalSymlinks(root)
	require.NoError(t, err)
	require.Equal(t, canonical, result.Root)
	require.Equal(t, ".rhizome/config.yml", result.Summary[0])
	require.Contains(t, result.Summary, "Skipped cmd/ and testdata/ (1 file) in .rhizome/ignore")
	require.Equal(t, ".rhizome/", result.Commit[0])
	require.Equal(t, PinResult{Version: version.Version}, result.Pin)
	require.NotContains(t, result.Created, ".rhizome/modules/action-items/ontology/action-items.graphql")
	require.Equal(t, []string{".rhizome/config.yml", ".rhizome/workflows.yml", ".rhizome/ignore"}, result.Created[:3])

	workflow, _, err := repoconfig.LoadLocalWorkflowConfig(root)
	require.NoError(t, err)
	require.Equal(t, []string{templateActionItems}, workflow.Addons.Disabled)
	require.Contains(t, readIgnoreFile(t, root), "# "+reasonManual+"\n/cmd/\n")

	// A terminal run afterward has nothing left to change.
	require.NoError(t, Run(RunOptions{Env: env, Dir: root, Check: true, Stdout: io.Discard, Stderr: io.Discard}))
}

func TestApplySavesAKeyFromOptionsWithoutReportingIt(t *testing.T) {
	t.Parallel()
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	root := machineRunRepo(t)

	result, err := Apply(RunOptions{Env: env, Dir: root, SearchKey: "pa-from-a-pipe"})
	require.NoError(t, err)

	require.Equal(t, "Voyage API Key", result.SavedKey)
	require.Equal(t, "pa-from-a-pipe", readCliConfigForTest(t, env).Env["VOYAGE_API_KEY"])
	cfg, err := repoconfig.LoadLocalConfig(root)
	require.NoError(t, err)
	require.True(t, cfg.NoteEmbeddings.Enabled)
	doc, err := json.Marshal(result)
	require.NoError(t, err)
	require.NotContains(t, string(doc), "pa-from-a-pipe")
}

func TestAPipedKeyIsSavedAfterDetectionRunsGit(t *testing.T) {
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	root := machineRunRepo(t)
	original := trackedFiles
	var seen []string
	trackedFiles = func(projectRoot string) map[string]bool {
		seen = append(seen, os.Getenv("VOYAGE_API_KEY"))
		return original(projectRoot)
	}
	t.Cleanup(func() { trackedFiles = original })

	_, err := Apply(RunOptions{Env: env, Dir: root, SearchKey: "pa-not-for-children"})
	require.NoError(t, err)
	require.NotEmpty(t, seen)
	require.NotContains(t, seen, "pa-not-for-children")
}

func TestSharedAgentsWriteOnlyTheSharedGuidance(t *testing.T) {
	t.Parallel()
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	root := machineRunRepo(t)
	plan, err := Plan(RunOptions{Env: env, Dir: root, Agents: "shared"})
	require.NoError(t, err)
	for _, agent := range plan.Agents {
		require.False(t, agent.Enabled, agent.ID)
	}
	require.Contains(t, plan.Writes.Files, "AGENTS.md")
	require.NotContains(t, plan.Writes.Files, "CLAUDE.md")

	_, err = Apply(RunOptions{Env: env, Dir: root, Agents: "shared"})
	require.NoError(t, err)
	require.FileExists(t, filepath.Join(root, "AGENTS.md"))
	require.DirExists(t, filepath.Join(root, ".agents", "skills"))
	require.NoFileExists(t, filepath.Join(root, "CLAUDE.md"))
}

func TestASearchKeyFromOptionsRecognizesTheTeamKey(t *testing.T) {
	t.Parallel()
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	root := machineRunRepo(t)
	const unlock = "synthetic-team-unlock"
	r, s, chosen, err := startMachineRun(RunOptions{Env: env, Dir: root, SearchKey: unlock})
	require.NoError(t, err)
	r.session = credentials.NewSession(env, credentials.WithTeamKeyBundle(func() bool { return true }, func(value string) bool { return value == unlock }))

	_, _, outcome, err := r.prepareFirstRun(s, chosen)
	require.NoError(t, err)
	require.Equal(t, "Atomic Object Rhizome key", outcome.savedKey)
	require.Equal(t, unlock, readCliConfigForTest(t, env).Env[credentials.AtomicRhizomeKey])
}

func TestApplyReportsAFailedPinnedInstallWithTheWrittenSetup(t *testing.T) {
	setTestChannel(t, "release")
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	root := machineRunRepo(t)
	original := installPinnedBinary
	installPinnedBinary = func(context.Context, appupdate.EnsureOptions) error { return errors.New("release not found") }
	t.Cleanup(func() { installPinnedBinary = original })

	result, err := Apply(RunOptions{Env: env, Dir: root})
	require.NoError(t, err)

	require.Contains(t, result.Pin.Error, "release not found")
	require.NotEmpty(t, result.Created)
	require.FileExists(t, filepath.Join(root, ".rhizome", "config.yml"))
}

func TestFirstRunOptionsNeedAFolderThatIsNotSetUp(t *testing.T) {
	t.Parallel()
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	root := machineRunRepo(t)
	_, err := Apply(RunOptions{Env: env, Dir: root})
	require.NoError(t, err)

	_, err = Plan(RunOptions{Env: env, Dir: root, Addons: "none"})
	require.ErrorIs(t, err, ErrNotFirstRun)
	_, err = Apply(RunOptions{Env: env, Dir: root, Skip: []string{"cmd"}})
	require.ErrorIs(t, err, ErrNotFirstRun)
	err = Run(RunOptions{Env: env, Dir: root, Skip: []string{"cmd"}, Stdout: io.Discard, Stderr: io.Discard})
	require.ErrorIs(t, err, ErrNotFirstRun)
}

func TestFirstRunOptionsFailBeforeWriting(t *testing.T) {
	t.Parallel()
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	for name, opts := range map[string]RunOptions{
		"unknown add-on":        {Addons: "core", SearchKey: "pa-never-saved"},
		"missing skip path":     {Skip: []string{"nope"}},
		"escaping keep path":    {KeepIndexed: []string{"../outside"}},
		"key while checking":    {SearchKey: "pa-key", Check: true},
		"key for a keyless one": {SearchKey: "pa-key", Search: "ollama"},
	} {
		t.Run(name, func(t *testing.T) {
			root := machineRunRepo(t)
			opts.Dir = root
			_, err := Apply(opts)
			require.Error(t, err)
			require.NoDirExists(t, filepath.Join(root, ".rhizome"))
			require.Empty(t, readCliConfigForTest(t, env).Env["VOYAGE_API_KEY"], "no key is saved before options are checked")
		})
	}
}
