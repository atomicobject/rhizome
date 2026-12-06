package noderead

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/noteformat/builtin"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/ontology"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

type pathCountingReader struct {
	*obsidian.Note
	mu       sync.Mutex
	lists    int
	contents map[string]int
}

func newPathCountingReader() *pathCountingReader {
	return &pathCountingReader{
		Note:     &obsidian.Note{},
		contents: make(map[string]int),
	}
}

func (r *pathCountingReader) GetNotesList(vaultDef obsidian.VaultDefinition) ([]string, error) {
	r.mu.Lock()
	r.lists++
	r.mu.Unlock()
	return r.Note.GetNotesList(vaultDef)
}

func (r *pathCountingReader) GetContents(vaultDef obsidian.VaultDefinition, notePath string) (string, error) {
	r.mu.Lock()
	r.contents[notePath]++
	r.mu.Unlock()
	return r.Note.GetContents(vaultDef, notePath)
}

func (r *pathCountingReader) readCount(notePath string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.contents[notePath]
}

func (r *pathCountingReader) listCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lists
}

func TestBuildNotePathCacheUsesStoreWithoutListingDisk(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "specs"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "specs", "main.md"), []byte("---\naliases: [SPEC-MAIN]\n---\n# Main\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "specs", "other.md"), []byte("# Other\n"), 0o644))

	vaultDef := obsidian.VaultDefinition{Path: root}
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	indexer := testNoteMetaIndexer(t)
	_, err = indexer.EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)

	reader := newPathCountingReader()
	scope := NewService(vaultDef, reader, store, nil).NewScope(ScopeOptions{})

	cache, err := scope.notePathCache(ctx)
	require.NoError(t, err)
	require.NotNil(t, cache)
	require.Zero(t, reader.listCount(), "store-backed notePathCache must not walk disk via GetNotesList")

	resolved, ok := cache.ResolveNote("SPEC-MAIN")
	require.True(t, ok)
	require.Equal(t, "specs/main.md", resolved)
	resolved, ok = cache.ResolveNote("other")
	require.True(t, ok)
	require.Equal(t, "specs/other.md", resolved)
}

func TestSubtreeInboundRelationsReadsOnlyBacklinkedAndOverlayNotes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "specs"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "efforts"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "specs", "main.md"), []byte("# Main\n\n### Story A ^story-a\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "specs", "other.md"), []byte("# Other\n\n### Story B ^story-b\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "efforts", "linked-a.md"), []byte("# Linked A\n\nSee [[main#^story-a]].\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "efforts", "linked-b.md"), []byte("# Linked B\n\nSee [[other#^story-b]].\n"), 0o644))
	for i := 0; i < 12; i++ {
		name := fmt.Sprintf("unrelated-%02d.md", i)
		require.NoError(t, os.WriteFile(filepath.Join(root, "efforts", name), []byte(fmt.Sprintf("# Unrelated %d\n\nNo links here.\n", i)), 0o644))
	}

	vaultDef := obsidian.VaultDefinition{Path: root}
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	indexer := testNoteMetaIndexer(t)
	_, err = indexer.EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)

	schema := &ontoschema.Schema{Types: map[string]*ontoschema.NoteType{}, Interfaces: map[string]*ontoschema.InterfaceType{}}
	effortsField := &ontoschema.Field{
		Name:      "efforts",
		Kind:      ontoschema.FieldKindNeighbor,
		TypeName:  "Effort",
		List:      true,
		Direction: ontoschema.NeighborDirectionInbound,
		Scope:     ontoschema.NeighborScopeSubtree,
	}
	schema.Types["UserStory"] = &ontoschema.NoteType{
		Name:   "UserStory",
		Role:   ontoschema.TypeRoleEmbeddedNode,
		Fields: []*ontoschema.Field{effortsField},
		ByName: map[string]*ontoschema.Field{"efforts": effortsField},
	}
	schema.Types["Effort"] = &ontoschema.NoteType{
		Name:   "Effort",
		Role:   ontoschema.TypeRoleNote,
		ByName: map[string]*ontoschema.Field{},
	}

	noteTypes := []semdb.OntologyNoteTypeRow{
		{NotePath: "efforts/linked-a.md", TypeName: "Effort"},
		{NotePath: "efforts/linked-b.md", TypeName: "Effort"},
		{NotePath: "efforts/overlay.md", TypeName: "Effort"},
	}
	for i := 0; i < 12; i++ {
		noteTypes = append(noteTypes, semdb.OntologyNoteTypeRow{
			NotePath: fmt.Sprintf("efforts/unrelated-%02d.md", i),
			TypeName: "Effort",
		})
	}
	require.NoError(t, store.ReplaceOntologySnapshot(ctx, semdb.OntologySnapshot{
		NoteTypes:   noteTypes,
		SchemaState: semdb.OntologySchemaState{SchemaHash: "schema", NotesHash: "notes", LoadedAt: 1, Ready: true},
	}))

	overlay := &ReadOverlay{
		SourceFormat: noteformat.FormatID("markdown"),
		Notes: map[string]ReadOverlayNote{
			"efforts/overlay.md": {Content: "# Overlay\n\nSee [[main#^story-a]].\n"},
		},
		TouchedPaths: []string{"efforts/overlay.md"},
	}

	reader := newPathCountingReader()
	scope := NewService(vaultDef, reader, store, schema).NewScope(ScopeOptions{ReadOverlay: overlay})

	selection, ok := RelationSelectionForField(schema, effortsField)
	require.True(t, ok)

	storyA := ontology.NodeRef{
		NotePath: "specs/main.md",
		Fragment: "^story-a",
		NodeID:   "specs/main.md#^story-a",
		Kind:     ontology.NodeKindEmbedded,
		TypeName: "UserStory",
	}
	selectionA := selection
	selectionA.Sources = []ontology.NodeRef{storyA}
	resultA, err := scope.executeSingleRelationSelection(ctx, selectionA, TraverseLimits{})
	require.NoError(t, err)
	require.Len(t, resultA.Edges, 2)
	gotTargetsA := []string{resultA.Edges[0].Target.NotePath, resultA.Edges[1].Target.NotePath}
	require.ElementsMatch(t, []string{"efforts/linked-a.md", "efforts/overlay.md"}, gotTargetsA)

	require.Zero(t, reader.listCount(), "store-backed inbound subtree relation must not walk disk")
	require.Equal(t, 1, reader.readCount("efforts/linked-a.md"))
	require.Zero(t, reader.readCount("efforts/linked-b.md"), "notes linking only to other targets must not be read")
	require.Zero(t, reader.readCount("efforts/overlay.md"), "overlay-staged notes must use staged content without disk reads")
	for i := 0; i < 12; i++ {
		name := fmt.Sprintf("efforts/unrelated-%02d.md", i)
		require.Zero(t, reader.readCount(name), "unrelated note %s must not be read from disk", name)
	}

	// Second query on the same Scope for a different target must load that target's backlinks.
	storyB := ontology.NodeRef{
		NotePath: "specs/other.md",
		Fragment: "^story-b",
		NodeID:   "specs/other.md#^story-b",
		Kind:     ontology.NodeKindEmbedded,
		TypeName: "UserStory",
	}
	selectionB := selection
	selectionB.Sources = []ontology.NodeRef{storyB}
	resultB, err := scope.executeSingleRelationSelection(ctx, selectionB, TraverseLimits{})
	require.NoError(t, err)
	require.Len(t, resultB.Edges, 1)
	require.Equal(t, "efforts/linked-b.md", resultB.Edges[0].Target.NotePath)
	require.Equal(t, 1, reader.readCount("efforts/linked-b.md"))
	require.Zero(t, reader.listCount())
	for i := 0; i < 12; i++ {
		name := fmt.Sprintf("efforts/unrelated-%02d.md", i)
		require.Zero(t, reader.readCount(name), "unrelated note %s must remain unread", name)
	}
}

func testNoteMetaIndexer(t *testing.T) notemeta.Indexer {
	t.Helper()
	formats, err := builtin.NewRuntime()
	require.NoError(t, err)
	indexer, err := notemeta.NewIndexer(formats)
	require.NoError(t, err)
	return indexer
}
