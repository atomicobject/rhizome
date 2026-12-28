package validationrun

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

// changingReader writes a note right after the checks list or read the notes.
type changingReader struct {
	obsidian.Note
	afterList, afterRead func()
}

func (r *changingReader) GetNotesList(vault obsidian.VaultDefinition) ([]string, error) {
	listed, err := r.Note.GetNotesList(vault)
	r.afterList()
	return listed, err
}

func (r *changingReader) GetContents(vault obsidian.VaultDefinition, path string) (string, error) {
	content, err := r.Note.GetContents(vault, path)
	r.afterRead()
	return content, err
}

// A check can follow a link to a note that is newer than the captured sources,
// so a run is published only when the notes on disk still match the index.
func TestIndexValidationSnapshotRejectsNotesChangedWhileChecksRun(t *testing.T) {
	for name, target := range map[string]string{"added": "b.md", "edited": "a.md"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			require.NoError(t, writeFixtureFiles(root, map[string]string{"a.md": "# A\n\n[[b]]\n"}))
			store := openTestStore(t, root)
			vaultDef := obsidian.VaultDefinition{Path: root, Links: obsidian.LinkTypeBoth}
			meta := testkit.NoteMetadataIndexer(t)
			_, err := meta.EnsureIndexed(t.Context(), vaultDef, &obsidian.Note{}, store)
			require.NoError(t, err)
			runtime, err := ontologytest.Publish(t.Context(), meta, vaultDef, &obsidian.Note{}, store)
			require.NoError(t, err)
			prepared, err := Prepare(vaultDef, meta, nil, 500, nil)
			require.NoError(t, err)
			change := func() { require.NoError(t, os.WriteFile(filepath.Join(root, target), []byte("# B\n"), 0o600)) }
			reader := &changingReader{afterList: func() {}, afterRead: func() {}}
			if name == "added" {
				reader.afterList = change
			} else {
				reader.afterRead = change
			}
			prepared.RunContext.NoteReader = reader
			_, _, err = IndexValidationSnapshotWithFingerprint(t.Context(), meta, vaultDef, runtime, nil, 500, nil, &prepared, nil)
			require.ErrorIs(t, err, ErrValidationInputsChanged)
		})
	}
}
