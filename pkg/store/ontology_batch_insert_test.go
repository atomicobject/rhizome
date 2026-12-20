//go:build fts5

package store

import (
	"context"
	"fmt"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/stretchr/testify/require"
)

// Batches hold 36 field values, 45 nodes, 81 edges and 90 dependencies, so
// each fixture spans several statements with duplicates inside and across them.
func ontologyBatchInsertFixture() ([]readmodel.NodeRow, []readmodel.FieldValueRow, []readmodel.LinkDependencyRow, []OntologyEdgeRow) {
	var nodes []readmodel.NodeRow
	for i := range 100 {
		nodes = append(nodes, readmodel.NodeRow{NodeID: fmt.Sprintf("n%d", i%95), NotePath: fmt.Sprintf("n%d.md", i%95), NodeRefJSON: "{}", NodeKind: "NOTE", Title: fmt.Sprintf("v%d", i), UpdatedAt: int64(i)})
	}
	nodes = append(nodes, readmodel.NodeRow{NodeID: " ", NotePath: "skip.md", NodeRefJSON: "{}", NodeKind: "NOTE"})
	var fields []readmodel.FieldValueRow
	for i := range 120 {
		// i%100 repeats conflict keys 100..119 onto rows 0..19, across batch boundaries; i%7 == 3 rows repeat their neighbour.
		key := i % 100
		if i%7 == 3 {
			key = (i - 1) % 100
		}
		fields = append(fields, readmodel.FieldValueRow{NodeID: fmt.Sprintf("n%d", key%95), NotePath: fmt.Sprintf("n%d.md", key%95), FieldName: "status", ValueNorm: fmt.Sprintf("k%d", key), ValueText: fmt.Sprintf("v%d", i), UpdatedAt: int64(i)})
	}
	fields = append(fields, readmodel.FieldValueRow{NodeID: "n1", NotePath: "n1.md", FieldName: ""})
	var deps []readmodel.LinkDependencyRow
	for i := range 200 {
		deps = append(deps, readmodel.LinkDependencyRow{SourceNotePath: fmt.Sprintf("n%d.md", i%150), NodeID: "n0", FieldName: "links", TargetInputNorm: "t", TargetInput: fmt.Sprintf("v%d", i), UpdatedAt: int64(i)})
	}
	deps = append(deps, readmodel.LinkDependencyRow{SourceNotePath: "n1.md", FieldName: "links", TargetInputNorm: " "})
	var edges []OntologyEdgeRow
	for i := range 200 {
		edges = append(edges, OntologyEdgeRow{SrcPath: fmt.Sprintf("n%d.md", i%170), RelationName: "links", DstPath: "dst.md", DstType: "Note", Provenance: "field", UpdatedAt: int64(i), OccurrencesJSON: fmt.Sprintf("[%d]", i)})
	}
	edges = append(edges, OntologyEdgeRow{SrcPath: "n1.md", RelationName: "", DstPath: "dst.md"})
	return nodes, fields, deps, edges
}

func dumpOntologyBatchTable(t *testing.T, store *Store, query string) [][]any {
	t.Helper()
	rows, err := store.db.QueryContext(t.Context(), query)
	require.NoError(t, err)
	defer rows.Close()
	cols, err := rows.Columns()
	require.NoError(t, err)
	var out [][]any
	for rows.Next() {
		row := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range row {
			ptrs[i] = &row[i]
		}
		require.NoError(t, rows.Scan(ptrs...))
		out = append(out, row)
	}
	require.NoError(t, rows.Err())
	return out
}

// Writing all rows at once must leave exactly the rows, values and rowids that
// one single-row statement per input row leaves.
func TestOntologyBatchedInsertsMatchRowByRow(t *testing.T) {
	ctx := t.Context()
	nodes, fields, deps, edges := ontologyBatchInsertFixture()
	write := func(name string, perRow bool) (*Store, int) {
		store, err := Open(currentSchemaTestDBPath(t, name))
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, store.Close()) })
		tx, err := store.db.BeginTx(ctx, nil)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback() }()
		apply := func(n int, insert func(lo, hi int) error) {
			if !perRow {
				require.NoError(t, insert(0, n))
				return
			}
			for i := range n {
				require.NoError(t, insert(i, i+1))
			}
		}
		written := 0
		apply(len(nodes), func(lo, hi int) error { return insertOntologyNodesTx(ctx, tx, nodes[lo:hi]) })
		apply(len(fields), func(lo, hi int) error {
			n, err := insertOntologyNodeFieldValuesTx(ctx, tx, fields[lo:hi])
			written += n
			return err
		})
		apply(len(deps), func(lo, hi int) error { return insertOntologyNodeLinkDependenciesTx(ctx, tx, deps[lo:hi]) })
		apply(len(edges), func(lo, hi int) error { return insertOntologyEdges(ctx, tx, edges[lo:hi]) })
		require.NoError(t, tx.Commit())
		return store, written
	}
	batched, batchedWritten := write("batched.db", false)
	reference, referenceWritten := write("row-by-row.db", true)
	require.Equal(t, len(fields)-1, batchedWritten)
	require.Equal(t, referenceWritten, batchedWritten)
	for _, tc := range []struct {
		query string
		rows  int
	}{
		{"SELECT * FROM ontology_nodes ORDER BY id", 95},
		{"SELECT * FROM ontology_node_field_values ORDER BY id", 89},
		{"SELECT * FROM ontology_node_field_value_dependencies ORDER BY id", 150},
		{"SELECT * FROM ontology_edges ORDER BY src_path, src_node_id, relation_name, dst_path, dst_node_id, provenance", 170},
	} {
		want := dumpOntologyBatchTable(t, reference, tc.query)
		require.Len(t, want, tc.rows, tc.query)
		require.Equal(t, want, dumpOntologyBatchTable(t, batched, tc.query), tc.query)
	}
}

// A failing row in a later statement, or a cancelled context, leaves no part
// of the delta behind.
func TestApplyOntologyDeltaBatchedInsertFailureRollsBack(t *testing.T) {
	ctx := t.Context()
	store := ontologyRebuildStore(t)
	nodes, fields, deps, edges := ontologyBatchInsertFixture()
	delta := OntologyDelta{Edges: edges, ReadModels: []readmodel.NodeReadModel{{FullReplace: true, Nodes: nodes, FieldValues: fields, LinkDependencies: deps}}}
	count := func() [4]int {
		var out [4]int
		for i, table := range []string{"ontology_nodes", "ontology_node_field_values", "ontology_node_field_value_dependencies", "ontology_edges"} {
			require.NoError(t, store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&out[i]))
		}
		return out
	}

	bad := delta
	bad.ReadModels = []readmodel.NodeReadModel{delta.ReadModels[0]}
	bad.ReadModels[0].FieldValues = append(append([]readmodel.FieldValueRow{}, fields...), readmodel.FieldValueRow{NodeID: "n2", NotePath: "n2.md", FieldName: "late", UpdatedAt: -1})
	require.ErrorContains(t, store.ApplyOntologyDelta(ctx, bad), "CHECK constraint failed")
	require.Equal(t, [4]int{}, count())

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorIs(t, store.ApplyOntologyDelta(cancelled, delta), context.Canceled)
	require.Equal(t, [4]int{}, count())

	require.NoError(t, store.ApplyOntologyDelta(ctx, delta))
	require.Equal(t, [4]int{95, 89, 150, 170}, count())
}
