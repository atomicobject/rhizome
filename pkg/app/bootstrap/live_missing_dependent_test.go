package bootstrap

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

// A linking note can leave disk before its own event arrives. The batch that
// needed it fails, and the next one rescans the vault without help.
func TestLiveOwnership_CreateRecoversWhenLinkingNoteIsAlreadyGone(t *testing.T) {
	t.Parallel()
	start := func(notes map[string]string) (string, *unifiedSemanticWatcher, func() any) {
		root := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
		for name, body := range notes {
			require.NoError(t, os.WriteFile(filepath.Join(root, "notes", name), []byte(body), 0o644))
		}
		w, store := newLiveOwnershipTestWatcher(t, root, obsidian.VaultDefinition{Root: root, Includes: []string{"notes/*.md"}})
		t.Cleanup(func() { _ = store.Close() })
		w.retainInputs(nil, true, nil)
		runWatcherBatch(t, w)
		return root, w, func() any {
			paths, err := store.CurrentNoteMetadataPaths(t.Context())
			require.NoError(t, err)
			edges, err := store.GraphDocNoteEdgesForPaths(t.Context(), paths)
			require.NoError(t, err)
			sources, err := store.NoteLinkInputSources(t.Context(), []string{"created"})
			require.NoError(t, err)
			return []any{paths, edges, sources}
		}
	}
	const linked, created = "# Reader\nSee [[created]].\n", "# Created\n"
	root, w, got := start(map[string]string{"waiting.md": linked, "reader.md": linked})
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes/created.md"), []byte(created), 0o644))
	require.NoError(t, os.Remove(filepath.Join(root, "notes/waiting.md")))

	w.retainInputs(map[string]watchDirtyKind{"notes/created.md": watchDirtyModified}, false, nil)
	failed := w.processOwnershipBatch()
	require.NotNil(t, failed)
	watcherJobTerminal(t, failed)
	require.Error(t, failed.Err())
	require.True(t, w.hasPendingWork(), "the next tick must retry")
	runWatcherBatch(t, w)
	_, _, want := start(map[string]string{"reader.md": linked, "created.md": created})
	require.Equal(t, want(), got(), "the retry publishes the created note")

	w.retainInputs(map[string]watchDirtyKind{"notes/waiting.md": watchDirtyRemoved}, false, nil)
	runWatcherBatch(t, w)
	require.Equal(t, want(), got(), "after the late event")
}
