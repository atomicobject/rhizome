//go:build fts5

package store

import (
	"sync"
	"testing"

	"github.com/atomicobject/rhizome/pkg/indexprogress"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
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
	stop := make(chan struct{})
	var seen []indexprogress.Snapshot
	var reader sync.WaitGroup
	reader.Go(func() {
		for {
			seen = append(seen, tracker.Snapshot())
			select {
			case <-stop:
				return
			default:
			}
		}
	})
	require.NoError(t, store.ApplyOntologyDelta(ctx, delta))
	close(stop)
	reader.Wait()

	total := int64(len(nodes) + len(fields) + len(deps) + len(edges))
	last := tracker.Snapshot()
	require.Equal(t, indexprogress.StepRecords, last.Step)
	require.Equal(t, total, last.Total)
	require.Equal(t, total, last.Done, "rows the write skips still finish")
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
