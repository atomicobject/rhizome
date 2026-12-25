package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/stretchr/testify/require"
)

func TestNoteMetadataSearchRegionsReplaceLexicalFTS(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "intel.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	snapshot := NoteMetadataSnapshot{
		State: NoteMetadataState{NotesHash: "v1", RawNotesHash: "v1", LoadedAt: 1, Ready: true},
		Notes: []NoteMetadataRow{
			{Path: "reports/visible.html", Title: "Visible", FormatID: "html", ContentHash: "v1"},
			{Path: "reports/script.html", Title: "Script", FormatID: "html", ContentHash: "s1"},
			{Path: "notes/markdown.md", Title: "Markdown", FormatID: "markdown", ContentHash: "m1"},
		},
		SearchRegions: []NoteSearchRegionRow{
			{NotePath: "reports/visible.html", Ordinal: 0, Origin: "derived", Kind: "visible", Text: "sharedtoken", MediaType: "text/plain"},
			{NotePath: "reports/script.html", Ordinal: 0, Origin: "derived", Kind: "supplemental", Text: "sharedtoken", MediaType: "application/javascript"},
			{NotePath: "notes/markdown.md", Ordinal: 0, Origin: "authored", Kind: "visible", Text: "markdownonlytoken", MediaType: "text/markdown"},
		},
	}
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, snapshot))

	rows, err := store.SearchIntelFTS(ctx, "sharedtoken", 1)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, noteRegionFTSVisible, rows[0].Type)
	require.Equal(t, "reports/visible.html", rows[0].Path)

	rows, err = store.SearchIntelFTS(ctx, "markdownonlytoken", 10)
	require.NoError(t, err)
	require.Empty(t, rows, "Markdown search regions must not duplicate structural section FTS")

	delta := NoteMetadataDelta{
		State:         NoteMetadataState{NotesHash: "v2", RawNotesHash: "v2", LoadedAt: 2, Ready: true},
		Notes:         []NoteMetadataRow{{Path: "reports/visible.html", Title: "Visible", FormatID: "html", ContentHash: "v2"}},
		SearchRegions: []NoteSearchRegionRow{{NotePath: "reports/visible.html", Ordinal: 0, Origin: "derived", Kind: "visible", Text: "replacementtoken", MediaType: "text/plain"}},
		DeletedPaths:  []string{"reports/script.html"},
	}
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, delta))

	rows, err = store.SearchIntelFTS(ctx, "sharedtoken", 10)
	require.NoError(t, err)
	require.Empty(t, rows)
	rows, err = store.SearchIntelFTS(ctx, "replacementtoken", 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "reports/visible.html", rows[0].Path)
}

func TestSearchIntelFTSNoteScopesIncludeProviderRegions(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "note-scope.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		State: NoteMetadataState{NotesHash: "v1", RawNotesHash: "v1", LoadedAt: 1, Ready: true},
		Notes: []NoteMetadataRow{
			{Path: "reports/visible.html", Title: "Visible", FormatID: "html", ContentHash: "v1"},
			{Path: "reports/script.html", Title: "Script", FormatID: "html", ContentHash: "s1"},
		},
		SearchRegions: []NoteSearchRegionRow{
			{NotePath: "reports/visible.html", Ordinal: 0, Origin: "derived", Kind: "visible", Text: "needle", MediaType: "text/plain"},
			{NotePath: "reports/script.html", Ordinal: 0, Origin: "derived", Kind: "supplemental", Text: "needle", MediaType: "application/javascript"},
		},
	}))
	require.NoError(t, store.ReplaceIntelCodeFile(ctx, "pkg/code.go", []codeanchor.IntelAnchor{{
		AnchorID: "code", Lang: codeanchor.LangGo, Kind: "function", Path: "pkg/code.go", Symbol: "Code", Fingerprint: "code",
	}}, nil, []codeanchor.IntelFTSRow{{ItemType: "anchor", ItemID: "code", Path: "pkg/code.go", Title: "Code", Body: "needle needle needle"}}))
	_, err = store.db.ExecContext(ctx, `INSERT INTO ontology_note_types(note_path, type_name, schema_hash, updated_at) VALUES
		('reports/visible.html', 'Report', 'schema', 1), ('reports/script.html', 'Report', 'schema', 1)`)
	require.NoError(t, err)
	for name, filters := range map[string]IntelSearchFilters{
		"note scope": {Types: []string{"note"}},
		"note type":  {NoteTypes: []string{"Report"}},
	} {
		t.Run(name, func(t *testing.T) {
			rows, err := store.SearchIntelFTSFiltered(ctx, "needle", 10, filters)
			require.NoError(t, err)
			require.Len(t, rows, 2)
			require.ElementsMatch(t, []string{"reports/visible.html", "reports/script.html"}, []string{rows[0].Path, rows[1].Path})
			rows, err = store.SearchIntelFTSFiltered(ctx, "needle", 1, filters)
			require.NoError(t, err)
			require.Len(t, rows, 1)
			require.Equal(t, "reports/visible.html", rows[0].Path)
		})
	}
}

func TestNoteRegionFTSLookupSeeksItemRanges(t *testing.T) {
	t.Parallel()

	store := newOwnershipTransitionStore(t)
	for _, count := range []int{1, 400} {
		args := make([]any, count)
		for i := range args {
			args[i] = fmt.Sprintf("notes/%d.html", i)
		}
		plan := explainQueryPlan(t, store, noteRegionFTSLookupSQL(count), args)
		t.Log(plan)
		require.Contains(t, plan, "SEARCH intel_fts_rowid USING PRIMARY KEY")
		require.Contains(t, plan, "item_type=? AND item_id>? AND item_id<?")
		require.NotContains(t, plan, "SCAN intel_fts")
		require.NotContains(t, plan, "VIRTUAL TABLE")
	}
}

func TestNoteRegionFTSReplacementOnlyDeletesExactPath(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newOwnershipTransitionStore(t)
	paths := []string{"notes/α.md", "notes/α.md:1", "notes/α.md:extra.md", "notes/α.md;other", "notes/α.md:1:2"}
	var regions []NoteSearchRegionRow
	for _, path := range paths {
		for i, kind := range []string{"visible", "supplemental"} {
			regions = append(regions, NoteSearchRegionRow{NotePath: path, Ordinal: 10 + i, Origin: "derived", Kind: kind, Text: "needle"})
		}
	}
	require.NoError(t, store.withWriteTx(ctx, func(tx *sql.Tx) error {
		if err := store.replaceAllNoteRegionFTSTx(ctx, tx, nil, regions); err != nil {
			return err
		}
		return store.replaceNoteRegionFTSPathsTx(ctx, tx, paths[:1], paths[1:2], nil, nil)
	}))
	hits, err := store.SearchIntelFTS(ctx, "needle", 20)
	require.NoError(t, err)
	var got []string
	for _, hit := range hits {
		got = append(got, hit.Path)
	}
	require.ElementsMatch(t, append(paths[2:], paths[2:]...), got)
	var mapped int
	require.NoError(t, store.db.QueryRowContext(ctx, "SELECT count(*) FROM intel_fts_rowid").Scan(&mapped))
	require.Equal(t, len(got), mapped)
}

// Ranking must not read the text of a match that cannot reach the limit: broad words match
// thousands of rows. Removing that text makes any read of it fail.
func TestSearchIntelFTSReadsTextOnlyForTopMatches(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "bounded.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	var regions []NoteSearchRegionRow
	var notes []NoteMetadataRow
	for i := range 40 {
		path := fmt.Sprintf("reports/%02d.html", i)
		notes = append(notes, NoteMetadataRow{Path: path, Title: path, FormatID: "html", ContentHash: "v1"})
		regions = append(regions, NoteSearchRegionRow{NotePath: path, Origin: "derived", Kind: "visible", Text: "needle" + strings.Repeat(" filler", i), MediaType: "text/plain"})
	}
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		State: NoteMetadataState{NotesHash: "v1", RawNotesHash: "v1", LoadedAt: 1, Ready: true},
		Notes: notes, SearchRegions: regions,
	}))
	want, err := store.SearchIntelFTS(ctx, "needle", 40)
	require.NoError(t, err)
	require.Len(t, want, 40)

	_, err = store.db.ExecContext(ctx, `DELETE FROM intel_fts_content WHERE id NOT IN (
		SELECT fts_rowid FROM intel_fts_rowid ORDER BY fts_rowid LIMIT 3)`)
	require.NoError(t, err)
	got, err := store.SearchIntelFTS(ctx, "needle", 3)
	require.NoError(t, err)
	require.Equal(t, want[:3], got)
}

func TestSearchIntelFTSOrdersTiesByIdentity(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "ties.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	var regions []NoteSearchRegionRow
	for _, ordinal := range []int{2, 10, 1} {
		regions = append(regions, NoteSearchRegionRow{NotePath: "reports/a.html", Ordinal: ordinal, Origin: "derived", Kind: "visible", Text: "needle", MediaType: "text/plain"})
	}
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		State: NoteMetadataState{NotesHash: "v1", RawNotesHash: "v1", LoadedAt: 1, Ready: true},
		Notes: []NoteMetadataRow{{Path: "reports/a.html", Title: "A", FormatID: "html", ContentHash: "v1"}}, SearchRegions: regions,
	}))
	var joined string
	require.NoError(t, store.db.QueryRowContext(ctx, `SELECT group_concat(item_id, '|' ORDER BY fts_rowid) FROM intel_fts_rowid`).Scan(&joined))
	inserted := strings.Split(joined, "|")
	require.Len(t, inserted, 3)
	require.False(t, slices.IsSorted(inserted), "the rows must not already be in identity order")
	for limit := 1; limit <= 3; limit++ {
		rows, err := store.SearchIntelFTS(ctx, "needle", limit)
		require.NoError(t, err)
		var got []string
		for _, row := range rows {
			got = append(got, row.ID)
		}
		require.Equal(t, slices.Sorted(slices.Values(inserted))[:limit], got)
	}
}
