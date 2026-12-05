package bootstrap

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/vault/cache"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/atomicobject/rhizome/pkg/vault/watchhub"
	"github.com/stretchr/testify/require"
)

func TestLiveOwnershipWatcherAutoDiscoversRecordSchemaYAML(t *testing.T) {
	root := t.TempDir()
	writeWatcherConfig(t, root, "both")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "model"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "model", "domain.yaml"), []byte("items:\n  - id: it-1\n    name: Intake\n"), 0o644))

	definition, err := repoconfig.LoadDefinitionFromPath(root)
	require.NoError(t, err)
	require.NotContains(t, definition.Includes, "model/**/*.yaml")

	w, cacheService, store := newLiveOwnershipTestWatcher(t, root, definition)
	t.Cleanup(func() { require.NoError(t, store.Close()); require.NoError(t, cacheService.Close()) })

	// Before any RECORD schema exists, model/domain.yaml stays unowned.
	cacheService.MarkDirty("model/domain.yaml", cache.DirtyModified)
	runOwnershipBatch(t, w)
	requireLiveOwnershipCompleted(t, w)
	notes, err := store.NotePaths(t.Context())
	require.NoError(t, err)
	require.NotContains(t, notes, "model/domain.yaml")

	// Adding a module RECORD schema causes the watcher to refresh selection and index model/domain.yaml automatically.
	schemaPath := filepath.Join(root, ".rhizome", "modules", "demo", "ontology", "demo.graphql")
	require.NoError(t, os.MkdirAll(filepath.Dir(schemaPath), 0o755))
	require.NoError(t, os.WriteFile(schemaPath, []byte(`
type DemoItem @node(locator: EMBEDDED) @source(
  shape: RECORD
  paths: ["model/**/*.yaml"]
  select: "items[]"
  key: {field: "id"}
  title: ["name", "id"]
  space: "demo"
  logicalKind: "demo_item"
) {
  aoId: String @field(path: "id")
  name: String @field(path: "name")
}
`), 0o644))
	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{RelPath: ".rhizome/modules/demo/ontology/demo.graphql", Op: watchhub.OpCreate}})
	runOwnershipBatch(t, w)
	requireLiveOwnershipCompleted(t, w)

	notes, err = store.NotePaths(t.Context())
	require.NoError(t, err)
	require.Contains(t, notes, "model/domain.yaml")

	// Subsequent edits to model/domain.yaml are picked up by normal scoped watch events.
	require.NoError(t, os.WriteFile(filepath.Join(root, "model", "domain.yaml"), []byte("items:\n  - id: it-1\n    name: Intake v2\n"), 0o644))
	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{RelPath: "model/domain.yaml", Op: watchhub.OpWrite}})
	runOwnershipBatch(t, w)
	requireLiveOwnershipCompleted(t, w)

	// Removing the module ontology retires model/domain.yaml from note ownership automatically.
	require.NoError(t, os.RemoveAll(filepath.Join(root, ".rhizome", "modules", "demo")))
	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{RelPath: ".rhizome/modules/demo", Op: watchhub.OpRemove, IsDir: true}})
	runOwnershipBatch(t, w)
	requireLiveOwnershipCompleted(t, w)

	notes, err = store.NotePaths(t.Context())
	require.NoError(t, err)
	require.NotContains(t, notes, "model/domain.yaml")
}
