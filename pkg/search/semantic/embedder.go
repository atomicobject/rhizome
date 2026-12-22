package semantic

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/search"
)

// QueryEmbedder computes query embeddings across code and note providers.
// It optimizes for the common case where both providers are the same (compute once),
// and runs providers in parallel when they differ.
type QueryEmbedder struct {
	CodeProvider embeddings.Provider
	NoteProvider embeddings.Provider
}

// QueryEmbeddings holds computed embeddings for a query.
type QueryEmbeddings struct {
	Code embeddings.Embedding // nil if no code provider
	Note embeddings.Embedding // nil if no note provider
}

// Embed computes query embeddings, calling providers in parallel when they differ.
// If both providers are the same instance, the embedding is computed once and shared.
func (e *QueryEmbedder) Embed(ctx context.Context, text string) (QueryEmbeddings, error) {
	if err := ctx.Err(); err != nil {
		return QueryEmbeddings{}, err
	}
	return queryEmbeddingMemoFromContext(ctx).embed(ctx, text, func() (QueryEmbeddings, error) {
		return e.compute(ctx, text)
	})
}

func (e *QueryEmbedder) compute(ctx context.Context, text string) (QueryEmbeddings, error) {
	hasCode := e.CodeProvider != nil
	hasNote := e.NoteProvider != nil

	if !hasCode && !hasNote {
		return QueryEmbeddings{}, nil
	}

	// Optimization: if both providers are the same, compute once.
	if hasCode && hasNote && e.CodeProvider == e.NoteProvider {
		started := time.Now()
		vec, err := embedOnce(ctx, e.CodeProvider, text)
		search.RecordTiming(ctx, search.TimingEvent{
			Name:     "semantic.embed.shared",
			Kind:     "retriever",
			Started:  started,
			Duration: time.Since(started),
			Status:   search.TimingStatus(err),
			Err:      search.TimingError(err),
		})
		if err != nil {
			return QueryEmbeddings{}, err
		}
		result := QueryEmbeddings{Code: vec, Note: vec}
		return result, nil
	}

	// Only one provider, or providers differ - compute separately.
	var result QueryEmbeddings
	var wg sync.WaitGroup

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	if hasCode {
		wg.Add(1)
		go func() {
			defer wg.Done()
			started := time.Now()
			vec, err := embedOnce(ctx, e.CodeProvider, text)
			search.RecordTiming(ctx, search.TimingEvent{
				Name:     "semantic.embed.code",
				Kind:     "retriever",
				Started:  started,
				Duration: time.Since(started),
				Status:   search.TimingStatus(err),
				Err:      search.TimingError(err),
			})
			if err != nil {
				cancel(fmt.Errorf("embed code query: %w", err))
				return
			}
			result.Code = vec
		}()
	}

	if hasNote {
		wg.Add(1)
		go func() {
			defer wg.Done()
			started := time.Now()
			vec, err := embedOnce(ctx, e.NoteProvider, text)
			search.RecordTiming(ctx, search.TimingEvent{
				Name:     "semantic.embed.note",
				Kind:     "retriever",
				Started:  started,
				Duration: time.Since(started),
				Status:   search.TimingStatus(err),
				Err:      search.TimingError(err),
			})
			if err != nil {
				cancel(fmt.Errorf("embed note query: %w", err))
				return
			}
			result.Note = vec
		}()
	}

	wg.Wait()

	// The cause is recorded before cancellation wakes the sibling provider.
	if err := context.Cause(ctx); err != nil {
		return QueryEmbeddings{}, err
	}

	return result, nil
}

// embedOnce embeds a single text and returns the embedding, from memory when
// the provider is a RecentQueries that has it.
func embedOnce(ctx context.Context, provider embeddings.Provider, text string) (embeddings.Embedding, error) {
	recent, _ := provider.(*RecentQueries)
	// A canceled request gets the provider's own error.
	if recent != nil && ctx.Err() == nil {
		if vector, ok := recent.get(text); ok {
			return vector, nil
		}
	}
	indexingperf.AddCount(ctx, indexingperf.ProviderCalls, 1)
	vecs, err := provider.EmbedTexts(embeddings.ForQuery(ctx), []string{text})
	if err != nil {
		return nil, err
	}
	if len(vecs) != 1 {
		return nil, fmt.Errorf("unexpected vector count: want 1, got %d", len(vecs))
	}
	// A provider can answer after its caller gave up; the request memo drops that answer too.
	if recent != nil && ctx.Err() == nil {
		recent.put(text, vecs[0])
	}
	return vecs[0], nil
}
