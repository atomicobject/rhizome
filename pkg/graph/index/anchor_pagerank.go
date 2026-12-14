// Docs: [Indexing pipeline - Graph signals (doc scores + anchor PageRank)](docs/reference/analysis/Indexing pipeline - Graph signals (doc scores + anchor PageRank).md)
package graphindex

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/graph/algorithms"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

// ComputeAnchorPageRank builds a call graph and computes PageRank over anchors + caller files.
//
// Graph construction:
// - Nodes: anchor_id (definitions)
// - Edges: caller anchor -> callee anchor for each intel_edges(kind='calls')
//
// The resulting PageRank scores are persisted via Store.ReplaceAnchorScores and used by
// GraphAnchorScoreRanker to boost frequently-called anchors in search results.
//
// See [Indexing pipeline - Graph signals (doc scores + anchor PageRank)](docs/reference/analysis/Indexing pipeline - Graph signals (doc scores + anchor PageRank).md) for design details.
func ComputeAnchorPageRank(ctx context.Context, store *semdb.Store) ([]semdb.AnchorScore, error) {
	if store == nil {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	rows, err := store.DB().QueryContext(ctx, `
		SELECT src.anchor_id, dst.anchor_id
		FROM intel_edges e
		JOIN intel_code_anchors src ON src.id = e.src_row_id
		JOIN intel_code_anchors dst ON dst.id = e.dst_row_id
		WHERE e.kind = 'calls'
		  AND e.src_type = 'anchor'
		  AND e.dst_type = 'anchor'
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	idByAnchor := make(map[string]int)
	var nodes []string
	var outEdges [][]int
	intern := func(id string) int {
		if idx, ok := idByAnchor[id]; ok {
			return idx
		}
		idx := len(nodes)
		idByAnchor[id] = idx
		nodes = append(nodes, id)
		outEdges = append(outEdges, nil)
		return idx
	}
	for rows.Next() {
		var srcID, dstID string
		if scanErr := rows.Scan(&srcID, &dstID); scanErr != nil {
			return nil, scanErr
		}
		if strings.TrimSpace(srcID) == "" || strings.TrimSpace(dstID) == "" {
			continue
		}
		u := intern(srcID)
		v := intern(dstID)
		outEdges[u] = append(outEdges[u], v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(nodes) == 0 {
		return nil, nil
	}

	for u := range outEdges {
		if len(outEdges[u]) > 1 {
			slices.Sort(outEdges[u])
			outEdges[u] = slices.Compact(outEdges[u])
		}
	}

	ranks := algorithms.DensePageRank(outEdges)
	ts := time.Now().Unix()
	out := make([]semdb.AnchorScore, len(nodes))
	for i, node := range nodes {
		out[i] = semdb.AnchorScore{
			AnchorID: node,
			PageRank: ranks[i],
			Updated:  ts,
		}
	}
	return out, nil
}
