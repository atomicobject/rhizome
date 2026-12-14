// Docs: [Indexing pipeline - Graph signals (doc scores + anchor PageRank)](docs/reference/analysis/Indexing pipeline - Graph signals (doc scores + anchor PageRank).md)
package algorithms

import "slices"

const (
	pageRankDamping    = 0.85
	pageRankIterations = 30
)

// DensePageRank computes PageRank over dense node indices 0..n-1 with damping
// factor 0.85 and 30 iterations. Outgoing adjacency slices must contain unique
// valid indices in [0, len(outEdges)). Dangling nodes redistribute their rank
// evenly via teleportation so total rank is conserved.
func DensePageRank(outEdges [][]int) []float64 {
	n := len(outEdges)
	if n == 0 {
		return nil
	}
	invN := 1.0 / float64(n)
	rank := make([]float64, n)
	newRank := make([]float64, n)
	for i := range rank {
		rank[i] = invN
	}
	teleport := (1.0 - pageRankDamping) * invN

	for iter := 0; iter < pageRankIterations; iter++ {
		clear(newRank)
		var dangling float64
		for u, edges := range outEdges {
			out := len(edges)
			if out == 0 {
				dangling += rank[u]
				continue
			}
			contrib := pageRankDamping * (rank[u] / float64(out))
			for _, v := range edges {
				newRank[v] += contrib
			}
		}
		base := teleport + pageRankDamping*dangling*invN
		for u := range newRank {
			newRank[u] += base
		}
		rank, newRank = newRank, rank
	}
	return rank
}

// PageRank computes PageRank over a directed graph (adjacency lists).
//
// Algorithm parameters:
// - Damping factor: 0.85 (standard value; controls teleport probability)
// - Iterations: 30 (fixed; sufficient for convergence on typical graphs)
//
// The algorithm handles dangling nodes (no outgoing edges) by redistributing their rank
// via the teleport mechanism. All nodes receive a base teleport score plus a share of
// dangling mass, ensuring rank conservation.
//
// Returns a map from node ID to PageRank score (not normalized; relative magnitudes matter).
// Used by ComputeAnchorPageRank to assign importance scores to code anchors based on call topology.
func PageRank(adjacency map[string]map[string]struct{}) map[string]float64 {
	n := len(adjacency)
	if n == 0 {
		return map[string]float64{}
	}
	nodes := make([]string, 0, n)
	for node := range adjacency {
		nodes = append(nodes, node)
	}
	slices.Sort(nodes)

	idByNode := make(map[string]int, n)
	for i, node := range nodes {
		idByNode[node] = i
	}
	outEdges := make([][]int, n)
	for i, node := range nodes {
		dsts := adjacency[node]
		if len(dsts) == 0 {
			continue
		}
		edges := make([]int, 0, len(dsts))
		for dst := range dsts {
			if j, ok := idByNode[dst]; ok {
				edges = append(edges, j)
			}
		}
		slices.Sort(edges)
		outEdges[i] = edges
	}

	dense := DensePageRank(outEdges)
	rank := make(map[string]float64, n)
	for i, node := range nodes {
		rank[node] = dense[i]
	}
	return rank
}
