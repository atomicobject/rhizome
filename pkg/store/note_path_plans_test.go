package store

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func openNoteFixture(t *testing.T, snapshot NoteMetadataSnapshot) *Store {
	t.Helper()
	store, err := Open(currentSchemaTestDBPath(t, "notes.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	snapshot.State = NoteMetadataState{NotesHash: "notes", LoadedAt: 1, Ready: true}
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(context.Background(), snapshot))
	return store
}

func TestNotePathLookupsSeekIndexesInsteadOfScanningTheVault(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	var snapshot NoteMetadataSnapshot
	for i := range 400 {
		notePath := fmt.Sprintf("notes/b%02d/spec-%04d.md", i%20, i)
		snapshot.Notes = append(snapshot.Notes, NoteMetadataRow{Path: notePath, Title: fmt.Sprintf("Spec %04d", i)})
		snapshot.Tags = append(snapshot.Tags, NoteTagRow{NotePath: notePath, TagNorm: "area/one"})
		snapshot.PropertyValues = append(snapshot.PropertyValues, NotePropertyValueRow{
			NotePath: notePath, PropertyName: "aliases", Source: NotePropertySourceFrontmatter,
			ValueText: fmt.Sprintf("ALIAS-%04d", i), ValueNorm: fmt.Sprintf("alias-%04d", i), ValueKind: NotePropertyValueString,
		})
	}
	store := openNoteFixture(t, snapshot)

	oneToken, oneTokenArgs := notePathsBySearchTokenPrefixesSQL(NoteSearchScopePath, []string{"spec"}, false)
	twoTokens, twoTokenArgs := notePathsBySearchTokenPrefixesSQL(NoteSearchScopeSegment, []string{"spec", "00"}, true)
	holders := sqlPlaceholderList(3)
	keys := []any{"a", "b", "c"}
	queries := map[string]struct {
		sql  string
		args []any
		want []string
	}{
		"path prefix":         {notePathsUnderSQL, []any{"notes", "notes/", "notes0"}, []string{"(path=?)", "(path>? AND path<?)"}},
		"bounded path prefix": {notePathsUnderSQL + " LIMIT ?", []any{"notes", "notes/", "notes0", 5}, []string{"(path=?)", "(path>? AND path<?)"}},
		"first segment":       {notePathsByFirstSegmentPrefixSQL, []any{"n", "o"}, []string{"idx_notes_first_segment_norm (first_segment_norm>? AND first_segment_norm<?)"}},
		"tag":                 {notePathsByTagSQL, []any{"area", "area/", "area0"}, []string{"idx_note_tags_tag (tag_norm=?)", "idx_note_tags_tag (tag_norm>? AND tag_norm<?)"}},
		"one search token":    {oneToken, oneTokenArgs, []string{"SEARCH t0 USING COVERING INDEX idx_note_search_terms_lookup (scope=? AND token_text>? AND token_text<?)"}},
		"two search tokens":   {twoTokens, twoTokenArgs, []string{"SEARCH t0 USING COVERING INDEX idx_note_search_terms_lookup (scope=? AND token_text>? AND token_text<?)", "(note_id=? AND scope=?"}},
		"link keys":           {noteKeyClaimantsSQL(holders), append(keys[:3:3], keys...), []string{"idx_notes_note_key_full (note_key_full=?)", "idx_notes_note_key_base (note_key_base=?)"}},
		"link aliases":        {noteAliasClaimantsSQL(holders), keys, []string{"(property_name=?)", "idx_note_property_values_lookup (property_id=? AND value_norm=?)"}},
	}
	for _, statistics := range []string{"without ANALYZE", "with ANALYZE"} {
		if statistics == "with ANALYZE" {
			_, err := store.db.ExecContext(ctx, `ANALYZE`)
			require.NoError(t, err)
		}
		for name, query := range queries {
			rows, err := store.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+query.sql, query.args...)
			require.NoError(t, err, name)
			plan := readExplainPlan(t, rows)
			require.NoError(t, rows.Close())
			require.NotContains(t, plan, "SCAN ", "%s %s", name, statistics)
			for _, want := range query.want {
				require.Contains(t, plan, want, "%s %s", name, statistics)
			}
		}
	}
}

func TestNoteLinkCandidateLookupsSeekIndexesAtFullBatchAndSkewedData(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	var snapshot NoteMetadataSnapshot
	for i := range 2000 {
		notePath := fmt.Sprintf("dir%02d/shared-%02d.md", i/25, i%25)
		snapshot.Notes = append(snapshot.Notes, NoteMetadataRow{Path: notePath, Title: fmt.Sprintf("Shared %04d", i)})
		snapshot.PropertyValues = append(snapshot.PropertyValues, NotePropertyValueRow{
			NotePath: notePath, PropertyName: "aliases", Source: NotePropertySourceFrontmatter,
			ValueText: fmt.Sprintf("COMMON-%02d", i%10), ValueNorm: fmt.Sprintf("common-%02d", i%10), ValueKind: NotePropertyValueString,
		})
	}
	store := openNoteFixture(t, snapshot)
	_, err := store.db.ExecContext(ctx, `ANALYZE`)
	require.NoError(t, err)

	fullKeyBatch := sqliteValuesBatchMaxParams / 2
	missingKeys := make([]any, fullKeyBatch)
	for i := range missingKeys {
		missingKeys[i] = fmt.Sprintf("missing-key-%04d", i)
	}
	keyHolders := sqlPlaceholderList(fullKeyBatch)
	rows, err := store.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+noteKeyClaimantsSQL(keyHolders), append(missingKeys[:fullKeyBatch:fullKeyBatch], missingKeys...)...)
	require.NoError(t, err)
	keyPlan := readExplainPlan(t, rows)
	require.NoError(t, rows.Close())
	require.NotContains(t, keyPlan, "SCAN ")
	require.Contains(t, keyPlan, "idx_notes_note_key_full (note_key_full=?)")
	require.Contains(t, keyPlan, "idx_notes_note_key_base (note_key_base=?)")

	aliasBatch := sqliteValuesBatchMaxParams
	missingAliases := make([]any, aliasBatch)
	for i := range missingAliases {
		missingAliases[i] = fmt.Sprintf("missing-alias-%04d", i)
	}
	aliasHolders := sqlPlaceholderList(aliasBatch)
	rows, err = store.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+noteAliasClaimantsSQL(aliasHolders), missingAliases...)
	require.NoError(t, err)
	aliasPlan := readExplainPlan(t, rows)
	require.NoError(t, rows.Close())
	require.NotContains(t, aliasPlan, "SCAN ")
	require.Contains(t, aliasPlan, "idx_note_property_values_lookup (property_id=? AND value_norm=?)")
}

func TestNotePathPrefixLookupsMatchLiteralBytes(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openNoteFixture(t, NoteMetadataSnapshot{
		Notes: []NoteMetadataRow{
			{Path: "100%/a.md"}, {Path: "100x/a.md"}, {Path: "a_b/one.md"}, {Path: "acb/one.md"},
			{Path: "docs.md"}, {Path: "docs/z.md"}, {Path: "docs/a/b.md"}, {Path: "docs-old/a.md"},
			{Path: "été/x.md"}, {Path: "étude/x.md"}, {Path: "zz/50%off.md"}, {Path: "zz/50 off.md"},
		},
		Tags: []NoteTagRow{
			{NotePath: "docs.md", TagNorm: "area"}, {NotePath: "docs.md", TagNorm: "area/one"},
			{NotePath: "docs/z.md", TagNorm: "area/two"}, {NotePath: "docs/a/b.md", TagNorm: "area-old"},
			{NotePath: "a_b/one.md", TagNorm: "a_b/x"}, {NotePath: "acb/one.md", TagNorm: "acb/x"},
		},
	})

	for prefix, want := range map[string][]string{
		"docs": {"docs/a/b.md", "docs/z.md"}, "docs/a/b.md": {"docs/a/b.md"}, "100%": {"100%/a.md"},
		"a_b": {"a_b/one.md"}, "été": {"été/x.md"}, "missing": nil,
	} {
		got, err := store.CurrentNotePathsByPathPrefix(ctx, prefix)
		require.NoError(t, err)
		require.Equal(t, want, got, prefix)
	}
	for prefix, want := range map[string][]string{"ét": {"étude/x.md", "été/x.md"}, "100%": {"100%/a.md"}, "a_": {"a_b/one.md"}} {
		got, err := store.CurrentNotePathsByFirstSegmentPrefix(ctx, prefix, false)
		require.NoError(t, err)
		require.Equal(t, want, got, prefix)
	}
	for tag, want := range map[string][]string{"area": {"docs.md", "docs/z.md"}, "a_b": {"a_b/one.md"}, "area/one": {"docs.md"}} {
		got, err := store.CurrentNotePathsByTag(ctx, tag)
		require.NoError(t, err)
		require.Equal(t, want, got, tag)
	}
	got, err := store.CurrentNotePathsBySearchTokenPrefixes(ctx, NoteSearchScopePath, []string{"zz", "50%"}, false)
	require.NoError(t, err)
	require.Equal(t, []string{"zz/50%off.md"}, got)
}
