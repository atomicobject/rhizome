package notemeta

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// A validation run must name the note it could not read, whichever note a
// worker reaches first, and must never return part of the vault.
func TestBuildNoteLinkSourcesReportsUnreadableNoteBeforeUndecodableOne(t *testing.T) {
	reader := fakeNoteReader{notes: map[string]string{"a.html": "<p>\xff</p>", "c.md": "# C"}, list: []string{"a.html", "b.md", "c.md"}}
	_, err := testIndexer(t).BuildNoteLinkSources(context.Background(), obsidian.VaultDefinition{}, reader)
	require.ErrorIs(t, err, os.ErrNotExist)
	require.ErrorContains(t, err, "read note b.md")

	reader.list = []string{"a.html", "c.md"}
	sources, err := testIndexer(t).BuildNoteLinkSources(context.Background(), obsidian.VaultDefinition{}, reader)
	require.ErrorIs(t, err, ErrProjectionNotCurrent)
	require.Empty(t, sources)
}
