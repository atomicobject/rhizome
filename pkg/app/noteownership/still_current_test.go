package noteownership

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/stretchr/testify/require"
)

func TestStillCurrentSeesWhatASecondWalkWould(t *testing.T) {
	affected := []paths.RelPath{"sub/note.md", "sub/link.md", "gone.md", "link.md", "unknown.md"}
	for name, change := range map[string]func(root string) error{
		"edited": func(root string) error {
			return os.WriteFile(filepath.Join(root, "sub/note.md"), []byte("# Note, edited"), 0o600)
		},
		"deleted":  func(root string) error { return os.Remove(filepath.Join(root, "sub/note.md")) },
		"restored": func(root string) error { return os.WriteFile(filepath.Join(root, "gone.md"), nil, 0o600) },
		"case-only rename": func(root string) error {
			return os.Rename(filepath.Join(root, "sub/note.md"), filepath.Join(root, "sub/NOTE.md"))
		},
		"case-only folder rename": func(root string) error {
			return os.Rename(filepath.Join(root, "sub"), filepath.Join(root, "SUB"))
		},
		"folder replaced by a link to it": func(root string) error {
			if err := os.Rename(filepath.Join(root, "sub"), filepath.Join(root, ".saved")); err != nil {
				return err
			}
			return os.Symlink(".saved", filepath.Join(root, "sub"))
		},
		"ignored": func(root string) error {
			return os.WriteFile(filepath.Join(root, ".rhizome/ignore"), []byte("sub/note.md\n"), 0o600)
		},
		"retargeted link": func(root string) error {
			if err := os.Remove(filepath.Join(root, "link.md")); err != nil {
				return err
			}
			return os.Symlink("new.txt", filepath.Join(root, "link.md"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(root, "sub"), 0o755))
			require.NoError(t, os.Mkdir(filepath.Join(root, ".rhizome"), 0o755))
			for _, file := range []string{"sub/note.md", "old.txt", "new.txt"} {
				require.NoError(t, os.WriteFile(filepath.Join(root, file), []byte("# Note"), 0o600))
			}
			if err := os.Symlink("old.txt", filepath.Join(root, "link.md")); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			require.NoError(t, os.Symlink("../old.txt", filepath.Join(root, "sub/link.md")))
			input := scopedDiscoveryInput(t, root, new([]string))
			input.PersistedNotePaths = []paths.NotePath{"gone.md"}
			snapshot, err := Discover(t.Context(), input)
			require.NoError(t, err)
			require.True(t, snapshot.StillCurrent(t.Context(), input, affected))

			require.NoError(t, change(root))
			require.False(t, snapshot.StillCurrent(t.Context(), input, affected))
			require.True(t, snapshot.StillCurrent(t.Context(), input, []paths.RelPath{"unknown.md"}))
		})
	}
}
