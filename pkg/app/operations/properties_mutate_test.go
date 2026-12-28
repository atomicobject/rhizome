package operations

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSetPropertyOnFilesWithWorkers(t *testing.T) {
	t.Parallel()
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	dir := t.TempDir()
	notePath := filepath.Join(dir, "note.MD")
	require.NoError(t, os.WriteFile(notePath, []byte("# Note"), 0644))

	vault := repoconfig.Vault{Env: env, Name: dir}
	note := obsidian.Note{}

	summary, err := SetPropertyOnFilesWithWorkers(t.Context(), &vault, &note, "status", "open", []string{"./note.MD"}, false, false, 1)
	require.NoError(t, err)
	require.Equal(t, 1, summary.NotesTouched)
	require.Equal(t, []string{"note.MD"}, summary.FilesChanged)
	require.Equal(t, 1, summary.PropertyChanges["status"])

	data, err := os.ReadFile(notePath)
	require.NoError(t, err)
	require.Contains(t, string(data), "status: open")
}

func TestPropertyMutationsRefuseRedirectedTargets(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		selected, sibling string
	}{
		{" Inbox/a.md", "Inbox/a.md"},
		{"Inbox/a.html", "Inbox/a.html.md"},
	} {
		for _, op := range []string{"set", "delete", "rename", "delete all", "rename all"} {
			t.Run(op+"/"+tc.selected, func(t *testing.T) {
				root := t.TempDir()
				original := map[string]string{
					"first.md":  "---\nold: first\n---\n",
					tc.selected: "---\nold: selected\n---\n",
					tc.sibling:  "---\nold: sibling\n---\n",
				}
				writeVaultFiles(t, root, original)
				vault, note := stubVault{path: root}, &obsidian.Note{}
				files := []string{"first.md", tc.selected}
				if op == "delete all" || op == "rename all" {
					files = nil
				}
				for _, dryRun := range []bool{true, false} {
					var summary PropertyMutationSummary
					var err error
					switch op {
					case "set":
						summary, err = SetPropertyOnFilesWithWorkers(t.Context(), vault, note, "new", "value", files, false, dryRun, 1)
					case "delete", "delete all":
						summary, err = DeletePropertiesWithWorkers(t.Context(), vault, note, []string{"old"}, files, dryRun, 1)
					case "rename", "rename all":
						summary, err = RenamePropertiesWithWorkers(t.Context(), vault, note, []string{"old"}, "new", false, files, dryRun, 1)
					}
					assert.ErrorContains(t, err, strconv.Quote(tc.selected), "dryRun=%v", dryRun)
					assert.Empty(t, summary.FilesChanged)
					for name, before := range original {
						data, err := os.ReadFile(filepath.Join(root, name))
						require.NoError(t, err)
						assert.Equal(t, before, string(data), "%q, dryRun=%v", name, dryRun)
					}
				}
			})
		}
	}
}

func TestPropertyMutationChecksSymlinkTarget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ target, wantError string }{
		{"allowed.md", ""},
		{"rules/main.mdc", ""},
		{"README", ""},
		{"owned.md", "Managed externally."},
		{"page.html", `"alias.md"`},
		{" spaced.md", `"alias.md"`},
	} {
		t.Run(tc.target, func(t *testing.T) {
			root := t.TempDir()
			const original = "---\nold: value\n---\nbody\n"
			writeVaultFiles(t, root, map[string]string{
				tc.target:                       original,
				".rhizome/source-ownership.yml": "sources:\n  - owner: external\n    reason: Managed externally.\n    paths: [owned.md]\n",
			})
			if err := os.Symlink(tc.target, filepath.Join(root, "alias.md")); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			_, err := DeletePropertiesWithWorkers(t.Context(), stubVault{path: root}, &obsidian.Note{}, []string{"old"}, []string{"alias.md"}, false, 1)
			data, readErr := os.ReadFile(filepath.Join(root, tc.target))
			require.NoError(t, readErr)
			if tc.wantError == "" {
				require.NoError(t, err)
				require.Equal(t, "body\n", string(data))
			} else {
				assert.ErrorContains(t, err, tc.wantError)
				require.Equal(t, original, string(data))
			}
		})
	}
}

func TestDeletePropertiesAcrossVault(t *testing.T) {
	t.Parallel()
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	dir := t.TempDir()
	notePath := filepath.Join(dir, "note.md")
	require.NoError(t, os.WriteFile(notePath, []byte("---\nstatus: open\n---\nbody"), 0644))

	vault := repoconfig.Vault{Env: env, Name: dir}
	note := obsidian.Note{}

	summary, err := DeletePropertiesWithWorkers(t.Context(), &vault, &note, []string{"status"}, nil, false, 1)
	require.NoError(t, err)
	require.Equal(t, 1, summary.NotesTouched)
	require.Equal(t, 1, summary.PropertyChanges["status"])

	data, err := os.ReadFile(notePath)
	require.NoError(t, err)
	require.NotContains(t, string(data), "status")
}

func TestRenamePropertiesMerge(t *testing.T) {
	t.Parallel()
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	dir := t.TempDir()
	notePath := filepath.Join(dir, "note.md")
	require.NoError(t, os.WriteFile(notePath, []byte("---\nold: a\nnew:\n  - b\n---\nbody"), 0644))

	vault := repoconfig.Vault{Env: env, Name: dir}
	note := obsidian.Note{}

	summary, err := RenamePropertiesWithWorkers(t.Context(), &vault, &note, []string{"old"}, "new", true, nil, false, 1)
	require.NoError(t, err)
	require.Equal(t, 1, summary.NotesTouched)
	require.Equal(t, 1, summary.PropertyChanges["old"])
	require.Equal(t, 1, summary.PropertyChanges["new"])

	data, err := os.ReadFile(notePath)
	require.NoError(t, err)
	content := string(data)
	require.Contains(t, content, "new:")
	require.Contains(t, content, "- a")
	require.Contains(t, content, "- b")
	require.NotContains(t, content, "old:")
}
