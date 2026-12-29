package mcp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/graph/algorithms"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
)

func runFullReferenceGraphPath(ctx context.Context, store *semdb.Store, vaultDef obsidian.VaultDefinition, fromInput, toInput string, maxHops, nodeLimit, edgeLimit int) (*algorithms.PathResult, error) {
	scope := noderead.NewService(vaultDef, &obsidian.Note{}, store, nil).NewScope(noderead.ScopeOptions{})
	return runGraphPathFull(ctx, scope, fromInput, toInput, maxHops, nodeLimit, edgeLimit)
}

func assertGraphPathParity(t *testing.T, ctx context.Context, store *semdb.Store, vaultDef obsidian.VaultDefinition, fromInput, toInput string, maxHops int) (*algorithms.PathResult, error) {
	t.Helper()
	want, wantErr := runFullReferenceGraphPath(ctx, store, vaultDef, fromInput, toInput, maxHops, graphPathNodeLimit, graphPathEdgeLimit)
	got, gotErr := runGraphPath(ctx, store, vaultDef, fromInput, toInput, maxHops, graphPathNodeLimit, graphPathEdgeLimit)
	if wantErr != nil {
		require.Error(t, gotErr, "input (%q -> %q, maxHops=%d) expected error %v, got result %+v", fromInput, toInput, maxHops, wantErr, got)
		require.Equal(t, wantErr.Error(), gotErr.Error(), "input (%q -> %q, maxHops=%d)", fromInput, toInput, maxHops)
		return nil, gotErr
	}
	require.NoError(t, gotErr, "input (%q -> %q, maxHops=%d) unexpected error", fromInput, toInput, maxHops)
	require.Equal(t, want, got, "input (%q -> %q, maxHops=%d)", fromInput, toInput, maxHops)
	return got, nil
}

func TestGraphPathParity_MixedGraphEndpointsAndResolution(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	vaultDef := obsidian.VaultDefinition{Name: "vault", Path: root}
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	specRef := ontology.NodeRef{NotePath: "docs/spec.md", Kind: ontology.NodeKindNote, TypeName: "TechnicalSpec"}
	storyRef := ontology.NodeRef{NotePath: "docs/spec.md", Kind: ontology.NodeKindEmbedded, TypeName: "UserStory", NodeID: "story-a", Fragment: "^story-a"}
	sectionRef := ontology.NodeRef{NotePath: "docs/spec.md", Kind: ontology.NodeKindSection, TypeName: "CriteriaSection", NodeID: "criteria-sec", Fragment: "Criteria"}
	criterionRef := ontology.NodeRef{NotePath: "docs/spec.md", Kind: ontology.NodeKindEmbedded, TypeName: "Criterion", NodeID: "crit-1", Fragment: "^crit-1"}
	dupA := ontology.NodeRef{NotePath: "docs/dup.md", Kind: ontology.NodeKindEmbedded, TypeName: "Item", NodeID: "aaa-dup", Fragment: "^same"}
	dupB := ontology.NodeRef{NotePath: "docs/dup.md", Kind: ontology.NodeKindEmbedded, TypeName: "Item", NodeID: "zzz-dup", Fragment: "^same"}

	mustJSON := func(ref ontology.NodeRef) string {
		b, err := json.Marshal(ref)
		require.NoError(t, err)
		return string(b)
	}

	require.NoError(t, store.ReplaceOntologySnapshot(ctx, semdb.OntologySnapshot{
		Edges: []semdb.OntologyEdgeRow{
			{SrcPath: "docs/effort.md", RelationName: "frozenSpecs", DstPath: "docs/spec.md", DstType: "TechnicalSpec", Provenance: "field", Structural: true},
			{SrcPath: "docs/spec.md", RelationName: "backLink", DstPath: "docs/effort.md", DstType: "Effort", Provenance: "field", Structural: true},
			{SrcPath: "docs/effort.md", RelationName: "frozenStories", DstPath: "docs/spec.md", DstNodeID: "story-a", DstType: "UserStory", Provenance: "field", Structural: true},
			{SrcPath: "docs/effort.md", RelationName: "brief", DstPath: "docs/Brief.HTML", DstType: "Brief", Provenance: "field", Structural: true},
			{SrcPath: "docs/dup.md", SrcNodeID: ontology.OntologyNodeID(dupB), RelationName: "tracks", DstPath: "docs/effort.md", DstType: "Effort", Provenance: "field", Structural: true},
		},
		SchemaState: semdb.OntologySchemaState{SchemaHash: "schema", NotesHash: "notes", LoadedAt: 1, Ready: true},
	}))
	require.NoError(t, store.ReplaceOntologyNodes(ctx, []string{"docs/spec.md", "docs/dup.md"}, []readmodel.NodeRow{
		{NodeID: ontology.OntologyNodeID(specRef), NotePath: "docs/spec.md", NodeRefJSON: mustJSON(specRef), NodeKind: string(ontology.NodeKindNote), TypeName: "TechnicalSpec", SourceLocator: "docs/spec.md", UpdatedAt: 1},
		// BlockID overrides SourceLocator ("docs/spec.md#Story Heading" -> "docs/spec.md#^story-a").
		{NodeID: ontology.OntologyNodeID(storyRef), NotePath: "docs/spec.md", NodeRefJSON: mustJSON(storyRef), NodeKind: string(ontology.NodeKindEmbedded), TypeName: "UserStory", ParentNodeID: ontology.OntologyNodeID(specRef), SourceLocator: "docs/spec.md#Story Heading", Fragment: "Story Heading", BlockID: "story-a", UpdatedAt: 1},
		{NodeID: ontology.OntologyNodeID(sectionRef), NotePath: "docs/spec.md", NodeRefJSON: mustJSON(sectionRef), NodeKind: string(ontology.NodeKindSection), TypeName: "CriteriaSection", ParentNodeID: ontology.OntologyNodeID(storyRef), SourceLocator: "docs/spec.md#Criteria", Fragment: "Criteria", UpdatedAt: 1},
		{NodeID: ontology.OntologyNodeID(criterionRef), NotePath: "docs/spec.md", NodeRefJSON: mustJSON(criterionRef), NodeKind: string(ontology.NodeKindEmbedded), TypeName: "Criterion", ParentNodeID: ontology.OntologyNodeID(sectionRef), SourceLocator: "docs/spec.md#^crit-1", BlockID: "crit-1", UpdatedAt: 1},
		// Duplicate preferred locator: zzz-dup sorts after aaa-dup and wins in PathInputsFromFacts.
		{NodeID: ontology.OntologyNodeID(dupA), NotePath: "docs/dup.md", NodeRefJSON: mustJSON(dupA), NodeKind: string(ontology.NodeKindEmbedded), TypeName: "Item", SourceLocator: "docs/dup.md#^same", BlockID: "same", UpdatedAt: 1},
		{NodeID: ontology.OntologyNodeID(dupB), NotePath: "docs/dup.md", NodeRefJSON: mustJSON(dupB), NodeKind: string(ontology.NodeKindEmbedded), TypeName: "Item", SourceLocator: "docs/dup.md#^same", BlockID: "same", UpdatedAt: 1},
	}))

	// Wikilink superseded by ontology edge, plus lexical/confidence ties and a shared path.
	require.NoError(t, store.ReplaceGraphDocEdgesWithConfidence(ctx, "docs/effort.md", semdb.GraphDocEdgeKindWikilink, []semdb.GraphDocEdge{
		{DstPath: "docs/spec.md", Confidence: semdb.EdgeConfidenceExtracted, ConfidenceScore: 1.0},
		{DstPath: "notes/mid-b.md", Confidence: semdb.EdgeConfidenceExtracted, ConfidenceScore: 1.0},
		{DstPath: "notes/mid-a.md", Confidence: semdb.EdgeConfidenceExtracted, ConfidenceScore: 1.0},
		{DstPath: "notes/target.md", Confidence: semdb.EdgeConfidenceAmbiguous, ConfidenceScore: 0.2},
	}))
	require.NoError(t, store.ReplaceGraphDocEdgesWithConfidence(ctx, "notes/mid-a.md", semdb.GraphDocEdgeKindWikilink, []semdb.GraphDocEdge{
		{DstPath: "notes/target.md", Confidence: semdb.EdgeConfidenceExtracted, ConfidenceScore: 1.0},
	}))
	require.NoError(t, store.ReplaceGraphDocEdgesWithConfidence(ctx, "notes/mid-b.md", semdb.GraphDocEdgeKindWikilink, []semdb.GraphDocEdge{
		{DstPath: "notes/target.md", Confidence: semdb.EdgeConfidenceExtracted, ConfidenceScore: 1.0},
	}))

	// Code files, coderef, mentions, overlapping note+code path, isolated notes-only and anchor-only rows.
	db := store.DB()
	_, err = db.ExecContext(ctx, `INSERT INTO notes(path, title, format_id, mtime, size, content_hash, indexer_version, indexed_at) VALUES ('notes/only-in-notes.md', 'Only', 'markdown', 1, 1, 'h', 1, 1)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO intel_doc_sections(section_id, path, title, level, start_byte, end_byte, content, fingerprint, updated_at, ord) VALUES ('s-iso', 'notes/isolated-section.md', 'Iso', 1, 0, 1, 'x', 'h', 1, 0)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO intel_doc_sections(section_id, path, title, level, start_byte, end_byte, content, fingerprint, updated_at, ord) VALUES ('s-ov', 'shared/both.md', 'Both', 1, 0, 1, 'x', 'h', 1, 0)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO intel_doc_sections(section_id, path, title, level, start_byte, end_byte, content, fingerprint, updated_at, ord) VALUES ('s-t', 'notes/target.md', 'Target', 1, 0, 1, 'x', 'h', 1, 0)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO files(path, lang, mtime, hash) VALUES ('pkg/service.go', 'go', 1, 'h'), ('shared/both.md', 'md', 1, 'h'), ('pkg/isolated.go', 'go', 1, 'h')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO intel_code_anchors(anchor_id, lang, kind, path, symbol, start_byte, end_byte, start_line, end_line, fingerprint, updated_at) VALUES ('a-svc', 'go', 'func', 'pkg/service.go', 'Run', 0, 1, 1, 1, 'h', 1), ('a-only', 'go', 'func', 'pkg/anchor-only.go', 'Only', 0, 1, 1, 1, 'h', 1)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO doc_links(src_type, src_path, src_id, dst_kind, dst_id, dst_path, updated_at) VALUES ('code', 'shared/both.md', 's1', 'note', 'n1', 'docs/effort.md', 1)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO intel_edges(src_type, src_row_id, dst_type, dst_row_id, kind)
		SELECT 'doc_section', d.id, 'anchor', a.id, 'mentions'
		FROM intel_doc_sections d, intel_code_anchors a
		WHERE d.path = 'notes/target.md' AND a.path = 'pkg/service.go'
	`)
	require.NoError(t, err)

	// Ambiguous basename / substring candidates.
	for _, p := range []string{"notes/amb-01.md", "notes/amb-02.md", "notes/amb-03.md", "notes/amb-04.md", "notes/amb-05.md", "notes/amb-06.md"} {
		_, err = db.ExecContext(ctx, `INSERT INTO intel_doc_sections(section_id, path, title, level, start_byte, end_byte, content, fingerprint, updated_at, ord) VALUES (?, ?, 'a', 1, 0, 1, 'x', 'h', 1, 0)`, "s-"+p, p)
		require.NoError(t, err)
	}

	cases := []struct {
		name     string
		from, to string
		maxHops  int
	}{
		{"direct-parallel-opposite-ontology", "docs/effort.md", "docs/spec.md", 4},
		{"direct-reverse-ontology", "docs/spec.md", "docs/effort.md", 4},
		{"case-insensitive-exact", "DOCS/EFFORT.MD", "docs/SPEC.md", 4},
		{"whitespace-padded-input", " docs/effort.md ", "docs/spec.md", 4},
		{"basename-resolution", "effort", "service", 6},
		{"non-markdown-case-preserved", "docs/effort.md", "docs/Brief.HTML", 4},
		{"embedded-block-id-preferred", "docs/effort.md", "docs/spec.md#^story-a", 4},
		{"embedded-stale-raw-locator-misses", "docs/effort.md", "docs/spec.md#Story Heading", 4},
		{"embedded-direct-id", "embedded:" + ontology.OntologyNodeID(storyRef), "docs/effort.md", 4},
		{"nested-embedded-skips-section", "docs/effort.md", "docs/spec.md#^crit-1", 6},
		{"duplicate-embedded-locator-tie", "docs/dup.md#^same", "docs/effort.md", 4},
		{"lexical-and-confidence-tie", "docs/effort.md", "notes/target.md", 4},
		{"code-mention-traversal", "docs/effort.md", "pkg/service.go", 6},
		{"code-prefix-explicit", "code:pkg/service.go", "docs/effort.md", 6},
		{"overlap-bare-resolves-note", "shared/both.md", "docs/effort.md", 4},
		{"overlap-code-prefix-resolves-code", "code:shared/both.md", "docs/effort.md", 4},
		{"note-prefix-rejected-like-baseline", "note:docs/effort.md", "docs/spec.md", 4},
		{"section-prefix-rejected-like-baseline", "section:" + ontology.OntologyNodeID(sectionRef), "docs/effort.md", 4},
		{"notes-table-only-not-graph-node", "notes/only-in-notes.md", "docs/effort.md", 4},
		{"anchor-table-only-not-graph-node", "pkg/anchor-only.go", "docs/effort.md", 4},
		{"isolated-section-node-unreachable", "notes/isolated-section.md", "docs/effort.md", 4},
		{"isolated-section-identity", "notes/isolated-section.md", "notes/isolated-section.md", 4},
		{"isolated-code-file-unreachable", "pkg/isolated.go", "docs/effort.md", 4},
		{"ambiguous-substring-deterministic", "amb-", "docs/effort.md", 4},
		{"both-missing-from-errors-first", "missing-from-xyz", "missing-to-xyz", 4},
		{"max-hops-cutoff", "docs/effort.md", "pkg/service.go", 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertGraphPathParity(t, ctx, store, vaultDef, tc.from, tc.to, tc.maxHops)
		})
	}

	// Verify embedded-targeted edges on a note with SECTION rows stay on the lazy path
	// (no false full-graph fallback in exact lookup or alias loading).
	snap, err := store.BeginGraphPathSnapshot(ctx)
	require.NoError(t, err)
	defer func() { _ = snap.Close() }()
	ep, ok, err := snap.ResolveGraphPathEndpointExact(ctx, "docs/spec.md")
	require.NoError(t, err)
	require.True(t, ok, "embedded-targeted edge on sectioned note must keep exact fast path")
	require.Equal(t, "note:docs/spec.md", ep)
	embEP, embOK, err := snap.ResolveGraphPathEndpointExact(ctx, "docs/spec.md#^story-a")
	require.NoError(t, err)
	require.True(t, embOK, "embedded locator on sectioned note must keep exact fast path")
	require.Equal(t, "embedded:"+ontology.OntologyNodeID(storyRef), embEP)
	_, _, needsFallback, err := snap.GraphPathEndpointAliases(ctx)
	require.NoError(t, err)
	require.False(t, needsFallback, "embedded-targeted edge on sectioned note must not force alias fallback")
}

func TestGraphPathParity_SectionTargetedEdgeFallsBackCleanly(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	vaultDef := obsidian.VaultDefinition{Name: "vault", Path: root}
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	sectionRef := ontology.NodeRef{NotePath: "docs/spec.md", Kind: ontology.NodeKindSection, TypeName: "Section", NodeID: "sec-1", Fragment: "Overview"}
	sectionJSON, err := json.Marshal(sectionRef)
	require.NoError(t, err)

	require.NoError(t, store.ReplaceOntologySnapshot(ctx, semdb.OntologySnapshot{
		Edges: []semdb.OntologyEdgeRow{
			{SrcPath: "docs/effort.md", RelationName: "refSection", DstPath: "docs/spec.md", DstNodeID: ontology.OntologyNodeID(sectionRef), DstType: "Section", Provenance: "field", Structural: true},
		},
		SchemaState: semdb.OntologySchemaState{SchemaHash: "s", NotesHash: "n", LoadedAt: 1, Ready: true},
	}))
	require.NoError(t, store.ReplaceOntologyNodes(ctx, []string{"docs/spec.md"}, []readmodel.NodeRow{
		{NodeID: ontology.OntologyNodeID(sectionRef), NotePath: "docs/spec.md", NodeRefJSON: string(sectionJSON), NodeKind: string(ontology.NodeKindSection), TypeName: "Section", SourceLocator: "docs/spec.md#Overview", Fragment: "Overview", UpdatedAt: 1},
	}))

	// Both directions must match full GraphFacts (which collapses section targets to note:docs/spec.md).
	res, err := assertGraphPathParity(t, ctx, store, vaultDef, "docs/effort.md", "docs/spec.md", 4)
	require.NoError(t, err)
	require.Equal(t, 1, res.Hops)
	require.Equal(t, "note:docs/spec.md", res.To)

	res, err = assertGraphPathParity(t, ctx, store, vaultDef, "docs/spec.md", "docs/effort.md", 4)
	require.NoError(t, err)
	require.Equal(t, 1, res.Hops)
	assertGraphPathParity(t, ctx, store, vaultDef, "effort", "spec", 4)
}

func TestGraphPathParity_RespectsGraphResultLimits(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	vaultDef := obsidian.VaultDefinition{Name: "vault", Path: root}
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	// 5-node chain: a -> b -> c -> d -> e. With edgeLimit=2, full GraphFacts truncates later edges.
	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, "notes/a.md", semdb.GraphDocEdgeKindWikilink, []string{"notes/b.md"}))
	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, "notes/b.md", semdb.GraphDocEdgeKindWikilink, []string{"notes/c.md"}))
	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, "notes/c.md", semdb.GraphDocEdgeKindWikilink, []string{"notes/d.md"}))
	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, "notes/d.md", semdb.GraphDocEdgeKindWikilink, []string{"notes/e.md"}))

	want, wantErr := runFullReferenceGraphPath(ctx, store, vaultDef, "notes/a.md", "notes/e.md", 8, 5, 2)
	got, gotErr := runGraphPath(ctx, store, vaultDef, "notes/a.md", "notes/e.md", 8, 5, 2)
	require.Error(t, wantErr, "edgeLimit=2 should prevent reaching notes/e.md")
	require.Equal(t, wantErr.Error(), gotErr.Error())
	require.Equal(t, want, got)
}

func TestGraphPathParity_EmptyAndSelfLoopOnlyGraph(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	vaultDef := obsidian.VaultDefinition{Name: "vault", Path: root}
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	_, err = store.DB().ExecContext(ctx, `INSERT INTO intel_doc_sections(section_id, path, title, level, start_byte, end_byte, content, fingerprint, updated_at, ord) VALUES ('s1', 'notes/a.md', 'A', 1, 0, 1, 'x', 'h', 1, 0)`)
	require.NoError(t, err)
	_, err = store.DB().ExecContext(ctx, `INSERT INTO graph_doc_edges(src_path, dst_path, kind, confidence, confidence_score, source_location) VALUES ('notes/a.md', 'notes/a.md', 'wikilink', 'extracted', 1.0, '')`)
	require.NoError(t, err)

	// Even from == to returns "graph is empty" when no non-self-loop edge exists.
	_, err = assertGraphPathParity(t, ctx, store, vaultDef, "notes/a.md", "notes/a.md", 4)
	require.Error(t, err)
	require.Contains(t, err.Error(), "graph is empty")
}

func TestGraphPathParity_CodeCallEndpointOverlapAndCustomNoteLocator(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	vaultDef := obsidian.VaultDefinition{Name: "vault", Path: root}
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	db := store.DB()
	// Anchors joined only by a code-code "calls" edge (not in files, doc_links, or mentions).
	// One path also exists as a note section, so addGraphEndpointPathsQuery keeps it as note-only.
	_, err = db.ExecContext(ctx, `INSERT INTO intel_doc_sections(section_id, path, title, level, start_byte, end_byte, content, fingerprint, updated_at, ord) VALUES ('s-dual', 'dual/file.md', 'Dual', 1, 0, 1, 'x', 'h', 1, 0)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO intel_code_anchors(anchor_id, lang, kind, path, symbol, start_byte, end_byte, start_line, end_line, fingerprint, updated_at) VALUES ('a1', 'go', 'func', 'pkg/caller.go', 'A', 0, 1, 1, 1, 'h', 1), ('a2', 'go', 'func', 'dual/file.md', 'B', 0, 1, 1, 1, 'h', 1)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO intel_edges(src_type, src_row_id, dst_type, dst_row_id, kind)
		SELECT 'anchor', s.id, 'anchor', d.id, 'calls'
		FROM intel_code_anchors s, intel_code_anchors d
		WHERE s.anchor_id = 'a1' AND d.anchor_id = 'a2'
	`)
	require.NoError(t, err)

	// Custom NOTE source_locator differing from note_path.
	noteRef := ontology.NodeRef{NotePath: "docs/real.md", Kind: ontology.NodeKindNote, TypeName: "Doc"}
	noteJSON, err := json.Marshal(noteRef)
	require.NoError(t, err)
	require.NoError(t, store.ReplaceOntologyNodes(ctx, []string{"docs/real.md"}, []readmodel.NodeRow{{
		NodeID: ontology.OntologyNodeID(noteRef), NotePath: "docs/real.md", NodeRefJSON: string(noteJSON),
		NodeKind: string(ontology.NodeKindNote), TypeName: "Doc", SourceLocator: "custom-locator", UpdatedAt: 1,
	}}))
	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, "docs/real.md", semdb.GraphDocEdgeKindWikilink, []string{"dual/file.md"}))

	assertGraphPathParity(t, ctx, store, vaultDef, "pkg/caller.go", "pkg/caller.go", 4)
	assertGraphPathParity(t, ctx, store, vaultDef, "code:pkg/caller.go", "pkg/caller.go", 4)
	assertGraphPathParity(t, ctx, store, vaultDef, "code:dual/file.md", "docs/real.md", 4)
	assertGraphPathParity(t, ctx, store, vaultDef, "custom-locator", "dual/file.md", 4)

	// A note literally named "code:pkg/a.md" colliding with a connected code endpoint
	// falls back cleanly so edge-level canonical overrides match PathInputsFromFacts.
	_, err = db.ExecContext(ctx, `INSERT INTO files(path, lang, mtime, hash) VALUES ('pkg/a.md', 'md', 1, 'h')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO doc_links(src_type, src_path, src_id, dst_kind, dst_id, dst_path, updated_at) VALUES ('code', 'pkg/a.md', 's1', 'note', 'n1', 'docs/real.md', 1)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO intel_doc_sections(section_id, path, title, level, start_byte, end_byte, content, fingerprint, updated_at, ord) VALUES ('s-code-col', 'code:pkg/a.md', 'Collision', 1, 0, 1, 'x', 'h', 1, 0)`)
	require.NoError(t, err)
	assertGraphPathParity(t, ctx, store, vaultDef, "code:pkg/a.md", "docs/real.md", 4)

	// Test note canonical-ID collision independently (without any code collision).
	t.Run("note-canonical-id-collision", func(t *testing.T) {
		isoRoot := t.TempDir()
		isoVault := obsidian.VaultDefinition{Name: "vault", Path: isoRoot}
		isoStore, err := sqlitefixture.Open(filepath.Join(isoRoot, ".rhizome", "db.sqlite"))
		require.NoError(t, err)
		t.Cleanup(func() { _ = isoStore.Close() })
		require.NoError(t, isoStore.ReplaceGraphDocEdgesForPath(ctx, "docs/real.md", semdb.GraphDocEdgeKindWikilink, []string{"docs/other.md"}))
		_, err = isoStore.DB().ExecContext(ctx, `INSERT INTO intel_doc_sections(section_id, path, title, level, start_byte, end_byte, content, fingerprint, updated_at, ord) VALUES ('s-note-col', 'note:docs/real.md', 'NoteCollision', 1, 0, 1, 'x', 'h', 1, 0)`)
		require.NoError(t, err)
		assertGraphPathParity(t, ctx, isoStore, isoVault, "note:docs/real.md", "docs/other.md", 4)
	})
}

func TestGraphPathTool_ConcurrentSnapshotConsistency(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	vaultDef := obsidian.VaultDefinition{Name: "vault", Path: root}
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	// Start in state A: a -> b1 -> b2 -> z.
	setStateA := func() error {
		return store.ReplaceOntologySnapshot(ctx, semdb.OntologySnapshot{
			Edges: []semdb.OntologyEdgeRow{
				{SrcPath: "notes/a.md", RelationName: "rel", DstPath: "notes/b1.md", DstType: "N", Provenance: "field", Structural: true},
				{SrcPath: "notes/b1.md", RelationName: "rel", DstPath: "notes/b2.md", DstType: "N", Provenance: "field", Structural: true},
				{SrcPath: "notes/b2.md", RelationName: "rel", DstPath: "notes/z.md", DstType: "N", Provenance: "field", Structural: true},
			},
			SchemaState: semdb.OntologySchemaState{SchemaHash: "s", NotesHash: "a", LoadedAt: 1, Ready: true},
		})
	}
	// State B: a -> c1 -> c2 -> z.
	setStateB := func() error {
		return store.ReplaceOntologySnapshot(ctx, semdb.OntologySnapshot{
			Edges: []semdb.OntologyEdgeRow{
				{SrcPath: "notes/a.md", RelationName: "rel", DstPath: "notes/c1.md", DstType: "N", Provenance: "field", Structural: true},
				{SrcPath: "notes/c1.md", RelationName: "rel", DstPath: "notes/c2.md", DstType: "N", Provenance: "field", Structural: true},
				{SrcPath: "notes/c2.md", RelationName: "rel", DstPath: "notes/z.md", DstType: "N", Provenance: "field", Structural: true},
			},
			SchemaState: semdb.OntologySchemaState{SchemaHash: "s", NotesHash: "b", LoadedAt: 2, Ready: true},
		})
	}
	require.NoError(t, setStateA())

	tool := GraphPathTool(Config{VaultDef: vaultDef, IntelStore: store})
	stop := make(chan struct{})
	errCh := make(chan error, 1)
	var writes atomic.Int64
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			var writeErr error
			if i%2 == 0 {
				writeErr = setStateB()
			} else {
				writeErr = setStateA()
			}
			if writeErr != nil {
				select {
				case errCh <- writeErr:
				default:
				}
				return
			}
			writes.Add(1)
		}
	}()
	var stopOnce sync.Once
	stopWriter := func() {
		stopOnce.Do(func() {
			close(stop)
			wg.Wait()
		})
	}
	t.Cleanup(stopWriter)

	var sawA, sawB bool
	deadline := time.Now().Add(5 * time.Second)
	for i := 0; i < 40 || (!sawA || !sawB) && time.Now().Before(deadline); i++ {
		if i >= 40 {
			runtime.Gosched()
			time.Sleep(time.Millisecond)
		}
		resp, callErr := tool(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "graph_path",
				Arguments: map[string]any{"from": "notes/a.md", "to": "notes/z.md", "maxHops": float64(6)},
			},
		})
		require.NoError(t, callErr)
		require.NotNil(t, resp)
		text := resp.Content[0].(mcp.TextContent).Text
		require.False(t, resp.IsError, text)
		var got algorithms.PathResult
		require.NoError(t, json.Unmarshal([]byte(text), &got))
		require.Equal(t, 3, got.Hops)
		mids := []string{got.Path[0].ToPath, got.Path[1].ToPath}
		switch {
		case mids[0] == "note:notes/b1.md" && mids[1] == "note:notes/b2.md":
			sawA = true
		case mids[0] == "note:notes/c1.md" && mids[1] == "note:notes/c2.md":
			sawB = true
		default:
			t.Fatalf("must observe one consistent state, got intermediates %v", mids)
		}
	}
	stopWriter()
	select {
	case writeErr := <-errCh:
		require.NoError(t, writeErr)
	default:
	}
	require.Greater(t, writes.Load(), int64(0), "concurrent writer must commit mutations during reads")
	require.True(t, sawA && sawB, "must observe both committed graph states (sawA=%v sawB=%v)", sawA, sawB)
}
