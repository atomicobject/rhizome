package notemeta

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// A validation run must name the note it could not read, whichever note a
// worker reaches first, and must never return part of the vault.
func TestBuildNoteLinkSourcesReportsUnreadableNoteBeforeUndecodableOne(t *testing.T) {
	reader := fakeNoteReader{notes: map[string]string{"a.html": "<p>\xff</p>", "c.md": "# C"}, list: []string{"a.html", "b.md", "c.md"}}
	_, err := testIndexer(t).BuildNoteLinkSources(context.Background(), obsidian.VaultDefinition{}, reader, true)
	require.ErrorIs(t, err, os.ErrNotExist)
	require.ErrorContains(t, err, "read note b.md")

	reader.list = []string{"a.html", "c.md"}
	sources, err := testIndexer(t).BuildNoteLinkSources(context.Background(), obsidian.VaultDefinition{}, reader, true)
	require.ErrorIs(t, err, ErrProjectionNotCurrent)
	require.Empty(t, sources)
}

// Content the index never saw, such as an ignored link target, must still be
// rejected when its structure is invalid.
func TestProjectNoteLinkSourceChecksStructure(t *testing.T) {
	for _, content := range []string{"- a ^dup\n  - b ^dup\n", "- parent\n  ~~~\n  # example\n  ~~~\n  - child\n"} {
		_, err := testIndexer(t).ProjectNoteLinkSource("a.md", content, 1)
		require.ErrorIs(t, err, noteformat.ErrInvalidProjectionFacts)
	}
}
