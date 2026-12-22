package semantic

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/stretchr/testify/require"
)

// lengthProvider answers with the text's length and records what it was sent.
type lengthProvider struct {
	sent []string
	err  error
}

func (p *lengthProvider) EmbedTexts(_ context.Context, texts []string) ([]embeddings.Embedding, error) {
	p.sent = append(p.sent, texts...)
	if p.err != nil {
		return nil, p.err
	}
	return []embeddings.Embedding{{float32(len(texts[0]))}}, nil
}
func (*lengthProvider) Dimensions() int { return 1 }

func TestRecentQueriesSendsEachTextOnce(t *testing.T) {
	t.Parallel()

	provider := &lengthProvider{}
	queries := NewRecentQueries(provider)
	embedder := QueryEmbedder{CodeProvider: queries, NoteProvider: queries}
	collector := indexingperf.NewSemanticQueryCollector()
	for range 3 {
		// Each search has its own request memo, as each web request does.
		ctx, _ := WithQueryEmbeddingMemo(indexingperf.WithCollector(t.Context(), collector), nil)
		got, err := embedder.Embed(ctx, "budget")
		require.NoError(t, err)
		require.Equal(t, embeddings.Embedding{6}, got.Note)
		require.Equal(t, embeddings.Embedding{6}, got.Code)
		got.Note[0], got.Code[0] = 0, 0 // a caller's changes must not reach the next search
	}
	require.Equal(t, []string{"budget"}, provider.sent)
	var calls int64
	for _, operation := range collector.SemanticQueryDiagnostics().Operations {
		if operation.Label == indexingperf.SemanticQueryOpProviderCalls {
			calls = int64(operation.Count)
		}
	}
	require.EqualValues(t, 1, calls, "a remembered vector is not a provider call")

	_, err := embedOnce(t.Context(), queries, "Budget")
	require.NoError(t, err)
	require.Equal(t, []string{"budget", "Budget"}, provider.sent, "only the exact text matches")

	ended, cancel := context.WithCancel(t.Context())
	cancel()
	provider.err = errors.New("canceled, in the provider's words")
	_, err = embedOnce(ended, queries, "budget")
	require.Equal(t, provider.err, err, "a remembered text does not answer a canceled request")
}

func TestRecentQueriesKeepsOnlyUsableVectors(t *testing.T) {
	t.Parallel()

	for name, bad := range map[string]embeddings.Embedding{
		"empty": {}, "zero": {0, 0, 0, 0}, "wrong size": {1}, "infinite": {float32(math.Inf(1)), 0, 0, 0}, "not a number": {float32(math.NaN()), 0, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			queries := NewRecentQueries(&controlledQueryProvider{embed: func(_ context.Context, _ string, call int32) (embeddings.Embedding, error) {
				if call == 1 {
					return bad, nil
				}
				return embeddings.Embedding{1, 0, 0, 0}, nil
			}})
			_, err := embedOnce(t.Context(), queries, "budget")
			require.NoError(t, err)
			got, err := embedOnce(t.Context(), queries, "budget")
			require.NoError(t, err)
			require.Equal(t, embeddings.Embedding{1, 0, 0, 0}, got)
		})
	}
}

func TestRecentQueriesForgetsErrorsAndTheOldestText(t *testing.T) {
	t.Parallel()

	provider := &lengthProvider{err: errors.New("offline")}
	queries := NewRecentQueries(provider)
	_, err := embedOnce(t.Context(), queries, "text 0")
	require.ErrorContains(t, err, "offline")
	provider.err = nil
	for i := range recentQueryLimit + 1 {
		_, err := embedOnce(t.Context(), queries, fmt.Sprintf("text %d", i))
		require.NoError(t, err)
	}
	require.Len(t, provider.sent, recentQueryLimit+2)
	require.Len(t, queries.vectors, recentQueryLimit)
	require.Len(t, queries.oldest, recentQueryLimit)

	_, err = embedOnce(t.Context(), queries, "text 1")
	require.NoError(t, err)
	require.Len(t, provider.sent, recentQueryLimit+2)
	_, err = embedOnce(t.Context(), queries, "text 0")
	require.NoError(t, err)
	require.Len(t, provider.sent, recentQueryLimit+3)
}
