package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/stretchr/testify/require"
)

func TestGraphPathReadQueriesSeekIndexes(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "index.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	const rows = 2000
	ontEdges := make([]OntologyEdgeRow, 0, rows)
	for i := range rows {
		ontEdges = append(ontEdges, OntologyEdgeRow{
			SrcPath:      fmt.Sprintf("notes/n-%04d.md", i),
			RelationName: "links",
			DstPath:      fmt.Sprintf("notes/n-%04d.md", (i+1)%rows),
			DstType:      "Note",
			Provenance:   "field",
			Structural:   true,
		})
	}
	require.NoError(t, store.ReplaceOntologySnapshot(ctx, OntologySnapshot{
		Edges:       ontEdges,
		SchemaState: OntologySchemaState{Ready: true},
	}))

	tx, err := store.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	for i := range rows {
		notePath := fmt.Sprintf("notes/n-%04d.md", i)
		nextNote := fmt.Sprintf("notes/n-%04d.md", (i+1)%rows)
		codePath := fmt.Sprintf("pkg/c-%04d.go", i)
		_, err := tx.ExecContext(ctx, `INSERT INTO graph_doc_edges(src_path, dst_path, kind, confidence, confidence_score, source_location) VALUES (?, ?, 'wikilink', 'extracted', 1.0, '')`, notePath, nextNote)
		require.NoError(t, err)
		_, err = tx.ExecContext(ctx, `INSERT INTO intel_doc_sections(section_id, path, title, level, start_byte, end_byte, content, fingerprint, updated_at, ord) VALUES (?, ?, 't', 1, 0, 1, 'c', 'h', 1, 0)`, fmt.Sprintf("sec-%d", i), notePath)
		require.NoError(t, err)
		_, err = tx.ExecContext(ctx, `INSERT INTO intel_code_anchors(anchor_id, lang, kind, path, symbol, start_byte, end_byte, start_line, end_line, fingerprint, updated_at) VALUES (?, 'go', 'func', ?, 'Fn', 0, 1, 1, 1, 'h', 1)`, fmt.Sprintf("anc-%d", i), codePath)
		require.NoError(t, err)
		_, err = tx.ExecContext(ctx, `INSERT INTO doc_links(src_type, src_path, src_id, dst_kind, dst_id, dst_path, updated_at) VALUES ('code', ?, ?, 'note', ?, ?, 1)`, codePath, fmt.Sprintf("anc-%d", i), fmt.Sprintf("id-%d", i), notePath)
		require.NoError(t, err)
	}
	for i := range rows {
		_, err := tx.ExecContext(ctx, `INSERT INTO intel_edges(src_type, src_row_id, dst_type, dst_row_id, kind) VALUES ('doc_section', ?, 'anchor', ?, 'mentions')`, i+1, i+1)
		require.NoError(t, err)
		_, err = tx.ExecContext(ctx, `INSERT INTO intel_edges(src_type, src_row_id, dst_type, dst_row_id, kind) VALUES ('anchor', ?, 'anchor', ?, 'calls')`, i+1, ((i+1)%rows)+1)
		require.NoError(t, err)
	}
	require.NoError(t, tx.Commit())

	for _, analyzed := range []bool{false, true} {
		if analyzed {
			_, err := store.db.ExecContext(ctx, "ANALYZE")
			require.NoError(t, err)
		}
		for _, n := range []int{2, 128} {
			t.Run(fmt.Sprintf("analyzed=%v/n=%d", analyzed, n), func(t *testing.T) {
				holders := sqlPlaceholderList(n)
				batchNotes := make([]any, n)
				batchCode := make([]any, n)
				for i := range n {
					batchNotes[i] = fmt.Sprintf("notes/n-%04d.md", i)
					batchCode[i] = fmt.Sprintf("pkg/c-%04d.go", i)
				}
				tripleNotes := append(append(append([]any{}, batchNotes...), batchNotes...), batchNotes...)
				tripleCode := append(append(append([]any{}, batchCode...), batchCode...), batchCode...)

				for _, check := range []struct {
					name   string
					query  string
					args   []any
					forbid []string
				}{
					{
						name: "ontology_edges",
						query: fmt.Sprintf(`
							SELECT src_path, dst_path FROM ontology_edges WHERE src_path IN (%s)
							UNION ALL
							SELECT src_path, dst_path FROM ontology_edges WHERE dst_path IN (%s) AND src_path NOT IN (%s)
						`, holders, holders, holders),
						args:   tripleNotes,
						forbid: []string{"SCAN ontology_edges", "AUTOMATIC"},
					},
					{
						name: "graph_doc_edges",
						query: fmt.Sprintf(`
							SELECT src_path, dst_path, kind, COUNT(*) FROM (
								SELECT src_path, dst_path, kind FROM graph_doc_edges WHERE src_path IN (%s) AND (kind = 'wikilink' OR kind = 'mdlink' OR kind GLOB 'note_link:*')
								UNION ALL
								SELECT src_path, dst_path, kind FROM graph_doc_edges WHERE dst_path IN (%s) AND src_path NOT IN (%s) AND (kind = 'wikilink' OR kind = 'mdlink' OR kind GLOB 'note_link:*')
							) GROUP BY src_path, dst_path, kind
						`, holders, holders, holders),
						args:   tripleNotes,
						forbid: []string{"SCAN graph_doc_edges", "AUTOMATIC"},
					},
					{
						name: "mentions",
						query: fmt.Sprintf(`
							SELECT src_path, dst_path, COUNT(*) FROM (
								SELECT d.path AS src_path, a.path AS dst_path
								FROM intel_doc_sections d
								CROSS JOIN intel_edges e ON e.src_type = 'doc_section' AND e.src_row_id = d.id AND e.dst_type = 'anchor' AND e.kind = 'mentions'
								CROSS JOIN intel_code_anchors a ON a.id = e.dst_row_id
								WHERE d.path IN (%s)
								UNION ALL
								SELECT d.path AS src_path, a.path AS dst_path
								FROM intel_code_anchors a
								CROSS JOIN intel_edges e ON e.dst_type = 'anchor' AND e.dst_row_id = a.id AND e.src_type = 'doc_section' AND e.kind = 'mentions'
								CROSS JOIN intel_doc_sections d ON d.id = e.src_row_id
								WHERE a.path IN (%s) AND d.path NOT IN (%s)
							) GROUP BY src_path, dst_path
						`, holders, holders, holders),
						args:   tripleNotes,
						forbid: []string{"SCAN d", "SCAN a", "SCAN e", "AUTOMATIC"},
					},
					{
						name: "coderef",
						query: fmt.Sprintf(`
							SELECT src_path, dst_path, COUNT(*) FROM (
								SELECT l.src_path, l.dst_path FROM doc_links l WHERE l.src_type = 'code' AND l.dst_kind = 'note' AND l.src_path IN (%s)
								UNION ALL
								SELECT l.src_path, l.dst_path FROM doc_links l WHERE +l.src_type = 'code' AND l.dst_kind = 'note' AND l.dst_path IN (%s) AND l.src_path NOT IN (%s)
							) GROUP BY src_path, dst_path
						`, holders, holders, holders),
						args:   tripleNotes,
						forbid: []string{"SCAN l", "AUTOMATIC"},
					},
					{
						name: "code_code",
						query: fmt.Sprintf(`
							SELECT src_path, dst_path, kind, COUNT(*) FROM (
								SELECT src.path AS src_path, dst.path AS dst_path, e.kind
								FROM intel_code_anchors src
								CROSS JOIN intel_edges e ON e.src_type = 'anchor' AND e.src_row_id = src.id AND e.dst_type = 'anchor' AND e.kind NOT IN ('defines', 'mentions')
								CROSS JOIN intel_code_anchors dst ON dst.id = e.dst_row_id
								WHERE src.path IN (%s)
								UNION ALL
								SELECT src.path AS src_path, dst.path AS dst_path, e.kind
								FROM intel_code_anchors dst
								CROSS JOIN intel_edges e ON e.dst_type = 'anchor' AND e.dst_row_id = dst.id AND e.src_type = 'anchor' AND e.kind NOT IN ('defines', 'mentions')
								CROSS JOIN intel_code_anchors src ON src.id = e.src_row_id
								WHERE dst.path IN (%s) AND src.path NOT IN (%s)
							) GROUP BY src_path, dst_path, kind
						`, holders, holders, holders),
						args:   tripleCode,
						forbid: []string{"SCAN src", "SCAN dst", "SCAN e", "AUTOMATIC"},
					},
				} {
					plan := explainQueryPlan(t, store, check.query, check.args)
					for _, bad := range check.forbid {
						require.NotContains(t, plan, bad, "%s plan scanned:\n%s", check.name, plan)
					}
					require.NotContains(t, plan, "(src_type=?)", "%s coderef dst arm scanned src_type:\n%s", check.name, plan)
				}
			})
		}
	}
}

func TestOntologyEdgesForPaths_DeduplicatesCrossChunkEdges(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "index.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	// Exceed sqliteValuesBatchMaxParams/3 so first and last paths land in separate chunks.
	count := sqliteValuesBatchMaxParams/3 + 50
	paths := make([]string, count)
	for i := range count {
		paths[i] = fmt.Sprintf("notes/p-%04d.md", i)
	}
	crossEdge := OntologyEdgeRow{
		SrcPath:      paths[0],
		RelationName: "relates",
		DstPath:      paths[count-1],
		DstType:      "Note",
		Provenance:   "field",
		Structural:   true,
	}
	require.NoError(t, store.ReplaceOntologySnapshot(ctx, OntologySnapshot{
		Edges:       []OntologyEdgeRow{crossEdge},
		SchemaState: OntologySchemaState{Ready: true},
	}))

	got, err := store.OntologyEdgesForPaths(ctx, paths, true, "", 0)
	require.NoError(t, err)
	require.Len(t, got, 1, "edge spanning two chunks must not be duplicated")
	require.Equal(t, paths[0], got[0].SrcPath)
	require.Equal(t, paths[count-1], got[0].DstPath)
}

func TestGraphPathSnapshot_PinsConsistentReadViewAcrossConcurrentWrites(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "index.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, "notes/a.md", GraphDocEdgeKindWikilink, []string{"notes/b.md"}))
	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, "notes/b.md", GraphDocEdgeKindWikilink, []string{"notes/c.md"}))

	snap, err := store.BeginGraphPathSnapshot(ctx)
	require.NoError(t, err)
	defer func() { _ = snap.Close() }()

	within, err := snap.WithinGraphLimits(ctx, 1000, 1000)
	require.NoError(t, err)
	require.True(t, within)

	// Mutate the graph after the snapshot has been pinned.
	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, "notes/b.md", GraphDocEdgeKindWikilink, nil))
	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, "notes/a.md", GraphDocEdgeKindWikilink, []string{"notes/d.md"}))

	// The pinned snapshot still observes the original a->b->c graph and not d.
	_, okD, err := snap.ResolveGraphPathEndpointExact(ctx, "notes/d.md")
	require.NoError(t, err)
	require.False(t, okD)

	edgesB, err := snap.GraphDocEdges(ctx, readmodel.GraphDocEdgeQuery{Paths: []string{"notes/b.md"}, IncludeCode: true})
	require.NoError(t, err)
	var pairs []string
	for _, e := range edgesB {
		pairs = append(pairs, e.SrcPath+"->"+e.DstPath)
	}
	require.ElementsMatch(t, []string{"notes/a.md->notes/b.md", "notes/b.md->notes/c.md"}, pairs)

	// A new snapshot opened after the write sees the updated graph.
	fresh, err := store.BeginGraphPathSnapshot(ctx)
	require.NoError(t, err)
	defer func() { _ = fresh.Close() }()
	epD, okD, err := fresh.ResolveGraphPathEndpointExact(ctx, "notes/d.md")
	require.NoError(t, err)
	require.True(t, okD)
	require.Equal(t, "note:notes/d.md", epD)
}

func TestGraphPathSnapshot_HasAnyEdgeAndLimits(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "index.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	checkHasEdge := func(want bool) {
		t.Helper()
		snap, err := store.BeginGraphPathSnapshot(ctx)
		require.NoError(t, err)
		defer func() { _ = snap.Close() }()
		got, err := snap.HasAnyGraphPathEdge(ctx)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}

	checkHasEdge(false)

	// Self-loops in ontology_edges and graph_doc_edges and dangling mentions do not count.
	require.NoError(t, store.ReplaceOntologySnapshot(ctx, OntologySnapshot{
		Edges: []OntologyEdgeRow{
			{SrcPath: "notes/self.md", RelationName: "self", DstPath: "notes/self.md", DstType: "Note", Provenance: "field", Structural: true},
		},
		SchemaState: OntologySchemaState{Ready: true},
	}))
	_, err = store.db.ExecContext(ctx, `INSERT INTO graph_doc_edges(src_path, dst_path, kind, confidence, confidence_score, source_location) VALUES ('notes/self.md', 'notes/self.md', 'wikilink', 'extracted', 1.0, '')`)
	require.NoError(t, err)
	_, err = store.db.ExecContext(ctx, `INSERT INTO intel_edges(src_type, src_row_id, dst_type, dst_row_id, kind) VALUES ('doc_section', 999, 'anchor', 999, 'mentions')`)
	require.NoError(t, err)
	checkHasEdge(false)

	// Adding an embedded node yields an embeds edge.
	require.NoError(t, store.ReplaceOntologyNodes(ctx, []string{"docs/spec.md"}, []readmodel.NodeRow{{
		NodeID: "emb-1", NotePath: "docs/spec.md", NodeRefJSON: `{"notePath":"docs/spec.md","kind":"EMBEDDED","nodeId":"emb-1"}`,
		NodeKind: "EMBEDDED", TypeName: "Story", SourceLocator: "docs/spec.md#^s1", BlockID: "s1", UpdatedAt: 1,
	}}))
	checkHasEdge(true)

	// WithinGraphLimits returns false when row bounds exceed the requested limits.
	snap, err := store.BeginGraphPathSnapshot(ctx)
	require.NoError(t, err)
	defer func() { _ = snap.Close() }()
	within, err := snap.WithinGraphLimits(ctx, 1, 1)
	require.NoError(t, err)
	require.False(t, within)
	within, err = snap.WithinGraphLimits(ctx, 100, 100)
	require.NoError(t, err)
	require.True(t, within)
}
