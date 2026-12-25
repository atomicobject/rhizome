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
		require.NoError(t, writeConfigPatched(root, repoconfig.LocalConfig{IndexPath: "x.db"}, changeSet{sectionIndexPath: true}))
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, "# keep\n\nindexPath: x.db\n", string(got), data)
	}
}
