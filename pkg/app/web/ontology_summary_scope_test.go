package web

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func newSummaryParityFixture(t *testing.T) *Server {
	t.Helper()
	fixture := prepareOntologyFixtureVault(t)
	require.NoError(t, os.MkdirAll(filepath.Join(fixture.root, "specs", "200-broken"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(fixture.root, "specs", "200-broken", "spec.md"), []byte(`---
summary: Broken spec summary
---
# Broken Spec

No requirements heading here.
`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(fixture.root, "loose.md"), []byte("# Loose note\n\nUntyped body.\n"), 0o644))
	_, err := ontologytest.Publish(context.Background(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)
	return newFixtureServer(t, fixture, &Runtime{IntelStore: fixture.intelStore})
}

func TestOntologySummary_ReadsInventoryThroughScope(t *testing.T) {
	t.Parallel()
	srv := newSummaryParityFixture(t)

	summary, err := srv.ontologySummary(context.Background())
	require.NoError(t, err)

	require.True(t, summary.SchemaPresent)
	require.Equal(t, 7, summary.TotalNotes)
	require.Equal(t, 6, summary.TypedNotes)
	require.Equal(t, 1, summary.UntypedNotes)
	require.Equal(t, 0, summary.AmbiguousNotes)
	require.Equal(t, 5, summary.IssueNotes)

	byName := map[string]OntologyTypeSummary{}
	for _, item := range summary.Types {
		byName[item.Name] = item
	}
	require.Equal(t, 2, byName["Spec"].Count)
	require.Equal(t, "Specifications", byName["Spec"].PluralLabel)
	require.Equal(t, "Delivery", byName["Spec"].DisplayGroup)
	require.Equal(t, "Artifact", byName["Spec"].DisplayParent)
	require.Equal(t, 1, byName["Spec"].IssueCount)
	require.Equal(t, 1, byName["Plan"].Count)
	require.Equal(t, 1, byName["Plan"].IssueCount)
	require.Equal(t, []string{"specs/100-demo/plan.md"}, byName["Plan"].StartingNotes)

	require.Empty(t, summary.Interfaces)

	// The issues pseudo-type lists the same notes the summary counts.
	issues, err := srv.ontologyType(context.Background(), pseudoTypeIssues, nil)
	require.NoError(t, err)
	require.Equal(t, 5, issues.Count)
}

func TestOntologySummary_RetainsPresentationInterfaceParents(t *testing.T) {
	for _, implementorCount := range []int{0, 1} {
		t.Run(fmt.Sprintf("%d implementors", implementorCount), func(t *testing.T) {
			fixture := prepareInterfaceFixtureVault(t)
			implementation := ""
			if implementorCount == 1 {
				implementation = "implements Category"
			}
			schema := fmt.Sprintf(`
interface Category @display(singular: "Category", plural: "Categories") {
  summary: String!
}
interface Ordinary { summary: String! }
type ProcessSpec %s @node(paths: ["specs/proc.md"]) @display(parent: "Category") {
  summary: String!
}
type ProductSpec implements Ordinary @node(paths: ["specs/prod.md"]) {
  summary: String!
}
`, implementation)
			require.NoError(t, os.WriteFile(filepath.Join(fixture.root, ".rhizome", "ontology", "schema.graphql"), []byte(schema), 0o644))
			_, err := ontologytest.Publish(context.Background(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
			require.NoError(t, err)
			srv := newFixtureServer(t, fixture, nil)
			summary, err := srv.ontologySummary(context.Background())
			require.NoError(t, err)
			require.Len(t, summary.Interfaces, 1, "only the presentation parent bypasses the ordinary interface threshold")
			category := summary.Interfaces[0]
			require.Equal(t, "Category", category.Name)
			require.Equal(t, "Categories", category.PluralLabel)
			require.Equal(t, implementorCount, category.Count, "presentation membership must not alter semantic counts")
			require.Len(t, category.Implementors, implementorCount)
		})
	}
}

// TestOntologySummary_CorruptAssessmentRowStaysInventoryReadable pins the
// documented relaxation: inventory reads trust the materialized flag columns
// and never decode assessment JSON, so a corrupt row no longer fails the
// summary. Detail reads still decode and still fail.
func TestOntologySummary_CorruptAssessmentRowStaysInventoryReadable(t *testing.T) {
	t.Parallel()
	srv := newSummaryParityFixture(t)
	ctx := context.Background()

	store := srv.runtime.Intel()
	require.NotNil(t, store)
	_, err := store.DB().ExecContext(ctx, `UPDATE ontology_note_assessments SET assessment_json = '{' WHERE note_path = ?`, "specs/100-demo/spec.md")
	require.NoError(t, err)

	summary, err := srv.ontologySummary(ctx)
	require.NoError(t, err)
	require.Equal(t, 7, summary.TotalNotes)
	require.Equal(t, 5, summary.IssueNotes)

	_, err = srv.ontologyType(ctx, pseudoTypeAll, nil)
	require.Error(t, err)
}

// Type lists decode assessments only for notes flagged with issues (and their
// fix targets), so a corrupt row on a healthy note no longer fails the list.
func TestOntologyType_CorruptHealthyAssessmentRowStaysListable(t *testing.T) {
	t.Parallel()
	srv := newSummaryParityFixture(t)
	ctx := context.Background()

	const healthy = "loose.md" // spec.md is healthy but a fix target, so it still decodes
	before, err := srv.ontologyType(ctx, pseudoTypeAll, nil)
	require.NoError(t, err)
	require.True(t, slices.ContainsFunc(before.Notes, func(note OntologyNoteListItem) bool {
		return note.Path == healthy && !note.HasIssues
	}))
	result, err := srv.runtime.Intel().DB().ExecContext(ctx, `UPDATE ontology_note_assessments SET assessment_json = '{' WHERE note_path = ?`, healthy)
	require.NoError(t, err)
	rows, err := result.RowsAffected()
	require.NoError(t, err)
	require.EqualValues(t, 1, rows)

	after, err := srv.ontologyType(ctx, pseudoTypeAll, nil)
	require.NoError(t, err)
	require.Equal(t, before, after)
}

// An issue published after the list read its cached flags still appears,
// because issue assessments are filtered on the stored flag when decoded.
func TestOntologyType_IssuePublishedMidRequestStillListed(t *testing.T) {
	t.Parallel()
	srv := newSummaryParityFixture(t)
	ctx := context.Background()

	schema, scope, result, err := srv.readOntologyType(ctx, pseudoTypeAll, nil, false)
	require.NoError(t, err)
	_, err = srv.runtime.Intel().DB().ExecContext(ctx, `UPDATE ontology_note_assessments
		SET has_issues = 1, assessment_json = (SELECT assessment_json FROM ontology_note_assessments WHERE note_path = ?)
		WHERE note_path = ?`, "specs/200-broken/spec.md", "loose.md")
	require.NoError(t, err)

	resp, err := srv.enrichOntologyType(ctx, pseudoTypeAll, schema, scope, result, false)
	require.NoError(t, err)
	idx := slices.IndexFunc(resp.Notes, func(note OntologyNoteListItem) bool { return note.Path == "loose.md" })
	require.GreaterOrEqual(t, idx, 0)
	require.True(t, resp.Notes[idx].HasIssues)
	require.NotEmpty(t, resp.Notes[idx].Issues)
}

// Healthy listed notes are read in the same batch as issue notes and decoded
// later only as fix targets, so a publication in between cannot mix states.
func TestOntologyType_FixTargetsDecodeFromIssueBatch(t *testing.T) {
	t.Parallel()
	srv := newSummaryParityFixture(t)
	ctx := context.Background()
	const research, spec = "specs/100-demo/research.md", "specs/100-demo/spec.md"

	_, scope, _, err := srv.readOntologyType(ctx, pseudoTypeAll, nil, false)
	require.NoError(t, err)
	issues, err := scope.CurrentIssueAssessmentsByPaths(ctx, []string{research, spec})
	require.NoError(t, err)
	require.Contains(t, issues, research)
	require.NotContains(t, issues, spec)

	_, err = srv.runtime.Intel().DB().ExecContext(ctx, `UPDATE ontology_note_assessments
		SET has_issues = 1, assessment_json = (SELECT assessment_json FROM ontology_note_assessments WHERE note_path = ?)
		WHERE note_path = ?`, "specs/200-broken/spec.md", spec)
	require.NoError(t, err)

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = scope.AssessmentsByPaths(canceled, []string{spec})
	require.ErrorIs(t, err, context.Canceled, "a canceled read must not cache the deferred row")

	targets, err := scope.AssessmentsByPaths(ctx, []string{spec})
	require.NoError(t, err)
	require.Contains(t, targets, spec)
	require.False(t, ontology.AssessmentHasIssues(targets[spec]))
}

// An ownership transition clears the published metadata state until the
// batch republishes it. A summary read in that window must keep the last
// published counts and say it is rebuilding, never report an empty vault.
func TestOntologySummary_ServesLastPublishedSnapshotWhileRebuilding(t *testing.T) {
	t.Parallel()
	srv := newSummaryParityFixture(t)
	ctx := context.Background()

	published, err := srv.ontologySummary(ctx)
	require.NoError(t, err)
	require.False(t, published.Rebuilding)
	require.Equal(t, 7, published.TotalNotes)

	_, err = srv.runtime.Intel().DB().ExecContext(ctx, `DELETE FROM note_metadata_state`)
	require.NoError(t, err)

	rebuilding, err := srv.ontologySummary(ctx)
	require.NoError(t, err)
	require.True(t, rebuilding.Rebuilding)
	require.Equal(t, published.TotalNotes, rebuilding.TotalNotes)
	require.Equal(t, published.TypedNotes, rebuilding.TypedNotes)
	require.Equal(t, published.IssueNotes, rebuilding.IssueNotes)
	require.Equal(t, published.Types, rebuilding.Types)
}

func TestOntologySummary_ReportsRebuildingBeforeFirstPublication(t *testing.T) {
	t.Parallel()
	srv := newSummaryParityFixture(t)
	ctx := context.Background()
	_, err := srv.runtime.Intel().DB().ExecContext(ctx, `DELETE FROM note_metadata_state`)
	require.NoError(t, err)

	summary, err := srv.ontologySummary(ctx)
	require.NoError(t, err)
	require.True(t, summary.Rebuilding)
	require.True(t, summary.SchemaPresent)
	require.Zero(t, summary.TotalNotes)
	require.Zero(t, summary.TypedNotes)
	require.Zero(t, summary.UntypedNotes)
	require.Zero(t, summary.AmbiguousNotes)
	require.Zero(t, summary.IssueNotes)

	// The schema's types still list, without counts, so the rail, type routes,
	// and type colors work during the first index after a start.
	published, err := newSummaryParityFixture(t).ontologySummary(ctx)
	require.NoError(t, err)
	names := func(types []OntologyTypeSummary) []string {
		out := make([]string, 0, len(types))
		for _, entry := range types {
			out = append(out, entry.Name)
		}
		sort.Strings(out)
		return out
	}
	require.NotEmpty(t, summary.Types)
	require.Equal(t, names(published.Types), names(summary.Types))
	require.Len(t, summary.Interfaces, len(published.Interfaces))
	for _, entry := range summary.Types {
		require.Zero(t, entry.Count, entry.Name)
		require.NotEmpty(t, entry.Label, entry.Name)
	}
}
