package validationrun

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

const streamingNoteCount = 32

func setupStreamingVault(t testing.TB, noteSize int) (obsidian.VaultDefinition, *semdb.Store, notemeta.Indexer) {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(root, ".rhizome", "config.yml"),
		[]byte("notes:\n  includes: ['notes/*.md']\nvalidation:\n  brokenLinks:\n    placeholders: strict\n"),
		0o644,
	))

	notesDir := filepath.Join(root, "notes")
	require.NoError(t, os.MkdirAll(notesDir, 0o755))
	body := strings.Repeat(strings.Repeat("a", 4095)+"\n", noteSize/4096)
	for i := range streamingNoteCount {
		content := fmt.Sprintf("# Note %02d\n\n%s", i, body)
		require.NoError(t, os.WriteFile(filepath.Join(notesDir, fmt.Sprintf("n%02d.md", i)), []byte(content), 0o644))
	}

	store := openTestStore(t, root)
	vaultDef := obsidian.VaultDefinition{Path: root, Links: obsidian.LinkTypeBoth}
	meta := testkit.NoteMetadataIndexer(t)
	_, err := meta.EnsureIndexed(t.Context(), vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	return vaultDef, store, meta
}

func TestDiskNotesMatchStoreStreamsWithBoundedMemory(t *testing.T) {
	ctx := t.Context()
	const noteSize = 512 * 1024
	vaultDef, store, meta := setupStreamingVault(t, noteSize)

	// Warm one call so lazy pools/caches are initialized before measuring.
	matched, err := DiskNotesMatchStore(ctx, meta, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.True(t, matched)

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)

	matched, err = DiskNotesMatchStore(ctx, meta, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.True(t, matched)

	runtime.ReadMemStats(&after)
	allocated := after.TotalAlloc - before.TotalAlloc
	const totalVaultBytes = streamingNoteCount * noteSize
	// Streaming with reusable worker buffers must allocate far less than the
	// 16 MiB vault size (bound allows worker buffers + path metadata + -race overhead).
	const maxAllowedAlloc = 4 * 1024 * 1024
	require.Less(t, allocated, uint64(maxAllowedAlloc),
		"DiskNotesMatchStore allocated %d bytes for a %d-byte vault; expected streaming bounded below %d bytes",
		allocated, totalVaultBytes, maxAllowedAlloc)
}

func BenchmarkDiskNotesMatchStoreStreaming(b *testing.B) {
	ctx := b.Context()
	vaultDef, store, meta := setupStreamingVault(b, 256*1024)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		matched, matchErr := DiskNotesMatchStore(ctx, meta, vaultDef, &obsidian.Note{}, store)
		if matchErr != nil {
			b.Fatal(matchErr)
		}
		if !matched {
			b.Fatal("expected disk notes to match store")
		}
	}
}
