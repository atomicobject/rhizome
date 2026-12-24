// Docs: [Indexing pipeline - Graph signals (doc scores + anchor PageRank)](docs/reference/analysis/Indexing pipeline - Graph signals (doc scores + anchor PageRank).md)
package algorithms

import (
	"math"
	"slices"
)

// HITSResult contains the hub and authority scores from the HITS algorithm.
type HITSResult struct {
	Hubs        map[string]float64
	Authorities map[string]float64
}

// ComputeHITS computes HITS (Hyperlink-Induced Topic Search) scores.
//
// HITS assigns two scores per node:
// - Hub score: measures how well a node curates/aggregates links to good authorities
// - Authority score: measures how often a node is referenced by good hubs
//
// Algorithm:
//   - Runs 30 iterations of alternating updates (authority then hub)
//   - Normalizes scores via L2 norm after each iteration to prevent explosion
//   - Initializes all scores to 1.0
//   - Assigns canonical sorted dense node IDs and accumulates sums in ascending ID order
//     so repeated calls produce bit-for-bit deterministic results
//
// Hub and authority scores are mutually reinforcing: good hubs link to good authorities,
// and good authorities are linked to by good hubs. This makes HITS effective for finding
// "important" nodes in directed graphs (e.g., notes that link to many important notes).
//
// Used by ComputeDocScores to assign hub/authority scores to documents in the unified
// doc graph (notes + code files).
func ComputeHITS(adjacency map[string]map[string]struct{}) HITSResult {
	const iterations = 30

	n := len(adjacency)
	if n == 0 {
		return HITSResult{
			Hubs:        map[string]float64{},
			Authorities: map[string]float64{},
		}
	}

	nodes := make([]string, 0, n)
	capEdges := 0
	for node, targets := range adjacency {
		nodes = append(nodes, node)
		capEdges += len(targets)
	}
	if capEdges == 0 {
		resHubs := make(map[string]float64, n)
		resAuth := make(map[string]float64, n)
		for _, node := range nodes {
			resHubs[node] = 0
			resAuth[node] = 0
		}
		return HITSResult{
			Hubs:        resHubs,
			Authorities: resAuth,
		}
	}
	slices.Sort(nodes)

	idByNode := make(map[string]int, n)
	for i, node := range nodes {
		idByNode[node] = i
	}

	// Build contiguous outgoing CSR adjacency with sorted target IDs per node.
	outOffsets := make([]int, n+1)
	outTargets := make([]int, 0, capEdges)
	for u, node := range nodes {
		start := len(outTargets)
		outOffsets[u] = start
		for dst := range adjacency[node] {
			if v, ok := idByNode[dst]; ok {
				outTargets = append(outTargets, v)
			}
		}
		if len(outTargets)-start > 1 {
			slices.Sort(outTargets[start:])
		}
	}
	outOffsets[n] = len(outTargets)

	resHubs := make(map[string]float64, n)
	resAuth := make(map[string]float64, n)
	if len(outTargets) == 0 {
		for _, node := range nodes {
			resHubs[node] = 0
			resAuth[node] = 0
		}
		return HITSResult{
			Hubs:        resHubs,
			Authorities: resAuth,
		}
	}

	hub := make([]float64, n)
	auth := make([]float64, n)
	for u := range hub {
		hub[u] = 1.0
	}

	// Iterative refinement reusing score buffers in canonical dense ID order.
	for i := 0; i < iterations; i++ {
		// Update authority scores: auth(v) = sum of hub(u) for all u that link to v.
		// Iterating u in ascending ID order accumulates each auth[v] in canonical source order.
		clear(auth)
		for u := 0; u < n; u++ {
			hu := hub[u]
			if hu == 0 {
				continue
			}
			for _, v := range outTargets[outOffsets[u]:outOffsets[u+1]] {
				auth[v] += hu
			}
		}

		// Update hub scores: hub(u) = sum of auth(v) for all v that u links to,
		// using the updated authority scores in canonical sorted target order.
		for u := 0; u < n; u++ {
			sum := 0.0
			for _, v := range outTargets[outOffsets[u]:outOffsets[u+1]] {
				sum += auth[v]
			}
			hub[u] = sum
		}

		// Normalize to prevent score explosion.
		authNormSq := 0.0
		hubNormSq := 0.0
		for u := 0; u < n; u++ {
			a := auth[u]
			h := hub[u]
			authNormSq += a * a
			hubNormSq += h * h
		}
		authNorm := math.Sqrt(authNormSq)
		hubNorm := math.Sqrt(hubNormSq)

		if authNorm > 0 {
			for u := 0; u < n; u++ {
				auth[u] /= authNorm
			}
		}
		if hubNorm > 0 {
			for u := 0; u < n; u++ {
				hub[u] /= hubNorm
			}
		}
	}

	for u, node := range nodes {
		resHubs[node] = hub[u]
		resAuth[node] = auth[u]
	}

	return HITSResult{
		Hubs:        resHubs,
		Authorities: resAuth,
	}
}
