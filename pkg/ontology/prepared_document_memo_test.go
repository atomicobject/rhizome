package ontology

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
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

			var shared1 *PreparedDocument
			for _, ref := range refs {
				projection, err := ProjectBoundNodeFromSnapshot(snapshot, schema1, ref)
				require.NoError(t, err)
				require.NotNil(t, projection)
				if shared1 == nil {
					shared1 = snapshot.memo.prepared
					require.NotNil(t, shared1)
				} else {
					require.Same(t, shared1, snapshot.memo.prepared, "same schema must reuse memoized preparation across all sections")
				}
				require.Same(t, shared1.preparedDocumentCore, projection.Prepared.preparedDocumentCore)
			}

			// Warm Prepare returns an independent handle sharing the memoized core with minimal allocations.
			warmAllocs := testing.AllocsPerRun(50, func() {
				prepared, err := snapshot.Prepare(schema1)
				if err != nil || prepared == nil || prepared.preparedDocumentCore != shared1.preparedDocumentCore {
					t.Fatalf("unexpected warm prepare result: err=%v", err)
				}
			})
			require.LessOrEqual(t, warmAllocs, 4.0, "warm Prepare must only allocate the lightweight caller handle")

			// A second schema with changed SDL must replace the single memo slot and not reuse stale preparation.
			root2 := t.TempDir()
			dir2 := filepath.Join(root2, ".rhizome", "ontology")
			require.NoError(t, os.MkdirAll(dir2, 0o755))
			updatedSDL := strings.Replace(memoSectionSDL, `derivedSuffix: "ITEM"`, `derivedSuffix: "ENTRY"`, 1) + "\n# changed\n"
			require.NoError(t, os.WriteFile(filepath.Join(dir2, "schema.graphql"), []byte(updatedSDL), 0o644))
			schema2, err := ontoschema.LoadSchema(root2)
			require.NoError(t, err)
			require.NotEqual(t, schema1.Hash, schema2.Hash)

			var shared2 *PreparedDocument
			for _, ref := range refs {
				projection, err := ProjectBoundNodeFromSnapshot(snapshot, schema2, ref)
				require.NoError(t, err)
				require.NotNil(t, projection)
				if shared2 == nil {
					shared2 = snapshot.memo.prepared
					require.NotSame(t, shared1, shared2, "schema change must build a new preparation")
				} else {
					require.Same(t, shared2, snapshot.memo.prepared, "updated schema must reuse its memoized preparation across all sections")
				}
				if projection.Type != nil && projection.Type.Name == "Item" {
					require.Equal(t, "ENTRY", projection.Type.PreferredIdentifierField().DerivedSuffix)
				}
			}

			// Returning to schema1 replaces the single slot cleanly and restores schema1's projections.
			var shared3 *PreparedDocument
			for _, ref := range refs {
				projection, err := ProjectBoundNodeFromSnapshot(snapshot, schema1, ref)
				require.NoError(t, err)
				if shared3 == nil {
					shared3 = snapshot.memo.prepared
					require.NotSame(t, shared2, shared3)
				} else {
					require.Same(t, shared3, snapshot.memo.prepared)
				}
				if projection.Type != nil && projection.Type.Name == "Item" {
					require.Equal(t, "ITEM", projection.Type.PreferredIdentifierField().DerivedSuffix)
				}
			}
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
	cores := make(chan *preparedDocumentCore, len(refs)*2)
	for _, ref := range refs {
		ref := ref
		wg.Add(2)
		go func() {
			defer wg.Done()
			proj, err := ProjectBoundNodeFromSnapshot(cold, schema, ref)
			if err != nil {
				errs <- err
				return
			}
			cores <- proj.Prepared.preparedDocumentCore
		}()
		go func() {
			defer wg.Done()
			// Also exercise structural lookup on unanchored source spans concurrently.
			byStructural := NodeRef{NotePath: cold.NotePath, Kind: NodeKindEmbedded, Structural: ref.Structural}
			proj, err := ProjectNodeFromSnapshot(cold, schema, byStructural)
			if err != nil {
				errs <- err
				return
			}
			cores <- proj.Prepared.preparedDocumentCore
		}()
	}
	wg.Wait()
	close(errs)
	close(cores)
	for err := range errs {
		require.NoError(t, err)
	}
	require.NotNil(t, cold.memo.prepared)
	expectedCore := cold.memo.prepared.preparedDocumentCore
	observed := 0
	for core := range cores {
		require.Same(t, expectedCore, core, "concurrent cold readers must share one prepared core")
		observed++
	}
	require.Equal(t, len(refs)*2, observed)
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
	var preparedA *PreparedDocument
	for _, ref := range refs {
		projA, err := ProjectBoundNodeFromSnapshot(snapshot, schemaA, ref)
		require.NoError(t, err)
		require.Equal(t, "Alpha", projA.Assessment.ResolvedType)
		if preparedA == nil {
			preparedA = snapshot.memo.prepared
		} else {
			require.Same(t, preparedA, snapshot.memo.prepared)
		}
	}

	var preparedB *PreparedDocument
	for _, ref := range refs {
		projB, err := ProjectBoundNodeFromSnapshot(snapshot, schemaB, ref)
		require.NoError(t, err)
		require.Equal(t, "Beta", projB.Assessment.ResolvedType)
		if preparedB == nil {
			preparedB = snapshot.memo.prepared
			require.NotSame(t, preparedA, preparedB)
		} else {
			require.Same(t, preparedB, snapshot.memo.prepared)
		}
	}
}

func TestDocumentSnapshotConcurrentBindAndReadRaceFree(t *testing.T) {
	t.Run("markdown without records", func(t *testing.T) {
		schema := recordFixtureSchema(t, `type Evidence @node(paths:["evidence/*.md"]){aoId:String @field(source:"id")}
type Row @node(locator:EMBEDDED) @source(shape:RECORD,paths:["*.native"],select:"rows",key:{field:"id"},title:["id"],space:"alpha",logicalKind:"row"){
 refs:[String!] @field(path:"refs") @references(to:["Evidence"],targetKey:"aoId",mode:STRICT,values:ELEMENTS,edge:{name:"evidenced-by"})
}`)
		snapshot, err := BuildDocumentSnapshot("evidence/source.md", "---\nid: a-Key\n---\n# Evidence\n", time.Time{})
		require.NoError(t, err)

		var wg sync.WaitGroup
		errs := make(chan error, 64)
		for g := 0; g < 8; g++ {
			wg.Add(3)
			go func() {
				defer wg.Done()
				for i := 0; i < 20; i++ {
					host, err := PrepareDocument(recordFixtureRoot(t, "model.native", map[string]any{"rows": []any{map[string]any{"id": "M", "refs": []any{"a-Key"}}}}), schema)
					if err != nil {
						errs <- err
						return
					}
					evidence, err := snapshot.Prepare(schema)
					if err != nil {
						errs <- err
						return
					}
					BindRecordDocuments(host, evidence)
					if len(host.records[0].projection.Fields["refs"].ReferenceTargets) != 1 {
						errs <- fmt.Errorf("expected bound reference target")
						return
					}
				}
			}()
			go func() {
				defer wg.Done()
				for i := 0; i < 20; i++ {
					prepared, err := snapshot.Prepare(schema)
					if err != nil {
						errs <- err
						return
					}
					_ = prepared.Diagnostics()
					if _, err := prepared.Nodes(); err != nil {
						errs <- err
						return
					}
				}
			}()
			go func() {
				defer wg.Done()
				for i := 0; i < 20; i++ {
					proj, err := ProjectNodeFromSnapshot(snapshot, schema, NodeRef{NotePath: snapshot.NotePath, Kind: NodeKindNote})
					if err != nil {
						errs <- err
						return
					}
					_ = proj.Prepared.Diagnostics()
					if err := proj.Prepared.ApplyIndexedRecordContext(nil); err != nil {
						errs <- err
						return
					}
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			require.NoError(t, err)
		}
	})

	t.Run("markdown with records isolates copy-on-bind state", func(t *testing.T) {
		schema := recordFixtureSchema(t, `type Document @node(default: true) { status: String }
type Target @node(paths: ["targets/*.md"]) { key: String @field(source: "id") }
type Row @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["records/*.md"], select: "rows", key: null, title: ["$key"], space: "alpha", logicalKind: "row") {
 refs: [String!] @field(path: "refs") @references(to: ["Target"], targetKey: "key", mode: STRICT, values: ELEMENTS, edge: {name: "cites"})
}`)
		root := recordFixtureRoot(t, "records/host.md", map[string]any{
			"rows": []any{map[string]any{"refs": []any{"t-1"}}},
		})
		root.Format = "markdown"
		root.RawSource = []byte("# Host\n")
		snapshot, err := BuildMarkdownDocumentSnapshot(root)
		require.NoError(t, err)

		targetSnap, err := BuildDocumentSnapshot("targets/one.md", "---\nid: t-1\n---\n# Target\n", time.Time{})
		require.NoError(t, err)

		// Capture an indexed row so ApplyIndexedRecordContext can be exercised concurrently too.
		seed, err := snapshot.Prepare(schema)
		require.NoError(t, err)
		require.Len(t, seed.records, 1)
		seedRefJSON, err := json.Marshal(seed.records[0].projection.Ref)
		require.NoError(t, err)
		restoredIdentity := seed.records[0].identity
		restoredIdentity.LogicalKey = "99"
		restoredJSON, err := json.Marshal(restoredIdentity)
		require.NoError(t, err)
		contextRows := []readmodel.NodeRow{{
			NotePath:    snapshot.NotePath,
			SchemaHash:  schema.Hash,
			NodeRefJSON: string(seedRefJSON),
			RecordJSON:  string(restoredJSON),
		}}

		sharedBase := snapshot.memo.prepared
		require.NotNil(t, sharedBase)
		require.Empty(t, sharedBase.Diagnostics())

		var wg sync.WaitGroup
		errs := make(chan error, 64)
		for g := 0; g < 6; g++ {
			wg.Add(4)
			// Binder with target present -> resolves cleanly with zero diagnostics.
			go func() {
				defer wg.Done()
				for i := 0; i < 15; i++ {
					doc, err := snapshot.Prepare(schema)
					if err != nil {
						errs <- err
						return
					}
					target, err := targetSnap.Prepare(schema)
					if err != nil {
						errs <- err
						return
					}
					BindRecordDocuments(doc, target)
					if doc.preparedDocumentCore != sharedBase.preparedDocumentCore {
						errs <- fmt.Errorf("copy-on-bind must keep immutable core shared")
						return
					}
					if len(doc.Diagnostics()) != 0 {
						errs <- fmt.Errorf("expected 0 diagnostics when target present, got %d", len(doc.Diagnostics()))
						return
					}
					if len(doc.records[0].projection.Fields["refs"].ReferenceTargets) != 1 {
						errs <- fmt.Errorf("expected resolved reference target")
						return
					}
				}
			}()
			// Binder without target -> produces record_reference_unresolved without affecting other callers.
			go func() {
				defer wg.Done()
				for i := 0; i < 15; i++ {
					doc, err := snapshot.Prepare(schema)
					if err != nil {
						errs <- err
						return
					}
					BindRecordDocuments(doc)
					diags := doc.Diagnostics()
					if len(diags) != 1 || diags[0].Code != "record_reference_unresolved" {
						errs <- fmt.Errorf("expected 1 unresolved diagnostic, got %+v", diags)
						return
					}
					if len(doc.records[0].projection.Fields["refs"].ReferenceTargets) != 0 {
						errs <- fmt.Errorf("expected 0 reference targets when unbound")
						return
					}
				}
			}()
			// Pure concurrent reader.
			go func() {
				defer wg.Done()
				for i := 0; i < 15; i++ {
					doc, err := snapshot.Prepare(schema)
					if err != nil {
						errs <- err
						return
					}
					if len(doc.Diagnostics()) != 0 {
						errs <- fmt.Errorf("unbound reader saw mutated diagnostics: %+v", doc.Diagnostics())
						return
					}
					nodes, err := doc.Nodes()
					if err != nil {
						errs <- err
						return
					}
					for _, node := range nodes {
						if node.Prepared != doc {
							errs <- fmt.Errorf("node.Prepared must point to caller handle")
							return
						}
					}
				}
			}()
			// Concurrent ApplyIndexedRecordContext mutator.
			go func() {
				defer wg.Done()
				for i := 0; i < 15; i++ {
					doc, err := snapshot.Prepare(schema)
					if err != nil {
						errs <- err
						return
					}
					if err := doc.ApplyIndexedRecordContext(contextRows); err != nil {
						errs <- err
						return
					}
					if doc.records[0].identity.LogicalKey != "99" {
						errs <- fmt.Errorf("expected restored logical key 99, got %q", doc.records[0].identity.LogicalKey)
						return
					}
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			require.NoError(t, err)
		}
		// Shared memoized base must remain untouched after all concurrent binders finished.
		require.Empty(t, sharedBase.Diagnostics())
		require.Equal(t, "1", sharedBase.records[0].identity.LogicalKey)
		require.Empty(t, sharedBase.records[0].projection.Fields["refs"].ReferenceTargets)
	})
}
