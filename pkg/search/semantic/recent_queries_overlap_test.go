package semantic

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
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

func TestRecentQueriesWaitersLeaveIndependently(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		provider := &controlledQueryProvider{embed: func(ctx context.Context, _ string, _ int32) (embeddings.Embedding, error) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
				return embeddings.Embedding{1, 2, 3, 4}, nil
			}
		}}
		embedder := QueryEmbedder{NoteProvider: NewRecentQueries(provider)}
		collector := indexingperf.NewSemanticQueryCollector()
		ctx := indexingperf.WithCollector(t.Context(), collector)
		leaderCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		leader := startQueryEmbedding(&embedder, leaderCtx, "budget")
		synctest.Wait()
		shortCtx, stop := context.WithTimeout(ctx, time.Second)
		defer stop()
		short := startQueryEmbedding(&embedder, shortCtx, "budget")
		live := startQueryEmbedding(&embedder, ctx, "budget")
		synctest.Wait()

		require.ErrorIs(t, receiveQueryEmbedding(t, short).err, context.DeadlineExceeded)
		cancel()
		require.ErrorIs(t, receiveQueryEmbedding(t, leader).err, context.Canceled)
		close(release)
		result := <-live
		require.NoError(t, result.err)
		require.Equal(t, embeddings.Embedding{1, 2, 3, 4}, result.vectors.Note)
		require.EqualValues(t, 1, provider.calls.Load())
		var sends int64
		for _, op := range collector.SemanticQueryDiagnostics().Operations {
			if op.Label == indexingperf.SemanticQueryOpProviderCalls {
				sends = op.Count
			}
		}
		require.EqualValues(t, 1, sends)
	})
}

func TestRecentQueriesAbandonedCallCannotReplaceNewAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := make(chan context.Context, 1)
		late, release := make(chan struct{}), make(chan struct{})
		provider := &controlledQueryProvider{embed: func(ctx context.Context, _ string, call int32) (embeddings.Embedding, error) {
			if call == 1 {
				started <- ctx
				<-late
			} else {
				<-release
			}
			return embeddings.Embedding{float32(call), 2, 3, 4}, nil
		}}
		queries := NewRecentQueries(provider)
		embedder := QueryEmbedder{CodeProvider: queries, NoteProvider: queries}
		ctx, cancel := context.WithCancel(t.Context())
		first := startQueryEmbedding(&embedder, ctx, "budget")
		shared := <-started
		cancel()
		require.ErrorIs(t, receiveQueryEmbedding(t, first).err, context.Canceled)
		require.ErrorIs(t, shared.Err(), context.Canceled)

		second := startQueryEmbedding(&embedder, t.Context(), "budget")
		synctest.Wait()
		require.EqualValues(t, 2, provider.calls.Load())
		close(late)
		synctest.Wait()
		third := startQueryEmbedding(&embedder, t.Context(), "budget")
		synctest.Wait()
		close(release)
		for _, reply := range []queryEmbeddingReply{<-second, <-third} {
			require.NoError(t, reply.err)
			require.Equal(t, embeddings.Embedding{2, 2, 3, 4}, reply.vectors.Code)
		}
		require.EqualValues(t, 2, provider.calls.Load())
	})
}

func TestRecentQueriesSharesFailureOnlyWithOverlappingSearches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		failure := errors.New("offline")
		release := make(chan struct{})
		provider := &controlledQueryProvider{embed: func(_ context.Context, _ string, call int32) (embeddings.Embedding, error) {
			if call == 1 {
				<-release
				return nil, failure
			}
			return embeddings.Embedding{float32(call), 2, 3, 4}, nil
		}}
		embedder := QueryEmbedder{NoteProvider: NewRecentQueries(provider)}
		first := startQueryEmbedding(&embedder, t.Context(), "budget")
		synctest.Wait()
		second := startQueryEmbedding(&embedder, t.Context(), "budget")
		synctest.Wait()
		close(release)
		require.ErrorIs(t, (<-first).err, failure)
		require.ErrorIs(t, (<-second).err, failure)
		result, err := embedder.Embed(t.Context(), "budget")
		require.NoError(t, err)
		require.Equal(t, embeddings.Embedding{2, 2, 3, 4}, result.Note)
	})
}

func TestRecentQueriesOnlySharesExactTextOnSameWrapper(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		provider := &controlledQueryProvider{embed: func(_ context.Context, _ string, call int32) (embeddings.Embedding, error) {
			if call == 1 {
				<-release
			}
			return embeddings.Embedding{float32(call), 2, 3, 4}, nil
		}}
		embedder := QueryEmbedder{NoteProvider: NewRecentQueries(provider)}
		first := startQueryEmbedding(&embedder, t.Context(), "budget")
		synctest.Wait()
		other := QueryEmbedder{NoteProvider: NewRecentQueries(provider)}
		for _, reply := range []<-chan queryEmbeddingReply{
			startQueryEmbedding(&embedder, t.Context(), " budget "),
			startQueryEmbedding(&other, t.Context(), "budget"),
		} {
			require.NoError(t, receiveQueryEmbedding(t, reply).err)
		}
		require.EqualValues(t, 3, provider.calls.Load())
		close(release)
		require.NoError(t, (<-first).err)
	})
}
