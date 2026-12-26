package indexing

import (
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/stretchr/testify/require"
)

func TestUnifiedSemanticResourcesCloseCachedProviders(t *testing.T) {
	for _, failure := range []string{"", "code store", "note store", "note provider"} {
		t.Run(failure, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("RHIZOME_EMBEDDING_CACHE", filepath.Join(root, "cache.sqlite"))
			codeCfg := embeddings.Config{Enabled: true, Provider: "openai", Model: "synthetic", Dimensions: 4, Endpoint: "http://127.0.0.1:1", IndexPath: filepath.Join(root, "code.sqlite")}
			noteCfg := codeCfg
			noteCfg.IndexPath = filepath.Join(root, "note.sqlite")
			if failure == "code store" {
				codeCfg.IndexPath = t.TempDir()
			}
			if failure == "note store" {
				noteCfg.IndexPath = t.TempDir()
			}
			if failure == "note provider" {
				noteCfg.Provider = "unsupported"
			}
			// Each open gets its own bubble. A leaked database leaves its
			// opener blocked, so synctest fails before the next open.
			for range 3 {
				synctest.Test(t, func(t *testing.T) {
					resources, err := prepareUnifiedSemanticResources(t.Context(), unifiedSemanticSetupOptions{VaultPath: root, APIKey: "synthetic-only"}, noopProgress{}, &sync.Mutex{}, nil, codeanchor.Config{}, noteCfg, codeCfg)
					if failure != "" {
						require.Error(t, err)
						require.Nil(t, resources)
						return
					}
					require.NoError(t, err)
					// Equal configurations share a node, while each factory-created
					// provider still owns its separate cache connection.
					require.Same(t, resources.noteNode, resources.codeNode)
					resources.close()
					resources.close()
				})
			}
		})
	}
}
