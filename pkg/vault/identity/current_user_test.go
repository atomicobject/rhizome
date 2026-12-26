package identity

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCurrentUserReadWriteUsesIgnoredAgentState(t *testing.T) {
	root := t.TempDir()
	cfg, err := WriteCurrentUser(root, "people/colthorp.md")
	require.NoError(t, err)
	require.Equal(t, "people/colthorp.md", cfg.Ref)

	path := CurrentUserPath(root)
	require.Equal(t, filepath.Join(root, ".rhizome", "agent", "user.yml"), path)
	body, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(body), "ref: people/colthorp.md")

	loaded, ok, err := ReadCurrentUser(root)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, CurrentUser{Version: 1, Ref: "people/colthorp.md", Source: path}, loaded)
}

func TestCurrentUserReadMissingIsNotAnError(t *testing.T) {
	cfg, ok, err := ReadCurrentUser(t.TempDir())
	require.NoError(t, err)
	require.False(t, ok)
	require.Empty(t, cfg.Ref)
}

func TestLinkedWorktreeUsesMainCheckoutCurrentUser(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	main, worktree := filepath.Join(base, "main"), filepath.Join(base, "worktree")
	for _, args := range [][]string{
		{"init", "-q", main},
		{"-C", main, "-c", "user.name=Rhizome Tests", "-c", "user.email=tests@rhizome.invalid", "commit", "-q", "--allow-empty", "-m", "start"},
		{"-C", main, "worktree", "add", "-q", worktree},
	} {
		output, err := exec.Command("git", args...).CombinedOutput()
		require.NoError(t, err, "%s", output)
	}
	read := func() (string, string) {
		cfg, ok, err := ReadCurrentUser(worktree)
		require.NoError(t, err)
		require.Equal(t, cfg.Ref != "", ok)
		return cfg.Ref, cfg.Source
	}
	ref, _ := read()
	require.Empty(t, ref)

	_, err = WriteCurrentUser(main, "people/ann.md")
	require.NoError(t, err)
	ref, source := read()
	require.Equal(t, "people/ann.md", ref)
	require.Equal(t, CurrentUserPath(main), source)

	_, err = WriteCurrentUser(worktree, "people/bob.md")
	require.NoError(t, err)
	ref, source = read()
	require.Equal(t, "people/bob.md", ref)
	require.Equal(t, CurrentUserPath(worktree), source)
	kept, _, err := ReadCurrentUser(main)
	require.NoError(t, err)
	require.Equal(t, "people/ann.md", kept.Ref)
}

func TestResolutionForConfigRequiresPerson(t *testing.T) {
	cfg := CurrentUser{Ref: "people/colthorp.md"}
	require.Empty(t, ResolutionForConfig(cfg, true, "people/colthorp.md", "people/colthorp.md", "Colthorp", "Person").ErrorCode)
	require.Equal(t, "unresolved_current_user", ResolutionForConfig(cfg, false, "", "", "", "").ErrorCode)
	require.Equal(t, "current_user_not_person", ResolutionForConfig(cfg, true, "projects/foo.md", "projects/foo.md", "Foo", "Project").ErrorCode)
}
