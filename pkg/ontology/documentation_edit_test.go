package ontology

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

func TestDocumentationEditSavesOnlyTheSchemaText(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
type Project @node(paths: ["notes/*.md"]) {
  "Old name wording."
  name: String!
  "Old next wording."
  next: Project @link(includeBodyLinks: false, includeBacklinks: false)
}
`)
	writeOntologyNote(t, root, "notes/project.md", "---\ntype: Project\nname: Roadmap\nnext: \"[[other]]\"\n---\n")
	writeOntologyNote(t, root, "notes/other.md", "---\ntype: Project\n---\n")
	store, err := semdb.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()
	vault := obsidian.VaultDefinition{Path: root}
	sync := func() *SyncResult {
		t.Helper()
		result, err := ensureIndexedForTest(t.Context(), testkit.NoteMetadataIndexer(t), vault, &obsidian.Note{}, store)
		require.NoError(t, err)
		return result
	}
	describe := func() (field, relation string) {
		t.Helper()
		schema, err := ontoschema.LoadSchema(root)
		require.NoError(t, err)
		assessment, ok, err := NewService(store, schema).Assessment(t.Context(), "notes/project.md")
		require.NoError(t, err)
		require.True(t, ok)
		name, _ := assessment.Field("name")
		next, _ := assessment.Relation("next")
		return name.Description, next.Description
	}
	require.True(t, sync().Rebuilt)
	name, next := describe()
	require.Equal(t, []string{"Old name wording.", "Old next wording."}, []string{name, next})
	writes := func() int64 {
		generation, err := store.WriteGeneration(context.Background())
		require.NoError(t, err)
		return int64(generation)
	}
	before := writes()

	writeOntologySchema(t, root, `# A comment.
type Project @node(paths: ["notes/*.md"]) @guidance(meaning: "Work") {
  "New name wording."
  name: String! @policy(requiresUserConfirmation: true)
  "New next wording."
  next: Project @link(includeBodyLinks: false, includeBacklinks: false)
}
`)
	result := sync()
	require.False(t, result.Rebuilt)
	require.False(t, result.Dirty)
	require.Equal(t, before+1, writes(), "the saved schema is one small write")
	require.Contains(t, savedSchemaText(t, root, store), "New name wording.")
	require.False(t, sync().Rebuilt)
	require.Equal(t, before+1, writes(), "a second sync has nothing to save")
	name, next = describe()
	require.Equal(t, []string{"New name wording.", "New next wording."}, []string{name, next})

	writeOntologySchema(t, root, `
type Project @node(paths: ["notes/*.md"]) {
  name: String! @field(source: "title")
}
`)
	require.True(t, sync().Rebuilt)
}
