package operations

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

// unlistableReader fails the test if an inventory enumerates the vault.
type unlistableReader struct {
	factReader
	t *testing.T
}

func (r unlistableReader) GetNotesList(obsidian.VaultDefinition) ([]string, error) {
	r.t.Error("inventory enumerated every note")
	return nil, nil
}

func TestInventoriesDistinguishOmittedFromEmptyNoteSelection(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	for name, area := range map[string]string{"one.md": "team0", "two.md": "team1"} {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte("---\ntags: [shared, dept/"+area+"]\narea: "+area+"\n---\n"), 0o644))
	}
	store, err := sqlitefixture.Open(filepath.Join(t.TempDir(), "selection.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	indexer := testkit.NoteMetadataIndexer(t)
	def := obsidian.VaultDefinition{Name: "test", Path: root}
	_, err = indexer.EnsureIndexed(ctx, def, &obsidian.Note{}, store)
	require.NoError(t, err)
	vault := &fixedVault{def: def, name: "test"}

	for name, tc := range map[string]struct {
		notes      []string
		wantShared int
	}{
		"omitted": {notes: nil, wantShared: 2},
		"subset":  {notes: []string{"one.md"}, wantShared: 1},
		"empty":   {notes: []string{}, wantShared: 0},
	} {
		t.Run(name, func(t *testing.T) {
			var tags []TagSummary
			var properties []PropertySummary
			selects := countSQLiteSelectsOnStore(t, ctx, store, func() {
				reader := unlistableReader{factReader: factReader{facts: LazyPersistedNoteFacts(ctx, indexer, store)}, t: t}
				var err error
				tags, err = Tags(vault, reader, TagsOptions{Notes: tc.notes})
				require.NoError(t, err)
				properties, err = Properties(vault, reader, PropertiesOptions{Notes: tc.notes, Only: []string{"area"}, SessionStore: store})
				require.NoError(t, err)
			})
			if tc.wantShared == 0 {
				require.Equal(t, []TagSummary{}, tags)
				require.Equal(t, []PropertySummary{}, properties)
				require.Zero(t, selects, "an empty selection must not query the store")
				return
			}
			require.Contains(t, tags, TagSummary{Name: "shared", IndividualCount: tc.wantShared, AggregateCount: tc.wantShared})
			require.Len(t, properties, 1)
			require.Equal(t, tc.wantShared, properties[0].NoteCount)
			require.Positive(t, selects)
		})
	}
}
