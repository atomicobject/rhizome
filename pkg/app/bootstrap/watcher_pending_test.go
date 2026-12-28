package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/watchhub"
	"github.com/stretchr/testify/require"
)

func TestLiveOwnershipSavedPathsScheduleDerivedWorkFromHints(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "note.md"), []byte("# Original\n"), 0o644))
	w, store := newLiveOwnershipTestWatcher(t, root, obsidian.VaultDefinition{Path: root})
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	runOwnershipBatch(t, w)
	hub, err := watchhub.NewHub(root, watchhub.Options{DisableFSNotify: true, Debounce: time.Millisecond})
	require.NoError(t, err)
	hub.Start(ctx)
	t.Cleanup(func() { require.NoError(t, hub.Close()) })
	w.watchHub = hub
	w.subscribeWatchHub()
	t.Cleanup(w.stopWatchHub)
	require.NoError(t, os.WriteFile(filepath.Join(root, "note.md"), []byte("# Saved\n"), 0o644))
	// The synchronous save has already published metadata before its completion hint.
	prep, err := w.noteMetadataIndexer.PreparePublishedMetadata(ctx, []paths.NotePath{"note.md"}, nil)
	require.NoError(t, err)
	delta, err := w.noteMetadataIndexer.BuildPublishedMetadataDeltaFromPreparation(ctx, w.vaultDef, &obsidian.Note{}, store, prep)
	require.NoError(t, err)
	require.NotNil(t, delta)
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, *delta))
	hub.EmitHintPaths([]string{"note.md"})
	require.Eventually(t, func() bool {
		w.pendingMu.Lock()
		defer w.pendingMu.Unlock()
		return len(w.pendingByRel) > 0
	}, time.Second, time.Millisecond)
	runOwnershipBatch(t, w)
	debt, err := store.PendingDerivedWork(ctx, time.Now(), 100)
	require.NoError(t, err)
	require.NotEmpty(t, debt, "saved path must schedule derived work")
	requireLiveOwnershipCompleted(t, w)
}

func TestWatcherAtomicReplacementKeepsLinksAndRetiresTemporaryPath(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()
	for name, content := range map[string]string{
		"incoming.md": "# Incoming\n[[note]]\n",
		"note.md":     "# Note\n[[old]]\n",
		"temp.md":     "# Replacement\n[[new]]\n",
		"old.md":      "# Old\n",
		"new.md":      "# New\n",
		"other.md":    "# Other\n[[old]]\n",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(content), 0o600))
	}
	w, intel := newLiveOwnershipTestWatcher(t, root, obsidian.VaultDefinition{Path: root, Links: obsidian.LinkTypeBoth})
	t.Cleanup(func() { require.NoError(t, intel.Close()) })
	links := func() [][2]string {
		rows, err := intel.GraphDocEdgesByKind(ctx, store.GraphDocEdgeKindWikilink)
		require.NoError(t, err)
		rels := make([][2]string, 0, len(rows))
		for _, row := range rows {
			rels = append(rels, [2]string{row.SrcPath, row.DstPath})
		}
		return rels
	}
	w.retainWatchEvents(nil, true)
	runOwnershipBatch(t, w)
	requireLiveOwnershipCompleted(t, w)
	require.ElementsMatch(t, [][2]string{{"incoming.md", "note.md"}, {"note.md", "old.md"}, {"temp.md", "new.md"}, {"other.md", "old.md"}}, links())

	require.NoError(t, os.Rename(filepath.Join(root, "temp.md"), filepath.Join(root, "note.md")))
	w.retainHubEvents(ctx, []watchhub.WatchEvent{
		{RelPath: "temp.md", Op: watchhub.OpRemove, Source: watchhub.SourceFSNotify},
		{RelPath: "note.md", Op: watchhub.OpWrite, Source: watchhub.SourceFSNotify},
	})
	runOwnershipBatch(t, w)
	requireLiveOwnershipCompleted(t, w)
	_, epoch := w.health.snapshot()
	require.Equal(t, []LiveDirtyPath{{Path: "note.md", Kind: "modified"}, {Path: "temp.md", Kind: "removed"}}, epoch.DirtyPaths)
	require.ElementsMatch(t, [][2]string{{"incoming.md", "note.md"}, {"note.md", "new.md"}, {"other.md", "old.md"}}, links())
}

func TestWatcherCoalescedRecreationStillResyncsAnUnmatchedRename(t *testing.T) {
	t.Parallel()
	w := &unifiedSemanticWatcher{}
	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{
		{RelPath: "note.md", Op: watchhub.OpCreate | watchhub.OpRemove | watchhub.OpRename},
	})
	dirty, _, _, resync, _, _ := w.takePendingWatchBatch()
	require.Equal(t, watchDirtyRecreated, dirty["note.md"])
	require.True(t, resync)
}

func TestWatcherTriggerReasonsSurviveRetryWithoutFlatteningNewEvents(t *testing.T) {
	t.Parallel()
	w := &unifiedSemanticWatcher{}
	w.retainWatchInputs(map[string]watchDirtyKind{"note.md": watchDirtyModified}, true, map[string]int64{"stale_overflow": 2, "directory_create": 1})
	dirty, _, _, resync, _, reasons := w.takePendingWatchBatch()
	w.retainWatchInputs(map[string]watchDirtyKind{"note.md": watchDirtyRemoved}, true, map[string]int64{"stale_ignore_changed": 1})
	w.restoreWatchInputs(dirty, resync, reasons)
	retried, _, _, resync, _, retained := w.takePendingWatchBatch()
	require.Equal(t, watchDirtyRemoved, retried["note.md"])
	require.True(t, resync)
	require.Equal(t, map[string]int64{"stale_overflow": 2, "directory_create": 1, "stale_ignore_changed": 1}, retained)
	_, _, _, resync, _, retained = w.takePendingWatchBatch()
	require.False(t, resync)
	require.Empty(t, retained)
}

func TestWatcherPendingRetryPreservesNewerChanges(t *testing.T) {
	t.Parallel()
	w := &unifiedSemanticWatcher{}
	w.retainWatchEvents(map[string]watchDirtyKind{"note.md": watchDirtyModified}, false)
	dirty, _, _, _, _, _ := w.takePendingWatchBatch()
	w.retainWatchEvents(map[string]watchDirtyKind{"note.md": watchDirtyRemoved}, true)
	w.restoreWatchInputs(dirty, false, nil)
	retried, _, _, resync, _, _ := w.takePendingWatchBatch()
	require.Equal(t, watchDirtyRemoved, retried["note.md"])
	require.True(t, resync)
}
