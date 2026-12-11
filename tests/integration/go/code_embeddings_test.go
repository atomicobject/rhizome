//go:build integration
// +build integration

package integration

import (
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/tests/integration/internal/fixture"
	"github.com/stretchr/testify/require"
)

func TestGo_CodeEmbeddings(t *testing.T) {
	t.Parallel()

	embeddings := fixture.NewCodeEmbeddings(t)
	embeddings.RequireSymbol(t, "go/todo/todo.go", "PushUpdates")

	t.Run("plan_skips_when_intel_embeddings_present", func(t *testing.T) {
		ctx := t.Context()
		intelStore := embeddings.Intel
		items, chunks, err := embeddings.Syncer.Index.Stats(ctx)
		require.NoError(t, err)
		require.Greater(t, items, 0, "expected code items to be indexed")
		require.Equal(t, 0, chunks, "expected no legacy chunk embeddings when EmbeddingWriter is set")

		meta, ok, err := embeddings.Syncer.Index.Metadata(ctx)
		require.NoError(t, err)
		require.True(t, ok)
		require.False(t, meta.SourceHighWater.IsZero(), "initial sync must publish a source high-water mark")

		anchors, err := intelStore.IntelAnchorMetas(ctx)
		require.NoError(t, err)
		require.NotEmpty(t, anchors)
		ownerIDs := make([]string, 0, len(anchors))
		for _, anchor := range anchors {
			ownerIDs = append(ownerIDs, anchor.AnchorID)
		}
		statesBefore, err := intelStore.IntelChunkEmbeddingStates(ctx, ownerIDs)
		require.NoError(t, err)
		require.True(t, anyNonEmptyChunkHash(statesBefore), "expected canonical Intel chunk hashes after sync")

		// Move only anchor timestamps above the stored high-water mark so Plan
		// bypasses its freshness fast path; content, IDs, fingerprints and
		// Intel chunk hashes stay unchanged. UpdateSourceHighWater is
		// monotonic, so rewinding LastSync alone would not reach this branch.
		afterHighWater := meta.SourceHighWater.Unix() + 1
		_, err = intelStore.DB().ExecContext(ctx, `UPDATE intel_code_anchors SET updated_at = ?`, afterHighWater)
		require.NoError(t, err)
		updated, err := intelStore.IntelAnchorMetas(ctx)
		require.NoError(t, err)
		require.Len(t, updated, len(anchors))
		var maxUpdated int64
		for i, anchor := range updated {
			require.Equal(t, anchors[i].AnchorID, anchor.AnchorID)
			require.Equal(t, anchors[i].Fingerprint, anchor.Fingerprint)
			if anchor.UpdatedAt > maxUpdated {
				maxUpdated = anchor.UpdatedAt
			}
		}
		require.Greater(t, maxUpdated, meta.SourceHighWater.Unix())
		statesAfter, err := intelStore.IntelChunkEmbeddingStates(ctx, ownerIDs)
		require.NoError(t, err)
		require.Equal(t, statesBefore, statesAfter)

		plan, err := embeddings.Syncer.Plan(ctx)
		require.NoError(t, err)
		require.Equal(t, 0, plan.TotalWork, "expected intel chunk hashes to skip embedding work")
		// TotalWork excludes embedding-cache hits, so a plan that re-queued every
		// task from empty legacy states could still report zero work.
		require.Equal(t, 0, plan.CacheHits, "expected intel chunk hashes to leave no task planned")
	})
}

func anyNonEmptyChunkHash(states map[string]map[int]string) bool {
	for _, hashes := range states {
		for _, hash := range hashes {
			if strings.TrimSpace(hash) != "" {
				return true
			}
		}
	}
	return false
}
