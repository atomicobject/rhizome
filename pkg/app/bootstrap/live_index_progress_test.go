package bootstrap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	"github.com/atomicobject/rhizome/pkg/indexprogress"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestWatcherBatchReportsProgressAndItsOutcome(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "note.md"), []byte("# Original\n"), 0o600))
	w, store := newLiveOwnershipTestWatcher(t, root, obsidian.VaultDefinition{Path: root})
	t.Cleanup(func() { _ = store.Close() })

	var during indexprogress.Snapshot
	runBatch := func(outcome error) lane.Handle {
		w.onProcessedPath = func(string) { during = w.progress.Snapshot() }
		w.afterPreparedOwnershipCommit = func(context.Context) error { return outcome }
		w.retainWatchEvents(nil, true)
		handle := w.processOwnershipBatch()
		watcherJobTerminal(t, handle)
		return handle
	}

	require.NoError(t, runBatch(nil).Err())
	require.Equal(t, indexprogress.StateRunning, during.State)
	require.Equal(t, indexprogress.StepRecords, during.Step, "the batch reached the ontology write")
	require.Equal(t, during.Total, during.Done)
	require.Equal(t, indexprogress.StateIdle, w.progress.Snapshot().State)

	require.Error(t, runBatch(errors.New("synthetic write denied")).Err())
	failed := w.progress.Snapshot()
	require.Equal(t, indexprogress.StateFailed, failed.State)
	require.Contains(t, failed.Error, "synthetic write denied")
	require.Empty(t, failed.Step)

	require.NoError(t, runBatch(nil).Err())
	require.Equal(t, indexprogress.StateIdle, w.progress.Snapshot().State, "a later success clears the failure")
}

func TestPreemptedWatcherBatchClearsItsProgress(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "note.md"), []byte("# Original\n"), 0o600))
	w, store := newLiveOwnershipTestWatcher(t, root, obsidian.VaultDefinition{Path: root})
	t.Cleanup(func() { _ = store.Close() })
	entered := make(chan struct{})
	w.afterPreparedOwnershipCommit = func(ctx context.Context) error {
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}
	w.retainWatchEvents(nil, true)
	interrupted := w.processOwnershipBatch()
	<-entered
	require.Equal(t, indexprogress.StateRunning, w.progress.Snapshot().State)
	explicit, _, err := w.lane.Submit(t.Context(), lane.Request{Kind: lane.KindExplicitIndex})
	require.NoError(t, err)
	watcherJobTerminal(t, interrupted)
	watcherJobTerminal(t, explicit)
	require.Equal(t, indexprogress.StateIdle, w.progress.Snapshot().State)
}
