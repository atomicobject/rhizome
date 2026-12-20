package noderead

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
	"slices"
	"strings"
	"testing"
)

type summaryReadStore struct {
	ReadStore
	catalogCalls, typeCalls, inventoryCalls, metadataCalls, flagCalls int
}

func (s *summaryReadStore) AllOntologyNodes(ctx context.Context) ([]readmodel.NodeRow, error) {
	s.catalogCalls++
	return s.ReadStore.AllOntologyNodes(ctx)
}
func (s *summaryReadStore) OntologyNodesByType(ctx context.Context, name string) ([]readmodel.NodeRow, error) {
	s.typeCalls++
	return s.ReadStore.OntologyNodesByType(ctx, name)
}
func (s *summaryReadStore) OntologyNodesByTypePlan(ctx context.Context, plan readmodel.NodeQueryPlan) ([]readmodel.NodeRow, error) {
	s.typeCalls++
	return s.ReadStore.OntologyNodesByTypePlan(ctx, plan)
}
func (s *summaryReadStore) OntologyPathsByType(ctx context.Context, name string, limit int) ([]string, error) {
	s.typeCalls++
	return s.ReadStore.OntologyPathsByType(ctx, name, limit)
}
func (s *summaryReadStore) CurrentNoteMetadataRows(ctx context.Context) ([]semdb.NoteMetadataRow, error) {
	s.inventoryCalls++
	return s.ReadStore.CurrentNoteMetadataRows(ctx)
}
func (s *summaryReadStore) CurrentNoteMetadataRowsByPaths(ctx context.Context, paths []string) (map[string]semdb.NoteMetadataRow, error) {
	s.metadataCalls++
	return s.ReadStore.CurrentNoteMetadataRowsByPaths(ctx, paths)
}
func (s *summaryReadStore) OntologyAssessmentFlagsByPaths(ctx context.Context, paths []string) (map[string]semdb.OntologyAssessmentFlags, error) {
	s.flagCalls++
	return s.ReadStore.OntologyAssessmentFlagsByPaths(ctx, paths)
}

func TestScopeTypeSummariesMatchesListingsWithOneCatalogRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault, store, schema := buildFixture(t, `
interface WorkItem { summary: String! }
type ProductSpec implements WorkItem @node(paths: ["specs/*.md"], keyField: "summary") {
  summary: String!
  stories: StoriesSection @contains(level: H2, heading: "Stories")
}
type TechnicalSpec implements WorkItem @node(paths: ["technical.md"]) { summary: String! }
type StoriesSection implements Section { stories: [Story!] @contains(level: H3) }
type Story implements WorkItem & Section @node(locator: EMBEDDED) { summary: String! @field }
type UnusedTask implements Section @node(locator: EMBEDDED) @source(shape: LIST_ITEM, marker: "#unused") { summary: String @field }
`, "---\nsummary: A label\n---\n# Z heading\n\n## Stories\n\n### Story A\n^story-a\n\n### Story B\n^story-b\nsummary:: Second story\n")
	writeFixtureNote(t, vault.Path, "specs/product-b.md", "---\nsummary: Z label\n---\n# A heading\n")
	writeFixtureNote(t, vault.Path, "technical.md", "---\nsummary: Technical\n---\n# Technical\n")
	_, err := ontologytest.Publish(ctx, testkit.NoteMetadataIndexer(t), vault, &obsidian.Note{}, store)
	require.NoError(t, err)
	typeNames := []string{"ProductSpec", "TechnicalSpec", "Story", "UnusedTask", "WorkItem", ontoschema.FallbackNoteTypeName}
	for _, staged := range []bool{false, true} {
		t.Run(map[bool]string{false: "committed", true: "staged"}[staged], func(t *testing.T) {
			options := ScopeOptions{}
			if staged {
				options.ReadOverlay = &ReadOverlay{SourceFormat: "markdown", UpdatedContentByPath: map[string]string{
					"specs/product.md": "---\nsummary: Updated label\n---\n# Z heading\n\n## Stories\n\n### Story A\n^story-a\nsummary:: Fixed staged story\n",
				}}
			}
			counted := &summaryReadStore{ReadStore: store}
			reader := &countingNoteReader{Note: &obsidian.Note{}}
			scope := NewService(vault, reader, counted, schema).NewScope(options)
			results, err := scope.TypeSummaries(ctx, typeNames, 2)
			require.NoError(t, err)
			for _, name := range typeNames {
				want, err := NewService(vault, &obsidian.Note{}, store, schema).NewScope(options).TypeInstances(ctx, TypeInstancesRequest{TypeName: name})
				require.NoError(t, err)
				got := results[name]
				require.Equal(t, want.TypeDoc, got.TypeDoc, name)
				require.Equal(t, want.Count, got.Count, name)
				require.Equal(t, want.IssueCount, got.IssueCount, name)
				require.Len(t, got.Items, min(2, len(want.Items)), name)
				for i, item := range got.Items {
					require.Equal(t, want.Items[i], item, name)
				}
			}
			require.Equal(t, 2, results["ProductSpec"].Count)
			require.Equal(t, 1, results["ProductSpec"].IssueCount)
			legacyReads := 0
			if staged {
				legacyReads = 1
			}
			require.Equal(t, legacyReads, counted.catalogCalls)
			require.Zero(t, counted.typeCalls)
			require.Zero(t, counted.inventoryCalls)
			require.Equal(t, legacyReads, counted.metadataCalls)
			require.Equal(t, legacyReads, counted.flagCalls)
			require.Zero(t, reader.contents)
			require.Zero(t, reader.lists)
			counts, err := NewService(vault, &obsidian.Note{}, store, schema).NewScope(options).TypeSummaries(ctx, typeNames, 0)
			require.NoError(t, err)
			for name, want := range results {
				require.Equal(t, want.Count, counts[name].Count)
				require.Equal(t, want.IssueCount, counts[name].IssueCount)
				require.Empty(t, counts[name].Items)
			}
		})
	}
}

func TestSummaryTotalsMatchesInventoryWithCurrentAndStaleFlags(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault, store, schema := buildFixture(t, `type Product @node(paths:["specs/*.md"]) { summary:String! }`, "# Missing summary\n")
	writeFixtureNote(t, vault.Path, "loose.md", "# Untyped\n")
	_, err := ontologytest.Publish(ctx, testkit.NoteMetadataIndexer(t), vault, &obsidian.Note{}, store)
	require.NoError(t, err)
	for _, stale := range []bool{false, true} {
		if stale {
			state, err := store.GetOntologySchemaState(ctx)
			require.NoError(t, err)
			state.MaterializationVersion = 0
			require.NoError(t, store.UpsertOntologySchemaState(ctx, state))
		}
		scope := NewService(vault, &obsidian.Note{}, store, schema).NewScope(ScopeOptions{})
		got, err := scope.SummaryTotals(ctx)
		require.NoError(t, err)
		all, err := scope.TypeInstances(ctx, TypeInstancesRequest{TypeName: ontology.TypeScopeAll})
		require.NoError(t, err)
		require.Equal(t, all.Count, got.Notes)
		require.Equal(t, all.IssueCount, got.Issues)
		require.Equal(t, 1, got.Typed)
		require.Zero(t, got.Ambiguous)
	}
}

type summaryPathStore struct {
	ReadStore
	reads, streams int
}

func (s *summaryPathStore) OntologySummaryRead(ctx context.Context, types []string, version, limit int) (readmodel.SummaryRead, bool, error) {
	s.reads++
	return s.ReadStore.OntologySummaryRead(ctx, types, version, limit)
}

func (s *summaryPathStore) VisitOntologySummaryRows(ctx context.Context, names []string, version int, visit func(readmodel.SummaryRow) error) (bool, error) {
	s.streams++
	return s.ReadStore.VisitOntologySummaryRows(ctx, names, version, visit)
}

// summaryEdgeNode inserts a catalog row the way the catalog writer shapes it:
// the JSON ref keeps raw values and the columns hold the trimmed ones.
type summaryEdgeNode struct {
	id, path, kind, typeName, fragment, structural, display, title string
}

func insertSummaryEdgeNodes(t *testing.T, ctx context.Context, store *semdb.Store, nodes []summaryEdgeNode) {
	t.Helper()
	for _, node := range nodes {
		ref, err := json.Marshal(ontology.NodeRef{NotePath: node.path, Kind: ontology.NodeKind(node.kind), NodeID: node.id, TypeName: node.typeName, Fragment: node.fragment, Structural: node.structural})
		require.NoError(t, err)
		fragment := strings.TrimSpace(node.fragment)
		locator := node.path
		if node.kind == string(ontology.NodeKindEmbedded) && fragment != "" {
			locator += "#" + strings.TrimPrefix(fragment, "#")
		}
		_, err = store.DB().ExecContext(ctx, `INSERT INTO ontology_nodes(node_id, note_path, node_ref_json, node_kind, type_name, title, source_locator, fragment, display_label, start_byte, end_byte, structural_fingerprint, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 1, ?, 7)`,
			node.typeName+"/"+node.id, node.path, string(ref), node.kind, node.typeName, node.title, locator, fragment, node.display, strings.TrimSpace(node.structural))
		require.NoError(t, err)
	}
}

func TestScopeTypeSummariesBoundedReadMatchesStream(t *testing.T) {
	ctx := context.Background()
	vault, store, schema := buildFixture(t, `
interface Work { summary: String }
type Alpha implements Work @node(paths: ["alpha/*.md"]) { summary: String }
type Beta implements Work @node(paths: ["beta/*.md"]) { summary: String }
type Piece implements Work & Section @node(locator: EMBEDDED) { summary: String @field }
type Chip implements Work & Section @node(locator: EMBEDDED) { summary: String @field }
type Empty @node(paths: ["empty/*.md"]) { summary: String }
`, "# Product\n")
	const note, embedded = string(ontology.NodeKindNote), string(ontology.NodeKindEmbedded)
	nodes := []summaryEdgeNode{
		// A note typed twice: Work counts it once, and its Alpha row wins the preview.
		{id: "both", path: "multi/both.md", kind: note, typeName: "Beta"},
		{id: "both", path: "multi/both.md", kind: note, typeName: "Alpha"},
		{id: "z", path: "alpha/z.md", kind: note, typeName: "Alpha"},
		{id: "ea", path: "alpha/ea.md", kind: note, typeName: "Alpha"},
		{id: "nbsp", path: "alpha/nbsp.md", kind: note, typeName: "Alpha"},
		{id: "untitled", path: " alpha/untitled.md", kind: note, typeName: "Alpha"},
		{id: "unindexed", path: "alpha/unindexed.md", kind: note, typeName: "Alpha"},
		{id: "emoji", path: "beta/emoji.md", kind: note, typeName: "Beta"},
		// One embedded node typed twice shares an identity across Piece and Chip.
		{id: "dup", path: "multi/both.md", kind: embedded, typeName: "Piece", fragment: "dup", structural: "s-dup", display: "Shared"},
		{id: "dup", path: "multi/both.md", kind: embedded, typeName: "Chip", fragment: "dup", structural: "s-dup ", display: "Shared chip"},
		// Equal titles fall back to the ref; equal titles and refs keep encounter
		// order. SQL meets a2 first, but the stream keeps a1 at the limit of 2.
		{id: "a2", path: "notes/a.md", kind: embedded, typeName: "Piece", fragment: "sec", structural: "s2", display: "Same"},
		{id: "a1", path: "notes/a.md", kind: embedded, typeName: "Piece", fragment: "sec", structural: "s1", display: "Same"},
		{id: "b1", path: "notes/b.md", kind: embedded, typeName: "Piece", fragment: "#sec", structural: "s3", display: "Same"},
		{id: "b2", path: "notes/b.md", kind: embedded, typeName: "Piece", fragment: "#", structural: "s4", display: "Same"},
		{id: "c1", path: "notes/c.md", kind: embedded, typeName: "Piece", fragment: " sec ", structural: "s5", display: "Same"},
		{id: "w1", path: "notes/w.md", kind: embedded, typeName: "Piece", fragment: "w1", structural: "s6", display: "\u3000", title: "Ideographic fallback"},
		{id: "w2", path: "notes/w.md", kind: embedded, typeName: "Piece", fragment: "w2", structural: "s7", display: "Trail\t"},
		{id: "w3", path: "notes/w.md", kind: embedded, typeName: "Piece", fragment: "w3", structural: "s8", display: "\u00a0Trail"},
		{id: "e1", path: "notes/e.md", kind: embedded, typeName: "Chip", fragment: "e1", structural: "s9", display: "Éclair"},
		{id: "e2", path: "notes/e.md", kind: embedded, typeName: "Chip", fragment: "e2", structural: "s10", display: "éclair"},
		{id: "e3", path: "notes/e.md", kind: embedded, typeName: "Chip", fragment: "e3", structural: "s11", display: "Eclair"},
		{id: "k2", path: "notes/k.md", kind: embedded, typeName: "Chip", fragment: "k", structural: "s13", display: "Eclair"},
		{id: "k1", path: "notes/k.md", kind: embedded, typeName: "Chip", fragment: "k", structural: "s12", display: "Eclair"},
	}
	// Fillers sort last and make Piece large enough to rank alone in SQL; Chip
	// ranks with the small types, and small types alone stream.
	for i := range 70 {
		nodes = append(nodes, summaryEdgeNode{id: fmt.Sprintf("f%02d", i), path: "notes/filler.md", kind: embedded, typeName: "Piece", fragment: fmt.Sprintf("f%02d", i), structural: fmt.Sprintf("fs%02d", i), display: fmt.Sprintf("zz filler %d", i%7)})
	}
	insertSummaryEdgeNodes(t, ctx, store, nodes)
	db := store.DB()
	for path, title := range map[string]string{"multi/both.md": "Both", "alpha/z.md": "Zebra", "alpha/ea.md": "Éa", "alpha/nbsp.md": "\u00a0Lead", "beta/emoji.md": "😀 Smile", "notes/a.md": "A", "notes/b.md": "B"} {
		_, err := db.ExecContext(ctx, `INSERT INTO notes(path, title, mtime, indexed_at) VALUES (?, ?, 11, 1)`, path, title)
		require.NoError(t, err)
	}
	_, err := db.ExecContext(ctx, `INSERT INTO notes(path, title, mtime, indexed_at) VALUES ('alpha/unindexed.md', 'Hidden', 11, 0)`)
	require.NoError(t, err)
	for path, issues := range map[string]int{"multi/both.md": 1, "alpha/z.md": 1, "notes/a.md": 1, "notes/e.md": 0} {
		_, err := db.ExecContext(ctx, `INSERT INTO ontology_note_assessments(note_path, declared_type, resolved_type, assessment_json, schema_hash, updated_at, has_issues) VALUES (?, '', '', '{}', '', 1, ?)`, path, issues)
		require.NoError(t, err)
	}

	nameSets := [][]string{{"Alpha"}, {"Beta"}, {"Piece"}, {"Chip"}, {"Work"}, {"Empty"}, {"Alpha", "Beta", "Piece", "Chip", "Work"}}
	for _, names := range nameSets {
		for _, limit := range []int{0, 1, 2, 3, 4, 5, 7, 50} {
			bounded := &summaryPathStore{ReadStore: store}
			got, err := NewService(vault, &obsidian.Note{}, bounded, schema).NewScope(ScopeOptions{}).TypeSummaries(ctx, names, limit)
			require.NoError(t, err)
			require.Equal(t, 1, bounded.reads)
			ranked := limit == 0 || slices.ContainsFunc(names, func(name string) bool { return name == "Piece" || name == "Work" || name == "Empty" })
			require.Equal(t, !ranked, bounded.streams == 1, "names %v limit %d", names, limit)

			streamed := &summaryPathStore{ReadStore: store}
			legacy := NewService(vault, &obsidian.Note{}, streamed, schema).NewScope(ScopeOptions{})
			legacy.noteRowKnown["\x00"] = true // any loaded scope fact selects the streaming path
			want, err := legacy.TypeSummaries(ctx, names, limit)
			require.NoError(t, err)
			require.Zero(t, streamed.reads)
			require.Equal(t, 1, streamed.streams)
			require.Equal(t, want, got, "names %v limit %d", names, limit)
		}
	}
	all, err := NewService(vault, &obsidian.Note{}, store, schema).NewScope(ScopeOptions{}).TypeSummaries(ctx, []string{"Alpha", "Work", "Piece"}, 50)
	require.NoError(t, err)
	require.Equal(t, 6, all["Alpha"].Count)
	require.Equal(t, 2, all["Alpha"].IssueCount)
	require.Equal(t, "Alpha", all["Work"].Items[slices.IndexFunc(all["Work"].Items, func(item ontology.NodeListItem) bool {
		return item.NotePath == "multi/both.md" && item.Ref.Kind == ontology.NodeKindNote
	})].ResolvedType)
	require.Equal(t, 6+2+79+6-2, all["Work"].Count, "both.md and its shared embedded node count once")
	require.Equal(t, 3, all["Work"].IssueCount, "both.md, z.md and a.md each count once")

	t.Run("key mismatch streams", func(t *testing.T) {
		// A ref whose fragment disagrees with its column breaks SQL ranking, so the
		// summary streams instead of trusting the bounded candidates.
		_, err := db.ExecContext(ctx, `INSERT INTO ontology_nodes(node_id, note_path, node_ref_json, node_kind, type_name, title, source_locator, fragment, display_label, start_byte, end_byte, structural_fingerprint, updated_at)
			VALUES ('drift', 'notes/a.md', '{"notePath":"notes/a.md","fragment":"other","kind":"EMBEDDED"}', 'EMBEDDED', 'Piece', '', 'notes/a.md#sec', 'sec', 'Aardvark', 0, 1, 'drift', 7)`)
		require.NoError(t, err)
		counted := &summaryPathStore{ReadStore: store}
		got, err := NewService(vault, &obsidian.Note{}, counted, schema).NewScope(ScopeOptions{}).TypeSummaries(ctx, []string{"Piece"}, 2)
		require.NoError(t, err)
		require.Equal(t, 1, counted.reads)
		require.Equal(t, 1, counted.streams)
		require.Equal(t, "notes/a.md#other", got["Piece"].Items[0].Ref.String())
	})

	t.Run("raw path duplicates stream", func(t *testing.T) {
		// Paths that differ only by spaces share an identity but count as two
		// issue hosts, so counts-only reads stream to keep the winner's host.
		insertSummaryEdgeNodes(t, ctx, store, []summaryEdgeNode{
			{id: "x1", path: " alpha/x.md", kind: note, typeName: "Alpha"},
			{id: "x2", path: "alpha/x.md", kind: note, typeName: "Alpha"},
		})
		for _, path := range []string{" alpha/x.md", "alpha/x.md"} {
			_, err := db.ExecContext(ctx, `INSERT INTO ontology_note_assessments(note_path, declared_type, resolved_type, assessment_json, schema_hash, updated_at, has_issues) VALUES (?, '', '', '{}', '', 1, 1)`, path)
			require.NoError(t, err)
		}
		counted := &summaryPathStore{ReadStore: store}
		got, err := NewService(vault, &obsidian.Note{}, counted, schema).NewScope(ScopeOptions{}).TypeSummaries(ctx, []string{"Alpha"}, 0)
		require.NoError(t, err)
		require.Equal(t, 1, counted.reads)
		require.Equal(t, 1, counted.streams)
		require.Equal(t, 7, got["Alpha"].Count)
		require.Equal(t, 3, got["Alpha"].IssueCount)
	})
}
