package ontology

import (
	"context"
	"fmt"
	"testing"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestBuildIndex_ReportsUnquotedNumbersInTextFields(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
type Release @node(paths: ["releases/*.md"]) {
  version: String serial: ID tested: [String!] build: String @field(path: "ci.build")
  old: String @field(sources: ["new", "legacy"]) commit: String @field(source: "Commit") weight: Float count: Int target: Release @link
}
`)
	writeOntologyNote(t, root, "releases/lost.md", `---
version: 1.10
serial: 007
tested: ["1.10", 2.0, 3, beta, 1.50]
ci: {build: 4.50}
new: null
legacy: 0x10
commit: 12e4
---
# Lost
`)
	writeOntologyNote(t, root, "releases/kept.md", `---
version: "1.10"
serial: 12
tested: [1.1, '2.0', !!str 3.0, !!float "4.0"]
ci: {build: 4.5}
legacy: 1.2.0
commit: -5
weight: 1.50
count: 2.0
---
# Kept
version:: 1.10
`)
	// Without the exact key, a field reads the first of VERSION and Version.
	writeOntologyNote(t, root, "releases/twins.md", "---\nVersion: 1.1\nVERSION: 1.10\n---\n# Twins\n")
	writeOntologyNote(t, root, "releases/spaced.md", "---\nVERSION: 1.1\n'version ': 1.10\n---\n# Spaced\n")
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	result, err := buildIndexFromCanonicalSourcesForTest(t, context.Background(), obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, schema, "notes-hash")
	require.NoError(t, err)

	requireNoIssueForPath(t, result.ValidationIssues, "releases/kept.md")
	var got []string
	for _, issue := range result.ValidationIssues {
		require.Equal(t, IssueCodeUnquotedNumber, issue.Code)
		got = append(got, fmt.Sprintf("%d %s", issue.Line, issue.Message))
	}
	require.ElementsMatch(t, []string{
		`2 field version reads 1.10 as the number 1.1; keep the text as written with quotes: "1.10"`,
		`3 field serial reads 007 as the number 7; keep the text as written with quotes: "007"`,
		`4 field tested reads 2.0 as the number 2, 1.50 as the number 1.5; keep the text as written with quotes: "2.0", "1.50"`,
		`5 field build reads 4.50 as the number 4.5; keep the text as written with quotes: "4.50"`,
		`7 field old reads 0x10 as the number 16; keep the text as written with quotes: "0x10"`,
		`8 field commit reads 12e4 as the number 120000; keep the text as written with quotes: "12e4"`,
		`3 field version reads 1.10 as the number 1.1; keep the text as written with quotes: "1.10"`,
		`3 field version reads 1.10 as the number 1.1; keep the text as written with quotes: "1.10"`,
	}, got)

	// The field itself has no issue, so queries still return its value.
	for _, field := range requireAssessment(t, result.Assessments, "releases/lost.md", "Release").Fields {
		require.Empty(t, field.Issues, field.Name)
	}
}
