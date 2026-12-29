package web

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/stretchr/testify/require"
)

func TestSearchHTTPCodeScopeDedupesSameModuleAnchorAcrossLexicalAndVector(t *testing.T) {
	t.Parallel()

	fixture := prepareWebFixtureVault(t)
	ctx := context.Background()
	provider := embeddings.NewDeterministicProvider(embeddings.ProviderConfig{Provider: "test", Dimensions: 256})

	// Embed the indexed code chunks for scripts/worker.py (module + run_sync)
	// so GET /api/v1/search?q=anchor&limit=20&scope=code exercises both
	// intel_lexical and code_vector + CodeRollupper on the exact fixture file.
	anchors, err := fixture.intelStore.IntelAnchorsByPath(ctx, "scripts/worker.py")
	require.NoError(t, err)
	require.NotEmpty(t, anchors)

	var moduleAnchorID string
	ownerIDs := make([]string, 0, len(anchors))
	for _, a := range anchors {
		ownerIDs = append(ownerIDs, a.AnchorID)
		if a.Kind == "module" {
			moduleAnchorID = a.AnchorID
		}
	}
	require.NotEmpty(t, moduleAnchorID, "fixture scripts/worker.py must have a module anchor")

	chunks, err := fixture.intelStore.IntelChunksByOwners(ctx, ownerIDs)
	require.NoError(t, err)
	if len(chunks) == 0 {
		for _, a := range anchors {
			gran := "signature_body"
			if a.Kind == "module" {
				gran = "module"
			}
			chunks = append(chunks, codeanchor.IntelChunk{
				ChunkID:     "chunk-" + a.AnchorID,
				OwnerID:     a.AnchorID,
				OwnerType:   "anchor",
				Ord:         0,
				Granularity: gran,
				ContentHash: "hash-" + a.AnchorID,
			})
		}
		require.NoError(t, fixture.intelStore.ReplaceIntelChunks(ctx, ownerIDs, chunks))
	}

	// Give the module chunk and function chunk deterministic embeddings that
	// match the query "anchor" so both enter CodeRollupper on scripts/worker.py.
	queryVecs, err := provider.EmbedTexts(ctx, []string{"anchor"})
	require.NoError(t, err)
	require.Len(t, queryVecs, 1)
	queryVec := queryVecs[0]
	secondaryVec := append(embeddings.Embedding(nil), queryVec...)
	secondaryVec[0] *= 0.9

	vectors := make(map[string]embeddings.Embedding, len(chunks))
	for _, ch := range chunks {
		if ch.OwnerID == moduleAnchorID {
			vectors[ch.ChunkID] = queryVec
		} else {
			vectors[ch.ChunkID] = secondaryVec
		}
	}
	require.NoError(t, fixture.intelStore.UpsertEmbeddings(ctx, vectors))

	// Sanity check that scripts/worker.py exists on disk and is small (<6000 bytes).
	fi, err := os.Stat(filepath.Join(fixture.root, "scripts", "worker.py"))
	require.NoError(t, err)
	require.LessOrEqual(t, fi.Size(), int64(6000))

	// Configure server with the same deterministic test embedding provider.
	srv := newFixtureServer(t, fixture, nil)
	srv.runtime.CodeProvider = provider
	srv.runtime.NoteProvider = provider
	httpSrv := httptest.NewServer(srv.Handler())
	defer httpSrv.Close()

	var resp SearchResponse
	getJSON(t, httpSrv.URL+"/api/v1/search?q=anchor&limit=20&scope=code", &resp)
	require.NotEmpty(t, resp.Matches)

	seenModuleHits := 0
	seenAnchorIDs := map[string]int{}
	for _, match := range resp.Matches {
		if match.AnchorID != "" {
			seenAnchorIDs[match.AnchorID]++
			require.Equal(t, 1, seenAnchorIDs[match.AnchorID], "duplicate code hit for anchorID=%s path=%s fqn=%q", match.AnchorID, match.Path, match.FQN)
		}
		if match.AnchorID == moduleAnchorID {
			seenModuleHits++
			require.Equal(t, "scripts/worker.py", match.Path)
			require.Equal(t, "module", match.Kind)
		}
	}
	require.Equal(t, 1, seenModuleHits, "scripts/worker.py module anchor should appear exactly once")
}
