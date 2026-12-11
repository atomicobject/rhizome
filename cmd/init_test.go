package cmd

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	appupdate "github.com/atomicobject/rhizome/pkg/app/update"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/version"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestInitCommand_AdvertisesWorkflowChoices(t *testing.T) {
	rootCmd := newRootCommand(commandEnv{Getwd: os.Getwd, Config: testkit.Env(t)})
	initCmd, _, _ := rootCmd.Find([]string{"init"})

	flag := initCmd.Flags().Lookup("workflow")
	require.NotNil(t, flag)
	require.Contains(t, flag.Usage, "agentic-engineering, domain, or none")
	require.Nil(t, initCmd.Flags().Lookup("template"))
}

func runInitCommand(t *testing.T, dir string, flags ...string) error {
	t.Helper()
	t.Setenv(repoSkipDelegateEnv, "1")
	root := newRootCommand(commandEnv{Getwd: os.Getwd, Config: testkit.Env(t)})
	root.SetArgs(append([]string{"init", "--path", dir}, flags...))
	return root.Execute()
}

func TestInitCommand_ExplainsRemovedFlags(t *testing.T) {
	for flag, want := range map[string]string{
		"--yes":            "--yes was removed",
		"--template=core":  "use --workflow",
		"--agentsmd=on":    "use --agents",
		"--reject-all":     "remembers what you keep",
		"--eject-template": "use --eject",
	} {
		require.ErrorContains(t, runInitCommand(t, t.TempDir(), flag), want, flag)
	}
}

func TestInitCommand_CheckExitsOneAndWritesNothing(t *testing.T) {
	dir := t.TempDir()

	err := runInitCommand(t, dir, "--check")

	var exit silentExitError
	require.ErrorAs(t, err, &exit)
	require.Equal(t, 1, exit.ExitCode())
	require.NoDirExists(t, filepath.Join(dir, ".rhizome"))
}

func TestInitCommand_WritesConfig(t *testing.T) {
	dir := t.TempDir()
	writeCmdFixture(t, dir, "docs/readme.md", "# Docs")
	writeCmdFixture(t, dir, "main.go", "package main\n")
	seedCurrentPinnedBinary(t, dir)

	require.NoError(t, runInitCommand(t, dir))

	configPath := filepath.Join(dir, ".rhizome", "config.yml")
	data, err := os.ReadFile(configPath)
	require.NoError(t, err)

	var cfg struct {
		Notes struct {
			Includes []string `yaml:"includes"`
		} `yaml:"notes"`
		Code struct {
			Enabled bool     `yaml:"enabled"`
			Scan    []string `yaml:"scan"`
		} `yaml:"code"`
		WorkflowTemplates []string `yaml:"workflowTemplates"`
	}
	require.NoError(t, yaml.Unmarshal(data, &cfg))
	require.Empty(t, cfg.Notes.Includes, "absent includes cover every Markdown and HTML file")
	selection := obsidian.VaultDefinition{Root: dir, Includes: cfg.Notes.Includes}
	for _, path := range []string{"docs/guide.md", "artifacts/_assets/walkthrough.html"} {
		require.True(t, obsidian.NotePathMatchesIncludes(selection, path), path)
	}
	require.True(t, cfg.Code.Enabled)

	require.FileExists(t, filepath.Join(dir, ".rhizome", "ignore"))

	gitignorePath := filepath.Join(dir, ".rhizome", ".gitignore")
	gitignore, err := os.ReadFile(gitignorePath)
	require.NoError(t, err)
	require.Contains(t, string(gitignore), "!.gitignore")
	require.Contains(t, string(gitignore), "!config.yml")
	require.Contains(t, string(gitignore), "!workflows.yml")
	require.Contains(t, string(gitignore), "!ignore")

	requireInitAgentFiles(t, dir)
}

func TestInitCommand_WritesExternalBinaryManager(t *testing.T) {
	dir := t.TempDir()
	writeCmdFixture(t, dir, "README.md", "# repo\n")

	require.NoError(t, runInitCommand(t, dir, "--binary-manager", "external"))

	data, err := os.ReadFile(filepath.Join(dir, ".rhizome", "config.yml"))
	require.NoError(t, err)
	require.Contains(t, string(data), "binaryManager: external")
	require.NotContains(t, string(data), "version:")
	require.NoDirExists(t, filepath.Join(dir, ".rhizome", "bin"))
}

func seedCurrentPinnedBinary(t *testing.T, dir string) {
	t.Helper()
	exe := "rzm"
	if runtime.GOOS == "windows" {
		exe = "rzm.exe"
	}
	target := filepath.Join(dir, ".rhizome", "bin", appupdate.CurrentPlatformDir(), exe)
	require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))
	require.NoError(t, os.WriteFile(target, []byte("test binary"), 0o755))
	require.NoError(t, appupdate.WriteVersionMarker(target, version.Version))
}

func TestInitCommand_RerunKeepsConfigAndUpdatesGeneratedFiles(t *testing.T) {
	dir := t.TempDir()
	writeCmdFixture(t, dir, "docs/readme.md", "# Docs")
	writeCmdFixture(t, dir, "main.go", "package main\n")

	rhizomeDir := filepath.Join(dir, ".rhizome")
	existingConfig := `rhizome:
  version: ` + version.Version + `
notes:
  includes:
    - "docs/**/*.md"
code:
  enabled: true
agents:
  agentSkills: on
  agentsmd: on
`
	configPath := filepath.Join(rhizomeDir, "config.yml")
	writeCmdFixture(t, dir, ".rhizome/config.yml", existingConfig)

	seedCurrentPinnedBinary(t, dir)

	require.NoError(t, runInitCommand(t, dir))

	data, err := os.ReadFile(configPath)
	require.NoError(t, err)
	require.Equal(t, existingConfig, string(data))

	gitignorePath := filepath.Join(rhizomeDir, ".gitignore")
	gitignore, err := os.ReadFile(gitignorePath)
	require.NoError(t, err)
	require.Contains(t, string(gitignore), "!config.yml")
	require.Contains(t, string(gitignore), "!workflows.yml")
	require.Contains(t, string(gitignore), "!generated-files.yml")

	requireInitAgentFiles(t, dir)
}

func requireInitAgentFiles(t *testing.T, dir string) {
	t.Helper()
	agentsPath := filepath.Join(dir, "AGENTS.md")
	agents, err := os.ReadFile(agentsPath)
	require.NoError(t, err)
	require.Contains(t, string(agents), "<!-- BEGIN RZM INIT RHIZOME BLOCK -->")
	require.Contains(t, string(agents), "# Rhizome integration")
	_, err = os.Stat(filepath.Join(dir, "RHIZOME.md"))
	require.ErrorIs(t, err, os.ErrNotExist)
}
