package store

import (
	"context"
	"math"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/stretchr/testify/require"
)

func seedNoteOnlyGraphStore(t *testing.T, ctx context.Context, s *Store) NoteOnlyGraphScoreDigestOptions {
	t.Helper()
	var notes []NoteMetadataRow
	for _, n := range []string{"a", "b", "c"} {
		p := "notes/" + n + ".md"
		notes = append(notes, NoteMetadataRow{
			Path: p, Title: n, ContentHash: "h-" + n, IndexerVersion: "n1", Mtime: 10, Size: 10, FormatID: "markdown",
			Projection: NoteProjectionState{ProviderVersion: "md-v1", ProjectionVersion: "p-v1", SourceContentHash: "h-" + n, Status: NoteProjectionStatusCurrent, UpdatedAt: 100},
		})
	}
	require.NoError(t, s.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		State:         NoteMetadataState{NotesHash: "nh-1", RawNotesHash: "rnh-1", LoadedAt: 100, Ready: true},
		Notes:         notes,
		WikilinkEdges: []GraphDocEdgeRow{{SrcPath: "notes/a.md", DstPath: "notes/b.md", Kind: GraphDocEdgeKindWikilink, Confidence: EdgeConfidenceExtracted, ConfidenceScore: 1.0}},
	}))
	for _, n := range notes {
		require.NoError(t, s.ReplaceIntelDocSections(ctx, n.Path, []codeanchor.IntelDocSection{{SectionID: "sec:" + n.Path, Path: n.Path, Title: "Body", Level: 1, Content: "prose", Fingerprint: "fp:" + n.Path}}, nil, nil))
	}
	require.NoError(t, s.ReplaceGraphDocScores(ctx, []GraphDocScore{
		{DocPath: "notes/a.md", DocType: "note", Hub: 1, Community: "notes/a.md", Outbound: 1, UpdatedAt: 500},
		{DocPath: "notes/b.md", DocType: "note", Authority: 1, Community: "notes/a.md", Inbound: 1, UpdatedAt: 500},
		{DocPath: "notes/c.md", DocType: "note", Community: "notes/c.md", UpdatedAt: 500},
	}))
	return NoteOnlyGraphScoreDigestOptions{ScopeConfigHash: "scope-1", ParserConfigHash: "parser-1", IndexerVersion: "idx-1", NoteIndexerVersion: "nidx-1"}
}

func TestNoteOnlyGraphScoreDigest_EligibilityAndSensitivity(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newOwnershipTransitionStore(t)
	opts := seedNoteOnlyGraphStore(t, ctx, s)

	base, ok, err := s.NoteOnlyGraphScoreDigest(ctx, opts)
	require.NoError(t, err)
	require.True(t, ok)

	for _, q := range []string{
		`UPDATE notes SET title='A2', content_hash='h-a2', mtime=999, size=42 WHERE path='notes/a.md'`,
		`UPDATE note_projection_state SET source_content_hash='h-a2' WHERE note_id=(SELECT id FROM notes WHERE path='notes/a.md')`,
		`UPDATE graph_doc_edges SET source_location='L99', link_text='shifted' WHERE src_path='notes/a.md'`,
	} {
		_, err := s.db.ExecContext(ctx, q)
		require.NoError(t, err)
	}
	require.NoError(t, s.ReplaceIntelDocSections(ctx, "notes/a.md", []codeanchor.IntelDocSection{
		{SectionID: "s1", Path: "notes/a.md", Title: "One", Level: 1, Content: "new", Fingerprint: "f1"},
		{SectionID: "s2", Path: "notes/a.md", Title: "Two", Level: 2, Content: "more", Fingerprint: "f2"},
	}, nil, nil))
	afterProse, ok, err := s.NoteOnlyGraphScoreDigest(ctx, opts)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, base, afterProse)

	for _, tc := range []struct {
		name string
		fn   func(*Store, *NoteOnlyGraphScoreDigestOptions)
	}{
		{"scope", func(_ *Store, o *NoteOnlyGraphScoreDigestOptions) { o.ScopeConfigHash = "scope-2" }},
		{"parser", func(_ *Store, o *NoteOnlyGraphScoreDigestOptions) { o.ParserConfigHash = "parser-2" }},
		{"rewire", func(st *Store, _ *NoteOnlyGraphScoreDigestOptions) {
			_, e := st.db.ExecContext(ctx, `UPDATE graph_doc_edges SET dst_path='notes/c.md'`)
			require.NoError(t, e)
		}},
		{"confidence", func(st *Store, _ *NoteOnlyGraphScoreDigestOptions) {
			_, e := st.db.ExecContext(ctx, `UPDATE graph_doc_edges SET confidence_score=?`, math.Nextafter(1, 0))
			require.NoError(t, e)
		}},
		{"projver", func(st *Store, _ *NoteOnlyGraphScoreDigestOptions) {
			_, e := st.db.ExecContext(ctx, `UPDATE note_projection_state SET projection_version='p-v2' WHERE note_id=(SELECT id FROM notes WHERE path='notes/a.md')`)
			require.NoError(t, e)
		}},
	} {
		t.Run("diff/"+tc.name, func(t *testing.T) {
			st := newOwnershipTransitionStore(t)
			o := seedNoteOnlyGraphStore(t, ctx, st)
			tc.fn(st, &o)
			got, eligible, err := st.NoteOnlyGraphScoreDigest(ctx, o)
			require.NoError(t, err)
			require.True(t, eligible)
			require.NotEqual(t, base, got)
		})
	}

	for _, tc := range []struct {
		name string
		sql  string
	}{
		{"unready metadata", `UPDATE note_metadata_state SET ready=0`},
		{"missing metadata", `DELETE FROM note_metadata_state`},
		{"stale projection", `UPDATE note_projection_state SET status='stale' WHERE note_id=(SELECT id FROM notes WHERE path='notes/a.md')`},
		{"hash mismatch", `UPDATE note_projection_state SET source_content_hash='x' WHERE note_id=(SELECT id FROM notes WHERE path='notes/a.md')`},
		{"abs note", `UPDATE notes SET path='/abs/a.md' WHERE path='notes/a.md'`},
		{"rel traversal section", `UPDATE intel_doc_sections SET path='../a.md' WHERE path='notes/a.md'`},
		{"drive edge", `UPDATE graph_doc_edges SET dst_path='C:/b.md'`},
		{"code file", `INSERT INTO files(path, lang, parse_status) VALUES ('src/a.go', 'go', 'ok')`},
		{"code doc_link", `INSERT INTO doc_links(src_type, src_path, dst_kind, dst_path, updated_at) VALUES ('code', 'src/a.go', 'note', 'notes/a.md', 1)`},
		{"ontology node", `INSERT INTO ontology_nodes(node_id, note_path, node_ref_json, node_kind, start_byte, end_byte, updated_at) VALUES ('n1', 'notes/a.md', '{}', 'NOTE', 0, 1, 1)`},
		{"anchor score", `INSERT INTO graph_anchor_scores(anchor_id, pagerank, updated_at) VALUES ('a1', 1.0, 1)`},
		{"code doc score", `INSERT INTO graph_doc_scores(doc_path, doc_type, hub, authority, community, inbound, outbound, updated_at) VALUES ('src/a.go', 'code', 1, 1, 'c', 0, 0, 1)`},
	} {
		t.Run("ineligible/"+tc.name, func(t *testing.T) {
			st := newOwnershipTransitionStore(t)
			o := seedNoteOnlyGraphStore(t, ctx, st)
			_, err := st.db.ExecContext(ctx, tc.sql)
			require.NoError(t, err)
			_, eligible, err := st.NoteOnlyGraphScoreDigest(ctx, o)
			require.NoError(t, err)
			require.False(t, eligible)
		})
	}
}

func TestRecordGraphScoreReuseState_CorruptCacheAndDoNothingRestore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newOwnershipTransitionStore(t)
	opts := seedNoteOnlyGraphStore(t, ctx, s)

	for _, raw := range []string{"{bad", `{"version":1,"digest":"d","post_web_fp":"fp"}`, `{"version":999,"digest":"d","post_web_fp":"fp"}`} {
		require.NoError(t, s.SetMetadata(ctx, MetaKeyGraphScoreReuseState, raw))
		_, ok, err := s.GetGraphScoreReuseState(ctx)
		require.NoError(t, err)
		require.False(t, ok)
	}

	digest, ok, err := s.NoteOnlyGraphScoreDigest(ctx, opts)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, s.RecordGraphScoreReuseState(ctx, digest, nil))
	fpBefore, err := s.GraphWebFingerprint(ctx)
	require.NoError(t, err)
	saved, ok, err := s.GetGraphScoreReuseState(ctx)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, GraphScoreReuseState{Version: GraphScoreReuseVersion, Digest: digest, PostWebFP: fpBefore}, saved)

	before, err := s.GraphDocScoresByPaths(ctx, []string{"notes/a.md", "notes/b.md"})
	require.NoError(t, err)
	_, err = s.db.ExecContext(ctx, `DELETE FROM graph_doc_scores WHERE doc_path='notes/a.md'`)
	require.NoError(t, err)
	staleB := before["notes/b.md"]
	staleB.Hub = 999
	require.NoError(t, s.RecordGraphScoreReuseState(ctx, digest, []GraphDocScore{before["notes/a.md"], staleB}))

	after, err := s.GraphDocScoresByPaths(ctx, []string{"notes/a.md", "notes/b.md"})
	require.NoError(t, err)
	require.Equal(t, before["notes/a.md"], after["notes/a.md"])
	require.Equal(t, before["notes/b.md"], after["notes/b.md"])
	updated, ok, err := s.GetGraphScoreReuseState(ctx)
	require.NoError(t, err)
	require.True(t, ok)
	fpAfter, err := s.GraphWebFingerprint(ctx)
	require.NoError(t, err)
	require.Equal(t, fpAfter, updated.PostWebFP)
	require.NotEqual(t, fpBefore, fpAfter)
}
