package ontology

import (
	"context"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestEditSessionAddSectionFieldUsesSchemaOrder(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
type EmptySection implements Section {}

type Spec @node(paths: ["specs/*.md"]) {
  summary: EmptySection @contains(level: H2, heading: "Summary")
  requirements: EmptySection @contains(level: H2, heading: "Requirements", required: true)
  status: EmptySection @contains(level: H2, heading: "Status")
}
`)
	writeOntologyNote(t, root, "specs/one.md", `---
type: Spec
---

# One

## Summary

Existing summary.

## Status

Draft.
`)

	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	session := NewEditSession(obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, schema)
	require.NoError(t, session.AddSectionField(NodeRef{NotePath: "specs/one.md", Kind: NodeKindNote}, "requirements"))
	plan, conflicts, err := session.PreviewCurrent(context.Background())
	require.NoError(t, err)
	require.Empty(t, conflicts)
	require.Len(t, plan.Files, 1)
	updated := plan.Files[0].UpdatedContentPreview
	previous := -1
	for _, heading := range []string{"## Summary", "## Requirements", "## Status"} {
		position := strings.Index(updated, "\n"+heading+"\n")
		require.GreaterOrEqual(t, position, 0, "missing heading %q", heading)
		require.Greater(t, position, previous, "heading %q is out of order", heading)
		previous = position
	}
}

func TestEditSessionAddSectionFieldUsesResolvedNestedParentAndIsIdempotent(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
type DetailsSection implements Section {}

type RequirementsSection implements Section {
  context: DetailsSection @contains(level: H3, heading: "Context")
  details: DetailsSection @contains(level: H3, heading: "Details", required: true)
  evidence: DetailsSection @contains(level: H3, heading: "Evidence")
}

type Spec @node(paths: ["specs/*.md"]) {
  requirements: RequirementsSection @contains(level: H2, heading: "Requirements", required: true)
  status: DetailsSection @contains(level: H2, heading: "Status")
}
`)
	writeOntologyNote(t, root, "specs/one.md", `---
type: Spec
---

# One

## Requirements

### Context

Background.

### Evidence

Proof.

## Status

Draft.
`)

	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	ref := NodeRef{NotePath: "specs/one.md", Kind: NodeKindNote}
	session := NewEditSession(obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, schema)
	require.NoError(t, session.AddSectionField(ref, "requirements.details"))
	plan, conflicts, err := session.PreviewCurrent(context.Background())
	require.NoError(t, err)
	require.Empty(t, conflicts)
	require.Len(t, plan.Files, 1)
	updated := plan.Files[0].UpdatedContentPreview
	previous := -1
	for _, heading := range []string{"## Requirements", "### Context", "### Details", "### Evidence", "## Status"} {
		position := strings.Index(updated, "\n"+heading+"\n")
		require.GreaterOrEqual(t, position, 0, "missing heading %q", heading)
		require.Greater(t, position, previous, "heading %q is out of order", heading)
		previous = position
	}

	writeOntologyNote(t, root, "specs/one.md", updated)
	idempotent := NewEditSession(obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, schema)
	require.NoError(t, idempotent.AddSectionField(ref, "requirements.details"))
	second, secondConflicts, err := idempotent.PreviewCurrent(context.Background())
	require.NoError(t, err)
	require.Empty(t, secondConflicts)
	require.Len(t, second.Files, 1)
	require.False(t, second.Files[0].HasMaterialChange)
}

func TestEditSessionAddSectionFieldRefusesToAdoptExistingContent(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
type Leaf implements Section {}
type Item implements Section @node(locator: EMBEDDED) {
  done: Boolean @field(sourceKind: CHECKBOX)
}
type Requirements implements Section {
  details: Leaf @contains(level: H3, heading: "Details", required: true)
  items: [Item!] @contains(shape: CHECKBOX_ITEM)
}
type Spec @node(paths: ["specs/*.md"]) {
  requirements: Requirements @contains(level: H2, heading: "Requirements")
  goal: Leaf @contains(level: H2, heading: "Goal", required: true)
  risks: [Leaf!] @contains(level: H3)
}
`)
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	vault := obsidian.VaultDefinition{Path: root}
	reader := &obsidian.Note{}
	ref := NodeRef{NotePath: "specs/one.md", Kind: NodeKindNote}
	for _, tc := range []struct{ field, body string }{
		{"requirements.details", "## Requirements\n\n- [ ] Review\n"},
		{"goal", "### Risks\n\nCost.\n"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			content := "# One\n\n" + tc.body
			writeOntologyNote(t, root, ref.NotePath, content)
			session := NewEditSession(vault, reader, schema)
			require.NoError(t, session.AddSectionField(ref, tc.field))
			_, conflicts, err := session.PreviewCurrent(t.Context())
			require.NoError(t, err)
			require.Len(t, conflicts, 1)
			require.Equal(t, ConflictKindUnsupportedTarget, conflicts[0].Kind)
			require.Equal(t, tc.field, conflicts[0].Field)

			result, err := session.Commit(t.Context())
			require.NoError(t, err)
			require.Equal(t, CommitOutcomeConflicted, result.Outcome)
			saved, err := reader.GetContents(vault, ref.NotePath)
			require.NoError(t, err)
			require.Equal(t, content, saved)
		})
	}
}

func TestEditSessionAddSectionFieldConflictPreservesRefAndFieldPath(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
type Leaf implements Section {}

type Spec @node(paths: ["specs/*.md"]) {
  status: Leaf @contains(level: H2, heading: "Status")
}
`)
	writeOntologyNote(t, root, "specs/one.md", `---
type: Spec
---

# One
`)

	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	ref := NodeRef{NotePath: "specs/one.md", Kind: NodeKindNote}
	session := NewEditSession(obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, schema)
	require.NoError(t, session.AddSectionField(ref, "missing.details"))

	_, conflicts, err := session.PreviewCurrent(context.Background())
	require.NoError(t, err)
	require.Len(t, conflicts, 1)
	require.Equal(t, ConflictKindMissingField, conflicts[0].Kind)
	require.Equal(t, ref.String(), conflicts[0].NodeRef)
	require.Equal(t, "missing.details", conflicts[0].Field)
}

// The new subsection goes after the parent's own `^id` line. Before it, the ID would name
// the subsection.
func TestEditSessionAddSectionFieldKeepsParentBlockID(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
type Leaf implements Section {}

type Story implements Section @node(locator: EMBEDDED) {
  notes: Leaf @contains(level: H4, heading: "Notes")
}

type Spec @node(paths: ["specs/*.md"]) {
  stories: [Story!] @contains(level: H3)
}
`)
	writeOntologyNote(t, root, "specs/one.md", "# One\n\n### Sign in\n\nProse.\n\n^story-1\n")
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	session := NewEditSession(obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, schema)
	require.NoError(t, session.AddSectionField(NodeRef{NotePath: "specs/one.md", Fragment: "^story-1", Kind: NodeKindEmbedded}, "notes"))
	plan, conflicts, err := session.PreviewCurrent(context.Background())
	require.NoError(t, err)
	require.Empty(t, conflicts)
	require.Len(t, plan.Files, 1)
	require.Equal(t, "# One\n\n### Sign in\n\nProse.\n\n^story-1\n\n#### Notes\n", plan.Files[0].UpdatedContentPreview)
}
