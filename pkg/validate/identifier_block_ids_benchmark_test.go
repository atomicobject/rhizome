package validate

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/ontology"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/stretchr/testify/require"
)

func buildIdentifierMigrationFixture(tb testing.TB, sectionCount int, migrated bool) (RunContext, *ontology.Runtime) {
	tb.Helper()
	root := tb.TempDir()
	require.NoError(tb, writeFixtureFiles(root, map[string]string{
		".rhizome/ontology/schema.graphql": `
type Item implements Section @node(locator: EMBEDDED) {
  id: ID! @field @identifier(preferred: true, derivedSuffix: "ITEM")
}
type Record @node(matches: ["tag:record"]) {
  items: [Item!] @contains(level: H2)
}`,
	}))
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(tb, err)

	idPrefix := ""
	if migrated {
		idPrefix = "^"
	}
	var content strings.Builder
	content.WriteString("# Record #record\n")
	for i := 0; i < sectionCount; i++ {
		fmt.Fprintf(&content, "\n## Item %d\nid:: %sitem-%d\nBody paragraph for item %d with representative specification prose.\n", i, idPrefix, i, i)
	}
	runCtx := RunContext{
		NoteMetadata: testkit.NoteMetadataIndexer(tb),
		sourceSnapshot: &validationRunSnapshot{
			sources: []notemeta.NoteSourceSnapshot{{
				Path:    paths.NotePath("record.md"),
				Format:  noteformat.FormatID("markdown"),
				Content: content.String(),
			}},
		},
	}
	return runCtx, &ontology.Runtime{Schema: schema}
}

func BenchmarkRunIdentifierBlockIDMigration(b *testing.B) {
	for _, sections := range []int{1, 10, 100} {
		b.Run(fmt.Sprintf("sections=%d", sections), func(b *testing.B) {
			runCtx, runtime := buildIdentifierMigrationFixture(b, sections, true)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				issues, fixes, err := RunIdentifierBlockIDMigration(context.Background(), runCtx, runtime)
				if err != nil {
					b.Fatal(err)
				}
				if len(issues) != 0 || len(fixes) != 0 {
					b.Fatalf("unexpected issues=%d fixes=%d", len(issues), len(fixes))
				}
			}
		})
	}
}

func TestRunIdentifierBlockIDMigrationPreparesOncePerNoteAndSchema(t *testing.T) {
	allocsBySections := make(map[int]float64, 3)
	for _, sections := range []int{1, 10, 100} {
		t.Run(fmt.Sprintf("sections=%d", sections), func(t *testing.T) {
			runCtx, runtime := buildIdentifierMigrationFixture(t, sections, false)

			issues, fixes, err := RunIdentifierBlockIDMigration(context.Background(), runCtx, runtime)
			require.NoError(t, err)
			require.Len(t, issues, sections, "unmigrated id:: item-N sections must each produce a migration issue")
			require.Len(t, fixes, sections, "unmigrated id:: item-N sections must each produce a migration fix")
			for i := range sections {
				require.Equal(t, "identifier_block_id_migration", issues[i].Code)
				require.Equal(t, "record.md", issues[i].Path)
				require.NotEmpty(t, issues[i].Target)
				require.Len(t, fixes[i].Edits, 1)
				require.Equal(t, FixKindEnsureBlockID, fixes[i].Edits[0].Kind)
			}

			allocs := testing.AllocsPerRun(5, func() {
				gotIssues, gotFixes, runErr := RunIdentifierBlockIDMigration(context.Background(), runCtx, runtime)
				if runErr != nil || len(gotIssues) != sections || len(gotFixes) != sections {
					t.Fatalf("unexpected migration result: err=%v issues=%d fixes=%d", runErr, len(gotIssues), len(gotFixes))
				}
			})
			allocsBySections[sections] = allocs
		})
	}

	// Preparing once per note keeps allocations linear in section count (10 -> 100
	// sections stays ~10x, whereas re-preparing per section scales quadratically ~50-100x).
	ratio := allocsBySections[100] / allocsBySections[10]
	require.Less(t, ratio, 20.0, "expected linear allocation scaling from 10 to 100 unmigrated sections (allocs10=%.0f allocs100=%.0f ratio=%.2f)", allocsBySections[10], allocsBySections[100], ratio)
	require.Less(t, allocsBySections[100]/100.0, 300.0, "per-section allocations for 100 unmigrated sections should stay bounded (allocs100=%.0f)", allocsBySections[100])
}

// The structural parse is needed only for notes that write an identifier key of
// an embedded type, however that key is spelled or bulleted.
func TestRunIdentifierBlockIDMigrationParsesOnlyCandidateNotes(t *testing.T) {
	schemaFor := func(t *testing.T, identifier string) *ontoschema.Schema {
		root := t.TempDir()
		require.NoError(t, writeFixtureFiles(root, map[string]string{".rhizome/ontology/schema.graphql": `
type Item implements Section @node(locator: EMBEDDED) {
  storyKey: ID! @field ` + identifier + `
}
type Record @node(matches: ["tag:record"], propertyCase: SNAKE) {
  items: [Item!] @contains(level: H2)
}`}))
		schema, err := ontoschema.LoadSchema(root)
		require.NoError(t, err)
		return schema
	}
	run := func(t *testing.T, schema *ontoschema.Schema, content string) (int, float64) {
		runCtx := RunContext{NoteMetadata: testkit.NoteMetadataIndexer(t), sourceSnapshot: &validationRunSnapshot{
			sources: []notemeta.NoteSourceSnapshot{{Path: "record.md", Format: "markdown", Content: content}},
		}}
		var issues []Issue
		allocs := testing.AllocsPerRun(1, func() {
			var err error
			issues, _, err = RunIdentifierBlockIDMigration(t.Context(), runCtx, &ontology.Runtime{Schema: schema})
			require.NoError(t, err)
		})
		return len(issues), allocs
	}
	note := func(line string) string {
		return "# Record #record\n" + strings.Repeat("\n## Item\n"+line+"\nBody.\n", 50)
	}
	schema := schemaFor(t, `@identifier(preferred: true, derivedSuffix: "ITEM")`)
	for _, line := range []string{"story_key:: item.1", "STORY_KEY:: item.1", "- story_key :: item.1", "note:: x story_key:: item.1"} {
		issues, _ := run(t, schema, note(line))
		require.Equal(t, 50, issues, line)
	}
	issues, allocs := run(t, schema, note("status:: open"))
	require.Zero(t, issues)
	require.Less(t, allocs, 50.0, "a note without the key must not be parsed")
	issues, allocs = run(t, schemaFor(t, ""), note("story_key:: item.1"))
	require.Zero(t, issues)
	require.Less(t, allocs, 50.0, "a schema without embedded identifiers has no candidates")

	root := t.TempDir()
	require.NoError(t, writeFixtureFiles(root, map[string]string{".rhizome/ontology/schema.graphql": `
type Task implements Section @node(locator: EMBEDDED) @source(shape: CHECKBOX_ITEM, marker: "#task") {
  id: ID! @field @identifier(preferred: true, derivedSuffix: "TASK")
}`}))
	listBacked, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	issues, _ = run(t, listBacked, "# Tasks\n- [ ] Fix it #task ref:: ^old\n  id:: task.1\n")
	require.Equal(t, 1, issues, "a heading resolves to the list item that shares its block ID")
}
