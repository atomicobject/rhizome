package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/stretchr/testify/require"
)

func TestOntologyViewPlanStoreSnapshotAndBucketParity(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "index.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })

	// Seed a consistent ready snapshot with mixed-case values, a multi-bucket
	// duplicate node, a zero-mtime note, and an unparseable date row.
	require.NoError(t, st.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		Notes: []NoteMetadataRow{
			{Path: "tasks/a.md", Title: "A", Mtime: 100, IndexedAt: 1000, FormatID: "markdown"},
			{Path: "tasks/b.md", Title: "B", Mtime: 200, IndexedAt: 1000, FormatID: "markdown"},
			{Path: "tasks/c.md", Title: "C", Mtime: 0, IndexedAt: 1000, FormatID: "markdown"},
		},
		State: NoteMetadataState{NotesHash: "h1", LoadedAt: 1000, Ready: true},
	}))
	dt1 := "2026-04-30T22:30:00.000000000Z" // 2026-05-01T00:30:00+02:00
	dt2 := "2026-04-30T23:00:00.000000000Z"
	dValid := "2026-06-05"
	require.NoError(t, st.ReplaceOntologySnapshot(ctx, OntologySnapshot{
		NoteTypes: []OntologyNoteTypeRow{
			{NotePath: "tasks/a.md", TypeName: "Task"},
			{NotePath: "tasks/b.md", TypeName: "Task"},
			{NotePath: "tasks/c.md", TypeName: "Task"},
		},
		Assessments: []OntologyNoteAssessmentRow{
			{NotePath: "tasks/a.md", ResolvedType: "Task", HasIssues: true, AssessmentJSON: `{}`},
		},
		SchemaState: OntologySchemaState{SchemaHash: "s1", NotesHash: "h1", LoadedAt: 1000, Ready: true, MaterializationVersion: 1},
	}))
	require.NoError(t, st.ReplaceOntologyNodeReadModel(ctx, readmodel.NodeReadModel{
		FullReplace: true,
		Nodes: []readmodel.NodeRow{
			{NodeID: "n-a", NotePath: "tasks/a.md", NodeRefJSON: `{"NotePath":"tasks/a.md","Kind":"NOTE"}`, NodeKind: "NOTE", TypeName: "Task", Title: "A", SourceLocator: "tasks/a.md", UpdatedAt: 100},
			{NodeID: "n-b", NotePath: "tasks/b.md", NodeRefJSON: `{"NotePath":"tasks/b.md","Kind":"NOTE"}`, NodeKind: "NOTE", TypeName: "Task", Title: "B", SourceLocator: "tasks/b.md", UpdatedAt: 200},
			{NodeID: "n-c", NotePath: "tasks/c.md", NodeRefJSON: `{"NotePath":"tasks/c.md","Kind":"NOTE"}`, NodeKind: "NOTE", TypeName: "Task", Title: "C", SourceLocator: "tasks/c.md", UpdatedAt: 300},
		},
		FieldValues: []readmodel.FieldValueRow{
			{NodeID: "n-a", NotePath: "tasks/a.md", TypeName: "Task", FieldName: "bucket", ValueText: "CaseMix", ValueNorm: "casemix"},
			{NodeID: "n-b", NotePath: "tasks/b.md", TypeName: "Task", FieldName: "bucket", ValueText: "casemix", ValueNorm: "casemix"},
			{NodeID: "n-a", NotePath: "tasks/a.md", TypeName: "Task", FieldName: "status", ValueText: "doing", ValueNorm: "doing"},
			{NodeID: "n-b", NotePath: "tasks/b.md", TypeName: "Task", FieldName: "status", ValueText: "doing", ValueNorm: "doing"},
			{NodeID: "n-c", NotePath: "tasks/c.md", TypeName: "Task", FieldName: "status", ValueText: "planned", ValueNorm: "planned"},
			{NodeID: "n-a", NotePath: "tasks/a.md", TypeName: "Task", FieldName: "createdat", ValueText: "2026-05-01T00:30:00+02:00", ValueNorm: "2026-04-30t22:30:00.000000000z", ValueDateTime: &dt1},
			{NodeID: "n-b", NotePath: "tasks/b.md", TypeName: "Task", FieldName: "createdat", ValueText: "2026-04-30T23:00:00Z", ValueNorm: "2026-04-30t23:00:00.000000000z", ValueDateTime: &dt2},
			{NodeID: "n-a", NotePath: "tasks/a.md", TypeName: "Task", FieldName: "due", ValueText: "2026-06-05", ValueNorm: "2026-06-05", ValueDate: &dValid},
			{NodeID: "n-b", NotePath: "tasks/b.md", TypeName: "Task", FieldName: "due", ValueText: "TBD", ValueNorm: "tbd"},
			// Multi-valued rows on one node for "dup" field (distinct) and "same" field (identical)
			{NodeID: "n-a", NotePath: "tasks/a.md", TypeName: "Task", FieldName: "dup", ValueText: "one", ValueNorm: "one", ListOrdinal: 0},
			{NodeID: "n-a", NotePath: "tasks/a.md", TypeName: "Task", FieldName: "dup", ValueText: "two", ValueNorm: "two", ListOrdinal: 1},
			{NodeID: "n-a", NotePath: "tasks/a.md", TypeName: "Task", FieldName: "same", ValueText: "doing", ValueNorm: "doing", ListOrdinal: 0},
			{NodeID: "n-a", NotePath: "tasks/a.md", TypeName: "Task", FieldName: "same", ValueText: "doing", ValueNorm: "doing", ListOrdinal: 1},
		},
	}))

	err = st.WithOntologyViewRead(ctx, func(r readmodel.ViewPlanReader) error {
		meta, err := r.SnapshotMeta(ctx, "s1", 1)
		require.NoError(t, err)
		require.True(t, meta.SummaryReady)

		plan := readmodel.NodeQueryPlan{TypeNames: []string{"Task"}, Limit: 100}

		// Over-cap MatchedSummary stops at capLimit and skips assessment probing
		// for both unfiltered and filtered plans.
		cappedUnfiltered, err := r.MatchedSummary(ctx, plan, 2, true)
		require.NoError(t, err)
		require.True(t, cappedUnfiltered.Capped)
		require.Equal(t, 2, cappedUnfiltered.Total)
		require.Zero(t, cappedUnfiltered.IssueCount)

		filteredPlan := readmodel.NodeQueryPlan{
			TypeNames: []string{"Task"},
			Predicates: []readmodel.FieldPredicate{{
				FieldName: "status",
				Op:        readmodel.FieldOpEq,
				Values:    []readmodel.FieldValueRow{{ValueText: "doing", ValueNorm: "doing"}},
			}},
			Limit: 100,
		}
		cappedFiltered, err := r.MatchedSummary(ctx, filteredPlan, 2, true)
		require.NoError(t, err)
		require.True(t, cappedFiltered.Capped)
		require.Equal(t, 2, cappedFiltered.Total)
		require.Zero(t, cappedFiltered.IssueCount)

		underCapFiltered, err := r.MatchedSummary(ctx, filteredPlan, 10, true)
		require.NoError(t, err)
		require.False(t, underCapFiltered.Capped)
		require.Equal(t, 2, underCapFiltered.Total)
		require.Equal(t, 1, underCapFiltered.IssueCount)

		// Case-sensitive buckets stay distinct and PageNodes returns exact membership
		// in both non-cutoff and covering sort-cutoff modes (no CaseMix/casemix leak).
		// Use Limit=1 and verify tryCoveringIndexSortPage itself succeeds on the cutoff path.
		gc, err := r.GroupCounts(ctx, plan, readmodel.ViewGroupCountRequest{
			FieldName: "bucket", ValueKind: "string", NoteOnly: true, MayHaveMultiRow: true,
		})
		require.NoError(t, err)
		require.False(t, gc.HasMultiBucketNode)
		require.Equal(t, map[string]int{"CaseMix": 1, "casemix": 1}, gc.Counts)

		descPlan := readmodel.NodeQueryPlan{
			TypeNames: []string{"Task"},
			Sort:      []readmodel.FieldSort{{FieldName: "createdat", ValueKind: "datetime", Desc: true, NullsLast: true}},
			Limit:     1,
		}
		readerImpl := r.(*ontologyViewPlanReader)
		for _, tc := range []struct {
			val    string
			wantID string
		}{
			{"CaseMix", "n-a"},
			{"casemix", "n-b"},
		} {
			bf := &readmodel.ViewBucketFilter{FieldName: "bucket", ValueKind: "string", Op: readmodel.ViewBucketEq, Value: tc.val}
			for _, allowCutoff := range []bool{false, true} {
				rows, err := r.PageNodes(ctx, descPlan, bf, allowCutoff)
				require.NoError(t, err)
				require.Len(t, rows, 1)
				require.Equal(t, tc.wantID, rows[0].NodeID)
			}
			// Directly verify the covering sort-cutoff helper hits ok=true (no ErrNoRows fallback).
			cutoffPlan := descPlan
			cutoffPlan.Predicates = []readmodel.FieldPredicate{{
				FieldName: "bucket",
				Op:        readmodel.FieldOpEq,
				Values:    []readmodel.FieldValueRow{{ValueText: tc.val, ValueNorm: "casemix"}},
			}}
			sfCond, sfArgs, okKind := compileViewBucketCondition(bf, "sf")
			require.True(t, okKind)
			cutoffRows, usedCutoff, err := readerImpl.tryCoveringIndexSortPage(ctx, cutoffPlan, sfCond, sfArgs)
			require.NoError(t, err)
			require.True(t, usedCutoff, "expected covering sort-cutoff path to execute for %s", tc.val)
			require.Len(t, cutoffRows, 1)
			require.Equal(t, tc.wantID, cutoffRows[0].NodeID)
		}

		// Exact DateTime bucket with catalog-normalized ValueNorm matches despite
		// authored timezone offset differing from UTC value_norm.
		dtBucket := &readmodel.ViewBucketFilter{
			FieldName: "createdat",
			ValueKind: "datetime",
			Op:        readmodel.ViewBucketEq,
			Value:     "2026-05-01T00:30:00+02:00",
			ValueNorm: "2026-04-30t22:30:00.000000000z",
		}
		dtRows, err := r.PageNodes(ctx, plan, dtBucket, false)
		require.NoError(t, err)
		require.Len(t, dtRows, 1)
		require.Equal(t, "n-a", dtRows[0].NodeID)

		// GroupExceedsLimit and MaxBuckets fast-bailout detect exceeding bucket limit early
		// for both unfiltered and filtered plans using bounded DISTINCT+LIMIT probes.
		exceededUnfilt, _, err := r.GroupExceedsLimit(ctx, plan, readmodel.ViewGroupCountRequest{
			FieldName: "status", ValueKind: "enum", MaxBuckets: 1,
		})
		require.NoError(t, err)
		require.True(t, exceededUnfilt)

		// Case-distinct buckets (CaseMix vs casemix) share one value_norm but count as 2 buckets.
		exceededCase, _, err := r.GroupExceedsLimit(ctx, plan, readmodel.ViewGroupCountRequest{
			FieldName: "bucket", ValueKind: "string", MaxBuckets: 1,
		})
		require.NoError(t, err)
		require.True(t, exceededCase)

		// Exact boundary: 2 populated buckets ("CaseMix", "casemix") + 1 missing node (n-c) = 3 > 2.
		exceededMissingUnfilt, _, err := r.GroupExceedsLimit(ctx, plan, readmodel.ViewGroupCountRequest{
			FieldName: "bucket", ValueKind: "string", MaxBuckets: 2,
		})
		require.NoError(t, err)
		require.True(t, exceededMissingUnfilt)

		// PageBuckets signals mayExceedPage in the PageBuckets..MaxBuckets band.
		exBand, mayExceed, err := r.GroupExceedsLimit(ctx, plan, readmodel.ViewGroupCountRequest{
			FieldName: "bucket", ValueKind: "string", MaxBuckets: 10, PageBuckets: 2,
		})
		require.NoError(t, err)
		require.False(t, exBand)
		require.True(t, mayExceed)

		exSafe, mayExceedSafe, err := r.GroupExceedsLimit(ctx, plan, readmodel.ViewGroupCountRequest{
			FieldName: "bucket", ValueKind: "string", MaxBuckets: 10, PageBuckets: 5,
		})
		require.NoError(t, err)
		require.False(t, exSafe)
		require.False(t, mayExceedSafe)

		// Filtered exact boundary: status in [doing, planned] has 2 populated buckets + 1 missing (n-c) = 3 > 2.
		allStatusPlan := readmodel.NodeQueryPlan{
			TypeNames: []string{"Task"},
			Predicates: []readmodel.FieldPredicate{{
				FieldName: "status",
				Op:        readmodel.FieldOpIn,
				Values: []readmodel.FieldValueRow{
					{ValueText: "doing", ValueNorm: "doing"},
					{ValueText: "planned", ValueNorm: "planned"},
				},
			}},
			Limit: 100,
		}
		exceededMissingFilt, _, err := r.GroupExceedsLimit(ctx, allStatusPlan, readmodel.ViewGroupCountRequest{
			FieldName: "bucket", ValueKind: "string", MaxBuckets: 2,
		})
		require.NoError(t, err)
		require.True(t, exceededMissingFilt)

		// When all matched rows are populated (status=doing has n-a & n-b, no missing), 2 <= 2 returns false.
		notExceededFilt, mayExceedFilt, err := r.GroupExceedsLimit(ctx, filteredPlan, readmodel.ViewGroupCountRequest{
			FieldName: "bucket", ValueKind: "string", MaxBuckets: 2, PageBuckets: 2,
		})
		require.NoError(t, err)
		require.False(t, notExceededFilt)
		require.True(t, mayExceedFilt)

		exceededFilt, _, err := r.GroupExceedsLimit(ctx, filteredPlan, readmodel.ViewGroupCountRequest{
			FieldName: "bucket", ValueKind: "string", MaxBuckets: 1,
		})
		require.NoError(t, err)
		require.True(t, exceededFilt)

		limited, err := r.GroupCounts(ctx, plan, readmodel.ViewGroupCountRequest{
			FieldName: "status", ValueKind: "enum", NoteOnly: true, MaxBuckets: 1,
		})
		require.NoError(t, err)
		require.True(t, limited.ExceededBucketLimit)

		limitedFilt, err := r.GroupCounts(ctx, filteredPlan, readmodel.ViewGroupCountRequest{
			FieldName: "bucket", ValueKind: "string", NoteOnly: true, MaxBuckets: 1,
		})
		require.NoError(t, err)
		require.True(t, limitedFilt.ExceededBucketLimit)

		// Covering value_norm fast path maps canonical enum labels accurately.
		normFast, err := r.GroupCounts(ctx, plan, readmodel.ViewGroupCountRequest{
			FieldName:         "status",
			ValueKind:         "enum",
			NoteOnly:          true,
			AllowNormFastPath: true,
			KnownValues:       map[string]string{"doing": "doing", "planned": "planned"},
		})
		require.NoError(t, err)
		require.Equal(t, map[string]int{"doing": 2, "planned": 1}, normFast.Counts)

		// Unparseable date ("TBD") lands in month-bucket missing query alongside absent date.
		missingDates, err := r.PageNodes(ctx, plan, &readmodel.ViewBucketFilter{FieldName: "due", ValueKind: "date", Op: readmodel.ViewBucketMissing, IsMonthBucket: true}, false)
		require.NoError(t, err)
		require.Len(t, missingDates, 2)

		// DateTime range picks First by UTC instant (2026-05-01T00:30:00+02:00 is earlier than 2026-04-30T23:00:00Z).
		dr, err := r.DateRange(ctx, plan, "createdat", true, false)
		require.NoError(t, err)
		require.Equal(t, "2026-05-01", dr.First)
		require.Equal(t, "2026-04-30", dr.Last)

		// Multi-bucket AND identical repeated rows set HasMultiBucketNode so caller falls back safely.
		dupCounts, err := r.GroupCounts(ctx, plan, readmodel.ViewGroupCountRequest{
			FieldName: "dup", ValueKind: "string", NoteOnly: true, MayHaveMultiRow: true,
		})
		require.NoError(t, err)
		require.True(t, dupCounts.HasMultiBucketNode)

		sameCounts, err := r.GroupCounts(ctx, plan, readmodel.ViewGroupCountRequest{
			FieldName: "same", ValueKind: "enum", NoteOnly: true, MayHaveMultiRow: true,
		})
		require.NoError(t, err)
		require.True(t, sameCounts.HasMultiBucketNode)

		// Covering sort index honors NullsLast=false on ASC (NULL sorts first).
		sortPlan := readmodel.NodeQueryPlan{
			TypeNames: []string{"Task"},
			Sort:      []readmodel.FieldSort{{FieldName: "createdat", ValueKind: "datetime", Desc: false, NullsLast: false}},
			Limit:     1,
			Offset:    0,
		}
		nullFirst, err := r.PageNodes(ctx, sortPlan, nil, true)
		require.NoError(t, err)
		require.Len(t, nullFirst, 1)
		require.Equal(t, "n-c", nullFirst[0].NodeID)

		// Bounded filtered MatchedCounts for exists and multi-filter plans never
		// materialize UNION or INTERSECT candidate sets and stop at capLimit.
		existsPlan := readmodel.NodeQueryPlan{
			TypeNames:  []string{"Task"},
			Predicates: []readmodel.FieldPredicate{{FieldName: "status", Op: readmodel.FieldOpExists}},
			Limit:      100,
		}
		existsSQL, _, err := compileBoundedFilteredCountsSQL(existsPlan, 2)
		require.NoError(t, err)
		require.NotContains(t, strings.ToUpper(existsSQL), "UNION")
		require.NotContains(t, strings.ToUpper(existsSQL), "INTERSECT")
		existsCapped, err := r.MatchedCounts(ctx, existsPlan, 2)
		require.NoError(t, err)
		require.True(t, existsCapped.Capped)
		require.Equal(t, 2, existsCapped.Total)

		multiPlan := readmodel.NodeQueryPlan{
			TypeNames: []string{"Task"},
			Predicates: []readmodel.FieldPredicate{
				{FieldName: "status", Op: readmodel.FieldOpEq, Values: []readmodel.FieldValueRow{{ValueText: "doing", ValueNorm: "doing"}}},
				{FieldName: "bucket", Op: readmodel.FieldOpEq, Values: []readmodel.FieldValueRow{{ValueText: "CaseMix", ValueNorm: "casemix"}}},
			},
			Limit: 100,
		}
		multiSQL, _, err := compileBoundedFilteredCountsSQL(multiPlan, 10)
		require.NoError(t, err)
		require.NotContains(t, strings.ToUpper(multiSQL), "UNION")
		require.NotContains(t, strings.ToUpper(multiSQL), "INTERSECT")
		multiCounts, err := r.MatchedCounts(ctx, multiPlan, 10)
		require.NoError(t, err)
		require.False(t, multiCounts.Capped)
		require.Equal(t, 2, multiCounts.Total)

		// Filtered GroupExceedsLimit also uses streaming SQL (zero UNION/INTERSECT).
		for _, p := range []readmodel.NodeQueryPlan{existsPlan, multiPlan} {
			dq, _, mq, _, err := compileFilteredExceedsGroupSQL(p, "bucket", "string", false, 1)
			require.NoError(t, err)
			require.NotContains(t, strings.ToUpper(dq), "UNION")
			require.NotContains(t, strings.ToUpper(dq), "INTERSECT")
			require.NotContains(t, strings.ToUpper(mq), "UNION")
			require.NotContains(t, strings.ToUpper(mq), "INTERSECT")
		}
		multiExceeded, _, err := r.GroupExceedsLimit(ctx, multiPlan, readmodel.ViewGroupCountRequest{
			FieldName: "bucket", ValueKind: "string", MaxBuckets: 1,
		})
		require.NoError(t, err)
		require.True(t, multiExceeded)

		// updatedAt sort treats missing/zero mtime as 0 (first in ASC, last in DESC)
		// to match views.sortRows numeric ordering.
		updAsc, err := r.PageNodes(ctx, readmodel.NodeQueryPlan{
			TypeNames: []string{"Task"},
			Sort:      []readmodel.FieldSort{{FieldName: "updatedAt", ValueKind: readmodel.FieldSortBuiltin, Desc: false, ResidualNoteUpdatedAt: true}},
			Limit:     3,
		}, nil, false)
		require.NoError(t, err)
		require.Equal(t, []string{"n-c", "n-a", "n-b"}, []string{updAsc[0].NodeID, updAsc[1].NodeID, updAsc[2].NodeID})

		updDesc, err := r.PageNodes(ctx, readmodel.NodeQueryPlan{
			TypeNames: []string{"Task"},
			Sort:      []readmodel.FieldSort{{FieldName: "updatedAt", ValueKind: readmodel.FieldSortBuiltin, Desc: true, ResidualNoteUpdatedAt: true}},
			Limit:     3,
		}, nil, false)
		require.NoError(t, err)
		require.Equal(t, []string{"n-b", "n-a", "n-c"}, []string{updDesc[0].NodeID, updDesc[1].NodeID, updDesc[2].NodeID})

		// Filtered updatedAt sort retains catalog UpdatedAt (300) for zero-mtime n-c.
		filtUpdDesc, err := r.PageNodes(ctx, readmodel.NodeQueryPlan{
			TypeNames: []string{"Task"},
			Predicates: []readmodel.FieldPredicate{{
				FieldName: "status",
				Op:        readmodel.FieldOpIn,
				Values: []readmodel.FieldValueRow{
					{ValueText: "doing", ValueNorm: "doing"},
					{ValueText: "planned", ValueNorm: "planned"},
				},
			}},
			Sort:  []readmodel.FieldSort{{FieldName: "updatedAt", ValueKind: readmodel.FieldSortBuiltin, Desc: true, ResidualNoteUpdatedAt: true}},
			Limit: 3,
		}, nil, false)
		require.NoError(t, err)
		require.Equal(t, []string{"n-c", "n-b", "n-a"}, []string{filtUpdDesc[0].NodeID, filtUpdDesc[1].NodeID, filtUpdDesc[2].NodeID})

		return nil
	})
	require.NoError(t, err)

	// UndeclaredNoteProps must not exceed SQLite's bind variable limit even when
	// property_keys has >=1200 keys across the vault, and must report JSON on
	// declared (excluded) frontmatter keys.
	_, err = st.db.ExecContext(ctx, `
		WITH RECURSIVE cnt(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM cnt WHERE x < 1200)
		INSERT OR IGNORE INTO property_keys(property_name, updated_at) SELECT printf('vault_key_%04d', x), 1000 FROM cnt
	`)
	require.NoError(t, err)
	var keyCount int
	require.NoError(t, st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM property_keys`).Scan(&keyCount))
	require.GreaterOrEqual(t, keyCount, 1200)
	err = st.WithOntologyViewRead(ctx, func(r readmodel.ViewPlanReader) error {
		plan := readmodel.NodeQueryPlan{TypeNames: []string{"Task"}, Limit: 100}
		props, needsFallback, err := r.UndeclaredNoteProps(ctx, plan, []string{"status"}, nil, []string{"status"}, nil, 3)
		require.NoError(t, err)
		require.False(t, needsFallback)
		require.Empty(t, props)
		return nil
	})
	require.NoError(t, err)

	// DateRange reports HasUnsupportedFormat on slash dates, equal-UTC-instant
	// local-date ties, and repeated singular-date rows on one node.
	// FieldFillCounts with CheckText=true counts malformed identifiers whose
	// value_norm is empty (e.g. "^") while value_text is non-empty.
	dSlash := "2026-06-05"
	dZero := "0001-01-01"
	dDup1 := "2026-05-01"
	dDup2 := "2026-06-01"
	dtTie := "2026-04-30T22:30:00.000000000Z"
	dtZero := "0001-01-01T00:00:00.000000000Z"
	dtOver9999 := "10000-01-01T04:30:00.000000000Z"
	require.NoError(t, st.ReplaceOntologyNodeReadModel(ctx, readmodel.NodeReadModel{
		FullReplace: true,
		Nodes: []readmodel.NodeRow{
			{NodeID: "n-a", NotePath: "tasks/a.md", NodeRefJSON: `{"NotePath":"tasks/a.md","Kind":"NOTE"}`, NodeKind: "NOTE", TypeName: "Task", Title: "A", SourceLocator: "tasks/a.md", UpdatedAt: 100},
			{NodeID: "n-b", NotePath: "tasks/b.md", NodeRefJSON: `{"NotePath":"tasks/b.md","Kind":"NOTE"}`, NodeKind: "NOTE", TypeName: "Task", Title: "B", SourceLocator: "tasks/b.md", UpdatedAt: 200},
		},
		FieldValues: []readmodel.FieldValueRow{
			{NodeID: "n-a", NotePath: "tasks/a.md", TypeName: "Task", FieldName: "id", ValueText: "^", ValueNorm: "", ValueKind: "string", SourcePresence: "value"},
			{NodeID: "n-a", NotePath: "tasks/a.md", TypeName: "Task", FieldName: "project", ValueText: "[[|Label]]", ValueNorm: "", ValueKind: "link", SourcePresence: "value"},
			{NodeID: "n-a", NotePath: "tasks/a.md", TypeName: "Task", FieldName: "due", ValueText: "2026/06/05", ValueNorm: "2026-06-05", ValueDate: &dSlash},
			{NodeID: "n-a", NotePath: "tasks/a.md", TypeName: "Task", FieldName: "zerodate", ValueText: "0001-01-01", ValueNorm: "0001-01-01", ValueDate: &dZero},
			{NodeID: "n-a", NotePath: "tasks/a.md", TypeName: "Task", FieldName: "zerodt", ValueText: "0001-01-01T00:00:00Z", ValueNorm: "0001-01-01t00:00:00.000000000z", ValueDateTime: &dtZero},
			{NodeID: "n-a", NotePath: "tasks/a.md", TypeName: "Task", FieldName: "over9999", ValueText: "9999-12-31T23:30:00-05:00", ValueNorm: "10000-01-01t04:30:00.000000000z", ValueDateTime: &dtOver9999},
			{NodeID: "n-a", NotePath: "tasks/a.md", TypeName: "Task", FieldName: "dupdate", ValueText: "2026-05-01", ValueNorm: "2026-05-01", ValueDate: &dDup1, ListOrdinal: 0},
			{NodeID: "n-a", NotePath: "tasks/a.md", TypeName: "Task", FieldName: "dupdate", ValueText: "2026-06-01", ValueNorm: "2026-06-01", ValueDate: &dDup2, ListOrdinal: 1},
			{NodeID: "n-a", NotePath: "tasks/a.md", TypeName: "Task", FieldName: "createdat", ValueText: "2026-05-01T00:30:00+02:00", ValueNorm: "2026-04-30t22:30:00.000000000z", ValueDateTime: &dtTie},
			{NodeID: "n-b", NotePath: "tasks/b.md", TypeName: "Task", FieldName: "createdat", ValueText: "2026-04-30T22:30:00Z", ValueNorm: "2026-04-30t22:30:00.000000000z", ValueDateTime: &dtTie},
		},
	}))
	err = st.WithOntologyViewRead(ctx, func(r readmodel.ViewPlanReader) error {
		plan := readmodel.NodeQueryPlan{TypeNames: []string{"Task"}, Limit: 100}
		fills, err := r.FieldFillCounts(ctx, plan, []readmodel.ViewFieldFillSpec{{Key: "id", FieldName: "id", CheckText: true}}, nil)
		require.NoError(t, err)
		require.Equal(t, 1, fills["id"])

		drSlash, err := r.DateRange(ctx, plan, "due", false, false)
		require.NoError(t, err)
		require.True(t, drSlash.HasUnsupportedFormat)

		drZero, err := r.DateRange(ctx, plan, "zerodate", false, false)
		require.NoError(t, err)
		require.True(t, drZero.HasUnsupportedFormat)

		drZeroDT, err := r.DateRange(ctx, plan, "zerodt", true, false)
		require.NoError(t, err)
		require.True(t, drZeroDT.HasUnsupportedFormat)

		drOver9999, err := r.DateRange(ctx, plan, "over9999", true, false)
		require.NoError(t, err)
		require.True(t, drOver9999.HasUnsupportedFormat)

		filledLane, targetsLane, err := r.RelationLaneDensity(ctx, plan, "project")
		require.NoError(t, err)
		require.Equal(t, 1, filledLane)
		require.Equal(t, 1, targetsLane)

		drDup, err := r.DateRange(ctx, plan, "dupdate", false, true)
		require.NoError(t, err)
		require.True(t, drDup.HasUnsupportedFormat)

		gcSlash, err := r.GroupCounts(ctx, plan, readmodel.ViewGroupCountRequest{
			FieldName: "due", ValueKind: "date", IsMonthBucket: true, NoteOnly: true,
		})
		require.NoError(t, err)
		require.True(t, gcSlash.HasUnsupportedFormat)

		drTie, err := r.DateRange(ctx, plan, "createdat", true, false)
		require.NoError(t, err)
		require.True(t, drTie.HasUnsupportedFormat)
		return nil
	})
	require.NoError(t, err)

	// OntologyViewEditCandidates returns usable=false when a candidate carries
	// case-distinct duplicate YAML keys (e.g. name + Name) even under limit=1.
	require.NoError(t, st.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		Notes: []NoteMetadataRow{
			{Path: "tasks/a.md", Title: "A", Mtime: 100, IndexedAt: 1000, FormatID: "markdown"},
			{Path: "tasks/b.md", Title: "B", Mtime: 200, IndexedAt: 1000, FormatID: "markdown"},
		},
		PropertyValues: []NotePropertyValueRow{
			{NotePath: "tasks/a.md", PropertyName: "name", Source: NotePropertySourceFrontmatter, ValueText: "Alice", ValueNorm: "alice", ValueKind: NotePropertyValueString, IsList: false, ListOrdinal: 0},
			{NotePath: "tasks/a.md", PropertyName: "name", Source: NotePropertySourceFrontmatter, ValueText: "Bob", ValueNorm: "bob", ValueKind: NotePropertyValueString, IsList: false, ListOrdinal: 0},
		},
		State: NoteMetadataState{NotesHash: "h2", LoadedAt: 1000, Ready: true},
	}))
	_, usableDup, err := st.OntologyViewEditCandidates(ctx, "Task", "name", 1, nil)
	require.NoError(t, err)
	require.False(t, usableDup)

	// OntologyViewEditCandidates returns usable=false when a candidate's metadata row is missing.
	require.NoError(t, st.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
		State:        NoteMetadataState{NotesHash: "h3", LoadedAt: 1001, Ready: true},
		DeletedPaths: []string{"tasks/a.md"},
	}))
	_, usableMissingMeta, err := st.OntologyViewEditCandidates(ctx, "Task", "", 10, nil)
	require.NoError(t, err)
	require.False(t, usableMissingMeta)

	// OntologyViewEditCandidates returns usable=false when note metadata is not ready.
	require.NoError(t, st.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		State: NoteMetadataState{NotesHash: "", LoadedAt: 0, Ready: false},
	}))
	_, usable, err := st.OntologyViewEditCandidates(ctx, "Task", "", 50, nil)
	require.NoError(t, err)
	require.False(t, usable)
}
