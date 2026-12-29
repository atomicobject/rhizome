package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

type mutatingGenerationProvider struct {
	base      embeddings.Provider
	store     *semdb.Store
	calls     atomic.Int32
	mutated   atomic.Bool
	mutateErr error
}

func (p *mutatingGenerationProvider) Dimensions() int { return p.base.Dimensions() }

func (p *mutatingGenerationProvider) EmbedTexts(ctx context.Context, texts []string) ([]embeddings.Embedding, error) {
	p.calls.Add(1)
	if p.mutated.CompareAndSwap(false, true) {
		p.mutateErr = p.store.UpsertFileMeta(ctx, codeanchor.FileMeta{
			Path:        "pkg/generation_bump.go",
			Lang:        codeanchor.LangGo,
			Hash:        "generation-bump-1",
			ParseStatus: codeanchor.ParseOK,
		})
	}
	return p.base.EmbedTexts(ctx, texts)
}

func TestSearchFirstPageGenerationChangeReportsIndexChangedNotStaleContinuation(t *testing.T) {
	t.Parallel()

	fixture := prepareWebFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	base := embeddings.NewDeterministicProvider(embeddings.ProviderConfig{Provider: "test", Dimensions: 4})
	provider := &mutatingGenerationProvider{base: base, store: fixture.intelStore}
	srv.runtime.NoteProvider, srv.runtime.CodeProvider = provider, provider
	httpSrv := httptest.NewServer(srv.Handler())
	defer httpSrv.Close()

	// First-page search (no continuationToken) whose index generation changes
	// mid-flight must fail closed with 409 INDEX_CHANGED instead of a fake
	// CONTINUATION_STALE, and must not retry or make extra provider calls.
	resp, err := http.Get(httpSrv.URL + "/api/v1/search?q=task+flow&limit=1")
	require.NoError(t, err)
	var conflict ErrorResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&conflict))
	require.NoError(t, resp.Body.Close())
	require.NoError(t, provider.mutateErr)
	require.Equal(t, http.StatusConflict, resp.StatusCode)
	require.Equal(t, PublicErrorIndexChanged, conflict.Code)
	require.Equal(t, "index changed during search", conflict.Error)
	require.NotContains(t, conflict.Error, "continuation")
	require.Equal(t, int32(1), provider.calls.Load(), "generation change must not trigger hidden retries or extra provider calls")

	// A follow-up first-page search against the settled generation succeeds.
	var first SearchResponse
	getJSON(t, httpSrv.URL+"/api/v1/search?q=task+flow&limit=1", &first)
	require.NotEmpty(t, first.Matches)
	require.NotEmpty(t, first.ContinuationToken)

	// True continuation guards stay intact: changing the index before a cursor
	// page still returns 409 CONTINUATION_STALE.
	require.NoError(t, fixture.intelStore.UpsertFileMeta(context.Background(), codeanchor.FileMeta{
		Path:        "pkg/generation_bump.go",
		Lang:        codeanchor.LangGo,
		Hash:        "generation-bump-2",
		ParseStatus: codeanchor.ParseOK,
	}))
	staleResp, err := http.Get(httpSrv.URL + "/api/v1/search?q=task+flow&limit=1&continuationToken=" + url.QueryEscape(first.ContinuationToken))
	require.NoError(t, err)
	var stale ErrorResponse
	require.NoError(t, json.NewDecoder(staleResp.Body).Decode(&stale))
	require.NoError(t, staleResp.Body.Close())
	require.Equal(t, http.StatusConflict, staleResp.StatusCode)
	require.Equal(t, "CONTINUATION_STALE", stale.Code)
	require.Contains(t, stale.Error, "stale search continuation")
}
