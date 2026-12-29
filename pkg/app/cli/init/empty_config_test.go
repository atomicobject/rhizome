package init

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func TestWriteConfigPatchedKeepsCommentsOfConfigWithoutSettings(t *testing.T) {
	for _, data := range []string{"# keep\n", "---\n# keep\n"} {
		root := t.TempDir()
		path := filepath.Join(root, ".rhizome", "config.yml")
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(data), 0o644))
		cfg := repoconfig.LocalConfig{Notes: repoconfig.LocalVaultConfig{Links: "markdown"}}
		require.NoError(t, writeConfigPatched(root, cfg, changeSet{sectionNotes: true}))
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, "# keep\n\nnotes:\n  links: markdown\n", string(got), data)
	}
}
