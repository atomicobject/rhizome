package ontology

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/stretchr/testify/require"
)

const memoSectionSDL = `type Item implements Section @node(locator: EMBEDDED) {
  id: ID! @field @identifier(preferred: true, derivedSuffix: "ITEM")
}

type Record @node(matches: ["tag:record"]) {
  items: [Item!] @contains(level: H2)
}`

func buildSectionMemoFixture(tb testing.TB, sectionCount int) (*DocumentSnapshot, *ontoschema.Schema, []NodeRef) {
	tb.Helper()
	root := tb.TempDir()
	dir := filepath.Join(root, ".rhizome", "ontology")
	require.NoError(tb, os.MkdirAll(dir, 0o755))
	require.NoError(tb, os.WriteFile(filepath.Join(dir, "schema.graphql"), []byte(memoSectionSDL), 0o644))
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(tb, err)

	var content strings.Builder
	content.WriteString("# Record #record\n")
	for i := 0; i < sectionCount; i++ {
		fmt.Fprintf(&content, "\n## Item %d\nid:: ^item-%d\nBody paragraph for item %d with enough text to mirror a real specification section.\n", i, i, i)
	}
	snapshot, err := BuildDocumentSnapshot("record.md", content.String(), time.Time{})
	require.NoError(tb, err)

	refs := make([]NodeRef, 0, sectionCount)
	var walk func([]*SectionNode)
	walk = func(nodes []*SectionNode) {
		for _, node := range nodes {
			if node == nil {
				continue
			}
			refs = append(refs, NodeRef{NotePath: snapshot.NotePath, NodeID: node.ID, Kind: NodeKindEmbedded})
			walk(node.Children)
		}
	}
	walk(snapshot.Sections)
	return snapshot, schema, refs
}

func BenchmarkProjectBoundNodeFromSnapshot(b *testing.B) {
	for _, sections := range []int{1, 10, 100} {
		b.Run(fmt.Sprintf("sections=%d", sections), func(b *testing.B) {
			snapshot, schema, refs := buildSectionMemoFixture(b, sections)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				fresh, err := BuildDocumentSnapshot(snapshot.NotePath, snapshot.Content, snapshot.ModTime)
				if err != nil {
					b.Fatal(err)
				}
				for _, ref := range refs {
					if _, err := ProjectBoundNodeFromSnapshot(fresh, schema, ref); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}

func TestProjectBoundNodeFromSnapshotPreparesOncePerNoteAndSchema(t *testing.T) {
	for _, sections := range []int{1, 10, 100} {
		t.Run(fmt.Sprintf("sections=%d", sections), func(t *testing.T) {
			snapshot, schema1, refs := buildSectionMemoFixture(t, sections)
			require.Len(t, refs, sections+1, "H1 plus H2 sections")

			for _, ref := range refs {
				projection, err := ProjectBoundNodeFromSnapshot(snapshot, schema1, ref)
				require.NoError(t, err)
				require.NotNil(t, projection)
			}
			require.Equal(t, int64(1), snapshot.memo.prepareCount.Load(), "same schema must prepare once across all sections")

			// A second schema with changed SDL must not reuse the stale preparation.
			root2 := t.TempDir()
			dir2 := filepath.Join(root2, ".rhizome", "ontology")
			require.NoError(t, os.MkdirAll(dir2, 0o755))
			updatedSDL := strings.Replace(memoSectionSDL, `derivedSuffix: "ITEM"`, `derivedSuffix: "ENTRY"`, 1) + "\n# changed\n"
			require.NoError(t, os.WriteFile(filepath.Join(dir2, "schema.graphql"), []byte(updatedSDL), 0o644))
			schema2, err := ontoschema.LoadSchema(root2)
			require.NoError(t, err)
			require.NotEqual(t, schema1.Hash, schema2.Hash)

			for _, ref := range refs {
				projection, err := ProjectBoundNodeFromSnapshot(snapshot, schema2, ref)
				require.NoError(t, err)
				require.NotNil(t, projection)
				if projection.Type != nil && projection.Type.Name == "Item" {
					require.Equal(t, "ENTRY", projection.Type.PreferredIdentifierField().DerivedSuffix)
				}
			}
			require.Equal(t, int64(2), snapshot.memo.prepareCount.Load(), "schema change must trigger exactly one new preparation")

			// Re-projecting under the first schema reuses its memoized preparation.
			for _, ref := range refs {
				projection, err := ProjectBoundNodeFromSnapshot(snapshot, schema1, ref)
				require.NoError(t, err)
				if projection.Type != nil && projection.Type.Name == "Item" {
					require.Equal(t, "ITEM", projection.Type.PreferredIdentifierField().DerivedSuffix)
				}
			}
			require.Equal(t, int64(2), snapshot.memo.prepareCount.Load())
		})
	}
}

func TestDocumentSnapshotConcurrentProjectionAndSourceSpans(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".rhizome", "ontology")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	sdl := `type ActionItem implements Section @node(locator: EMBEDDED) @source(shape: CHECKBOX_ITEM, marker: "#action-item", paths: ["*.md"]) {
  done: Boolean! @field(sourceKind: CHECKBOX)
}
type NoteDoc @node(paths: ["*.md"]) {
  items: [ActionItem!] @contains(shape: CHECKBOX_ITEM, marker: "#action-item")
}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "schema.graphql"), []byte(sdl), 0o644))
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)

	var content strings.Builder
	content.WriteString("# Tasks\n\n")
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&content, "- [ ] Task %d #action-item\n", i)
	}
	snapshot, err := BuildDocumentSnapshot("tasks.md", content.String(), time.Time{})
	require.NoError(t, err)

	refs, err := GlobalSourceNodeRefsFromSnapshot(snapshot, schema)
	require.NoError(t, err)
	require.Len(t, refs, 40)

	// Fresh snapshot for cold concurrent fan-out under -race.
	cold, err := BuildDocumentSnapshot("tasks.md", content.String(), time.Time{})
	require.NoError(t, err)

	var wg sync.WaitGroup
	errs := make(chan error, len(refs)*2)
	for _, ref := range refs {
		ref := ref
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, err := ProjectBoundNodeFromSnapshot(cold, schema, ref); err != nil {
				errs <- err
			}
		}()
		go func() {
			defer wg.Done()
			// Also exercise structural lookup on unanchored source spans concurrently.
			byStructural := NodeRef{NotePath: cold.NotePath, Kind: NodeKindEmbedded, Structural: ref.Structural}
			if _, err := ProjectNodeFromSnapshot(cold, schema, byStructural); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.Equal(t, int64(1), cold.memo.prepareCount.Load(), "concurrent cold readers must prepare the snapshot once")
}

func TestDocumentSnapshotMemoDoesNotCollideOnEmptySchemaHash(t *testing.T) {
	snapshot, _, refs := buildSectionMemoFixture(t, 5)
	schemaA := &ontoschema.Schema{
		Types: map[string]*ontoschema.NoteType{
			"Alpha": {Name: "Alpha", Role: ontoschema.TypeRoleNote},
		},
		DefaultNoteType: "Alpha",
	}
	schemaB := &ontoschema.Schema{
		Types: map[string]*ontoschema.NoteType{
			"Beta": {Name: "Beta", Role: ontoschema.TypeRoleNote},
		},
		DefaultNoteType: "Beta",
	}
	for _, ref := range refs {
		projA, err := ProjectBoundNodeFromSnapshot(snapshot, schemaA, ref)
		require.NoError(t, err)
		require.Equal(t, "Alpha", projA.Assessment.ResolvedType)
	}
	require.Equal(t, int64(1), snapshot.memo.prepareCount.Load())

	for _, ref := range refs {
		projB, err := ProjectBoundNodeFromSnapshot(snapshot, schemaB, ref)
		require.NoError(t, err)
		require.Equal(t, "Beta", projB.Assessment.ResolvedType)
	}
	require.Equal(t, int64(2), snapshot.memo.prepareCount.Load())
}
