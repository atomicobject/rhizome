package notemeta

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/noteformat/markdown"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

type retargetingProvider struct {
	markdown.Provider
	retarget func() error
}

func (p retargetingProvider) Project(source noteformat.AuthoredSource) (noteformat.Projection, error) {
	if source.Path() == "notes/a.md" {
		if err := p.retarget(); err != nil {
			return noteformat.Projection{}, err
		}
	}
	return p.Provider.Project(source)
}

// A folder link can move to another folder between two reads of one batch. The
// second read must see the new folder. Not parallel: one worker orders the reads.
func TestLoadNoteSourceSnapshotsFollowsAFolderLinkThatMoved(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	root := t.TempDir()
	at := func(name string) string { return filepath.Join(root, name) }
	for name, content := range map[string]string{".old/a.md": "# A\n", ".old/b.md": "# Old\n", ".new/b.md": "# New\n"} {
		require.NoError(t, os.MkdirAll(filepath.Dir(at(name)), 0o700))
		require.NoError(t, os.WriteFile(at(name), []byte(content), 0o600))
	}
	require.NoError(t, os.Link(at(".old/a.md"), at(".new/a.md")))
	if err := os.Symlink(".old", at("notes")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	require.NoError(t, os.Symlink(".new", at("next")))
	store, err := sqlitefixture.Open(at(".rhizome/db.sqlite"))
	require.NoError(t, err)
	defer store.Close()
	vault, reader := obsidian.VaultDefinition{Path: root, Includes: []string{"notes/*.md"}}, &obsidian.Note{}
	notes := []string{"notes/a.md", "notes/b.md"}
	_, err = testIndexer(t).EnsureIndexed(t.Context(), vault, listedReader{reader, notes}, store)
	require.NoError(t, err)

	formats, err := runtimeForProjector(retargetingProvider{retarget: func() error {
		if err := os.Remove(at("notes")); err != nil {
			return err
		}
		return os.Rename(at("next"), at("notes"))
	}})
	require.NoError(t, err)
	indexer, err := NewIndexer(formats)
	require.NoError(t, err)
	_, err = indexer.LoadNoteSourceSnapshots(t.Context(), vault, reader, store, notes)
	require.ErrorIs(t, err, ErrProjectionNotCurrent)
}

// Discovery follows more links in a row than the operating system does.
func TestNotesMatchPublishedStateReadsANoteBehindManyLinks(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "real.md"), []byte("# Real\n"), 0o600))
	target := "real.md"
	for i := range 65 {
		name := fmt.Sprintf("link%02d", i)
		if i == 64 {
			name = "alias.md"
		}
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		target = name
	}
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	defer store.Close()
	vault, reader := obsidian.VaultDefinition{Path: root, Includes: []string{"alias.md"}}, &obsidian.Note{}
	indexer := testIndexer(t)
	_, err = indexer.EnsureIndexed(t.Context(), vault, reader, store)
	require.NoError(t, err)
	matched, err := indexer.NotesMatchPublishedState(t.Context(), vault, reader, store)
	require.NoError(t, err)
	require.True(t, matched)
}

type listedReader struct {
	*obsidian.Note
	notes []string
}

func (r listedReader) GetNotesList(obsidian.VaultDefinition) ([]string, error) { return r.notes, nil }
