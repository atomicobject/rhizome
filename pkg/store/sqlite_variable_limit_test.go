package store

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/stretchr/testify/require"
)

// SQLite rejects statements that bind more than 32,766 variables. These lists
// exceed it even when each value binds once.
func manyNotePaths(n int) []string {
	paths := make([]string, n)
	for i := range paths {
		paths[i] = fmt.Sprintf("notes/n-%05d.md", i)
	}
	return paths
}

func openVariableLimitStore(t *testing.T, name string) *Store {
	t.Helper()
	store, err := Open(currentSchemaTestDBPath(t, name))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestGraphDocEdgesWithConfidenceForPathsBatchesManyPaths(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openVariableLimitStore(t, "graph-confidence-edges-batches.db")
	paths := manyNotePaths(33000)
	last := paths[len(paths)-1]
	// The first and last notes land in different batches but share one edge.
	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, paths[0], GraphDocEdgeKindWikilink, []string{last, "notes/outside.md"}))
	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, "notes/outside.md", GraphDocEdgeKindWikilink, []string{paths[1]}))

	edges, err := store.GraphDocEdgesWithConfidenceForPaths(ctx, paths)
	require.NoError(t, err)
	require.Equal(t, [][2]string{{paths[0], last}, {paths[0], "notes/outside.md"}, {"notes/outside.md", paths[1]}}, graphDocEdgePairs(edges))

	limited, err := store.GraphDocEdgesWithConfidenceForPathsLimit(ctx, paths, 2)
	require.NoError(t, err)
	require.Equal(t, [][2]string{{paths[0], last}, {paths[0], "notes/outside.md"}}, graphDocEdgePairs(limited))
}

func TestGraphDocEdgesReadmodelBatchesManyPaths(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openVariableLimitStore(t, "graph-readmodel-edges-batches.db")
	paths := manyNotePaths(33000)
	last := paths[len(paths)-1]
	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, paths[0], GraphDocEdgeKindWikilink, []string{last}))
	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, "notes/outside.md", GraphDocEdgeKindWikilink, []string{paths[1]}))

	rows, err := store.GraphDocEdges(ctx, readmodel.GraphDocEdgeQuery{Paths: paths})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Equal(t, readmodel.GraphDocEdgeRow{SrcPath: paths[0], DstPath: last, SourceKind: "note", TargetKind: "note", Kind: "wikilink", Weight: 1, Confidence: "extracted", ConfidenceScore: 1}, rows[0])
	require.Equal(t, [2]string{"notes/outside.md", paths[1]}, [2]string{rows[1].SrcPath, rows[1].DstPath})

	limited, err := store.GraphDocEdges(ctx, readmodel.GraphDocEdgeQuery{Paths: paths, Limit: 1})
	require.NoError(t, err)
	require.Equal(t, rows[:1], limited)
}

func TestOntologyPathDeletesBatchManyPaths(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openVariableLimitStore(t, "ontology-path-deletes-batches.db")
	paths := manyNotePaths(33000)
	for _, edge := range [][2]string{{paths[0], paths[len(paths)-1]}, {"notes/outside.md", paths[1]}, {"notes/outside.md", "notes/kept.md"}, {paths[2], "notes/kept.md"}} {
		_, err := store.db.ExecContext(ctx, `INSERT INTO ontology_edges (src_path, relation_name, dst_path, dst_type, provenance, structural, schema_hash, updated_at) VALUES (?, 'related', ?, 'Note', 'authored', 0, 'h', 1)`, edge[0], edge[1])
		require.NoError(t, err)
	}

	require.NoError(t, store.withWriteTx(ctx, func(tx *sql.Tx) error {
		return deleteOntologyEdgesForSourcesTx(ctx, tx, paths)
	}))
	require.Equal(t, [][2]string{{"notes/outside.md", "notes/kept.md"}, {"notes/outside.md", paths[1]}}, ontologyEdgePairs(t, store))

	require.NoError(t, store.withWriteTx(ctx, func(tx *sql.Tx) error {
		return deleteOntologyForPathsTx(ctx, tx, paths, true)
	}))
	require.Equal(t, [][2]string{{"notes/outside.md", "notes/kept.md"}}, ontologyEdgePairs(t, store))
}

// Every other fixed read and write binds its list in batches; on an empty
// store each one must simply succeed.
func TestStoreListQueriesAcceptMoreValuesThanSQLiteVariables(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openVariableLimitStore(t, "list-queries-batches.db")
	paths := manyNotePaths(33000)
	calls := map[string]func() error{
		"SymbolRefsByPaths":               func() error { _, err := store.SymbolRefsByPaths(ctx, paths); return err },
		"ImportRefsByPaths":               func() error { _, err := store.ImportRefsByPaths(ctx, paths); return err },
		"ModuleDefsByPaths":               func() error { _, err := store.ModuleDefsByPaths(ctx, paths); return err },
		"CalleesForFiles":                 func() error { _, err := store.CalleesForFiles(ctx, paths, 0); return err },
		"CalleesForOwnerFQNs":             func() error { _, err := store.CalleesForOwnerFQNs(ctx, "go", paths, 0); return err },
		"GoDerivedRelationshipsByTargets": func() error { _, err := store.GoDerivedRelationshipsByTargets(ctx, "calls", paths); return err },
		"GraphDocNoteEdgesBySources":      func() error { _, err := store.GraphDocNoteEdgesBySources(ctx, paths); return err },
		"OntologyTypePoliciesForPaths":    func() error { _, err := store.OntologyTypePoliciesForPaths(ctx, paths); return err },
		"MarkCallEdgesStale":              func() error { return store.MarkCallEdgesStale(ctx, paths) },
		"goPackageKeysForSnapshotTx": func() error {
			return store.withWriteTx(ctx, func(tx *sql.Tx) error { _, err := goPackageKeysForSnapshotTx(ctx, tx, paths); return err })
		},
		"goPackageKeysForPathsTx": func() error {
			return store.withWriteTx(ctx, func(tx *sql.Tx) error { _, err := goPackageKeysForPathsTx(ctx, tx, paths); return err })
		},
		"existingAnchorsByLabels": func() error {
			return store.withWriteTx(ctx, func(tx *sql.Tx) error { _, err := existingAnchorsByLabels(ctx, tx, paths); return err })
		},
	}
	for name, call := range calls {
		require.NoError(t, call(), name)
	}
}

func graphDocEdgePairs(edges []GraphDocEdge) [][2]string {
	out := make([][2]string, len(edges))
	for i, edge := range edges {
		out[i] = [2]string{edge.SrcPath, edge.DstPath}
	}
	return out
}

func ontologyEdgePairs(t *testing.T, store *Store) [][2]string {
	t.Helper()
	rows, err := store.db.Query(`SELECT src_path, dst_path FROM ontology_edges ORDER BY src_path, dst_path`)
	require.NoError(t, err)
	defer rows.Close()
	var out [][2]string
	for rows.Next() {
		var pair [2]string
		require.NoError(t, rows.Scan(&pair[0], &pair[1]))
		out = append(out, pair)
	}
	require.NoError(t, rows.Err())
	return out
}
