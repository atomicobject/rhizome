package notemeta_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

type countedStore struct {
	notemeta.Store
	rows int
}

func (s *countedStore) CurrentNoteMetadataRowsByPaths(ctx context.Context, paths []string) (map[string]notemeta.MetadataRow, error) {
	s.rows += len(paths)
	return s.Store.CurrentNoteMetadataRowsByPaths(ctx, paths)
}

func TestInventoryFollowsPublishedDeltasAndRereadsOnlyEditedNotes(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	write := func(rel, content string) {
		require.NoError(t, os.WriteFile(filepath.Join(root, rel), []byte(content), 0o644))
	}
	for _, note := range []string{"a", "b", "c", "d"} {
		write(note+".md", "# "+note+"\n")
	}
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	indexer, vault, reader := testkit.NoteMetadataIndexer(t), obsidian.VaultDefinition{Path: root}, &obsidian.Note{}
	_, err = indexer.EnsureIndexed(ctx, vault, reader, store)
	require.NoError(t, err)

	counted := &countedStore{Store: store}
	inventory := notemeta.NewInventory(counted)
	publish := func(changed, deleted []string) {
		t.Helper()
		delta, err := indexer.BuildPathDelta(ctx, vault, reader, inventory, changed, deleted)
		require.NoError(t, err)
		require.NoError(t, store.ApplyNoteMetadataDelta(ctx, *delta))
		require.NoError(t, inventory.Published(ctx, *delta))
	}
	requireCurrent := func() {
		t.Helper()
		paths, err := store.CurrentNoteMetadataPaths(ctx)
		require.NoError(t, err)
		got, err := inventory.CurrentNoteMetadataPaths(ctx)
		require.NoError(t, err)
		require.Equal(t, paths, got)
		rows, err := store.CurrentNoteMetadataRowsByPaths(ctx, paths)
		require.NoError(t, err)
		gotRows, err := inventory.CurrentNoteMetadataRowsByPaths(ctx, paths)
		require.NoError(t, err)
		require.Equal(t, rows, gotRows)
		aliases, err := store.CurrentNoteAliases(ctx)
		require.NoError(t, err)
		gotAliases, err := inventory.CurrentNoteAliases(ctx)
		require.NoError(t, err)
		require.Equal(t, aliases, gotAliases)
	}

	write("a.md", "# a\nedited\n")
	publish([]string{"a.md"}, nil)
	_, err = indexer.LoadNoteSourceSnapshots(ctx, vault, reader, inventory, []string{"a.md"})
	require.NoError(t, err)
	require.Equal(t, 4+1, counted.rows, "one read of the vault, then the edited note")
	requireCurrent()

	write("b.md", "---\naliases: [bee]\n---\n# b\n")
	publish([]string{"b.md"}, nil)
	requireCurrent()
	write("b.md", "---\naliases: [bee, buzz]\n---\n# b\n")
	publish([]string{"b.md"}, nil)
	requireCurrent()
	write("b.md", "---\naliases: [buzz, bee]\n---\n# b\n")
	publish([]string{"b.md"}, nil)
	requireCurrent()
	write("e.md", "# e\n")
	require.NoError(t, os.Remove(filepath.Join(root, "c.md")))
	publish([]string{"e.md"}, []string{"c.md"})
	requireCurrent()
}
