package notemeta

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/noteformat/markdown"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// A validation run must name the note it could not read, whichever note a
// worker reaches first, and must never return part of the vault.
func TestBuildNoteLinkSourcesReportsUnreadableNoteBeforeUndecodableOne(t *testing.T) {
	reader := fakeNoteReader{notes: map[string]string{"a.html": "<p>\xff</p>", "c.md": "# C"}, list: []string{"a.html", "b.md", "c.md"}}
	_, err := testIndexer(t).BuildNoteLinkSources(context.Background(), obsidian.VaultDefinition{}, reader, nil)
	require.ErrorIs(t, err, os.ErrNotExist)
	require.ErrorContains(t, err, "read note b.md")

	reader.list = []string{"a.html", "c.md"}
	sources, err := testIndexer(t).BuildNoteLinkSources(context.Background(), obsidian.VaultDefinition{}, reader, nil)
	require.ErrorIs(t, err, ErrProjectionNotCurrent)
	require.Empty(t, sources)
}

// invalidStructureProjector is Markdown whose full projection breaks the
// structure rules, while its link projection stays valid.
type invalidStructureProjector struct{ markdown.Provider }

func (p invalidStructureProjector) Project(source noteformat.AuthoredSource) (noteformat.Projection, error) {
	projection, err := p.Provider.Project(source)
	if err == nil {
		projection.Facts.Structure.Owners[0].Range.Range.EndByte = 0
	}
	return projection, err
}

func invalidStructureIndexer(t *testing.T) Indexer {
	t.Helper()
	runtime, err := runtimeForProjector(invalidStructureProjector{})
	require.NoError(t, err)
	indexer, err := NewIndexer(runtime)
	require.NoError(t, err)
	return indexer
}

// Content the index never saw, such as an ignored link target, must still be
// rejected when its structure is invalid.
func TestProjectNoteLinkSourceChecksStructure(t *testing.T) {
	_, err := invalidStructureIndexer(t).ProjectNoteLinkSource("a.md", "- a\n", 1)
	require.ErrorIs(t, err, noteformat.ErrInvalidProjectionFacts)
}

// Only bytes the index accepted may skip the structural parse. The invalid note
// stands in for an accepted one here, to show which projection ran.
func TestBuildNoteLinkSourcesSkipsStructureOnlyForAcceptedBytes(t *testing.T) {
	content := "- a\n"
	indexer := invalidStructureIndexer(t)
	reader := fakeNoteReader{notes: map[string]string{"a.md": content}}
	sum := sha256.Sum256([]byte(content))
	sources, err := indexer.BuildNoteLinkSources(t.Context(), obsidian.VaultDefinition{}, reader, map[string]string{"a.md": hex.EncodeToString(sum[:])})
	require.NoError(t, err)
	require.Len(t, sources, 1)
	for name, accepted := range map[string]map[string]string{"edited since": {"a.md": "other"}, "never indexed": nil} {
		_, err := indexer.BuildNoteLinkSources(t.Context(), obsidian.VaultDefinition{}, reader, accepted)
		require.ErrorIs(t, err, noteformat.ErrInvalidProjectionFacts, name)
	}
}
