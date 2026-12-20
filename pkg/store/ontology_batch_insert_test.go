//go:build fts5

package store

import (
	"context"
	"fmt"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
)

// Batches hold 36 field values, 45 nodes, 81 edges and 90 dependencies, so
// each fixture spans several statements with duplicates inside and across them.
func ontologyBatchInsertFixture() ([]readmodel.NodeRow, []readmodel.FieldValueRow, []readmodel.LinkDependencyRow, []OntologyEdgeRow) {
	var nodes []readmodel.NodeRow
	// Rows with i%7 == 3 are followed by an adjacent duplicate with a different payload.
	adjacent := func(i int) []int {
		if i%7 == 3 {
			return []int{i, i + 1000}
		}
		return []int{i}
	}
	for i := range 100 {
		for _, v := range adjacent(i) {
			nodes = append(nodes, readmodel.NodeRow{NodeID: fmt.Sprintf("n%d", i%95), NotePath: fmt.Sprintf("n%d.md", i%95), NodeRefJSON: "{}", NodeKind: "NOTE", Title: fmt.Sprintf("v%d", v), UpdatedAt: int64(v)})
		}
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
		for _, v := range adjacent(i) {
			deps = append(deps, readmodel.LinkDependencyRow{SourceNotePath: fmt.Sprintf("n%d.md", i%150), NodeID: "n0", FieldName: "links", TargetInputNorm: "t", TargetInput: fmt.Sprintf("v%d", v), UpdatedAt: int64(v)})
		}
	}
	deps = append(deps, readmodel.LinkDependencyRow{SourceNotePath: "n1.md", FieldName: "links", TargetInputNorm: " "})
	var edges []OntologyEdgeRow
	for i := range 200 {
		for _, v := range adjacent(i) {
			edges = append(edges, OntologyEdgeRow{SrcPath: fmt.Sprintf("n%d.md", i%170), RelationName: "links", DstPath: "dst.md", DstType: "Note", Provenance: "field", UpdatedAt: int64(v), OccurrencesJSON: fmt.Sprintf("[%d]", v)})
		}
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

// A failing row or a cancellation in a later statement leaves the previous
// delta's rows exactly as they were.
func TestApplyOntologyDeltaBatchedInsertFailureRollsBack(t *testing.T) {
	ctx := t.Context()
	store := ontologyRebuildStore(t)
	nodes, fields, deps, edges := ontologyBatchInsertFixture()
	delta := func(suffix string, extra ...readmodel.FieldValueRow) OntologyDelta {
		next := append([]readmodel.FieldValueRow{}, fields...)
		for i := range next {
			next[i].ValueText += suffix
		}
		return OntologyDelta{Edges: edges, ReadModels: []readmodel.NodeReadModel{{FullReplace: true, Nodes: nodes, FieldValues: append(next, extra...), LinkDependencies: deps}}}
	}
	snapshot := func() [][][]any {
		var out [][][]any
		for _, table := range []string{"ontology_nodes", "ontology_node_field_values", "ontology_node_field_value_dependencies", "ontology_edges"} {
			out = append(out, dumpOntologyBatchTable(t, store, "SELECT * FROM "+table+" ORDER BY 1, 2, 3, 4, 5, 6"))
		}
		return out
	}
	require.NoError(t, store.ApplyOntologyDelta(ctx, delta("")))
	before := snapshot()
	require.Equal(t, []int{95, 89, 150, 170}, []int{len(before[0]), len(before[1]), len(before[2]), len(before[3])})

	require.ErrorContains(t, store.ApplyOntologyDelta(ctx, delta("-bad", readmodel.FieldValueRow{NodeID: "n2", NotePath: "n2.md", FieldName: "late", UpdatedAt: -1})), "CHECK constraint failed")
	require.Equal(t, before, snapshot())

	// Cancel from inside the second field-value statement (rows 36..71).
	store.db.SetMaxOpenConns(1)
	cancelled, cancel := context.WithCancel(ctx)
	defer cancel()
	conn, err := store.db.Conn(ctx)
	require.NoError(t, err)
	require.NoError(t, conn.Raw(func(driverConn any) error {
		return driverConn.(*sqlite3.SQLiteConn).RegisterFunc("cancel_ontology_batch", func() int { cancel(); return 0 }, false)
	}))
	require.NoError(t, conn.Close())
	_, err = store.db.ExecContext(ctx, "CREATE TRIGGER cancel_ontology_insert BEFORE INSERT ON ontology_node_field_values WHEN NEW.value_norm = 'k60' BEGIN SELECT cancel_ontology_batch(); END")
	require.NoError(t, err)
	require.ErrorIs(t, store.ApplyOntologyDelta(cancelled, delta("-cancelled")), context.Canceled)
	require.Equal(t, before, snapshot())
}
