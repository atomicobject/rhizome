package obsidian

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

type listedDirs struct {
	fs.FS
	names []string
}

func (l *listedDirs) ReadDir(name string) ([]fs.DirEntry, error) {
	l.names = append(l.names, name)
	return fs.ReadDir(l.FS, name)
}

func TestDiscoveryDoesNotFollowADirectoryReplacedByASymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks needs a privilege on Windows")
	}
	root, outside := t.TempDir(), t.TempDir()
	for _, base := range []string{root, outside} {
		require.NoError(t, os.MkdirAll(filepath.Join(base, "docs", "deep"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(base, "docs", "deep", "a.md"), nil, 0o644))
	}
	cfg := VaultDefinition{Root: root, Includes: []string{"**/*.md"}}
	walk, err := discover(cfg, nil)
	require.NoError(t, err)
	require.True(t, walk.current(cfg))

	require.NoError(t, os.RemoveAll(filepath.Join(root, "docs")))
	require.NoError(t, os.Symlink(filepath.Join(outside, "docs"), filepath.Join(root, "docs")))
	listed := &listedDirs{FS: walk.FS}
	walk.FS = listed
	require.False(t, walk.current(cfg))
	require.Equal(t, []string{"."}, listed.names)
}

// Each step changes one thing the walk reads, in place where the file system
// allows it, so a reuse that misses an input returns the previous answer.
func TestDiscoveryReusesOnlyAnUnchangedWalk(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		abs := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(body), 0o644))
	}
	write("docs/a.md", "a")
	write("docs/drafts/b.md", "b")
	write("private/c.md", "c")
	write("build/d.md", "d")
	write(".gitignore", "build/\n")
	require.NoError(t, os.WriteFile(filepath.Join(outside, "o.md"), nil, 0o644))
	cfg := VaultDefinition{Root: root, Includes: []string{"**/*.md"}}

	var discovery Discovery
	check := func(name string) []string {
		t.Helper()
		got, err := discovery.Files(cfg)
		require.NoError(t, err, name)
		want, err := DiscoverFiles(cfg)
		require.NoError(t, err, name)
		require.Equal(t, want, got, name)
		again, err := discovery.Files(cfg)
		require.NoError(t, err, name)
		require.Same(t, &got[0], &again[0], "%s: an unchanged vault repeats no walk", name)
		return got
	}
	require.Equal(t, []string{"docs/a.md", "docs/drafts/b.md", "private/c.md"}, check("initial"))

	steps := []struct {
		name   string
		change func()
	}{
		{"new note", func() { write("docs/new.md", "n") }},
		{"removed note", func() { require.NoError(t, os.Remove(filepath.Join(root, "docs/new.md"))) }},
		{"new directory", func() { write("later/deep/e.md", "e") }},
		{"edited ignore file", func() { write(".gitignore", "later\n") }},
		{"new nested ignore file", func() { write("docs/.gitignore", "drafts/\n") }},
		{"emptied nested ignore file", func() { write("docs/.gitignore", "") }},
		{"first Rhizome ignore file", func() { write(".rhizome/ignore", "private/\n") }},
		{"excludes", func() { cfg.Excludes = []string{"build/"} }},
		{"directory in place of a note", func() {
			require.NoError(t, os.Remove(filepath.Join(root, "docs/a.md")))
			write("docs/a.md/inner.md", "i")
		}},
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(root, "docs", "link.md")
		relink := func(target string) func() {
			return func() {
				_ = os.Remove(link)
				require.NoError(t, os.Symlink(target, link))
			}
		}
		steps = append(steps, []struct {
			name   string
			change func()
		}{
			{"link inside the vault", relink(filepath.Join(root, "docs", "drafts", "b.md"))},
			{"link retargeted outside", relink(filepath.Join(outside, "o.md"))},
		}...)
	}
	before := check("before")
	for _, step := range steps {
		step.change()
		after := check(step.name)
		if step.name != "excludes" || len(before) != len(after) {
			require.NotEqual(t, before, after, step.name)
		}
		before = after
	}
}
