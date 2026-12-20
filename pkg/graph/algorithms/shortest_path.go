package algorithms

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// AdjEntry is one neighbor in the adjacency map.
type AdjEntry struct {
	Path            string
	EdgeKind        string
	Confidence      string
	ConfidenceScore float64
}

// PathHop is one edge in a path result.
type PathHop struct {
	FromPath        string
	ToPath          string
	EdgeKind        string
	Confidence      string
	ConfidenceScore float64
}

// PathResult is the result of a shortest path query.
type PathResult struct {
	From string    // resolved source path
	To   string    // resolved target path
	Hops int       // number of edges
	Path []PathHop // ordered hops
}

// GraphDocEdgeMinimal is the minimal edge data needed for path-finding.
// It corresponds to graph_doc_edges columns (src_path, dst_path, kind, confidence, confidence_score).
type GraphDocEdgeMinimal struct {
	SrcPath         string
	DstPath         string
	Kind            string
	Confidence      string
	ConfidenceScore float64
}

const pathStateEpsilon = 1e-9

// ShortestPath finds the best path between fromPath and toPath in the undirected graph.
// Paths are bounded by maxHops, but among admissible routes we prefer lower total
// confidence cost, then fewer hops, then a deterministic lexical path key.
func ShortestPath(edges []GraphDocEdgeMinimal, fromPath, toPath string, maxHops int) (*PathResult, error) {
	if maxHops < 0 {
		return nil, fmt.Errorf("maxHops must be >= 0")
	}
	if len(edges) == 0 {
		return nil, fmt.Errorf("no path found: graph is empty")
	}
	if fromPath == toPath {
		return &PathResult{From: fromPath, To: toPath, Hops: 0, Path: nil}, nil
	}

	// Build undirected adjacency map.
	adj := make(map[string][]AdjEntry, len(edges)*2)
	for _, e := range edges {
		adj[e.SrcPath] = append(adj[e.SrcPath], AdjEntry{
			Path:            e.DstPath,
			EdgeKind:        e.Kind,
			Confidence:      e.Confidence,
			ConfidenceScore: e.ConfidenceScore,
		})
		adj[e.DstPath] = append(adj[e.DstPath], AdjEntry{
			Path:            e.SrcPath,
			EdgeKind:        e.Kind,
			Confidence:      e.Confidence,
			ConfidenceScore: e.ConfidenceScore,
		})
	}

	return ShortestPathLazy(context.Background(), fromPath, toPath, maxHops, true, func(_ context.Context, endpoints []string) (map[string][]AdjEntry, error) {
		out := make(map[string][]AdjEntry, len(endpoints))
		for _, ep := range endpoints {
			out[ep] = adj[ep]
		}
		return out, nil
	})
}

// ResolvePathFuzzy matches an input string to a path in allPaths using:
//  1. Exact match (case-insensitive; exact case preferred, then lexical)
//  2. Basename match (without extension)
//  3. Substring scoring (terms in input scored against path; ties broken lexically)
//
// Returns an error if no match or if ambiguous (top 2 have equal score).
func ResolvePathFuzzy(allPaths []string, input string) (string, error) {
	lower := strings.ToLower(input)

	// 1. Exact match (case-insensitive).
	var ciMatch string
	for _, p := range allPaths {
		if p == input {
			return p, nil
		}
		if strings.ToLower(p) == lower && (ciMatch == "" || p < ciMatch) {
			ciMatch = p
		}
	}
	if ciMatch != "" {
		return ciMatch, nil
	}

	// 2. Basename match (without extension).
	var basenameMatches []string
	for _, p := range allPaths {
		base := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
		if strings.ToLower(base) == lower {
			basenameMatches = append(basenameMatches, p)
		}
	}
	if len(basenameMatches) == 1 {
		return basenameMatches[0], nil
	}
	if len(basenameMatches) > 1 {
		sort.Strings(basenameMatches)
		return "", ambiguousPathError(input, basenameMatches)
	}

	// 3. Substring scoring: split input into terms, score each path.
	terms := strings.Fields(lower)
	if len(terms) == 0 {
		return "", fmt.Errorf("no node matching %q found", input)
	}

	type scored struct {
		path  string
		score int
	}
	var candidates []scored
	for _, p := range allPaths {
		lp := strings.ToLower(p)
		s := 0
		for _, t := range terms {
			if strings.Contains(lp, t) {
				s++
			}
		}
		if s > 0 {
			candidates = append(candidates, scored{p, s})
		}
	}

	if len(candidates) == 0 {
		return "", fmt.Errorf("no node matching %q found", input)
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		return candidates[i].path < candidates[j].path
	})

	if len(candidates) > 1 && candidates[0].score == candidates[1].score {
		top := candidates
		if len(top) > 5 {
			top = top[:5]
		}
		paths := make([]string, len(top))
		for i, c := range top {
			paths[i] = c.path
		}
		sort.Strings(paths)
		return "", ambiguousPathError(input, paths)
	}

	return candidates[0].path, nil
}

func ambiguousPathError(input string, paths []string) error {
	return fmt.Errorf("ambiguous match for %q: did you mean one of?\n  %s", input, strings.Join(paths, "\n  "))
}
