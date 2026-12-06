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

func TestDiscoverFilesSinglePassAndSkipsSymlinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(outside, "secret.rs"), []byte("// [[Secret]]\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "src/app.go"), []byte("package app\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "src/lib.rs"), []byte("// [[Note]]\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "src/upper.RS"), []byte("// [[Note]]\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "src/types.d.ts"), []byte("// [[Note]]\n"), 0o600))
	require.NoError(t, os.Symlink(filepath.Join(outside, "secret.rs"), filepath.Join(root, "src/escape.rs")))
	require.NoError(t, os.Symlink(outside, filepath.Join(root, "linked_dir")))

	cfg := &Config{
		Enabled:  true,
		Includes: append(append([]string(nil), DefaultIncludes...), "**/*.d.ts"),
		Excludes: DefaultExcludes,
	}

	obs := &observedDiscoveryFS{FS: os.DirFS(root)}
	got, err := DiscoverFilesIn(obs, cfg, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"src/app.go", "src/lib.rs", "src/types.d.ts"}, got)
	require.False(t, MatchesConfig("src/upper.RS", cfg, nil), "extension fast path must match doublestar case-sensitivity")

	rootReads := 0
	for _, dir := range obs.dirs {
		if dir == "." {
			rootReads++
		}
	}
	require.Equal(t, 1, rootReads, "DiscoverFilesIn must traverse the tree in a single WalkDir pass")
	require.NotContains(t, obs.dirs, "linked_dir", "symlink directories must not be descended")

	require.True(t, MatchesExcludes("src/gen/file.go", []string{"**/gen/**"}))
	require.False(t, MatchesExcludes("src/app.go", []string{"**/gen/**"}))
}
