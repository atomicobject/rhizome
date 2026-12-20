package bootstrap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestWatcherCancellationBeforeMarkPreservesScope(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, path := range []string{"first.md", "second.md", "untouched.md"} {
		require.NoError(t, os.WriteFile(filepath.Join(root, path), []byte("# Original\n"), 0o600))
	}
	w, store := newLiveOwnershipTestWatcher(t, root, obsidian.VaultDefinition{Path: root})
	t.Cleanup(func() { _ = store.Close() })
	w.retainWatchEvents(nil, true)
	runOwnershipBatch(t, w)

	var blocked atomic.Bool
	blocked.Store(true)
	entered, release := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	w.beforeReconcile = func(ctx context.Context) error {
		if blocked.CompareAndSwap(true, false) {
			close(entered)
			<-release
			return ctx.Err()
		}
		return nil
	}

	require.NoError(t, os.WriteFile(filepath.Join(root, "first.md"), []byte("# Changed first\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "second.md"), []byte("# Changed second\n"), 0o600))
	w.retainInputs(map[string]watchDirtyKind{"first.md": watchDirtyModified, "second.md": watchDirtyModified}, false, nil)

	interrupted := w.processOwnershipBatch()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("watcher batch did not block")
	}
	explicit, _, err := w.lane.Submit(t.Context(), lane.Request{Kind: lane.KindExplicitIndex})
	require.NoError(t, err)
	close(release)
	watcherJobTerminal(t, interrupted)
	require.ErrorIs(t, interrupted.Err(), lane.ErrPreempted)
	watcherJobTerminal(t, explicit)
	unready, err := store.HasUnreadyDerivedWork(t.Context())
	require.NoError(t, err)
	require.False(t, unready, "interruption must precede mark()")
	w.pendingMu.Lock()
	resyncPending := w.pendingResync
	w.pendingMu.Unlock()
	require.False(t, resyncPending, "preemption before mark must restore scoped inputs without forcing resync")

	var processed []string
	w.onProcessedPath = func(path string) { processed = append(processed, path) }
	retry := w.processOwnershipBatch()
	watcherJobTerminal(t, retry)
	require.NoError(t, retry.Err())
	require.ElementsMatch(t, []string{"first.md", "second.md"}, processed, "retry must keep the interrupted scope")
}

func TestWatcherCancellationAfterMarkKeepsCoarseRecovery(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, path := range []string{"changed.md", "untouched.md"} {
		require.NoError(t, os.WriteFile(filepath.Join(root, path), []byte("# Original\n"), 0o600))
	}
	w, store := newLiveOwnershipTestWatcher(t, root, obsidian.VaultDefinition{Path: root})
	t.Cleanup(func() { _ = store.Close() })
	w.retainWatchEvents(nil, true)
	runOwnershipBatch(t, w)
	w.afterPreparedOwnershipCommit = func(ctx context.Context) error {
		priority, err := indexlock.RequestPriority(filepath.Join(root, ".rhizome", "index.lock"))
		if err != nil {
			return err
		}
		defer priority.Close()
		<-ctx.Done()
		return ctx.Err()
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, "changed.md"), []byte("# Changed\n"), 0o600))
	w.retainInputs(map[string]watchDirtyKind{"changed.md": watchDirtyModified}, false, nil)
	interrupted := w.processOwnershipBatch()
	watcherJobTerminal(t, interrupted)
	require.ErrorIs(t, interrupted.Err(), context.Canceled)
	unready, err := store.HasUnreadyDerivedWork(t.Context())
	require.NoError(t, err)
	require.True(t, unready)
	w.afterPreparedOwnershipCommit = nil
	var processed []string
	w.onProcessedPath = func(path string) { processed = append(processed, path) }
	retry := w.processOwnershipBatch()
	watcherJobTerminal(t, retry)
	require.NoError(t, retry.Err())
	require.ElementsMatch(t, []string{"changed.md", "untouched.md"}, processed)
}

func TestWatcherStructuralErrorsStillTriggerFullResync(t *testing.T) {
	t.Parallel()
	for _, failure := range []error{errors.New("synthetic structural failure"), context.Canceled, context.DeadlineExceeded} {
		t.Run(failure.Error(), func(t *testing.T) {
			root := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(root, "note.md"), []byte("# Original\n"), 0o600))
			w, store := newLiveOwnershipTestWatcher(t, root, obsidian.VaultDefinition{Path: root})
			t.Cleanup(func() { _ = store.Close() })
			w.afterPreparedOwnershipCommit = func(ctx context.Context) error {
				require.NoError(t, ctx.Err(), "the batch context is still live")
				return failure
			}
			w.retainInputs(map[string]watchDirtyKind{"note.md": watchDirtyModified}, false, nil)
			failed := w.processOwnershipBatch()
			watcherJobTerminal(t, failed)
			require.ErrorIs(t, failed.Err(), failure)
			w.pendingMu.Lock()
			resyncPending := w.pendingResync
			batchFailedCount := w.pendingReasons["batch_failed"]
			w.pendingMu.Unlock()
			require.True(t, resyncPending, "every non-batch-cancellation error retains full resync for retry")
			require.Equal(t, int64(1), batchFailedCount)
		})
	}
}
