package semantic

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/stretchr/testify/require"
)

type rateLimitedTransport struct {
	release  chan struct{}
	attempts int
}

func (p *rateLimitedTransport) RoundTrip(*http.Request) (*http.Response, error) {
	p.attempts++
	if p.attempts == 1 {
		<-p.release
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     http.Header{"Retry-After": {"60"}},
			Body:       http.NoBody,
		}, nil
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(`{"data":[{"index":0,"embedding":[1]}]}`)),
	}, nil
}

func TestRecentQueriesVoyageRetryBudget(t *testing.T) {
	for _, longer := range []bool{false, true} {
		name := "single deadline"
		if longer {
			name = "longer search joins"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				transport := &rateLimitedTransport{release: make(chan struct{})}
				provider, err := embeddings.NewVoyageProvider(embeddings.ProviderConfig{
					Dimensions: 1,
					Managed:    &embeddings.ManagedAccess{Origin: "https://example.invalid", Transport: transport},
				})
				require.NoError(t, err)
				e := QueryEmbedder{NoteProvider: NewRecentQueries(provider)}
				short, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				defer cancel()
				first := startQueryEmbedding(&e, short, "budget")
				synctest.Wait()
				var second <-chan queryEmbeddingReply
				if longer {
					second = startQueryEmbedding(&e, t.Context(), "budget")
					synctest.Wait()
				}
				close(transport.release)
				require.ErrorIs(t, (<-first).err, context.DeadlineExceeded)
				if !longer {
					require.NoError(t, short.Err(), "reject an impossible retry before the search times out")
					require.Equal(t, 1, transport.attempts)
					return
				}
				result := <-second
				require.NoError(t, result.err)
				require.Equal(t, embeddings.Embedding{1}, result.vectors.Note)
				require.Equal(t, 2, transport.attempts)
			})
		})
	}
}
