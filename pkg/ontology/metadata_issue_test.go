package ontology

import (
	"context"
	"testing"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

// A colon followed by a space inside an unquoted value breaks the YAML, and the
// note would silently lose its declared type. The issue names the field and line.
func TestBuildIndex_ReportsFrontmatterThatDoesNotParse(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
type EffortNote @node(paths: ["docs/efforts/*.md"]) {
  id: String! @field(source: "id") @identifier(strategy: DATETIME, preferred: true, prefix: "EFF")
  name: String @field
}
`)
	writeOntologyNote(t, root, "docs/efforts/2026-12-04-21-50-broken.md", `---
type: EffortNote
id: EFF-2026-12-04-21-50
name: Standalone KB
summary: Shipped the starter with `+"`kbId`"+` and `+"`space: \"kb\"`"+` while keeping the rest
status: complete
---
# Broken
`)
	writeOntologyNote(t, root, "docs/efforts/2026-12-04-21-51-fine.md", `---
type: EffortNote
id: EFF-2026-12-04-21-51
name: Fine
---
# Fine
`)

	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	result, err := buildIndexFromCanonicalSourcesForTest(t, context.Background(), obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, schema, "notes-hash")
	require.NoError(t, err)

	issue := requireIssue(t, result.ValidationIssues, IssueCodeNoteMetadataInvalid, "docs/efforts/2026-12-04-21-50-broken.md")
	require.Equal(t, "summary", issue.FieldName)
	require.Equal(t, 5, issue.Line)
	require.Contains(t, issue.Message, "mapping values are not allowed")
	assessment := requireAssessment(t, result.Assessments, "docs/efforts/2026-12-04-21-50-broken.md", "")
	requireIssueCode(t, assessment.Issues, IssueCodeNoteMetadataInvalid)
	for _, other := range result.ValidationIssues {
		require.NotEqual(t, "docs/efforts/2026-12-04-21-51-fine.md", other.NotePath, other.Message)
	}
}
