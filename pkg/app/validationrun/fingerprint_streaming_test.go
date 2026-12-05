package validationrun

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestDiskNotesMatchStoreStreamsWithBoundedMemory(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(root, ".rhizome", "config.yml"),
		[]byte("notes:\n  includes: ['notes/*.md']\nvalidation:\n  brokenLinks:\n    placeholders: strict\n"),
		0o644,
	))

	// Write 32 notes of 512 KiB each (~16 MiB total vault bytes on disk).
	const (
		noteCount = 32
		noteSize  = 512 * 1024
	)
	notesDir := filepath.Join(root, "notes")
	require.NoError(t, os.MkdirAll(notesDir, 0o755))
	body := strings.Repeat(strings.Repeat("a", 4095)+"\n", noteSize/4096)
	for i := range noteCount {
		content := fmt.Sprintf("# Note %02d\n\n%s", i, body)
		require.NoError(t, os.WriteFile(filepath.Join(notesDir, fmt.Sprintf("n%02d.md", i)), []byte(content), 0o644))
	}

	store := openTestStore(t, root)
	vaultDef := obsidian.VaultDefinition{Path: root, Links: obsidian.LinkTypeBoth}
	meta := testNoteMetadata(t)
	_, err := meta.EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)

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
	const totalVaultBytes = noteCount * noteSize
	// Streaming with reusable worker buffers must allocate far less than the
	// 16 MiB vault size (bound allows worker buffers + path metadata + -race overhead).
	const maxAllowedAlloc = 4 * 1024 * 1024
	require.Less(t, allocated, uint64(maxAllowedAlloc),
		"DiskNotesMatchStore allocated %d bytes for a %d-byte vault; expected streaming bounded below %d bytes",
		allocated, totalVaultBytes, maxAllowedAlloc)
}

func BenchmarkDiskNotesMatchStoreStreaming(b *testing.B) {
	ctx := b.Context()
	root := b.TempDir()
	require.NoError(b, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(b, os.WriteFile(
		filepath.Join(root, ".rhizome", "config.yml"),
		[]byte("notes:\n  includes: ['notes/*.md']\nvalidation:\n  brokenLinks:\n    placeholders: strict\n"),
		0o644,
	))

	const (
		noteCount = 32
		noteSize  = 256 * 1024
	)
	notesDir := filepath.Join(root, "notes")
	require.NoError(b, os.MkdirAll(notesDir, 0o755))
	body := strings.Repeat(strings.Repeat("a", 4095)+"\n", noteSize/4096)
	for i := range noteCount {
		content := fmt.Sprintf("# Note %02d\n\n%s", i, body)
		require.NoError(b, os.WriteFile(filepath.Join(notesDir, fmt.Sprintf("n%02d.md", i)), []byte(content), 0o644))
	}

	store := openTestStore(b, root)
	vaultDef := obsidian.VaultDefinition{Path: root, Links: obsidian.LinkTypeBoth}
	meta := testNoteMetadata(b)
	_, err := meta.EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
	require.NoError(b, err)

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
