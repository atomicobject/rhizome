package indexcore_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/stretchr/testify/require"
)

func TestAutomaticScopePublishesWithDisabledLanguage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "ignored.py"), []byte("def ignored():\n    pass\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "included.go"), []byte("package fixture\nfunc Included() {}\n"), 0600))
	enableCodeOnFixture(t, f, func(cfg *anchors.Config) {
		cfg.DisabledLanguages = []string{"python"}
	})
	t.Cleanup(func() { require.NoError(t, f.writer.Close()) })
	f.publish(t, f.request)
	indexed, err := f.store.IndexedFilePaths(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{"included.go"}, indexed)
}
