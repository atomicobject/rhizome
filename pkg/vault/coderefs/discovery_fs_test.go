package coderefs

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/vault/ignore"
	"github.com/stretchr/testify/require"
)

type observedDiscoveryFS struct {
	fs.FS
	dirs []string
}

func (f *observedDiscoveryFS) ReadDir(name string) ([]fs.DirEntry, error) {
	f.dirs = append(f.dirs, name)
	return fs.ReadDir(f.FS, name)
}

func TestDiscoverFilesPrunesIgnoredAndExcludedDirectories(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		abs := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(body), 0o600))
	}

	write(".gitignore", ".gocache/\nignored/\n")
	write(".rhizome/ignore", "!/ignored/keep/\n")
	write("src/keep.go", "package keep")
	write("scripts/run.sh", "#!/bin/sh\n")
	write(".gocache/deep/skip.go", "package skip")
	write("vendor/pkg/skip.go", "package skip")
	write("ignored/other/drop.go", "package drop")
	write("ignored/keep/ok.rs", "// [[Note]]")
	write(".git/hook.sh", "#!/bin/sh")

	matcher := ignore.LoadUnifiedMatcher(root, nil)
	cfg := &Config{
		Enabled:  true,
		Includes: []string{"**/*.go", "**/*.sh", "**/*.rs", ".gocache/deep/*.go"},
		Excludes: []string{"**/vendor/**"},
	}

	obs := &observedDiscoveryFS{FS: os.DirFS(root)}
	got, err := DiscoverFilesIn(obs, cfg, matcher)
	require.NoError(t, err)
	require.Equal(t, []string{"ignored/keep/ok.rs", "scripts/run.sh", "src/keep.go"}, got)
	require.NotContains(t, obs.dirs, ".gocache")
	require.NotContains(t, obs.dirs, ".gocache/deep")
	require.NotContains(t, obs.dirs, "vendor")
	require.NotContains(t, obs.dirs, ".git")

	// NewDiscoveryFS also prunes ignored dirs directly.
	pruned := NewDiscoveryFS(root, matcher)
	entries, err := fs.ReadDir(pruned, ".gocache")
	require.NoError(t, err)
	require.Empty(t, entries)

	// MatchesConfig agrees with DiscoverFiles.
	require.True(t, MatchesConfig("scripts/run.sh", cfg, matcher))
	require.True(t, MatchesConfig("ignored/keep/ok.rs", cfg, matcher))
	require.False(t, MatchesConfig("ignored/other/drop.go", cfg, matcher))
	require.False(t, MatchesConfig("vendor/pkg/skip.go", cfg, matcher))
	require.False(t, MatchesConfig(".git/hook.sh", cfg, matcher))
	require.False(t, MatchesConfig("notes/readme.md", cfg, matcher))
}
