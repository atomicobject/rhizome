package semantic

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/stretchr/testify/require"
)

func TestRecentQueriesSharesOverlappingSearches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		provider := &controlledQueryProvider{embed: func(_ context.Context, text string, _ int32) (embeddings.Embedding, error) {
			<-release
			return embeddings.Embedding{float32(len(text)), 2, 3, 4}, nil
		}}
		queries := NewRecentQueries(provider)
		embedder := QueryEmbedder{CodeProvider: queries, NoteProvider: queries}
		firstCtx, _ := WithQueryEmbeddingMemo(t.Context(), nil)
		secondCtx, _ := WithQueryEmbeddingMemo(t.Context(), nil)
		first := startQueryEmbedding(&embedder, firstCtx, "budget")
		synctest.Wait()
		second := startQueryEmbedding(&embedder, secondCtx, "budget")
		synctest.Wait()
		close(release)

		a, b := <-first, <-second
		require.NoError(t, a.err)
		require.NoError(t, b.err)
		require.Equal(t, embeddings.Embedding{6, 2, 3, 4}, a.vectors.Code)
		require.Equal(t, a.vectors, b.vectors)
		a.vectors.Code[0] = 0
		require.Equal(t, float32(6), b.vectors.Code[0])
		t.Logf("provider inputs for two overlapping searches: %d", provider.calls.Load())
		require.EqualValues(t, 1, provider.calls.Load())
	})
}
