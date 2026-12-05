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

func buildIdentifierMigrationFixture(tb testing.TB, sectionCount int) (RunContext, *ontology.Runtime) {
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

	var content strings.Builder
	content.WriteString("# Record #record\n")
	for i := 0; i < sectionCount; i++ {
		fmt.Fprintf(&content, "\n## Item %d\nid:: ^item-%d\nBody paragraph for item %d with representative specification prose.\n", i, i, i)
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
			runCtx, runtime := buildIdentifierMigrationFixture(b, sections)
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
	orig := prepareIdentifierBlockIDDocument
	t.Cleanup(func() { prepareIdentifierBlockIDDocument = orig })

	for _, sections := range []int{1, 10, 100} {
		t.Run(fmt.Sprintf("sections=%d", sections), func(t *testing.T) {
			runCtx, runtime := buildIdentifierMigrationFixture(t, sections)
			var preparations int
			prepareIdentifierBlockIDDocument = func(snapshot *ontology.DocumentSnapshot, schema *ontoschema.Schema) (*ontology.PreparedDocument, error) {
				preparations++
				return orig(snapshot, schema)
			}

			issues, fixes, err := RunIdentifierBlockIDMigration(context.Background(), runCtx, runtime)
			require.NoError(t, err)
			require.Empty(t, issues)
			require.Empty(t, fixes)
			require.Equal(t, 1, preparations, "identifier block-id check must prepare each note once regardless of section count")
		})
	}
}
