//go:build cgo

package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

func TestCodeExplain_TSReindexPreservesAliasImportResolution(t *testing.T) {
	ctx := t.Context()
	const component = "tsapp/src/components/SomeComponent.tsx"
	const app = "tsapp/src/app/App.tsx"
	files := map[string]string{
		".rhizome/config.yml": codeConfigYAML,
		"tsapp/package.json":  "{\"name\":\"@polyglot/tsapp\"}\n",
		component:             `export function SomeComponent(){ return <div /> }` + "\n",
		app: `
import { SomeComponent } from "@/src/components/SomeComponent";
export function App() { return <SomeComponent />; }
` + "\n",
	}
	vaultDir := testkit.Vault(t, files)
	componentPath := filepath.Join(vaultDir, component)
	appPath := filepath.Join(vaultDir, app)

	// Seed an initial index with a pre-populated tail index so alias imports resolve.
	dbPath := codeanchor.DefaultIndexPath(vaultDir)
	store, err := semdb.Open(dbPath)
	require.NoError(t, err)

	tail := codeanchor.NewPathTailIndex(5)
	tail.Add(componentPath)
	svc := codeanchor.NewServiceWithOptions(
		store,
		[]codeanchor.LanguageIndexer{
			codeanchor.NewTSIndexerWithRootAndTailIndex(vaultDir, tail),
		},
		codeanchor.WithBasePath(vaultDir),
		codeanchor.WithPathTailIndex(tail),
		codeanchor.WithoutWarmCache(),
	)

	require.NoError(t, svc.IndexCodeFile(ctx, codeanchor.LangTS, componentPath, []byte(files[component])))
	require.NoError(t, svc.IndexCodeFile(ctx, codeanchor.LangTS, appPath, []byte(files[app])))
	require.NoError(t, store.Close())

	require.NoError(t, os.WriteFile(appPath, []byte(files[app]+"\n// changed\n"), 0o644))
	_, err = runCodeAnchorsJSON(t, vaultDir, "explain", appPath)
	require.NoError(t, err)

	store2, err := semdb.Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store2.Close() })

	calls, err := store2.CallsFromFile(ctx, app)
	require.NoError(t, err)
	found := false
	for _, cs := range calls {
		if cs.CalleeSymbol.Name == "SomeComponent" {
			require.Equal(t, "@polyglot/tsapp/src/components/SomeComponent", cs.CalleeSymbol.Pkg)
			found = true
		}
	}
	require.True(t, found, "expected a SomeComponent call-site after explain reindex")
}
