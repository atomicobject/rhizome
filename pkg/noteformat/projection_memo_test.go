package noteformat

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProjectionMemoLRUEviction(t *testing.T) {
	memo := newProjectionMemo(3)
	memo.put("k1", Projection{ProviderVersion: "v1"})
	memo.put("k2", Projection{ProviderVersion: "v2"})
	memo.put("k3", Projection{ProviderVersion: "v3"})

	// Refresh k1 so k2 becomes the least-recently-used entry.
	got, ok := memo.get("k1")
	require.True(t, ok)
	require.Equal(t, "v1", got.ProviderVersion)

	// Inserting k4 should evict only k2, preserving k1 and k3.
	memo.put("k4", Projection{ProviderVersion: "v4"})
	_, ok = memo.get("k2")
	require.False(t, ok, "least-recently-used entry must be evicted")

	for _, item := range []struct{ key, want string }{
		{"k1", "v1"},
		{"k3", "v3"},
		{"k4", "v4"},
	} {
		got, ok := memo.get(item.key)
		require.True(t, ok, "expected %s to remain cached", item.key)
		require.Equal(t, item.want, got.ProviderVersion)
	}

	// Updating an existing key refreshes recency without evicting others.
	memo.put("k3", Projection{ProviderVersion: "v3-updated"})
	memo.put("k5", Projection{ProviderVersion: "v5"})
	_, ok = memo.get("k1")
	require.False(t, ok, "k1 was least-recently-used after k3 and k4")
	got, ok = memo.get("k3")
	require.True(t, ok)
	require.Equal(t, "v3-updated", got.ProviderVersion)
}

func TestProjectionMemoDefaultCapacityExceeds1024WithoutWipe(t *testing.T) {
	require.Equal(t, 4096, projectionMemoEntries)
	memo := newProjectionMemo(projectionMemoEntries)
	for i := range 1500 {
		memo.put(fmt.Sprintf("k-%04d", i), Projection{ProviderVersion: fmt.Sprintf("v-%d", i)})
	}
	// None of the 1500 entries should be wiped since capacity is 4096.
	for _, idx := range []int{0, 512, 1024, 1499} {
		got, ok := memo.get(fmt.Sprintf("k-%04d", idx))
		require.True(t, ok, "entry %d should stay cached below 4096", idx)
		require.Equal(t, fmt.Sprintf("v-%d", idx), got.ProviderVersion)
	}

	// Fill past 4096 and verify only the LRU tail evicts, not a full clear.
	for i := 1500; i < 4200; i++ {
		memo.put(fmt.Sprintf("k-%04d", i), Projection{ProviderVersion: fmt.Sprintf("v-%d", i)})
	}
	require.Equal(t, 4096, len(memo.entries))
	require.Equal(t, 4096, memo.order.Len())
	// Recently touched entries and latest entries remain cached.
	_, ok := memo.get("k-4199")
	require.True(t, ok)
	_, ok = memo.get("k-0000")
	require.True(t, ok, "refreshed k-0000 should remain cached")
	// Unrefreshed oldest entry k-0001 should be evicted.
	_, ok = memo.get("k-0001")
	require.False(t, ok)
}

func TestProjectionMemoConcurrentAccess(t *testing.T) {
	memo := newProjectionMemo(64)
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := range 200 {
				key := fmt.Sprintf("w%d-k%d", worker, i%40)
				memo.put(key, Projection{ProviderVersion: key})
				_, _ = memo.get(key)
			}
		}(g)
	}
	wg.Wait()
	require.LessOrEqual(t, len(memo.entries), 64)
}

func TestProjectionMemoByteBudgetEvictionAndOversizedSkip(t *testing.T) {
	// Each entry with a 1 KiB ProviderVersion estimates around ~1.5 KiB.
	// A 4 KiB budget fits 2 entries, evicts LRU on the 3rd, and skips a single
	// 8 KiB entry without clearing cached entries.
	memo := newProjectionMemoWithByteBudget(100, 4096)
	payload := strings.Repeat("x", 1024)
	memo.put("k1", Projection{ProviderVersion: payload})
	memo.put("k2", Projection{ProviderVersion: payload})
	require.Equal(t, 2, memo.order.Len())
	require.LessOrEqual(t, memo.bytes, 4096)

	// Refresh k1 so k2 is LRU.
	_, ok := memo.get("k1")
	require.True(t, ok)

	memo.put("k3", Projection{ProviderVersion: payload})
	require.LessOrEqual(t, memo.bytes, 4096)
	_, ok = memo.get("k2")
	require.False(t, ok, "LRU entry should be evicted when byte budget is exceeded")
	_, ok = memo.get("k1")
	require.True(t, ok)
	_, ok = memo.get("k3")
	require.True(t, ok)

	// Oversized entry (> maxBytes) is not cached and does not evict existing entries.
	memo.put("huge", Projection{ProviderVersion: strings.Repeat("y", 8192)})
	_, ok = memo.get("huge")
	require.False(t, ok)
	_, ok = memo.get("k1")
	require.True(t, ok)
	_, ok = memo.get("k3")
	require.True(t, ok)

	// S4: Oversized RootMetadata values (including nested strings/collections)
	// must count toward the byte budget and be rejected without evicting others.
	hugeMetaVal, err := NewMetadataValue(map[string]any{
		"blob": strings.Repeat("z", 8192),
	})
	require.NoError(t, err)
	memo.put("huge-meta", Projection{
		Facts: ProjectionFacts{
			RootMetadata: []RootMetadataFact{{Key: "payload", Value: hugeMetaVal}},
		},
	})
	_, ok = memo.get("huge-meta")
	require.False(t, ok, "entry with oversized RootMetadata must not bypass byte budget")
	_, ok = memo.get("k1")
	require.True(t, ok)
	_, ok = memo.get("k3")
	require.True(t, ok)

	// S4 follow-up: Oversized HTML DocumentBase.URI and standalone Title must
	// also count toward the byte budget.
	memo.put("huge-base", Projection{
		Facts: ProjectionFacts{
			DocumentBase: &DocumentBaseFact{
				URI: URIReferenceFact{Raw: "https://example.com/" + strings.Repeat("b", 8192)},
			},
		},
	})
	_, ok = memo.get("huge-base")
	require.False(t, ok, "entry with oversized DocumentBase.URI must not bypass byte budget")

	memo.put("huge-title", Projection{
		Facts: ProjectionFacts{
			Title: &TitleFact{Value: strings.Repeat("t", 8192)},
		},
	})
	_, ok = memo.get("huge-title")
	require.False(t, ok, "entry with oversized Title must not bypass byte budget")

	memo.put("huge-owner-key", Projection{
		Facts: ProjectionFacts{
			Structure: &StructureFacts{
				Owners: []OwnerFact{{Key: OwnerKey(strings.Repeat("k", 8192))}},
			},
		},
	})
	_, ok = memo.get("huge-owner-key")
	require.False(t, ok, "entry with oversized OwnerFact.Key must not bypass byte budget")

	memo.put("huge-region-media", Projection{
		Facts: ProjectionFacts{
			SearchRegions: []SearchRegionFact{{Text: "ok", MediaType: "text/plain; x=" + strings.Repeat("m", 8192)}},
		},
	})
	_, ok = memo.get("huge-region-media")
	require.False(t, ok, "entry with oversized SearchRegionFact.MediaType must not bypass byte budget")
	_, ok = memo.get("k1")
	require.True(t, ok)
}
