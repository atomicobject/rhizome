package algorithms

import (
	"context"
	"fmt"
	"math/rand"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
)

type referencePathState struct {
	Path     string
	PrevPath string
	PrevHops int
	Edge     AdjEntry
	Hops     int
	Cost     float64
	PathKey  string
}

func betterReferencePath(a, b referencePathState) bool {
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

// referenceShortestPath is the original layered dynamic-programming reference
// implementation used to verify ShortestPathLazy across random and adversarial graphs.
func referenceShortestPath(edges []GraphDocEdgeMinimal, fromPath, toPath string, maxHops int) (*PathResult, error) {
	if maxHops < 0 {
		return nil, fmt.Errorf("maxHops must be >= 0")
	}
	if len(edges) == 0 {
		return nil, fmt.Errorf("no path found: graph is empty")
	}
	if fromPath == toPath {
		return &PathResult{From: fromPath, To: toPath, Hops: 0, Path: nil}, nil
	}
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
	layers := make([]map[string]referencePathState, maxHops+1)
	layers[0] = map[string]referencePathState{
		fromPath: {Path: fromPath, Hops: 0, Cost: 0, PathKey: fromPath},
	}
	for hops := 0; hops < maxHops; hops++ {
		currentLayer := layers[hops]
		if len(currentLayer) == 0 {
			continue
		}
		nextLayer := make(map[string]referencePathState)
		layers[hops+1] = nextLayer
		for _, current := range currentLayer {
			for _, neighbor := range adj[current.Path] {
				next := referencePathState{
					Path:     neighbor.Path,
					PrevPath: current.Path,
					PrevHops: hops,
					Edge:     neighbor,
					Hops:     hops + 1,
					Cost:     current.Cost + ConfidenceCost(neighbor.Confidence, neighbor.ConfidenceScore),
					PathKey:  current.PathKey + "\x00" + neighbor.Path,
				}
				if existing, ok := nextLayer[next.Path]; !ok || betterReferencePath(next, existing) {
					nextLayer[next.Path] = next
				}
			}
		}
	}
	var best referencePathState
	found := false
	for hops := 1; hops <= maxHops; hops++ {
		if candidate, ok := layers[hops][toPath]; ok {
			if !found || betterReferencePath(candidate, best) {
				best = candidate
				found = true
			}
		}
	}
	if !found {
		return nil, fmt.Errorf("no path found within %d hops", maxHops)
	}
	var hops []PathHop
	cur := best
	for cur.Hops > 0 {
		hops = append(hops, PathHop{
			FromPath:        cur.PrevPath,
			ToPath:          cur.Path,
			EdgeKind:        cur.Edge.EdgeKind,
			Confidence:      cur.Edge.Confidence,
			ConfidenceScore: cur.Edge.ConfidenceScore,
		})
		cur = layers[cur.PrevHops][cur.PrevPath]
	}
	for i, j := 0, len(hops)-1; i < j; i, j = i+1, j-1 {
		hops[i], hops[j] = hops[j], hops[i]
	}
	return &PathResult{From: fromPath, To: best.Path, Hops: len(hops), Path: hops}, nil
}

func TestShortestPathLazy_MatchesReferenceDifferential(t *testing.T) {
	rng := rand.New(rand.NewSource(42355))
	scores := []float64{0.2, 0.55, 0.7, 0.83, 1.0, 1.0, 1.0}
	for step := 0; step < 10000; step++ {
		n := rng.Intn(14) + 2
		size := rng.Intn(n*3 + 1)
		node := func() string { return fmt.Sprintf("N%02d", rng.Intn(n)) }
		edges := make([]GraphDocEdgeMinimal, 0, size)
		for i := 0; i < size; i++ {
			edges = append(edges, GraphDocEdgeMinimal{
				SrcPath:         node(),
				DstPath:         node(),
				Kind:            fmt.Sprintf("k%d", i),
				ConfidenceScore: scores[rng.Intn(len(scores))],
			})
		}
		from, to, maxHops := node(), node(), rng.Intn(10)
		want, wantErr := referenceShortestPath(edges, from, to, maxHops)
		got, gotErr := ShortestPath(edges, from, to, maxHops)
		if !reflect.DeepEqual(got, want) || fmt.Sprint(gotErr) != fmt.Sprint(wantErr) {
			t.Fatalf("case %d (%s -> %s, maxHops=%d) mismatch:\n  got:  %+v err=%v\n  want: %+v err=%v\n  edges: %+v",
				step, from, to, maxHops, got, gotErr, want, wantErr, edges)
		}
	}
}

func TestShortestPathLazy_PreservesEqualCostParallelEdgeOrder(t *testing.T) {
	// Equal-cost parallel edges at hop 1, hop 2 (reverse lookahead), and hop 3.
	edges := []GraphDocEdgeMinimal{
		edge("a", "b", "first-ab", "extracted", 1.0),
		edge("b", "a", "second-ba", "extracted", 1.0),
		edge("b", "c", "first-bc", "extracted", 1.0),
		edge("c", "b", "second-cb", "extracted", 1.0),
		edge("c", "d", "first-cd", "extracted", 1.0),
		edge("d", "c", "second-dc", "extracted", 1.0),
	}

	for _, tc := range []struct {
		name      string
		from, to  string
		wantKinds []string
	}{
		{"1-hop", "a", "b", []string{"first-ab"}},
		{"2-hop", "a", "c", []string{"first-ab", "first-bc"}},
		{"3-hop", "a", "d", []string{"first-ab", "first-bc", "first-cd"}},
		{"reverse-3-hop", "d", "a", []string{"first-cd", "first-bc", "first-ab"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want, wantErr := referenceShortestPath(edges, tc.from, tc.to, 6)
			got, gotErr := ShortestPath(edges, tc.from, tc.to, 6)
			require.NoError(t, wantErr)
			require.NoError(t, gotErr)
			require.Equal(t, want, got)
			kinds := make([]string, len(got.Path))
			for i, hop := range got.Path {
				kinds[i] = hop.EdgeKind
			}
			require.Equal(t, tc.wantKinds, kinds)
		})
	}
}

func TestShortestPathLazy_ParetoCostHopReexpansionAndMaxHopsZero(t *testing.T) {
	// Lower-cost 4-hop route reaches m at hops=3, cost=0.0, but cannot reach dst within maxHops=3.
	// Higher-cost 2-hop route reaches m at hops=1, cost=0.3 and reaches dst at hops=2.
	edges := []GraphDocEdgeMinimal{
		edge("src", "x1", "e1", "extracted", 1.0),
		edge("x1", "x2", "e2", "extracted", 1.0),
		edge("x2", "m", "e3", "extracted", 1.0),
		edge("src", "m", "direct-inferred", "inferred", 0.7),
		edge("m", "dst", "final", "extracted", 1.0),
	}
	want, wantErr := referenceShortestPath(edges, "src", "dst", 3)
	got, gotErr := ShortestPath(edges, "src", "dst", 3)
	require.NoError(t, wantErr)
	require.NoError(t, gotErr)
	require.Equal(t, want, got)
	require.Equal(t, 2, got.Hops)
	require.Equal(t, "direct-inferred", got.Path[0].EdgeKind)

	// maxHops=0: identity succeeds, distinct endpoints fail.
	same, err := ShortestPath(edges, "src", "src", 0)
	require.NoError(t, err)
	require.Equal(t, 0, same.Hops)
	_, err = ShortestPath(edges, "src", "m", 0)
	require.Error(t, err)
	require.Contains(t, err.Error(), "within 0 hops")
}

func TestShortestPathLazy_MinimalExpansionsAndContextCancel(t *testing.T) {
	adj := map[string][]AdjEntry{
		"a": {{Path: "b", EdgeKind: "wikilink", Confidence: "extracted", ConfidenceScore: 1}},
		"b": {
			{Path: "a", EdgeKind: "wikilink", Confidence: "extracted", ConfidenceScore: 1},
			{Path: "c", EdgeKind: "wikilink", Confidence: "extracted", ConfidenceScore: 1},
		},
		"c": {
			{Path: "b", EdgeKind: "wikilink", Confidence: "extracted", ConfidenceScore: 1},
			{Path: "d", EdgeKind: "wikilink", Confidence: "extracted", ConfidenceScore: 1},
		},
		"d": {{Path: "c", EdgeKind: "wikilink", Confidence: "extracted", ConfidenceScore: 1}},
	}

	var expanded []string
	res, err := ShortestPathLazy(context.Background(), "a", "b", 8, true, func(_ context.Context, endpoints []string) (map[string][]AdjEntry, error) {
		expanded = append(expanded, endpoints...)
		out := make(map[string][]AdjEntry, len(endpoints))
		for _, ep := range endpoints {
			out[ep] = adj[ep]
		}
		return out, nil
	})
	require.NoError(t, err)
	require.Equal(t, 1, res.Hops)
	require.Equal(t, []string{"a"}, expanded, "direct cost-0 path should only expand fromPath")

	expanded = nil
	res, err = ShortestPathLazy(context.Background(), "a", "c", 8, true, func(_ context.Context, endpoints []string) (map[string][]AdjEntry, error) {
		expanded = append(expanded, endpoints...)
		out := make(map[string][]AdjEntry, len(endpoints))
		for _, ep := range endpoints {
			out[ep] = adj[ep]
		}
		return out, nil
	})
	require.NoError(t, err)
	require.Equal(t, 2, res.Hops)
	require.Equal(t, []string{"a", "c"}, expanded, "2-hop cost-0 path should only expand endpoints")

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = ShortestPathLazy(canceled, "a", "d", 8, true, func(_ context.Context, endpoints []string) (map[string][]AdjEntry, error) {
		t.Fatal("expander must not run when context is already canceled")
		return nil, nil
	})
	require.ErrorIs(t, err, context.Canceled)
}

func TestResolvePathFuzzy_DeterministicOrderAndCasePrecedence(t *testing.T) {
	// Exact case wins regardless of input slice order.
	for _, paths := range [][]string{
		{"Docs/Spec.md", "docs/spec.md"},
		{"docs/spec.md", "Docs/Spec.md"},
	} {
		got, err := ResolvePathFuzzy(paths, "docs/spec.md")
		require.NoError(t, err)
		require.Equal(t, "docs/spec.md", got)

		// Pure case-insensitive match picks lexicographically smallest deterministically.
		got, err = ResolvePathFuzzy(paths, "DOCS/SPEC.MD")
		require.NoError(t, err)
		require.Equal(t, "Docs/Spec.md", got)
	}

	// Ambiguous substring matches with >5 candidates return the deterministic lexical top 5.
	orderA := []string{"notes/note-00009.md", "notes/note-00002.md", "notes/note-00005.md", "notes/note-00001.md", "notes/note-00007.md", "notes/note-00003.md", "notes/note-00004.md"}
	orderB := []string{"notes/note-00004.md", "notes/note-00003.md", "notes/note-00007.md", "notes/note-00001.md", "notes/note-00005.md", "notes/note-00002.md", "notes/note-00009.md"}
	_, errA := ResolvePathFuzzy(orderA, "note-000")
	_, errB := ResolvePathFuzzy(orderB, "note-000")
	require.Error(t, errA)
	require.Error(t, errB)
	require.Equal(t, errA.Error(), errB.Error())
	require.Contains(t, errA.Error(), "notes/note-00001.md")
	require.Contains(t, errA.Error(), "notes/note-00005.md")
	require.NotContains(t, errA.Error(), "notes/note-00007.md")
}
