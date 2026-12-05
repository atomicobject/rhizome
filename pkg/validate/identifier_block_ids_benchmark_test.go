package validate

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/noteformat/builtin"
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

	rt, err := builtin.NewRuntime()
	require.NoError(tb, err)
	indexer, err := notemeta.NewIndexer(rt)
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
		NoteMetadata: indexer,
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
