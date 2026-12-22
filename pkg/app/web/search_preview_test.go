package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/stretchr/testify/require"
)

// countingQueryProvider records the calls a search makes, and answers none.
type countingQueryProvider struct{ calls atomic.Int32 }

func (p *countingQueryProvider) EmbedTexts(context.Context, []string) ([]embeddings.Embedding, error) {
	p.calls.Add(1)
	return nil, errors.New("query embedding refused")
}
func (*countingQueryProvider) Dimensions() int { return 4 }

func TestSearchPreviewAnswersWithoutTheEmbeddingProvider(t *testing.T) {
	t.Parallel()

	srv := newFixtureServer(t, prepareWebFixtureVault(t), nil)
	provider := &countingQueryProvider{}
	srv.runtime.NoteProvider, srv.runtime.CodeProvider = provider, provider
	httpSrv := httptest.NewServer(srv.Handler())
	defer httpSrv.Close()

	var preview SearchResponse
	getJSON(t, httpSrv.URL+"/api/v1/search?q=task+flow&preview=true", &preview)
	require.NotEmpty(t, preview.Matches)
	require.Zero(t, provider.calls.Load(), "a preview must not wait for a query embedding")

	var first SearchResponse
	getJSON(t, httpSrv.URL+"/api/v1/search?q=task+flow&limit=1&preview=true", &first)
	require.Greater(t, first.Total, first.Returned)
	require.Empty(t, first.ContinuationToken, "a preview has one page")
	resp, err := http.Get(httpSrv.URL + "/api/v1/search?q=task+flow&preview=true&continuationToken=any")
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)

	var full SearchResponse
	getJSON(t, httpSrv.URL+"/api/v1/search?q=task+flow", &full)
	require.Positive(t, provider.calls.Load())
	require.Equal(t, webSearchIdentities(full.Matches), webSearchIdentities(preview.Matches), "with no vectors, both rank the same evidence")
}

func TestSearchPreviewIsEmptyWithoutEmbeddings(t *testing.T) {
	t.Parallel()

	srv := newFixtureServer(t, prepareWebFixtureVault(t), nil)
	srv.runtime.NoteProvider, srv.runtime.CodeProvider = nil, nil
	httpSrv := httptest.NewServer(srv.Handler())
	defer httpSrv.Close()

	var preview SearchResponse
	getJSON(t, httpSrv.URL+"/api/v1/search?q=task+flow&preview=true", &preview)
	require.Empty(t, preview.Matches, "the full search is as fast, so the preview must not run it twice")
}
