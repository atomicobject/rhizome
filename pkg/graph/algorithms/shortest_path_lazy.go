package algorithms

import (
	"container/heap"
	"context"
	"fmt"
)

type pathNode struct {
	sequence int
	Path     string
	Prev     *pathNode
	Edge     AdjEntry
	Hops     int
	Cost     float64
	PathKey  string
}

type pathNodeHeap []*pathNode

func (h pathNodeHeap) Len() int { return len(h) }
func (h pathNodeHeap) Less(i, j int) bool {
	if betterPathNode(h[i], h[j]) {
		return true
	}
	if betterPathNode(h[j], h[i]) {
		return false
	}
	return h[i].sequence < h[j].sequence
}
func (h pathNodeHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *pathNodeHeap) Push(x any)   { *h = append(*h, x.(*pathNode)) }
func (h *pathNodeHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	old[n-1] = nil
	*h = old[:n-1]
	return item
}

func betterPathNode(a, b *pathNode) bool {
	if a.Cost < b.Cost-pathStateEpsilon {
		return true
	}
	if a.Cost > b.Cost+pathStateEpsilon {
		return false
	}
	if a.Hops != b.Hops {
		return a.Hops < b.Hops
	}
	return a.PathKey < b.PathKey
}

// BatchNeighborExpander returns the undirected incident adjacency lists for the
// requested endpoints in the same canonical edge order used for full-graph traversal.
// For each undirected edge (u, v), u's slice contains an AdjEntry with Path == v
// and v's slice contains an AdjEntry with Path == u.
type BatchNeighborExpander func(ctx context.Context, endpoints []string) (map[string][]AdjEntry, error)

// ShortestPathLazy finds the same optimal weighted shortest path as ShortestPath
// while expanding only popped frontier endpoints lazily via expandBatch. It uses
// hop-bounded Dijkstra with exact dominance pruning and 1-hop reverse lookahead
// from toPath.
func ShortestPathLazy(ctx context.Context, fromPath, toPath string, maxHops int, hasAnyEdge bool, expandBatch BatchNeighborExpander) (*PathResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if maxHops < 0 {
		return nil, fmt.Errorf("maxHops must be >= 0")
	}
	if !hasAnyEdge {
		return nil, fmt.Errorf("no path found: graph is empty")
	}
	if fromPath == toPath {
		return &PathResult{From: fromPath, To: toPath, Hops: 0, Path: nil}, nil
	}
	if maxHops == 0 {
		return nil, fmt.Errorf("no path found within %d hops", maxHops)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	adjCache := make(map[string][]AdjEntry)
	ensureExpanded := func(endpoints []string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		missing := make([]string, 0, len(endpoints))
		seen := make(map[string]struct{}, len(endpoints))
		for _, ep := range endpoints {
			if _, ok := adjCache[ep]; ok {
				continue
			}
			if _, ok := seen[ep]; ok {
				continue
			}
			seen[ep] = struct{}{}
			missing = append(missing, ep)
		}
		if len(missing) == 0 {
			return nil
		}
		fetched, err := expandBatch(ctx, missing)
		if err != nil {
			return err
		}
		for _, ep := range missing {
			adjCache[ep] = fetched[ep]
		}
		return nil
	}

	if err := ensureExpanded([]string{fromPath}); err != nil {
		return nil, err
	}
	fromNeighbors := adjCache[fromPath]
	if len(fromNeighbors) == 0 {
		return nil, fmt.Errorf("no path found within %d hops", maxHops)
	}

	start := &pathNode{Path: fromPath, Hops: 0, Cost: 0, PathKey: fromPath}
	var bestTo *pathNode
	considerTo := func(candidate *pathNode) {
		if bestTo == nil || betterPathNode(candidate, bestTo) {
			bestTo = candidate
		}
	}

	// Check 1-hop edges directly from fromPath.
	for _, e := range fromNeighbors {
		if e.Path == toPath {
			considerTo(&pathNode{
				Path:    toPath,
				Prev:    start,
				Edge:    e,
				Hops:    1,
				Cost:    ConfidenceCost(e.Confidence, e.ConfidenceScore),
				PathKey: start.PathKey + "\x00" + toPath,
			})
		}
	}
	if bestTo != nil && bestTo.Cost <= pathStateEpsilon && bestTo.Hops == 1 {
		return reconstructPathNode(fromPath, bestTo), nil
	}
	if maxHops == 1 {
		if bestTo != nil {
			return reconstructPathNode(fromPath, bestTo), nil
		}
		return nil, fmt.Errorf("no path found within %d hops", maxHops)
	}

	// Expand toPath once for exact 1-hop reverse lookahead (resolves all 2-hop
	// cost-0 paths in 2 queries total and avoids expanding layer maxHops-1).
	if err := ensureExpanded([]string{toPath}); err != nil {
		return nil, err
	}
	toIncident := adjCache[toPath]
	if len(toIncident) == 0 {
		if bestTo != nil {
			return reconstructPathNode(fromPath, bestTo), nil
		}
		return nil, fmt.Errorf("no path found within %d hops", maxHops)
	}
	toByNeighbor := make(map[string][]AdjEntry, len(toIncident))
	for _, rev := range toIncident {
		// rev.Path is the neighbor m; build the forward edge m -> toPath.
		toByNeighbor[rev.Path] = append(toByNeighbor[rev.Path], AdjEntry{
			Path:            toPath,
			EdgeKind:        rev.EdgeKind,
			Confidence:      rev.Confidence,
			ConfidenceScore: rev.ConfidenceScore,
		})
	}

	checkLookahead := func(node *pathNode) {
		if node.Hops+1 > maxHops {
			return
		}
		edgesToTarget, ok := toByNeighbor[node.Path]
		if !ok {
			return
		}
		for _, e := range edgesToTarget {
			cand := &pathNode{
				Path:    toPath,
				Prev:    node,
				Edge:    e,
				Hops:    node.Hops + 1,
				Cost:    node.Cost + ConfidenceCost(e.Confidence, e.ConfidenceScore),
				PathKey: node.PathKey + "\x00" + toPath,
			}
			considerTo(cand)
		}
	}

	sequence := 0
	pq := &pathNodeHeap{}
	heap.Init(pq)
	minSettledHops := map[string]int{fromPath: 0}

	// Seed priority queue with 1-hop neighbors of fromPath in deterministic order.
	bestHop1 := make(map[string]*pathNode, len(fromNeighbors))
	bestHop1Order := make([]string, 0, len(fromNeighbors))
	for _, e := range fromNeighbors {
		if e.Path == fromPath || e.Path == toPath {
			continue
		}
		cand := &pathNode{
			Path:    e.Path,
			Prev:    start,
			Edge:    e,
			Hops:    1,
			Cost:    ConfidenceCost(e.Confidence, e.ConfidenceScore),
			PathKey: start.PathKey + "\x00" + e.Path,
		}
		prev, ok := bestHop1[e.Path]
		if !ok {
			bestHop1Order = append(bestHop1Order, e.Path)
			bestHop1[e.Path] = cand
		} else if betterPathNode(cand, prev) {
			bestHop1[e.Path] = cand
		}
	}
	for _, ep := range bestHop1Order {
		cand := bestHop1[ep]
		checkLookahead(cand)
		if cand.Hops < maxHops-1 {
			sequence++
			cand.sequence = sequence
			heap.Push(pq, cand)
		}
	}

	cannotBeatBest := func(cost float64, hops int) bool {
		if bestTo == nil {
			return false
		}
		if cost > bestTo.Cost+pathStateEpsilon {
			return true
		}
		if cost >= bestTo.Cost-pathStateEpsilon && hops+1 > bestTo.Hops {
			return true
		}
		return false
	}

	if bestTo != nil && bestTo.Cost <= pathStateEpsilon && bestTo.Hops <= 2 {
		return reconstructPathNode(fromPath, bestTo), nil
	}

	for pq.Len() > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		first := heap.Pop(pq).(*pathNode)
		if bestTo != nil && first.Cost > bestTo.Cost+pathStateEpsilon {
			break
		}
		if cannotBeatBest(first.Cost, first.Hops) {
			continue
		}
		if prevHops, settled := minSettledHops[first.Path]; settled && prevHops <= first.Hops {
			continue
		}
		minSettledHops[first.Path] = first.Hops
		batch := []*pathNode{first}

		// Coalesce same-(Cost, Hops) frontier nodes into one batched neighbor lookup.
		for pq.Len() > 0 && len(batch) < 128 {
			peek := (*pq)[0]
			if peek.Hops != first.Hops || peek.Cost > first.Cost+pathStateEpsilon || cannotBeatBest(peek.Cost, peek.Hops) {
				break
			}
			next := heap.Pop(pq).(*pathNode)
			if prevHops, settled := minSettledHops[next.Path]; settled && prevHops <= next.Hops {
				continue
			}
			minSettledHops[next.Path] = next.Hops
			batch = append(batch, next)
		}

		epList := make([]string, len(batch))
		for i, n := range batch {
			epList[i] = n.Path
		}
		if err := ensureExpanded(epList); err != nil {
			return nil, err
		}

		for _, cur := range batch {
			nextHops := cur.Hops + 1
			for _, e := range adjCache[cur.Path] {
				if e.Path == cur.Path {
					continue
				}
				nextCost := cur.Cost + ConfidenceCost(e.Confidence, e.ConfidenceScore)
				if bestTo != nil {
					if nextCost > bestTo.Cost+pathStateEpsilon {
						continue
					}
					if nextCost >= bestTo.Cost-pathStateEpsilon && nextHops > bestTo.Hops {
						continue
					}
				}
				cand := &pathNode{
					Path:    e.Path,
					Prev:    cur,
					Edge:    e,
					Hops:    nextHops,
					Cost:    nextCost,
					PathKey: cur.PathKey + "\x00" + e.Path,
				}
				if e.Path == toPath {
					considerTo(cand)
					continue
				}
				if prevHops, settled := minSettledHops[e.Path]; settled && prevHops <= nextHops {
					continue
				}
				checkLookahead(cand)
				if nextHops < maxHops-1 && !cannotBeatBest(nextCost, nextHops) {
					sequence++
					cand.sequence = sequence
					heap.Push(pq, cand)
				}
			}
		}
	}

	if bestTo == nil {
		return nil, fmt.Errorf("no path found within %d hops", maxHops)
	}
	return reconstructPathNode(fromPath, bestTo), nil
}

func reconstructPathNode(fromPath string, end *pathNode) *PathResult {
	hops := make([]PathHop, 0, end.Hops)
	for cur := end; cur != nil && cur.Prev != nil; cur = cur.Prev {
		hops = append(hops, PathHop{
			FromPath:        cur.Prev.Path,
			ToPath:          cur.Path,
			EdgeKind:        cur.Edge.EdgeKind,
			Confidence:      cur.Edge.Confidence,
			ConfidenceScore: cur.Edge.ConfidenceScore,
		})
	}
	for i, j := 0, len(hops)-1; i < j; i, j = i+1, j-1 {
		hops[i], hops[j] = hops[j], hops[i]
	}
	return &PathResult{
		From: fromPath,
		To:   end.Path,
		Hops: len(hops),
		Path: hops,
	}
}
