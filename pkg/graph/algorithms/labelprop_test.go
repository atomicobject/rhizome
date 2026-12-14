package algorithms

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"testing"

	"github.com/stretchr/testify/require"
)

func referenceWeightedLabelPropagation(adjacency map[string]map[string]float64) map[string]string {
	if len(adjacency) == 0 {
		return map[string]string{}
	}
	nodes := make([]string, 0, len(adjacency))
	for node := range adjacency {
		nodes = append(nodes, node)
	}
	sort.Strings(nodes)
	labels := make(map[string]string, len(nodes))
	for _, node := range nodes {
		labels[node] = node
	}
	undirected := make(map[string]map[string]float64, len(adjacency))
	for _, node := range nodes {
		undirected[node] = make(map[string]float64)
	}
	for src, dsts := range adjacency {
		for dst, w := range dsts {
			if w <= 0 {
				continue
			}
			undirected[src][dst] += w
			undirected[dst][src] += w
		}
	}
	degree := make(map[string]float64, len(undirected))
	for node, dsts := range undirected {
		sum := 0.0
		for _, w := range dsts {
			sum += w
		}
		degree[node] = sum
	}
	const iterations = 20
	const epsilon = 1e-9
	for i := 0; i < iterations; i++ {
		changed := 0
		for _, node := range nodes {
			bestLabel := labels[node]
			bestWeight := -1.0
			labelWeights := make(map[string]float64)
			for neighbor, w := range undirected[node] {
				if w <= 0 {
					continue
				}
				denom := math.Sqrt(degree[node] * degree[neighbor])
				if denom > 0 {
					w = w / denom
				}
				label := labels[neighbor]
				labelWeights[label] += w
			}
			for label, weight := range labelWeights {
				if weight > bestWeight+epsilon || (math.Abs(weight-bestWeight) <= epsilon && label < bestLabel) {
					bestLabel = label
					bestWeight = weight
				}
			}
			if bestLabel != labels[node] {
				labels[node] = bestLabel
				changed++
			}
		}
		if changed == 0 {
			break
		}
	}
	return labels
}

func TestWeightedLabelPropagationDenseParityAndTieBreaking(t *testing.T) {
	t.Parallel()

	// Exact tie-breaking case: center connects equally to "a" and "z" (and isolated "m").
	tieAdj := map[string]map[string]float64{
		"a":      {"center": 1.0},
		"center": {"a": 1.0, "z": 2.0},
		"z":      {},
		"m":      {},
	}
	require.Equal(t, referenceWeightedLabelPropagation(tieAdj), WeightedLabelPropagation(tieAdj))

	// Larger deterministic random graph with reciprocal edges, components, and isolated nodes.
	rng := rand.New(rand.NewSource(42))
	const n = 200
	names := make([]string, n)
	adj := make(map[string]map[string]float64, n)
	for i := 0; i < n; i++ {
		names[i] = fmt.Sprintf("node-%03d", i)
		adj[names[i]] = make(map[string]float64)
	}
	for i := 0; i < n; i++ {
		if i%17 == 0 {
			continue // keep some isolated nodes
		}
		edges := 1 + rng.Intn(6)
		for e := 0; e < edges; e++ {
			j := rng.Intn(n)
			if i == j || j%17 == 0 {
				continue
			}
			adj[names[i]][names[j]] += float64(1 + rng.Intn(4))
		}
	}

	want := referenceWeightedLabelPropagation(adj)
	got := WeightedLabelPropagation(adj)
	require.Equal(t, want, got)
}

func BenchmarkWeightedLabelPropagation(b *testing.B) {
	rng := rand.New(rand.NewSource(99))
	const n = 2000
	names := make([]string, n)
	adj := make(map[string]map[string]float64, n)
	for i := 0; i < n; i++ {
		names[i] = fmt.Sprintf("pkg/mod%02d/file%04d.go", i%25, i)
		adj[names[i]] = make(map[string]float64)
	}
	for i := 0; i < n; i++ {
		for e := 0; e < 8; e++ {
			j := rng.Intn(n)
			if i != j {
				adj[names[i]][names[j]] += float64(1 + rng.Intn(3))
			}
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = WeightedLabelPropagation(adj)
	}
}
