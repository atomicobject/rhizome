package cmd

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/repositorytrust"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func TestStatusReportsEachPartWithoutWriting(t *testing.T) {
	t.Setenv(repoSkipDelegateEnv, "1")
	root := t.TempDir()
	env := testkit.Env(t)
	env.WorkingDir = root
	run := func(args ...string) (string, error) {
		stdout, _, err := runRootCLI(t, vaultconfig.WithEnv(context.Background(), env), args)
		return stdout, err
	}
	_, err := run("status")
	require.ErrorIs(t, err, errScopeNotConfigured)

	writeCmdFixture(t, root, ".rhizome/config.yml", "code:\n  enabled: true\nnoteEmbeddings:\n  enabled: true\n  provider: voyage\n  model: voyage-4-lite\n")
	writeCmdFixture(t, root, "notes/a.md", "# A\n")
	writeCmdFixture(t, root, "src/a.go", "package src\n")
	out, err := run("status")
	require.NoError(t, err)
	require.Contains(t, out, "Setup    `rzm init` has changes to make")
	require.Contains(t, out, "Index    none yet; run `rzm index`")
	require.Contains(t, out, "Search   text only: voyage provider requires api key")
	require.Contains(t, out, "Runtime  not running")
	require.NoFileExists(t, repoconfig.UnifiedIndexPath(root, ""))

	_, err = run("index", "--in-process")
	require.NoError(t, err)
	out, err = run("doctor")
	require.NoError(t, err)
	require.Contains(t, out, "Index    notes: 1, code files: 1, changed since the last index: none")

	// An edit, a new file and a deletion count; a touched file does not.
	writeCmdFixture(t, root, "notes/b.md", "# B\n")
	require.NoError(t, os.Remove(filepath.Join(root, "src", "a.go")))
	touched := time.Unix(1_700_000_000, 0)
	require.NoError(t, os.Chtimes(filepath.Join(root, "notes", "a.md"), touched, touched))
	out, err = run("health")
	require.NoError(t, err)
	require.Contains(t, out, "changed since the last index: 2; run `rzm index`")
	// Same length and the same recorded second, so only the text shows the edit.
	writeCmdFixture(t, root, "notes/a.md", "# C\n")
	require.NoError(t, os.Chtimes(filepath.Join(root, "notes", "a.md"), touched, touched))
	out, err = run("status")
	require.NoError(t, err)
	require.Contains(t, out, "changed since the last index: 3; run `rzm index`")
}

func TestTrustWithoutTerminalSaysAPersonMustRunIt(t *testing.T) {
	t.Setenv(repoSkipDelegateEnv, "1")
	env := testkit.Env(t)
	env.WorkingDir = t.TempDir()
	writeCmdFixture(t, env.WorkingDir, ".rhizome/config.yml", "code:\n  enabled: false\n")
	_, _, err := runRootCLIWithInput(t, vaultconfig.WithEnv(context.Background(), env), []string{"trust"}, "")
	require.ErrorContains(t, err, "`rzm trust` needs a terminal")
	require.ErrorContains(t, err, repositorytrust.AskPerson)
}
