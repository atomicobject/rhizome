package ignore

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSelectionIgnoreDigest(t *testing.T) {
	write := func(root, rel, body string) {
		t.Helper()
		abs := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(body), 0o600))
	}

	root := t.TempDir()
	write(root, ".gitignore", "ignored_dir/\n")
	write(root, "src/.gitignore", "*.tmp\n")
	write(root, "ignored_dir/.gitignore", "*.bak\n")

	d1 := SelectionIgnoreDigest(root, nil)
	d2 := SelectionIgnoreDigest(root, nil)
	require.NotEmpty(t, d1)
	require.Equal(t, d1, d2, "digest must be deterministic")

	// Changing a .gitignore inside an ignored directory must not change the digest.
	write(root, "ignored_dir/.gitignore", "*.changed\n")
	require.Equal(t, d1, SelectionIgnoreDigest(root, nil))

	// Changing a nested .gitignore in an active directory must change the digest.
	write(root, "src/.gitignore", "*.tmp\n*.log\n")
	d3 := SelectionIgnoreDigest(root, nil)
	require.NotEqual(t, d1, d3)

	// Adding .rhizome/ignore must change the digest.
	write(root, ".rhizome/ignore", "secret/\n")
	d4 := SelectionIgnoreDigest(root, nil)
	require.NotEqual(t, d3, d4)

	// Re-including an ignored subtree via include boundary folds its nested .gitignore in.
	write(root, ".rhizome/ignore", "!/ignored_dir/\n")
	d5 := SelectionIgnoreDigest(root, nil)
	require.NotEqual(t, d4, d5)
	write(root, "ignored_dir/.gitignore", "*.another\n")
	d6 := SelectionIgnoreDigest(root, nil)
	require.NotEqual(t, d5, d6)
}
