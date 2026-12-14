// Docs: [Indexing pipeline - Graph signals (doc scores + anchor PageRank)](docs/reference/analysis/Indexing pipeline - Graph signals (doc scores + anchor PageRank).md)
package algorithms

import (
	"math"
	"sort"
)

// LabelPropagation performs synchronous label propagation on an undirected view of the graph.
//
// Algorithm:
// - Converts directed adjacency to undirected neighbor sets
// - Initializes each node with its own ID as label
// - Runs up to 20 iterations: each node adopts the most frequent label among neighbors
// - Ties broken by lexicographic order (deterministic)
// - Stops early if no labels change in an iteration
//
// The result is a community assignment: nodes with the same label form a community.
// This is useful for discovering clusters of related documents (e.g., notes about the same
// topic that link to each other).
//
// Used by ComputeDocScores to assign community labels to documents, enabling same-community
// boosting in graph-aware ranking.
func LabelPropagation(adjacency map[string]map[string]struct{}) map[string]string {
	// Build undirected neighbor sets.
	neighbors := make(map[string]map[string]struct{}, len(adjacency))
	for src, targets := range adjacency {
		if _, ok := neighbors[src]; !ok {
			neighbors[src] = make(map[string]struct{})
		}
		for dst := range targets {
			if src == dst {
				continue
			}
			neighbors[src][dst] = struct{}{}
			if _, ok := neighbors[dst]; !ok {
				neighbors[dst] = make(map[string]struct{})
			}
			neighbors[dst][src] = struct{}{}
		}
	}
	for node := range adjacency {
		if _, ok := neighbors[node]; !ok {
			neighbors[node] = make(map[string]struct{})
		}
	}

	labels := make(map[string]string, len(neighbors))
	for node := range neighbors {
		labels[node] = node
	}

	nodes := make([]string, 0, len(neighbors))
	for node := range neighbors {
		nodes = append(nodes, node)
	}
	sort.Strings(nodes)

	const maxIter = 20
	for iter := 0; iter < maxIter; iter++ {
		changed := false
		for _, node := range nodes {
			counts := make(map[string]int)
			for neigh := range neighbors[node] {
				counts[labels[neigh]]++
			}
			if len(counts) == 0 {
				continue
			}
			var bestLabel string
			bestCount := -1
			for label, count := range counts {
				if count > bestCount || (count == bestCount && label < bestLabel) {
					bestLabel = label
					bestCount = count
				}
			}
			if bestLabel != "" && bestLabel != labels[node] {
				labels[node] = bestLabel
				changed = true
			}
		}
		if !changed {
			break
		}
	}

	return labels
}

type neighborWeight struct {
	id     int
	weight float64
}

// WeightedLabelPropagation performs degree-normalized weighted label propagation
// on an undirected view of the graph.
//
// Algorithm:
//   - Converts directed weighted adjacency to undirected edges between known nodes
//   - Normalizes each edge weight by sqrt(deg(u) * deg(v))
//   - Initializes each node with its own ID as label
//   - Runs up to 20 iterations in deterministic sorted-node order, breaking ties
//     within 1e-9 lexicographically
//   - Stops early when no node changes label in an iteration
//
// Used by ComputeDocScores to assign community labels to documents.
func WeightedLabelPropagation(adjacency map[string]map[string]float64) map[string]string {
	n := len(adjacency)
	if n == 0 {
		return map[string]string{}
	}
	nodes := make([]string, 0, n)
	for node := range adjacency {
		nodes = append(nodes, node)
	}
	sort.Strings(nodes)

	nodeID := make(map[string]int, n)
	for i, node := range nodes {
		nodeID[node] = i
	}

	undirected := make([][]neighborWeight, n)
	for src, dsts := range adjacency {
		u := nodeID[src]
		for dst, w := range dsts {
			if w <= 0 {
				continue
			}
			v, ok := nodeID[dst]
			if !ok {
				continue
			}
			undirected[u] = append(undirected[u], neighborWeight{id: v, weight: w})
			undirected[v] = append(undirected[v], neighborWeight{id: u, weight: w})
		}
	}

	degree := make([]float64, n)
	maxDeg := 0
	for u := 0; u < n; u++ {
		edges := undirected[u]
		if len(edges) == 0 {
			continue
		}
		if len(edges) > 1 {
			sort.Slice(edges, func(i, j int) bool { return edges[i].id < edges[j].id })
			merged := edges[:0]
			for _, e := range edges {
				if len(merged) > 0 && merged[len(merged)-1].id == e.id {
					merged[len(merged)-1].weight += e.weight
				} else {
					merged = append(merged, e)
				}
			}
			edges = merged
			undirected[u] = edges
		}
		sum := 0.0
		for _, e := range edges {
			sum += e.weight
		}
		degree[u] = sum
		if len(edges) > maxDeg {
			maxDeg = len(edges)
		}
	}

	// Precompute degree-normalized edge weights once before iterating.
	for u := 0; u < n; u++ {
		du := degree[u]
		if du <= 0 {
			continue
		}
		edges := undirected[u]
		for i := range edges {
			denom := math.Sqrt(du * degree[edges[i].id])
			if denom > 0 {
				edges[i].weight /= denom
			}
		}
	}

	labels := make([]int, n)
	for i := range labels {
		labels[i] = i
	}

	labelWeights := make([]float64, n)
	labelStamp := make([]int, n)
	touched := make([]int, 0, maxDeg)
	epoch := 0

	const iterations = 20
	const epsilon = 1e-9
	for iter := 0; iter < iterations; iter++ {
		changed := 0
		for u := 0; u < n; u++ {
			edges := undirected[u]
			if len(edges) == 0 {
				continue
			}
			epoch++
			touched = touched[:0]
			for _, e := range edges {
				lbl := labels[e.id]
				if labelStamp[lbl] != epoch {
					labelStamp[lbl] = epoch
					labelWeights[lbl] = e.weight
					touched = append(touched, lbl)
				} else {
					labelWeights[lbl] += e.weight
				}
			}
			bestLabel := labels[u]
			bestWeight := -1.0
			for _, lbl := range touched {
				weight := labelWeights[lbl]
				if weight > bestWeight+epsilon || (math.Abs(weight-bestWeight) <= epsilon && lbl < bestLabel) {
					bestLabel = lbl
					bestWeight = weight
				}
			}
			if bestLabel != labels[u] {
				labels[u] = bestLabel
				changed++
			}
		}
		if changed == 0 {
			break
		}
	}

	out := make(map[string]string, n)
	for i, node := range nodes {
		out[node] = nodes[labels[i]]
	}
	return out
}
