//go:build integration

package fixture

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/embeddings/sqlite"
	"github.com/atomicobject/rhizome/pkg/embedindex"
	"github.com/atomicobject/rhizome/pkg/search"
	"github.com/atomicobject/rhizome/pkg/search/retrieval"
	"github.com/atomicobject/rhizome/pkg/search/semantic"
	"github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

type CodeEmbeddings struct {
	Intel  *store.Store
	Syncer *embedindex.Syncer
}

func NewCodeEmbeddings(t *testing.T) CodeEmbeddings {
	t.Helper()
	ctx := t.Context()
	ws := NewWorkspace(t)
	ws.IndexCodeAnchors(t, ctx)
	config, err := repoconfig.Load(ws.VaultRoot)
	require.NoError(t, err)
	cfg := config.CodeEmbeddings
	require.True(t, cfg.Enabled, "fixture should enable codeEmbeddings")
	require.Equal(t, "test", cfg.Provider, "fixture should use deterministic embeddings provider")

	providerCfg := cfg.ProviderCfg("")
	provider, err := embeddings.NewProvider(providerCfg)
	require.NoError(t, err)

	intel, err := store.Open(ws.DBPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = intel.Close() })

	index, err := sqlite.OpenCode(ctx, sqlite.File(cfg.IndexPath), sqlite.Options{
		Access:     sqlite.WriteIndex,
		Dimensions: provider.Dimensions(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = index.Close() })

	budget := embedindex.DefaultChunkBudget()
	syncer := &embedindex.Syncer{
		Index:           index,
		Provider:        provider,
		ProviderInfo:    providerCfg,
		Intel:           intel,
		ChunkWriter:     intel,
		EmbeddingWriter: intel,
		Root:            ws.VaultRoot,
		Budget:          budget,
		Policy:          embedindex.DefaultSynthesisPolicy(embedindex.PolicyOptions{Budget: budget}),
	}
	require.NoError(t, syncer.Sync(ctx))
	return CodeEmbeddings{Intel: intel, Syncer: syncer}
}

func (e CodeEmbeddings) RequireSymbol(t *testing.T, path, symbol string) {
	t.Helper()
	t.Run("lexical_search_finds_symbol", func(t *testing.T) {
		retriever := &retrieval.IntelLexicalRetriever{Store: e.Intel}
		matches, err := retriever.Retrieve(t.Context(), search.QuerySpec{Text: symbol, Limits: search.Limits{Total: 25}})
		require.NoError(t, err)
		require.True(t, slices.ContainsFunc(matches, func(m search.Candidate) bool {
			return strings.HasSuffix(filepath.ToSlash(m.Path), path) &&
				(strings.Contains(m.Symbol, symbol) || strings.Contains(m.FQN, symbol))
		}), "expected %s in lexical results for %s", symbol, path)
	})

	t.Run("semantic_search_finds_symbol", func(t *testing.T) {
		searcher := semantic.Searcher{CodeProvider: e.Syncer.Provider, IntelStore: e.Intel}
		results, err := searcher.Search(t.Context(), semantic.SearchRequest{
			QueryText: symbol,
			Filters:   semantic.SearchFilters{Types: []string{"code"}},
			K:         100,
		})
		require.NoError(t, err)
		require.True(t, slices.ContainsFunc(results, func(r semantic.Result) bool {
			return r.Type == "code" && strings.HasSuffix(filepath.ToSlash(r.Path), path) && r.Symbol == symbol
		}), "expected %s in semantic results for %s", symbol, path)
	})
}
