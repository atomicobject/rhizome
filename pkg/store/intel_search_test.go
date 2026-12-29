package store

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSearchIntelFTS(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := currentSchemaTestDBPath(t, "db.sqlite")
	store, err := Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	// Anchor
	_, err = store.db.ExecContext(ctx, `
		INSERT INTO intel_code_anchors(anchor_id, lang, kind, path, symbol, fqn, signature, doc_comment, start_byte, end_byte, start_line, end_line, fingerprint, updated_at)
		VALUES ('a1', 'go', 'function', 'pkg/foo.go', 'Foo', 'example.com/mod/pkg.Foo', '', '', 0, 1, 1, 1, 'fp', 1)
	`)
	require.NoError(t, err)
	_, err = store.db.ExecContext(ctx, `
		INSERT INTO intel_fts(item_type, item_id, path, title, body)
		VALUES ('anchor', 'a1', 'pkg/foo.go', 'Foo', 'Bar does things')
	`)
	require.NoError(t, err)

	// Doc section
	_, err = store.db.ExecContext(ctx, `
		INSERT INTO intel_doc_sections(section_id, path, title, level, start_byte, end_byte, content, fingerprint, updated_at)
		VALUES ('s1', 'notes/foo.md', 'Foo Note', 1, 0, 10, 'Foo note content', 'fp', 1)
	`)
	require.NoError(t, err)
	_, err = store.db.ExecContext(ctx, `
		INSERT INTO intel_fts(item_type, item_id, path, title, body)
		VALUES ('doc_section', 's1', 'notes/foo.md', 'Bar Note', 'Foo note content mentions Foo')
	`)
	require.NoError(t, err)

	results, err := store.SearchIntelFTS(ctx, "Foo", 10)
	require.NoError(t, err)
	require.Len(t, results, 2)
	types := []string{results[0].Type, results[1].Type}
	require.Contains(t, types, "anchor")
	require.Contains(t, types, "doc_section")
	for _, result := range results {
		if result.ID == "a1" {
			require.True(t, result.TitleHit)
			require.False(t, result.BodyHit)
		} else {
			require.False(t, result.TitleHit)
			require.True(t, result.BodyHit)
		}
	}
	punctuation, err := store.SearchIntelFTS(ctx, "Foo?", 10)
	require.NoError(t, err)
	require.Len(t, punctuation, 2)
	_, err = store.SearchIntelFTS(ctx, "how do modules have their embedding code prepared?", 10)
	require.NoError(t, err)
}

func TestSearchIntelFTS_OnlyMatchesSearchableText(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	_, err = store.db.ExecContext(ctx, `
		INSERT INTO intel_fts(item_type, item_id, path, title, body) VALUES
			('anchor', 'a1', 'pkg/main.go', 'Run', ''),
			('doc_section', 'opaqueid', 'notes/setup.md', 'Setup', ''),
			('anchor', 'a2', 'pkg/queue.go', 'Poll', ''),
			('anchor', 'a3', 'pkg/jobs.go', 'Enqueue', ''),
			('doc_section', 's1', 'notes/jobs.md', 'Jobs', 'Retry failed jobs'),
			(?, 'intro', 'notes/jobs.md', 'Jobs', 'Retry failed jobs')
	`, ontologyNoteIntroFTSType)
	require.NoError(t, err)

	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"anchor", nil},
		{"opaqueid", nil},
		{"queue", []string{"a2"}},
		{"enqueue", []string{"a3"}},
		{"retry", []string{"s1"}},
		{"anchor opaqueid queue enqueue retry", []string{"a2", "a3", "s1"}},
	} {
		t.Run(tc.query, func(t *testing.T) {
			rows, err := store.SearchIntelFTS(ctx, tc.query, 10)
			require.NoError(t, err)
			var ids []string
			for _, row := range rows {
				ids = append(ids, row.ID)
			}
			require.ElementsMatch(t, tc.want, ids)
		})
	}
}

func TestSearchIntelFTS_DownweightsPathMatches(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := currentSchemaTestDBPath(t, "db.sqlite")
	store, err := Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	// Path-only match (should rank lower than body match).
	_, err = store.db.ExecContext(ctx, `
		INSERT INTO intel_code_anchors(anchor_id, lang, kind, path, symbol, fqn, signature, doc_comment, start_byte, end_byte, start_line, end_line, fingerprint, updated_at)
		VALUES ('p1', 'go', 'module', 'pkg/chunker.go', 'chunker.go', '', '', '', 0, 0, 1, 1, 'fp', 1)
	`)
	require.NoError(t, err)
	_, err = store.db.ExecContext(ctx, `
		INSERT INTO intel_fts(item_type, item_id, path, title, body)
		VALUES ('anchor', 'p1', 'pkg/chunker.go', 'chunker.go', 'pkg/chunker.go')
	`)
	require.NoError(t, err)

	// Body match (should rank higher).
	_, err = store.db.ExecContext(ctx, `
		INSERT INTO intel_code_anchors(anchor_id, lang, kind, path, symbol, fqn, signature, doc_comment, start_byte, end_byte, start_line, end_line, fingerprint, updated_at)
		VALUES ('b1', 'go', 'function', 'pkg/foo.go', 'Foo', 'example.com/mod/pkg.Foo', '', '', 0, 1, 1, 1, 'fp', 1)
	`)
	require.NoError(t, err)
	_, err = store.db.ExecContext(ctx, `
		INSERT INTO intel_fts(item_type, item_id, path, title, body)
		VALUES ('anchor', 'b1', 'pkg/foo.go', 'Foo', 'chunker chunker chunker')
	`)
	require.NoError(t, err)

	results, err := store.SearchIntelFTS(ctx, "chunker", 10)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(results), 2)
	require.Equal(t, "b1", results[0].ID)
}

func TestSearchIntelFTS_RetainsDistinguishingSingleDigitsWithoutBareNumberExplosion(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	tx, err := store.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	for i := range 300 {
		id := fmt.Sprintf("s%d", i)
		path := fmt.Sprintf("n%d.md", i)
		title := fmt.Sprintf("Note %d", i)
		body := fmt.Sprintf("Plain text %d.", i)
		_, err = tx.ExecContext(ctx, `INSERT INTO intel_fts(item_type, item_id, path, title, body) VALUES ('doc_section', ?, ?, ?, ?)`, id, path, title, body)
		require.NoError(t, err)
	}
	for _, row := range [][4]string{
		{"p1", "phases/phase-1.md", "Phase 1 Scoping", "Initial scoping."},
		{"p2", "phases/phase-2.md", "Phase 2 Rollout", "Delivery rollout."},
		{"p12", "phases/phase-12.md", "Phase 12 Archive", "Archive cleanup."},
		{"p20", "phases/phase-20.md", "Phase 20 Review", "Long-term review."},
	} {
		_, err = tx.ExecContext(ctx, `INSERT INTO intel_fts(item_type, item_id, path, title, body) VALUES ('doc_section', ?, ?, ?, ?)`, row[0], row[1], row[2], row[3])
		require.NoError(t, err)
	}
	require.NoError(t, tx.Commit())

	plain7, err := store.SearchIntelFTS(ctx, "plain text 7", 100)
	require.NoError(t, err)
	require.NotEmpty(t, plain7)
	require.Equal(t, "n7.md", plain7[0].Path)

	plain77, err := store.SearchIntelFTS(ctx, "plain text 77", 100)
	require.NoError(t, err)
	require.NotEmpty(t, plain77)
	require.Equal(t, "n77.md", plain77[0].Path)

	phase2, err := store.SearchIntelFTS(ctx, "Phase 2", 25)
	require.NoError(t, err)
	require.NotEmpty(t, phase2)
	require.Equal(t, "phases/phase-2.md", phase2[0].Path)
	for _, row := range phase2 {
		require.NotEqual(t, "n2.md", row.Path, "unrelated note containing only '2' must not leak into Phase 2")
	}

	// Non-digit rows must keep exact 1x base BM25 score (no double-counting base words).
	phaseOnly, err := store.SearchIntelFTS(ctx, "Phase", 25)
	require.NoError(t, err)
	scoreByPath := func(rows []IntelSearchRow) map[string]float64 {
		out := make(map[string]float64, len(rows))
		for _, row := range rows {
			out[row.Path] = row.Score
		}
		return out
	}
	baseScores := scoreByPath(phaseOnly)
	phase2Scores := scoreByPath(phase2)
	require.InDelta(t, baseScores["phases/phase-1.md"], phase2Scores["phases/phase-1.md"], 1e-12)
	require.InDelta(t, baseScores["phases/phase-12.md"], phase2Scores["phases/phase-12.md"], 1e-12)
	require.Less(t, phase2Scores["phases/phase-2.md"], baseScores["phases/phase-2.md"], "matching the digit must improve (lower) BM25")

	noMatch, err := store.SearchIntelFTS(ctx, "nonexistent 2", 25)
	require.NoError(t, err)
	require.Empty(t, noMatch)

	bareDigit, err := store.SearchIntelFTS(ctx, "7", 25)
	require.NoError(t, err)
	require.Empty(t, bareDigit)
}

func TestSearchIntelFTS_PathOnlyRowsDoNotGetDigitCreditOrBodyHit(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	_, err = store.db.ExecContext(ctx, `
		INSERT INTO intel_fts(item_type, item_id, path, title, body) VALUES
			('anchor', 'a1', 'pkg/phase.go', 'retryLimit', 'returns 2 attempts'),
			('ontology_record', 'r1', 'projects/phase.md', 'Budget', 'Needs 2 people'),
			('doc_section', 's1', 'docs/overview.md', 'Phase overview', 'Summary of phase goals')
	`)
	require.NoError(t, err)

	baseRows, err := store.SearchIntelFTS(ctx, "Phase", 10)
	require.NoError(t, err)
	digitRows, err := store.SearchIntelFTS(ctx, "Phase 2", 10)
	require.NoError(t, err)
	require.Len(t, digitRows, 3)
	require.Equal(t, "s1", digitRows[0].ID, "real section must stay ahead of path-only rows with stray digits")

	byID := func(rows []IntelSearchRow) map[string]IntelSearchRow {
		out := make(map[string]IntelSearchRow, len(rows))
		for _, row := range rows {
			out[row.ID] = row
		}
		return out
	}
	baseByID := byID(baseRows)
	digitByID := byID(digitRows)
	for _, id := range []string{"a1", "r1"} {
		require.InDelta(t, baseByID[id].Score, digitByID[id].Score, 1e-12, "path-only row %s must not gain digit BM25 credit", id)
		require.False(t, digitByID[id].TitleHit, "path-only row %s must keep title_hit=false", id)
		require.False(t, digitByID[id].BodyHit, "path-only row %s must keep body_hit=false", id)
	}
}

func TestSearchIntelFTS_DigitQueryPlanUsesSingleFTSScan(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	stmt, args, ok := buildIntelFTSSearchSQL("phase plan 2", 25, IntelSearchFilters{})
	require.True(t, ok)

	rows, err := store.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+stmt, args...)
	require.NoError(t, err)
	defer rows.Close()

	var plans []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		require.NoError(t, rows.Scan(&id, &parent, &notused, &detail))
		plans = append(plans, detail)
		require.NotContains(t, detail, "INDEX 0:=M", "digit branch must not restart FTS5 MATCH per eligible rowid: %s", detail)
	}
	require.NoError(t, rows.Err())
	require.NotEmpty(t, plans)
}
