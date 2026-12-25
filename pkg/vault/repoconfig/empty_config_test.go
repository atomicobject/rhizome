package repoconfig_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

// Each input holds no settings. want is what an edit writes ahead of the
// setting it adds.
var emptyConfigs = []struct{ name, data, want string }{
	{"empty", "", ""},
	{"blank", " \n\n", ""},
	{"comments", "# one\n\n# two\n#   three\n", "# one\n\n# two\n#   three\n\n"},
	{"CRLF comments", "# one\r\n# two\r\n", "# one\n# two\n\n"},
	{"marker", "---\n", ""},
	{"comments around marker", "# one\n---\n# two\n", "# one\n\n# two\n\n"},
	{"null", "# one\nnull # two\n", "# one\n# two\n\n"},
}

func TestEmptyLocalConfigMeansDefaultsAndKeepsCommentsOnEdit(t *testing.T) {
	for _, tc := range emptyConfigs {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, ".rhizome", "config.yml")
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
			require.NoError(t, os.WriteFile(path, []byte(tc.data), 0o644))

			found, cfg, err := repoconfig.FindLocalConfigForDelegation(dir)
			require.NoError(t, err)
			require.Equal(t, paths.ResolveSymlinks(dir).String(), found)
			require.Equal(t, &repoconfig.LocalConfig{}, cfg)
			_, _, err = repoconfig.FindLocalConfig(dir)
			require.NoError(t, err)

			require.NoError(t, repoconfig.UpdateLocalConfig(t.Context(), dir, func(cfg *repoconfig.LocalConfig) error {
				cfg.IndexPath = "x.db"
				return nil
			}))
			got, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, tc.want+"indexPath: x.db\n", string(got))

			require.NoError(t, os.WriteFile(path, []byte(tc.data), 0o644))
			require.NoError(t, repoconfig.SaveLocalTasksDefaultLand(t.Context(), dir, "pr"))
			got, err = os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, tc.want+"tasks:\n  defaultLand: pr\n", string(got))
		})
	}
}

func TestEmptyUserConfigMeansDefaultsAndKeepsCommentsOnEdit(t *testing.T) {
	for _, tc := range emptyConfigs {
		t.Run(tc.name, func(t *testing.T) {
			env := testkit.Env(t)
			env.CLIConfigFile = filepath.Join(t.TempDir(), "config.yml")
			require.NoError(t, os.WriteFile(env.CLIConfigFile, []byte(tc.data), 0o600))
			require.NoError(t, repoconfig.UpdateCliConfig(env, func(cfg *repoconfig.CliConfig) error {
				require.Equal(t, &repoconfig.CliConfig{}, cfg)
				cfg.DefaultVaultName = "new"
				return nil
			}))
			got, err := os.ReadFile(env.CLIConfigFile)
			require.NoError(t, err)
			require.Equal(t, tc.want+"default_vault_name: new\n", string(got))

			require.NoError(t, os.WriteFile(env.CLIConfigFile, []byte(tc.data), 0o600))
			value := "v"
			require.NoError(t, repoconfig.PatchCliConfigValues(env, "env", map[string]*string{"K": &value}))
			got, err = os.ReadFile(env.CLIConfigFile)
			require.NoError(t, err)
			require.Equal(t, tc.want+"env:\n    K: v\n", string(got))
		})
	}
}

func TestSaveNeverReplacesSettingsItMistookForAnEmptyConfig(t *testing.T) {
	for _, data := range []string{
		"---\n# keep\n---\nindexPath: custom.db\n",
		"!!null {indexPath: custom.db, future: keep}\n",
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, ".rhizome", "config.yml")
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(data), 0o644))
		_ = repoconfig.SaveLocalConfig(dir, repoconfig.LocalConfig{IndexPath: "custom.db"})
		_ = repoconfig.SaveLocalTasksDefaultLand(t.Context(), dir, "pr")
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Contains(t, string(got), "indexPath: custom.db")
		require.Contains(t, string(got), "keep")
	}
}

func TestEditOfUTF16CommentsOnlyConfigStaysReadable(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".rhizome", "config.yml")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("\xff\xfe#\x00 \x00k\x00\n\x00"), 0o644))
	require.NoError(t, repoconfig.SaveLocalTasksDefaultLand(t.Context(), dir, "pr"))
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "tasks:\n  defaultLand: pr\n", string(got))
}
