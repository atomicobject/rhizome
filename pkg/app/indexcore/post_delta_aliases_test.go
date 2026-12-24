package indexcore

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/paths"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/stretchr/testify/require"
)

func TestPostDeltaNoteAliasesIgnoresNonStringValues(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := sqlitefixture.Open(filepath.Join(t.TempDir(), "index.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, sqlite.NoteMetadataSnapshot{
		State: sqlite.NoteMetadataState{Ready: true, LoadedAt: 1},
		Notes: []sqlite.NoteMetadataRow{
			{Path: "notes/existing.md"},
			{Path: "notes/updated.md"},
		},
		PropertyValues: []sqlite.NotePropertyValueRow{
			{
				NotePath:     "notes/existing.md",
				PropertyName: "aliases",
				Source:       sqlite.NotePropertySourceFrontmatter,
				ValueText:    "Keep",
				ValueNorm:    paths.LinkKey("Keep"),
				ValueKind:    sqlite.NotePropertyValueString,
			},
			{
				NotePath:     "notes/existing.md",
				PropertyName: "aliases",
				Source:       sqlite.NotePropertySourceFrontmatter,
				ValueText:    "2023",
				ValueNorm:    "2023",
				ValueKind:    sqlite.NotePropertyValueInt,
			},
		},
	}))

	delta := &notemeta.MetadataDelta{
		Notes: []sqlite.NoteMetadataRow{{Path: "notes/updated.md"}},
		PropertyValues: []sqlite.NotePropertyValueRow{
			{
				NotePath:     "notes/updated.md",
				PropertyName: "aliases",
				Source:       sqlite.NotePropertySourceFrontmatter,
				ValueText:    "2024",
				ValueNorm:    "2024",
				ValueKind:    sqlite.NotePropertyValueInt,
			},
			{
				NotePath:     "notes/updated.md",
				PropertyName: "aliases",
				Source:       sqlite.NotePropertySourceFrontmatter,
				ValueText:    "StringAlias",
				ValueNorm:    paths.LinkKey("StringAlias"),
				ValueKind:    sqlite.NotePropertyValueString,
			},
		},
	}

	got, err := postDeltaNoteAliases(ctx, store, notemeta.PublishedBaseline{}, delta)
	require.NoError(t, err)
	require.Equal(t, map[string][]string{
		"notes/existing.md": {"Keep"},
		"notes/updated.md":  {"StringAlias"},
	}, got)
}
