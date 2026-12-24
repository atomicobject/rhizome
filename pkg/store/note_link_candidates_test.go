package store

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStoredLinkCandidatesRetainFoldedExactAndAmbiguousClaimants(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "note-candidates.sqlite"))
	require.NoError(t, err)
	defer store.Close()
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{State: NoteMetadataState{Ready: true, LoadedAt: 1}, Notes: []NoteMetadataRow{{Path: "a/Foo.md"}, {Path: "b/foo.md"}, {Path: "notes/Cafe\u0301.md"}, {Path: "other.md"}}}))
	got, err := store.StoredNoteLinkCandidatePaths(ctx, []string{"FOO", "CAFÉ"})
	require.NoError(t, err)
	require.Equal(t, []string{"a/Foo.md", "b/foo.md", "notes/Cafe\u0301.md"}, got)
}

func TestStoredNoteLinkCandidatesReturnEveryPathAndAliasClaimant(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	alias := func(notePath, text, norm string, ordinal int) NotePropertyValueRow {
		return NotePropertyValueRow{NotePath: notePath, PropertyName: "aliases", Source: NotePropertySourceFrontmatter, ValueText: text, ValueNorm: norm, ValueKind: NotePropertyValueString, IsList: true, ListOrdinal: ordinal}
	}
	inline := alias("other.md", "SPEC-1", "spec-1", 0)
	inline.Source = NotePropertySourceInline
	store := openNoteFixture(t, NoteMetadataSnapshot{
		Notes: []NoteMetadataRow{{Path: "a/one.md"}, {Path: "b/two.md"}, {Path: "notes/v1.2.md"}, {Path: "notes/v1.md"}, {Path: "notes/C#.md"}, {Path: "other.md"}},
		PropertyValues: []NotePropertyValueRow{
			alias("a/one.md", "SPEC-1", "spec-1", 0), alias("a/one.md", "Spec-1", "spec-1", 1), alias("a/one.md", "Unrequested", "unrequested", 2),
			alias("b/two.md", "spec-1", "spec-1", 0), inline,
		},
	})

	paths, aliases, ready, err := store.StoredNoteLinkCandidates(ctx, []string{"v1.2", "notes/C#.md", "One#Heading"}, []string{" Spec-1.MD "})
	require.NoError(t, err)
	require.True(t, ready)
	require.Equal(t, []string{"a/one.md", "b/two.md", "notes/C#.md", "notes/v1.2.md", "notes/v1.md"}, paths)
	require.ElementsMatch(t, []string{"SPEC-1", "Spec-1"}, aliases["a/one.md"])
	require.Equal(t, []string{"spec-1"}, aliases["b/two.md"])
	require.Len(t, aliases, 2)

	paths, aliases, ready, err = store.StoredNoteLinkCandidates(ctx, []string{"missing"}, []string{"missing"})
	require.NoError(t, err)
	require.True(t, ready)
	require.Empty(t, paths)
	require.Empty(t, aliases)

	many := make([]string, 0, 2000)
	for i := range 2000 {
		many = append(many, fmt.Sprintf("missing-%d", i))
	}
	paths, _, _, err = store.StoredNoteLinkCandidates(ctx, append(many, "v1.2"), append(many, "SPEC-1"))
	require.NoError(t, err)
	require.Equal(t, []string{"a/one.md", "b/two.md", "notes/v1.2.md", "notes/v1.md"}, paths)
}

func TestStoredNoteLinkCandidatesReportUnpublishedAndEmptyIndexesNotReady(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "notes.db"))
	require.NoError(t, err)
	defer store.Close()
	for _, state := range []NoteMetadataState{{}, {NotesHash: "empty", LoadedAt: 1, Ready: true}} {
		require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{State: state}))
		_, _, ready, err := store.StoredNoteLinkCandidates(ctx, []string{"a"}, []string{"a"})
		require.NoError(t, err)
		require.False(t, ready)
	}
}
