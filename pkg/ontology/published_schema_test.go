package ontology

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

func savedSchemaText(t *testing.T, root string, store *semdb.Store) string {
	t.Helper()
	publication, err := store.GetOntologyPublication(t.Context())
	require.NoError(t, err)
	schema, err := LoadPublishedSchema(t.Context(), root, store, publication.Saved)
	require.NoError(t, err)
	var text strings.Builder
	for _, file := range schema.Authored {
		text.Write(file.SDL)
	}
	return text.String()
}

func TestPublishedSchemaIsSavedWithItsRows(t *testing.T) {
	const first = "type Project @node(paths: [\"notes/*.md\"]) {\n  name: String!\n}\n"
	setup := func(t *testing.T) (string, *semdb.Store, func() *SyncResult) {
		root := t.TempDir()
		writeOntologyTestConfig(t, root)
		writeOntologySchema(t, root, first)
		writeOntologyNote(t, root, "notes/project.md", "---\ntype: Project\nname: Roadmap\n---\n")
		store, err := semdb.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })
		sync := func() *SyncResult {
			t.Helper()
			result, err := ensureIndexedForTest(t.Context(), testkit.NoteMetadataIndexer(t), obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, store)
			require.NoError(t, err)
			return result
		}
		require.True(t, sync().Rebuilt)
		return root, store, sync
	}
	identity := func(t *testing.T, store *semdb.Store) semdb.OntologySchemaIdentity {
		t.Helper()
		publication, err := store.GetOntologyPublication(t.Context())
		require.NoError(t, err)
		return publication.Saved
	}

	t.Run("compiles to the schema on disk", func(t *testing.T) {
		root, store, _ := setup(t)
		disk, err := ontoschema.LoadSchema(root)
		require.NoError(t, err)
		saved, err := LoadPublishedSchema(t.Context(), root, store, identity(t, store))
		require.NoError(t, err)
		require.Equal(t, disk.SourceHash, saved.SourceHash)
		require.Equal(t, disk.Files, saved.Files)
	})
	t.Run("a current index without one gets it without a rewrite", func(t *testing.T) {
		root, store, sync := setup(t)
		_, err := store.DB().Exec(`DELETE FROM ontology_published_schema`)
		require.NoError(t, err)
		require.Empty(t, identity(t, store))
		require.False(t, sync().Rebuilt)
		require.Equal(t, first, savedSchemaText(t, root, store))
	})
	t.Run("a note edit after a documentation edit saves the new text", func(t *testing.T) {
		root, store, _ := setup(t)
		writeOntologySchema(t, root, "# Projects.\n"+first)
		writeOntologyNote(t, root, "notes/project.md", "---\ntype: Project\nname: Plan\n---\n")
		result, err := syncNoteEditForTest(t.Context(), testkit.NoteMetadataIndexer(t), obsidian.VaultDefinition{Path: root}, store, "notes/project.md")
		require.NoError(t, err)
		require.False(t, result.Rebuilt)
		require.Equal(t, "# Projects.\n"+first, savedSchemaText(t, root, store))
	})
	t.Run("an invalid schema on disk keeps it", func(t *testing.T) {
		root, store, _ := setup(t)
		writeOntologySchema(t, root, "type Project {")
		result, err := syncPublishedPathsForTest(t.Context(), testkit.NoteMetadataIndexer(t), obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, store, nil, nil, nil)
		require.NoError(t, err)
		require.Equal(t, "schema_invalid", result.Issues[0].Code)
		require.Equal(t, first, savedSchemaText(t, root, store))
	})
	t.Run("an unusable copy is no published schema", func(t *testing.T) {
		root, store, _ := setup(t)
		good := identity(t, store)
		load := func(identity semdb.OntologySchemaIdentity) error {
			_, err := LoadPublishedSchema(t.Context(), root, store, identity)
			return err
		}
		require.NoError(t, load(good))
		require.ErrorIs(t, load(semdb.OntologySchemaIdentity{}), ErrNoPublishedSchema)
		older := good
		older.MaterializationVersion--
		_, err := store.DB().Exec(`UPDATE ontology_published_schema SET materialization_version = ?`, older.MaterializationVersion)
		require.NoError(t, err)
		require.ErrorIs(t, load(older), ErrNoPublishedSchema)
		// {"path":"a.graphql","sdl":"type Project {"} no longer compiles.
		_, err = store.DB().Exec(`UPDATE ontology_published_schema SET materialization_version = ?, files_json = '[{"path":"a.graphql","sdl":"dHlwZSBQcm9qZWN0IHs="}]'`, good.MaterializationVersion)
		require.NoError(t, err)
		require.ErrorIs(t, load(good), ErrNoPublishedSchema)
	})
}
