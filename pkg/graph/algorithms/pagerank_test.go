package algorithms

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDensePageRankMatchesPageRankAndConservesMass(t *testing.T) {
	t.Parallel()

	rng := rand.New(rand.NewSource(7))
	const n = 300
	names := make([]string, n)
	adj := make(map[string]map[string]struct{}, n)
	outEdges := make([][]int, n)
	for i := 0; i < n; i++ {
		names[i] = fmt.Sprintf("anchor-%03d", i)
		adj[names[i]] = make(map[string]struct{})
	}
	for i := 0; i < n; i++ {
		if i%10 == 0 {
			continue // dangling nodes
		}
		deg := 1 + rng.Intn(8)
		for e := 0; e < deg; e++ {
			j := rng.Intn(n)
			adj[names[i]][names[j]] = struct{}{}
			outEdges[i] = append(outEdges[i], j)
		}
		slices.Sort(outEdges[i])
		outEdges[i] = slices.Compact(outEdges[i])
	}

	want := PageRank(adj)
	got := DensePageRank(outEdges)
	require.Len(t, got, n)
	var sum float64
	for i, name := range names {
		require.InDelta(t, want[name], got[i], 1e-12, "mismatch for %s", name)
		sum += got[i]
	}
	require.InDelta(t, 1.0, sum, 1e-9, "PageRank mass must be conserved")
}

func BenchmarkDensePageRank(b *testing.B) {
	rng := rand.New(rand.NewSource(11))
	const n = 10000
	outEdges := make([][]int, n)
	for i := 0; i < n; i++ {
		if i%10 == 0 {
			continue
		}
		deg := 1 + rng.Intn(6)
		edges := make([]int, deg)
		for e := 0; e < deg; e++ {
			edges[e] = rng.Intn(n)
		}
		slices.Sort(edges)
		outEdges[i] = slices.Compact(edges)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = DensePageRank(outEdges)
	}
}
