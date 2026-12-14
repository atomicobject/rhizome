package graphindex

import (
	"context"
	"fmt"
	"math/rand"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/graph/algorithms"
	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"

	"github.com/atomicobject/rhizome/pkg/anchors"
)

func TestComputeAnchorPageRank_UsesCallGraph(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "db.sqlite")
	store, err := semdb.Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	now := time.Now().Unix()

	a1 := codeanchor.IntelAnchor{
		AnchorID:    "a1",
		Lang:        "go",
		Kind:        "function",
		Path:        "pkg/foo/a.go",
		Symbol:      "Foo",
		Fingerprint: "fp-a1",
		StartByte:   0, EndByte: 1, StartLine: 1, EndLine: 1,
		UpdatedAt: now,
	}
	a2 := codeanchor.IntelAnchor{
		AnchorID:    "a2",
		Lang:        "go",
		Kind:        "function",
		Path:        "pkg/qux/d.go", // Different path from bmod so both are preserved
		Symbol:      "Bar",
		Fingerprint: "fp-a2",
		StartByte:   0, EndByte: 1, StartLine: 1, EndLine: 1,
		UpdatedAt: now,
	}
	bmod := codeanchor.IntelAnchor{
		AnchorID:    "bmod",
		Lang:        "go",
		Kind:        "module",
		Path:        "pkg/bar/b.go",
		Symbol:      "b.go",
		Fingerprint: "fp-bmod",
		StartByte:   0, EndByte: 1, StartLine: 1, EndLine: 1,
		UpdatedAt: now,
	}
	cmod := codeanchor.IntelAnchor{
		AnchorID:    "cmod",
		Lang:        "go",
		Kind:        "module",
		Path:        "pkg/baz/c.go",
		Symbol:      "c.go",
		Fingerprint: "fp-cmod",
		StartByte:   0, EndByte: 1, StartLine: 1, EndLine: 1,
		UpdatedAt: now,
	}
	require.NoError(t, store.ReplaceIntelCodeFile(ctx, a1.Path, []codeanchor.IntelAnchor{a1}, nil, nil))
	require.NoError(t, store.ReplaceIntelCodeFile(ctx, a2.Path, []codeanchor.IntelAnchor{a2}, nil, nil))
	require.NoError(t, store.ReplaceIntelCodeFile(ctx, bmod.Path, []codeanchor.IntelAnchor{bmod}, []codeanchor.IntelEdge{
		{SrcID: "bmod", DstID: "a1", Kind: "calls"},
		{SrcID: "bmod", DstID: "a2", Kind: "calls"},
	}, nil))
	require.NoError(t, store.ReplaceIntelCodeFile(ctx, cmod.Path, []codeanchor.IntelAnchor{cmod}, []codeanchor.IntelEdge{
		{SrcID: "cmod", DstID: "a1", Kind: "calls"},
	}, nil))

	scores, err := ComputeAnchorPageRank(ctx, store)
	require.NoError(t, err)
	// All 4 anchors participate in the call graph: 2 callers (bmod, cmod) and 2 callees (a1, a2).
	require.Len(t, scores, 4)

	// Higher PageRank should go to Foo (more inbound from the caller file).
	pr := map[string]float64{}
	for _, sc := range scores {
		pr[sc.AnchorID] = sc.PageRank
	}
	require.Greater(t, pr["a1"], pr["a2"])
	require.NotZero(t, pr["a1"])
	require.NotZero(t, pr["a2"])

	// Verify concurrent ComputeDerivedScores produces consistent doc and anchor scores.
	derived, err := ComputeDerivedScores(ctx, store, DocScoresOptions{
		WikilinkOptions: markdownsyntax.DefaultWikilinkOptions,
		VaultRoot:       t.TempDir(),
	})
	require.NoError(t, err)
	require.Len(t, derived.Anchors, 4)
	require.NotEmpty(t, derived.Documents)
}

func TestComputeDensePageRankMatchesAlgorithmsPageRank(t *testing.T) {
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

	want := algorithms.PageRank(adj)
	got := computeDensePageRank(outEdges)
	require.Len(t, got, n)
	for i, name := range names {
		require.InDelta(t, want[name], got[i], 1e-12, "mismatch for %s", name)
	}
}

func TestComputeDerivedScoresPrefersSubstantiveAnchorErrorOverSiblingCancel(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "db.sqlite")
	store, err := semdb.Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	// Populate enough doc edges so ComputeDocScores takes work while anchor query fails.
	tx, err := store.DB().BeginTx(ctx, nil)
	require.NoError(t, err)
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO graph_doc_edges(src_path, dst_path, kind) VALUES (?, ?, 'wikilink')`)
	require.NoError(t, err)
	for i := range 500 {
		_, err := stmt.ExecContext(ctx, fmt.Sprintf("notes/n%03d.md", i), fmt.Sprintf("notes/n%03d.md", (i+1)%500))
		require.NoError(t, err)
	}
	require.NoError(t, stmt.Close())
	require.NoError(t, tx.Commit())

	// Drop intel_code_anchors to force an anchor-side SQL failure while doc scoring runs.
	_, err = store.DB().ExecContext(ctx, `DROP TABLE intel_code_anchors`)
	require.NoError(t, err)

	_, err = ComputeDerivedScores(ctx, store, DocScoresOptions{
		WikilinkOptions: markdownsyntax.DefaultWikilinkOptions,
	})
	require.Error(t, err)
	require.NotErrorIs(t, err, context.Canceled, "substantive anchor SQL failure must not be masked by sibling cancellation")
	require.Contains(t, err.Error(), "intel_code_anchors")
}

func BenchmarkComputeDensePageRank(b *testing.B) {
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
		_ = computeDensePageRank(outEdges)
	}
}
