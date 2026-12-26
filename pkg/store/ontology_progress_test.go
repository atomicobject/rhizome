//go:build fts5

package store

import (
	"fmt"
	"testing"

	"github.com/atomicobject/rhizome/pkg/indexprogress"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
)

// One delta is one transaction, so its progress has to come from the rows.
func TestApplyOntologyDeltaCountsRowsWithinOneWrite(t *testing.T) {
	nodes, fields, deps, edges := ontologyBatchInsertFixture()
	delta := OntologyDelta{FullRebuild: true, Edges: edges, ReadModels: []readmodel.NodeReadModel{{
		FullReplace: true, Nodes: nodes, FieldValues: fields, LinkDependencies: deps,
	}}}
	store, err := Open(currentSchemaTestDBPath(t, "progress.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	require.NoError(t, store.ApplyOntologyDelta(t.Context(), delta), "a write without a run")

	tracker := indexprogress.NewTracker(nil)
	ctx, end := tracker.Begin(t.Context())
	total := int64(len(nodes) + len(fields) + len(deps) + len(edges))
	seen := make([]indexprogress.Snapshot, 0, total)

	// Sample inside the write. The SQLite function and TEMP triggers are connection-local.
	store.db.SetMaxOpenConns(1)
	conn, err := store.db.Conn(ctx)
	require.NoError(t, err)
	require.NoError(t, conn.Raw(func(driverConn any) error {
		return driverConn.(*sqlite3.SQLiteConn).RegisterFunc("sample_progress", func() int {
			seen = append(seen, tracker.Snapshot())
			return 0
		}, false)
	}))
	require.NoError(t, conn.Close())
	for _, table := range []string{"ontology_edges", "ontology_nodes", "ontology_node_field_values", "ontology_node_field_value_dependencies"} {
		_, err := store.db.ExecContext(ctx, fmt.Sprintf(`CREATE TEMP TRIGGER sample_%[1]s BEFORE INSERT ON main.%[1]s
			BEGIN SELECT sample_progress(); END`, table))
		require.NoError(t, err)
	}
	require.NoError(t, store.ApplyOntologyDelta(ctx, delta))

	last := tracker.Snapshot()
	require.Equal(t, indexprogress.StepRecords, last.Step)
	require.Equal(t, total, last.Total)
	require.Equal(t, total, last.Done, "rows the write skips still finish")
	require.Greater(t, len(seen), 1, "compare progress across inserts")
	seen = append(seen, last)
	partial := false
	for i, snapshot := range seen {
		partial = partial || (snapshot.Done > 0 && snapshot.Done < total)
		if i > 0 {
			require.GreaterOrEqual(t, snapshot.Percent, seen[i-1].Percent)
			require.GreaterOrEqual(t, snapshot.Done, seen[i-1].Done)
		}
	}
	require.True(t, partial, "progress advanced inside the transaction")
	end(nil)
	require.Equal(t, indexprogress.StateIdle, tracker.Snapshot().State)
}
