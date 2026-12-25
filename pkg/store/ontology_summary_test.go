package store

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func seedSummaryCountsStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	st, err := Open(currentSchemaTestDBPath(t, "ontology-summary-counts.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })

	require.NoError(t, st.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		State: NoteMetadataState{
			NotesHash:    "notes-v1",
			RawNotesHash: "raw-v1",
			LoadedAt:     10,
			Ready:        true,
		},
		Notes: []NoteMetadataRow{
			{Path: "specs/a.md", Title: "Spec A", IndexedAt: 10, FormatID: "markdown"},
			{Path: "specs/b.md", Title: "Spec B", IndexedAt: 10, FormatID: "markdown"},
			{Path: "specs/c.md", Title: "Spec C", IndexedAt: 10, FormatID: "markdown"},
			{Path: "plans/p.md", Title: "Plan P", IndexedAt: 10, FormatID: "markdown"},
		},
	}))
	require.NoError(t, st.ReplaceOntologySnapshot(ctx, OntologySnapshot{
		SchemaState: OntologySchemaState{
			SchemaHash:             "schema-v1",
			NotesHash:              "notes-v1",
			MaterializationVersion: 5,
			LoadedAt:               10,
			Ready:                  true,
		},
		NoteTypes: []OntologyNoteTypeRow{
			{NotePath: "specs/a.md", TypeName: "ProductSpec", SchemaHash: "schema-v1", UpdatedAt: 10},
			{NotePath: "specs/b.md", TypeName: "ProductSpec", SchemaHash: "schema-v1", UpdatedAt: 10},
			{NotePath: "specs/c.md", TypeName: "ProductSpec", SchemaHash: "schema-v1", UpdatedAt: 10},
			{NotePath: "plans/p.md", TypeName: "Plan", SchemaHash: "schema-v1", UpdatedAt: 10},
		},
		Assessments: []OntologyNoteAssessmentRow{
			{NotePath: "specs/a.md", DeclaredType: "ProductSpec", ResolvedType: "ProductSpec", AssessmentJSON: "{}", SchemaHash: "schema-v1", UpdatedAt: 10, HasIssues: true},
			{NotePath: "specs/b.md", DeclaredType: "ProductSpec", ResolvedType: "ProductSpec", AssessmentJSON: "{}", SchemaHash: "schema-v1", UpdatedAt: 10, HasIssues: false},
			// specs/c.md deliberately has no assessment row to verify LEFT JOIN zero fallback.
			{NotePath: "plans/p.md", DeclaredType: "Plan", ResolvedType: "Plan", AssessmentJSON: "{}", SchemaHash: "schema-v1", UpdatedAt: 10, HasIssues: true},
		},
	}))
	return st
}

func TestOntologyNoteTypeCounts_CountsAndUsesIndexes(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st := seedSummaryCountsStore(t)

	count, issueCount, usable, err := st.OntologyNoteTypeCounts(ctx, "ProductSpec", "schema-v1", 5)
	require.NoError(t, err)
	require.True(t, usable)
	require.Equal(t, 3, count)
	require.Equal(t, 1, issueCount)

	count, issueCount, usable, err = st.OntologyNoteTypeCounts(ctx, "Plan", "schema-v1", 5)
	require.NoError(t, err)
	require.True(t, usable)
	require.Equal(t, 1, count)
	require.Equal(t, 1, issueCount)

	// Zero-instance concrete type returns zero counts, still usable.
	count, issueCount, usable, err = st.OntologyNoteTypeCounts(ctx, "EmptyType", "schema-v1", 5)
	require.NoError(t, err)
	require.True(t, usable)
	require.Equal(t, 0, count)
	require.Equal(t, 0, issueCount)

	// Verify SQLite seeks idx_ontology_note_types_type and ontology_note_assessments PK.
	rows, err := st.db.QueryContext(ctx, `EXPLAIN QUERY PLAN
		SELECT COUNT(*), COALESCE(SUM(CASE WHEN COALESCE(a.has_issues, 0) != 0 THEN 1 ELSE 0 END), 0)
		FROM ontology_note_types t
		LEFT JOIN ontology_note_assessments a ON a.note_path = t.note_path
		WHERE t.type_name = ?`, "ProductSpec")
	require.NoError(t, err)
	defer rows.Close()
	var details []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		require.NoError(t, rows.Scan(&id, &parent, &notused, &detail))
		details = append(details, detail)
	}
	require.NoError(t, rows.Err())
	plan := strings.Join(details, "\n")
	require.Contains(t, plan, "idx_ontology_note_types_type")
	require.Contains(t, plan, "SEARCH a USING INDEX sqlite_autoindex_ontology_note_assessments_1")
	require.NotContains(t, plan, "SCAN t")
	require.NotContains(t, plan, "SCAN a")
}

func TestOntologyNoteTypeCountsAndSummaryReadiness_RejectUnreadyOrMismatchedState(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	cases := []struct {
		name       string
		mutate     func(t *testing.T, st *Store)
		typeName   string
		schemaHash string
		version    int
	}{
		{
			name:       "empty type name",
			typeName:   "",
			schemaHash: "schema-v1",
			version:    5,
		},
		{
			name:       "empty schema hash",
			typeName:   "ProductSpec",
			schemaHash: "",
			version:    5,
		},
		{
			name:       "non-positive version",
			typeName:   "ProductSpec",
			schemaHash: "schema-v1",
			version:    0,
		},
		{
			name:       "mismatched schema hash",
			typeName:   "ProductSpec",
			schemaHash: "schema-v2",
			version:    5,
		},
		{
			name:       "stale materialization version",
			typeName:   "ProductSpec",
			schemaHash: "schema-v1",
			version:    6,
		},
		{
			name: "missing note_metadata_state",
			mutate: func(t *testing.T, st *Store) {
				_, err := st.db.ExecContext(ctx, `DELETE FROM note_metadata_state`)
				require.NoError(t, err)
			},
			typeName:   "ProductSpec",
			schemaHash: "schema-v1",
			version:    5,
		},
		{
			name: "unready note_metadata_state",
			mutate: func(t *testing.T, st *Store) {
				_, err := st.db.ExecContext(ctx, `UPDATE note_metadata_state SET ready = 0`)
				require.NoError(t, err)
			},
			typeName:   "ProductSpec",
			schemaHash: "schema-v1",
			version:    5,
		},
		{
			name: "missing ontology_schema_state",
			mutate: func(t *testing.T, st *Store) {
				_, err := st.db.ExecContext(ctx, `DELETE FROM ontology_schema_state`)
				require.NoError(t, err)
			},
			typeName:   "ProductSpec",
			schemaHash: "schema-v1",
			version:    5,
		},
		{
			name: "unready ontology_schema_state",
			mutate: func(t *testing.T, st *Store) {
				_, err := st.db.ExecContext(ctx, `UPDATE ontology_schema_state SET ready = 0`)
				require.NoError(t, err)
			},
			typeName:   "ProductSpec",
			schemaHash: "schema-v1",
			version:    5,
		},
		{
			name: "mismatched notes_hash between metadata and ontology",
			mutate: func(t *testing.T, st *Store) {
				_, err := st.db.ExecContext(ctx, `UPDATE note_metadata_state SET notes_hash = 'notes-v2'`)
				require.NoError(t, err)
			},
			typeName:   "ProductSpec",
			schemaHash: "schema-v1",
			version:    5,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := seedSummaryCountsStore(t)
			if tc.mutate != nil {
				tc.mutate(t, st)
			}
			_, _, usable, err := st.OntologyNoteTypeCounts(ctx, tc.typeName, tc.schemaHash, tc.version)
			require.NoError(t, err)
			require.False(t, usable)

			if tc.typeName != "" {
				ready, err := st.OntologySummarySnapshotReady(ctx, tc.schemaHash, tc.version)
				require.NoError(t, err)
				require.False(t, ready)
			}
		})
	}

	// Sanity check: ready store returns true from OntologySummarySnapshotReady.
	st := seedSummaryCountsStore(t)
	ready, err := st.OntologySummarySnapshotReady(ctx, "schema-v1", 5)
	require.NoError(t, err)
	require.True(t, ready)
}
