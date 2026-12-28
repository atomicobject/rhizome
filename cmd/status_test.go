package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/repositorytrust"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	semdb "github.com/atomicobject/rhizome/pkg/store"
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

// An index run also redoes unchanged files when the schema or the code settings
// differ from the ones it last used.
func TestStatusNoticesSettingsTheIndexWasNotMadeWith(t *testing.T) {
	t.Setenv(repoSkipDelegateEnv, "1")
	const (
		clean      = "Index    notes: 1, code files: 1, changed since the last index: none\n"
		waiting    = "Index    notes: 1, code files: 1; some index work is still waiting, so run `rzm index`\n"
		schemaFile = ".rhizome/ontology/schema.graphql"
		schema     = "type Task @node(paths: [\"notes/*.md\"]) {\n  owner: String @field(source: \"owner\", sourceKind: FRONTMATTER)\n}\n"
		// Without code.enabled, which the first run writes: that is not a change.
		config = "code:\n  python:\n    roots: [src]\nnoteEmbeddings:\n  enabled: false\n"
		owner  = `SELECT value_text FROM ontology_node_field_values WHERE field_name = 'owner'`
		symbol = `SELECT fqn FROM symbols WHERE file = 'src/pkg/util.py' AND kind = 'func'`
	)
	for _, tc := range []struct{ name, file, body, status, query, before, after string }{
		{"field binding", schemaFile, strings.Replace(schema, `source: "owner"`, `source: "lead"`, 1), waiting, owner, "ann", "bo"},
		{"python roots", ".rhizome/config.yml", strings.Replace(config, "[src]", "[src/pkg]", 1), waiting, symbol, "pkg.util.answer", "util.answer"},
		// A run records a broken schema and keeps the last good rows, so a second run has nothing to add.
		{"broken schema", schemaFile, "type Task {", waiting, owner, "ann", "ann"},
		{"schema comment", schemaFile, "# Tasks\n" + schema, clean, owner, "ann", "ann"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := testkit.Env(t)
			root := t.TempDir()
			env.WorkingDir = root
			run := func(args ...string) string {
				stdout, _, err := runRootCLI(t, vaultconfig.WithEnv(context.Background(), env), args)
				require.NoError(t, err)
				return stdout
			}
			stored := func() (value string) {
				store, err := semdb.OpenReadOnlyExisting(repoconfig.UnifiedIndexPath(root, ""), context.Background(), sqliteutil.Options{})
				require.NoError(t, err)
				defer store.Close()
				require.NoError(t, store.DB().QueryRow(tc.query).Scan(&value))
				return value
			}
			writeCmdFixture(t, root, ".rhizome/config.yml", config)
			writeCmdFixture(t, root, schemaFile, schema)
			writeCmdFixture(t, root, "notes/a.md", "---\nowner: ann\nlead: bo\n---\n# A\n")
			writeCmdFixture(t, root, "src/pkg/util.py", "def answer():\n    return 42\n")
			run("index", "--in-process")
			require.Contains(t, run("status"), clean)

			writeCmdFixture(t, root, tc.file, tc.body)
			out := run("status")
			require.Contains(t, out, tc.status)
			require.Len(t, strings.Split(out, "\n"), 5)
			require.Equal(t, tc.before, stored())

			run("index", "--in-process")
			require.Contains(t, run("status"), clean)
			require.Equal(t, tc.after, stored())
		})
	}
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
