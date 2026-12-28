package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	actions "github.com/atomicobject/rhizome/pkg/app/operations"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateFixLinkHygieneApplyRunsProductionSessionAndReturnsClearedPostcheck(t *testing.T) {
	commandOptions := newRuntimeOptionsForTest(t)

	root := writeValidationProductIntegrationVault(t, map[string]string{
		"target.md": "# Target\n",
		"source.md": "bad extension: [[target.md]]\n",
	})
	runner := &capturingValidationProductRunner{delegate: newProductionValidationRunner()}
	cmd := commandOptions.newValidateProductCmdWithRunner(runner)
	cmd.SetContext(validationProductIntegrationContext(root))

	stdout, stderr, err := executeValidationProductIntegrationCommand(cmd, "fix", "link-hygiene", "--apply")
	require.NoError(t, err, stderr)
	require.Len(t, runner.results, 1)
	result := runner.results[0]
	require.NotNil(t, result.FixExecution)

	assert.True(t, result.OK)
	assert.Zero(t, result.IssueCount)
	require.Len(t, result.Checks, 1)
	assert.Equal(t, "link-hygiene", result.Checks[0].Name)
	assert.True(t, result.Checks[0].OK)
	assert.Zero(t, result.Checks[0].IssueCount)
	assert.NotEmpty(t, result.FixExecution.Applied)
	require.NotNil(t, result.FixExecution.Refresh)
	assert.Equal(t, []string{"metadata"}, result.FixExecution.Refresh.Domains)
	assert.Equal(t, []string{"source.md"}, result.FixExecution.Refresh.Paths)
	assert.Equal(t, "bad extension: [[target]]\n", string(readValidationProductIntegrationFile(t, root, "source.md")))
	assertNoValidationProductRepairJournals(t, root)
	assert.Contains(t, stdout, "Repair apply: applied=1")
	assert.Contains(t, stdout, "Validation summary: 0 issues; 0 errors; exit=0")
}

func TestValidationProductReadOnlySurfacesLeaveNotesAndRepairJournalUntouched(t *testing.T) {
	commandOptions := newRuntimeOptionsForTest(t)

	originalVaultName := commandOptions.vaultName
	commandOptions.vaultName = ""
	t.Cleanup(func() { commandOptions.vaultName = originalVaultName })

	tests := []struct {
		name       string
		newCommand func(validationProductRunner) *cobra.Command
		args       []string
		wantOutput string
	}{
		{
			name:       "human fix plan",
			newCommand: commandOptions.newValidateProductCmdWithRunner,
			args:       []string{"fix", "link-hygiene"},
			wantOutput: "Repair plan:",
		},
		{
			name:       "agent fix plan",
			newCommand: commandOptions.newAgentValidateProductCmdWithRunner,
			args:       []string{"fix", "link-hygiene"},
			wantOutput: `"fixPlan":`,
		},
		{
			name:       "ci validation",
			newCommand: newCIProductCmdWithRunner,
			args:       []string{"link-hygiene", "--format", "json"},
			wantOutput: `"fixPlan":`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := writeValidationProductIntegrationVault(t, map[string]string{
				"target.md": "# Target\n",
				"source.md": "bad extension: [[target.md]]\n",
			})
			before := readValidationProductIntegrationFile(t, root, "source.md")
			runner := &capturingValidationProductRunner{delegate: newProductionValidationRunner()}
			cmd := test.newCommand(runner)
			cmd.SetContext(validationProductIntegrationContext(root))

			stdout, _, err := executeValidationProductIntegrationCommand(cmd, test.args...)
			assertValidationProductIntegrationExit(t, err, actions.ValidationExitFindings)
			require.Len(t, runner.results, 1)
			result := runner.results[0]

			require.NotNil(t, result.FixPlan)
			assert.NotEmpty(t, result.FixPlan.Actions)
			assert.Nil(t, result.FixExecution)
			assert.Equal(t, before, readValidationProductIntegrationFile(t, root, "source.md"))
			assertNoValidationProductRepairJournals(t, root)
			assert.Contains(t, stdout, test.wantOutput)
		})
	}
}

func TestValidateFixIdentifiersApplyPreservesPrivateRepairAuthority(t *testing.T) {
	commandOptions := newRuntimeOptionsForTest(t)

	root := writeValidationProductIntegrationVault(t, map[string]string{
		".rhizome/ontology/schema.graphql": `
type Spec @node(paths: ["specs/*.md"], propertyCase: AS_DEFINED) {
  id: String! @field @identifier(preferred: true, prefix: "SPEC", separator: "-", pad: 4)
  aliases: [String!] @field
}
`,
		"specs/a.md": "---\nid: SPEC-0001\naliases: [SPEC-0001]\n---\n# A\n",
		"specs/b.md": "---\nid: SPEC-0001\naliases: [SPEC-0001]\n---\n# B\n",
	})
	runner := &capturingValidationProductRunner{delegate: newProductionValidationRunner()}
	cmd := commandOptions.newValidateProductCmdWithRunner(runner)
	cmd.SetContext(validationProductIntegrationContext(root))
	cmd.SetIn(bytes.NewBufferString("yes\n"))

	stdout, stderr, err := executeValidationProductIntegrationCommand(cmd, "fix", "identifiers", "--apply")
	require.NoError(t, err, stderr)
	require.Len(t, runner.results, 1)
	result := runner.results[0]
	require.NotNil(t, result.FixExecution)
	require.NotNil(t, result.IdentifierReconciliation)
	require.NotNil(t, result.IdentifierReconciliation.Plan)

	assert.True(t, result.OK)
	assert.Zero(t, result.IssueCount)
	require.Len(t, result.Checks, 1)
	assert.Equal(t, validate.CheckIdentifiers, result.Checks[0].Name)
	assert.Zero(t, result.Checks[0].IssueCount)
	assert.Contains(t, string(readValidationProductIntegrationFile(t, root, "specs/a.md")), "id: SPEC-0001")
	assert.Contains(t, string(readValidationProductIntegrationFile(t, root, "specs/b.md")), "id: SPEC-0002")
	assert.Contains(t, string(readValidationProductIntegrationFile(t, root, "specs/b.md")), "aliases: [SPEC-0002]")
	assert.Empty(t, result.IdentifierReconciliation.Plan.Collisions, "returned prepared postcheck must be clean")
	assert.Positive(t, result.IdentifierReconciliation.Diagnostics.Timings.Apply)
	assert.Positive(t, result.IdentifierReconciliation.Diagnostics.Timings.PostValidation)
	assertNoValidationProductRepairJournals(t, root)
	assert.Contains(t, stdout, "Identifier reconciliation:")
	assert.Contains(t, stdout, "Validation summary: 0 issues; 0 errors; exit=0")
}

func TestValidatePathsLimitEveryCheckToTheNamedNotes(t *testing.T) {
	root := writeValidationProductIntegrationVault(t, map[string]string{
		"a.md":            "[[gone]]\n",
		"b.md":            "[[gone]]\n",
		"clean.md":        "# Clean\n",
		"docs/c.md":       "[[gone]] [[gone too]]\n",
		"skipped/note.md": "[[gone]]\n",
		".rhizome/ignore": "skipped/\n",
	})
	run := func(args ...string) (string, string, error) {
		cmd := newRuntimeOptionsForTest(t).newValidateProductCmdWithRunner(newProductionValidationRunner())
		cmd.SetContext(validationProductIntegrationContext(root))
		return executeValidationProductIntegrationCommand(cmd, args...)
	}

	stdout, _, err := run("a.md")
	assertValidationProductIntegrationExit(t, err, actions.ValidationExitFindings)
	assert.Contains(t, stdout, "  - a.md:1 [broken_note_link]")
	assert.NotContains(t, stdout, "b.md")
	assert.Contains(t, stdout, "Remediate: rzm validate fix broken-links a.md\n")
	assert.Contains(t, stdout, "Checked only a.md; 3 issues elsewhere not shown\nValidation summary: 1 issue; 0 errors; exit=1")

	stdout, _, err = run("broken-links", "clean.md")
	require.NoError(t, err)
	assert.Contains(t, stdout, "Checked only clean.md; 4 issues elsewhere not shown")

	for _, args := range [][]string{{"broken-links", "docs/c.md", "a"}, {"broken-links", "docs", "--scope-note", filepath.Join(root, "a.md")}} {
		stdout, _, err = run(append(args, "--json")...)
		assertValidationProductIntegrationExit(t, err, actions.ValidationExitFindings)
		var result actions.ValidationResult
		require.NoError(t, json.Unmarshal([]byte(stdout), &result))
		assert.Equal(t, 3, result.IssueCount)
		assert.Equal(t, 1, result.IssuesOutsideScope)
		assert.Len(t, result.ScopePaths, 2)
	}

	// A note written since the last run is read as it is now.
	require.NoError(t, os.WriteFile(filepath.Join(root, "new.md"), []byte("[[never there]]\n"), 0o644))
	stdout, _, err = run("new.md")
	assertValidationProductIntegrationExit(t, err, actions.ValidationExitFindings)
	assert.Contains(t, stdout, "never there")

	for input, want := range map[string]string{
		"docs/none.md":    `no note, file or folder "docs/none.md" in the vault at`,
		"skipped/note.md": `"skipped/note.md" holds no note that Rhizome reads`,
		"../out.md":       "is outside the vault",
		"brokenlnks":      `unknown validation selector "brokenlnks"`,
		"":                "a path is empty",
		"clean/":          `no note, file or folder "clean/" in the vault at`,
		" .":              `no note, file or folder " ." in the vault at`,
	} {
		_, stderr, err := run(input)
		assertValidationProductIntegrationExit(t, err, actions.ValidationExitFailure)
		assert.Contains(t, stderr, want)
	}
	_, stderr, err := run("all", "skipped/note.md")
	assertValidationProductIntegrationExit(t, err, actions.ValidationExitFailure)
	assert.Contains(t, stderr, `"skipped/note.md" holds no note that Rhizome reads`)
	for _, flag := range []string{"--scope-note", "--scope-target", "--scope-ref"} {
		_, stderr, err = run("fix", "all", "--apply", flag, " ")
		assertValidationProductIntegrationExit(t, err, actions.ValidationExitFailure)
		assert.Contains(t, stderr, flag+" is empty")
	}
	_, stderr, err = run("broken-links", "missing")
	assertValidationProductIntegrationExit(t, err, actions.ValidationExitFailure)
	assert.Contains(t, stderr, `no note, file or folder "missing" in the vault at`)
}

func TestValidateFixPathsLeavesOtherNotesAlone(t *testing.T) {
	files := map[string]string{
		".rhizome/ontology/schema.graphql": `
type Spec @node(paths: ["specs/*.md"], propertyCase: AS_DEFINED) {
  id: String! @field @identifier(preferred: true, prefix: "SPEC", separator: "-", pad: 4)
  aliases: [String!] @field
}
type Step implements Section @node(locator: EMBEDDED) { note: String @field }
type Plan @node(paths: ["plans/*.md"]) { steps: [Step!] @contains(level: H2) }
type Epic @node(paths: ["epics/*.md"]) { features: [Feature!] @link(inverse: "epics") }
type Feature @node(paths: ["features/*.md"]) { epics: [Epic!] @link(inverse: "features") }
`,
		"epics/auth.md":     "---\ntype: Epic\nfeatures:\n  - features/login.md\n---\n# Auth\n",
		"features/login.md": "---\ntype: Feature\n---\n# Login\n",
		"Fitting Guide.md":  "# Fitting Guide\n",
		"plans/one.md":      "# One\n\n## Measure the frame\n",
		"c.md":              "[[plans/one#Measure the fram]]\n",
		"a.md":              "[[fitting-guide]]\n",
		"b.md":              "[[fitting-guide]]\n",
		"specs/a.md":        "---\nid: SPEC-0001\naliases: [SPEC-0001]\n---\n# A\n",
		"specs/b.md":        "---\nid: SPEC-0001\naliases: [SPEC-0001]\n---\n# B\n",
	}
	root := writeValidationProductIntegrationVault(t, files)
	run := func(args ...string) actions.ValidationResult {
		runner := &capturingValidationProductRunner{delegate: newProductionValidationRunner()}
		cmd := newRuntimeOptionsForTest(t).newValidateProductCmdWithRunner(runner)
		cmd.SetContext(validationProductIntegrationContext(root))
		cmd.SetIn(bytes.NewBufferString("yes\nyes\n"))
		_, stderr, _ := executeValidationProductIntegrationCommand(cmd, args...)
		require.Len(t, runner.results, 1, stderr)
		require.Empty(t, stderr)
		return runner.results[0]
	}

	require.Zero(t, run("fix", "broken-links", "a.md", "--apply").IssueCount)
	assert.Equal(t, "[[Fitting Guide|fitting-guide]]\n", string(readValidationProductIntegrationFile(t, root, "a.md")))
	assert.Equal(t, files["b.md"], string(readValidationProductIntegrationFile(t, root, "b.md")))

	// Reconciling an identifier can rename and relink any note, so a scoped run
	// reports the collision and leaves the repair to a whole-vault run.
	result := run("fix", "identifiers", "specs/b.md", "--apply")
	require.Equal(t, 1, result.IssueCount)
	require.Equal(t, 1, result.FixPlan.AgentCount)
	require.Contains(t, result.FixPlan.Actions[0].Summary, "without a path")
	// Upgrading a heading link can write a block ID into the note it points to.
	result = run("fix", "fragile-external", "c.md", "--apply")
	require.Equal(t, 1, result.FixPlan.AgentCount)
	require.Contains(t, result.FixPlan.Actions[0].Summary, "can also change plans/one.md")
	// The missing half of an inverse link belongs in the note at the other end.
	for _, args := range [][]string{{"epics/auth.md"}, {"epics/auth.md", "--apply"}} {
		result = run(append([]string{"fix", "ontology"}, args...)...)
		require.Equal(t, 1, result.IssueCount)
		require.Zero(t, result.FixPlan.SafeCount)
		require.Contains(t, result.FixPlan.Actions[0].Summary, "can also change features/login.md")
	}
	require.Zero(t, result.FixExecution.AppliedWrites)
	for _, path := range []string{"specs/a.md", "specs/b.md", "plans/one.md", "c.md", "epics/auth.md", "features/login.md"} {
		assert.Equal(t, files[path], string(readValidationProductIntegrationFile(t, root, path)))
	}
	require.Zero(t, run("fix", "ontology", "epics/auth.md", "features/login.md", "--apply").IssueCount)
	assert.Contains(t, string(readValidationProductIntegrationFile(t, root, "features/login.md")), "[[epics/auth.md]]")
	require.Zero(t, run("fix", "fragile-external", "c.md", "plans", "--apply", "--action", "upgrade-heading-link:c.md:0").IssueCount)
	assert.Contains(t, string(readValidationProductIntegrationFile(t, root, "c.md")), "[[one#^")
}

func TestValidateFixRefusesPathsThatNormalizeToOthers(t *testing.T) {
	files := map[string]string{
		"target.md":     "# Target\n",
		"a.md":          "[[target.md]]\n",
		"docs/other.md": "[[target.md]]\n",
	}
	inputs := []string{"a.md/", "a.md/..", "missing/.."}
	if runtime.GOOS != "windows" { // Windows drops the space.
		files["docs /named.md"] = "[[target.md]]\n"
		inputs = append(inputs, "docs /")
	}
	root := writeValidationProductIntegrationVault(t, files)
	ctx := validationProductIntegrationContext(root)
	assertFiles := func(input string) {
		t.Helper()
		for path, content := range files {
			assert.Equal(t, content, string(readValidationProductIntegrationFile(t, root, path)), "%s after %q", path, input)
		}
	}
	command := func(args ...string) error {
		cmd := newRuntimeOptionsForTest(t).newValidateProductCmdWithRunner(newProductionValidationRunner())
		cmd.SetContext(ctx)
		_, _, err := executeValidationProductIntegrationCommand(cmd, append([]string{"fix", "link-hygiene", "--apply"}, args...)...)
		return err
	}
	codeMode := func(options map[string]any) int {
		input := map[string]any{"action": "fix", "apply": true, "selector": "link-hygiene"}
		maps.Copy(input, options)
		service := actions.CodeModeValidationService{Runner: newProductionValidationRunner(), ReadWrite: true}
		return service.Call(ctx, input).ExitCode
	}
	for _, input := range inputs {
		assertValidationProductIntegrationExit(t, command(input), actions.ValidationExitFailure)
		assertValidationProductIntegrationExit(t, command("--scope-note", input), actions.ValidationExitFailure)
		for _, options := range []map[string]any{{"selector": input}, {"scopeNote": input}, {"paths": []any{input}}} {
			assert.Equal(t, actions.ValidationExitFailure, codeMode(options), "%v", options)
		}
		assertFiles(input)
	}

	require.NoError(t, command("docs/"))
	files["docs/other.md"] = "[[target]]\n"
	assertFiles("docs/")
	require.Equal(t, actions.ValidationExitClean, codeMode(map[string]any{"paths": []any{"./a.md"}}))
	files["a.md"] = "[[target]]\n"
	assertFiles("./a.md")
}

// The scan names folders and notes as they are on disk, so a generated command
// has to keep one that looks like a flag or a check from being read as that.
func TestValidateFollowUpCommandsKeepToTheNamedPaths(t *testing.T) {
	for name, test := range map[string]struct{ args, scope []string }{
		"flag":                {args: []string{"link-hygiene", "./--apply"}, scope: []string{"--apply"}},
		"flag after --":       {args: []string{"link-hygiene", "--", "--apply"}, scope: []string{"--apply"}},
		"note without .md":    {args: []string{"link-hygiene", "--", "--skip-anchors"}, scope: []string{"--skip-anchors.md"}},
		"flag with a value":   {args: []string{"link-hygiene", "--", "--vault=x"}, scope: []string{"--vault=x"}},
		"short flag":          {args: []string{"link-hygiene", "--", "-v"}, scope: []string{"-v"}},
		"short flag quoted":   {args: []string{"link-hygiene", "--", "-v x"}, scope: []string{"-v x"}},
		"two dashes":          {args: []string{"link-hygiene", "--", "--"}, scope: []string{"--"}},
		"one dash":            {args: []string{"link-hygiene", "-"}, scope: []string{"-"}},
		"scope note":          {args: []string{"link-hygiene", "--scope-note", "--skip-anchors.md"}, scope: []string{"--skip-anchors.md"}},
		"several":             {args: []string{"link-hygiene", "--", "plain.md", "--", "-v", "--apply"}, scope: []string{"--", "--apply", "-v", "plain.md"}},
		"check after a check": {args: []string{"link-hygiene", "tasks", "fix"}, scope: []string{"fix", "tasks"}},
		"check, no selector":  {args: []string{"./tasks"}, scope: []string{"tasks"}},
		"flag, no selector":   {args: []string{"--", "--apply", "tasks"}, scope: []string{"--apply", "tasks"}},
	} {
		for _, surface := range [][]string{{"validate"}, {"agent", "validate"}} {
			t.Run(name+"/"+surface[0], func(t *testing.T) {
				files := map[string]string{
					"target.md":           "# Target\n",
					".rhizome/config.yml": "validation:\n  default:\n    add: [link-hygiene]\n",
				}
				for _, path := range []string{"--apply/in.md", "--skip-anchors.md", "--vault=x/in.md", "-v/in.md", "-v x/in.md", "--/in.md", "-/in.md", "tasks/in.md", "fix/in.md", "plain.md", "outside.md"} {
					files[path] = "[[target.md]]\n"
				}
				root := writeValidationProductIntegrationVault(t, files)
				run := func(args []string) actions.ValidationResult {
					t.Helper()
					runner := &capturingValidationProductRunner{delegate: newProductionValidationRunner()}
					options := newRuntimeOptionsForTest(t)
					rzm, agent := &cobra.Command{Use: "rzm", SilenceErrors: true, SilenceUsage: true}, &cobra.Command{Use: "agent"}
					agent.AddCommand(options.newAgentValidateProductCmdWithRunner(runner))
					rzm.AddCommand(options.newValidateProductCmdWithRunner(runner), agent)
					rzm.SetContext(validationProductIntegrationContext(root))
					rzm.SetIn(strings.NewReader("yes\n"))
					_, stderr, err := executeValidationProductIntegrationCommand(rzm, args...)
					require.Len(t, runner.results, 1, "%q: %v %s", args, err, stderr)
					require.Equal(t, test.scope, runner.results[0].ScopePaths, "%q", args)
					return runner.results[0]
				}
				requireFixed := func(scope []string, command string) {
					t.Helper()
					for path, content := range files {
						if slices.ContainsFunc(scope, func(named string) bool { return path == named || strings.HasPrefix(path, named+"/") }) {
							content = "[[target]]\n"
						}
						require.Equal(t, content, string(readValidationProductIntegrationFile(t, root, path)), "%s after %s", path, command)
					}
				}

				found := run(append(slices.Clone(surface), test.args...))
				remediated := 0
				for _, outcome := range found.Outcomes {
					if outcome.RemediationCommand == "" {
						continue
					}
					remediated++
					require.Nil(t, run(shellArguments(t, outcome.RemediationCommand)).FixExecution, outcome.RemediationCommand)
					requireFixed(nil, outcome.RemediationCommand)
				}
				require.Positive(t, remediated)

				apply := found.NextActions.SafeAutoFixCommand
				fixed := run(shellArguments(t, apply))
				require.NotNil(t, fixed.FixExecution, apply)
				requireFixed(test.scope, apply)

				replan := fixed.FixExecution.ReplanCommand
				require.Nil(t, run(shellArguments(t, replan)).FixExecution, replan)
				requireFixed(test.scope, replan)
			})
		}
	}
}

// shellArguments returns what a shell passes to rzm for a generated command.
func shellArguments(t *testing.T, command string) []string {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("needs a POSIX shell")
	}
	out, err := exec.Command(sh, "-c", `rzm() { printf '%s\0' "$@"; }; `+command).Output()
	require.NoError(t, err, command)
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
}

func TestValidateSaysWhenTheIssueListIsCut(t *testing.T) {
	files := map[string]string{}
	for i := range 23 {
		files[fmt.Sprintf("note-%02d.md", i)] = "[[gone]]\n"
	}
	root := writeValidationProductIntegrationVault(t, files)
	for limit, cut := range map[string]bool{"20": true, "23": false, "0": false} {
		runner := &capturingValidationProductRunner{delegate: newProductionValidationRunner()}
		cmd := newRuntimeOptionsForTest(t).newValidateProductCmdWithRunner(runner)
		cmd.SetContext(validationProductIntegrationContext(root))
		stdout, _, _ := executeValidationProductIntegrationCommand(cmd, "broken-links", "--max-issues", limit)
		assert.Equal(t, cut, strings.Contains(stdout, "  Showing 20 of 23 issues; --max-issues 0 lists all\n"), limit)
		assert.Equal(t, !cut, strings.Contains(stdout, "note-22.md"), limit)
		assert.Equal(t, cut, runner.results[0].Checks[0].Truncated, limit)
		assert.Contains(t, stdout, "  Note: Git history is unavailable")
	}
}

type capturingValidationProductRunner struct {
	delegate validationProductRunner
	results  []actions.ValidationResult
}

func (runner *capturingValidationProductRunner) Run(ctx context.Context, request validationProductRequest) (actions.ValidationResult, error) {
	result, err := runner.delegate.Run(ctx, request)
	runner.results = append(runner.results, result)
	return result, err
}

func writeValidationProductIntegrationVault(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, repoconfig.SaveLocalConfig(root, repoconfig.LocalConfig{}))
	for path, content := range files {
		absolute := filepath.Join(root, filepath.FromSlash(path))
		require.NoError(t, os.MkdirAll(filepath.Dir(absolute), 0o755))
		require.NoError(t, os.WriteFile(absolute, []byte(content), 0o644))
	}
	return root
}

func validationProductIntegrationContext(root string) context.Context {
	return contextWithCommandEnv(context.Background(), commandEnv{
		Getwd: func() (string, error) { return root, nil },
	})
}

func executeValidationProductIntegrationCommand(cmd *cobra.Command, args ...string) (string, string, error) {
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return stdout.String(), stderr.String(), err
}

func assertValidationProductIntegrationExit(t *testing.T, err error, want int) {
	t.Helper()
	var coded interface{ ExitCode() int }
	require.ErrorAs(t, err, &coded)
	assert.Equal(t, want, coded.ExitCode())
}

func readValidationProductIntegrationFile(t *testing.T, root, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
	require.NoError(t, err)
	return data
}

func assertNoValidationProductRepairJournals(t *testing.T, root string) {
	t.Helper()
	evidence, err := validate.DetectPendingRepairJournals(validate.RunContext{
		VaultPath: root,
		VaultDef:  obsidian.VaultDefinition{Root: root},
	})
	require.NoError(t, err)
	assert.Empty(t, evidence)
}
