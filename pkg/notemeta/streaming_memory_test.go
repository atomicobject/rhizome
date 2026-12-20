package notemeta

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestNotesMatchPublishedStateCases(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	noteA := filepath.Join(root, "a.md")
	require.NoError(t, os.WriteFile(noteA, []byte("# A\n"), 0o644))
	vault := obsidian.VaultDefinition{Path: root}
	indexer := testIndexer(t)

	// Unready store never matches.
	matched, err := indexer.NotesMatchPublishedState(ctx, vault, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.False(t, matched)

	_, err = indexer.EnsureIndexed(ctx, vault, &obsidian.Note{}, store)
	require.NoError(t, err)

	// Indexed unchanged vault matches.
	matched, err = indexer.NotesMatchPublishedState(ctx, vault, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.True(t, matched)

	// Mtime-only touch still matches.
	future := time.Now().Add(10 * time.Second)
	require.NoError(t, os.Chtimes(noteA, future, future))
	matched, err = indexer.NotesMatchPublishedState(ctx, vault, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.True(t, matched)

	// Content change mismatches.
	require.NoError(t, os.WriteFile(noteA, []byte("# A edited\n"), 0o644))
	matched, err = indexer.NotesMatchPublishedState(ctx, vault, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.False(t, matched)

	// Restore and verify added/deleted notes mismatch.
	require.NoError(t, os.WriteFile(noteA, []byte("# A\n"), 0o644))
	noteB := filepath.Join(root, "b.md")
	require.NoError(t, os.WriteFile(noteB, []byte("# B\n"), 0o644))
	matched, err = indexer.NotesMatchPublishedState(ctx, vault, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.False(t, matched)
	require.NoError(t, os.Remove(noteB))
	require.NoError(t, os.Remove(noteA))
	matched, err = indexer.NotesMatchPublishedState(ctx, vault, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.False(t, matched)

	// Marking state unready mismatches even after restoring disk.
	require.NoError(t, os.WriteFile(noteA, []byte("# A\n"), 0o644))
	_, err = store.DB().ExecContext(ctx, `UPDATE note_metadata_state SET ready = 0`)
	require.NoError(t, err)
	matched, err = indexer.NotesMatchPublishedState(ctx, vault, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.False(t, matched)
}

func TestStreamingNoteIdentityBoundedAllocation(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	const (
		noteCount = 24
		noteSize  = 512 * 1024
	)
	body := strings.Repeat(strings.Repeat("x", 4095)+"\n", noteSize/4096)
	for i := range noteCount {
		content := fmt.Sprintf("# Note %02d\n\n%s", i, body)
		require.NoError(t, os.WriteFile(filepath.Join(root, fmt.Sprintf("n%02d.md", i)), []byte(content), 0o644))
	}

	vault := obsidian.VaultDefinition{Path: root}
	indexer := testIndexer(t)
	_, err = indexer.EnsureIndexed(ctx, vault, &obsidian.Note{}, store)
	require.NoError(t, err)

	// Warm lazy state before measuring.
	dirty, err := indexer.DiscoverDirtyPaths(ctx, vault, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.Empty(t, dirty.Changed)
	require.Empty(t, dirty.Deleted)

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)

	dirty, err = indexer.DiscoverDirtyPaths(ctx, vault, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.Empty(t, dirty.Changed)
	require.Empty(t, dirty.Deleted)

	matched, err := indexer.NotesMatchPublishedState(ctx, vault, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.True(t, matched)

	runtime.ReadMemStats(&after)
	allocated := after.TotalAlloc - before.TotalAlloc
	const maxAllowedAlloc = 4 * 1024 * 1024
	require.Less(t, allocated, uint64(maxAllowedAlloc),
		"DiscoverDirtyPaths + NotesMatchPublishedState allocated %d bytes for a %d-byte vault",
		allocated, noteCount*noteSize)
}
