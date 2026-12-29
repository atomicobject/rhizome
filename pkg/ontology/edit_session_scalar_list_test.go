package ontology

import (
	"context"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestEditSessionSetScalarListFieldPreservesSequenceStyle(t *testing.T) {
	tests := []struct {
		name string
		list string
		want string
	}{
		{name: "flow", list: "aliases: [OLD, KEEP]", want: "aliases: [KEEP, NEW]"},
		{name: "block", list: "aliases:\n  - OLD\n  - KEEP", want: "aliases:\n  - KEEP\n  - NEW"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeOntologyTestConfig(t, root)
			writeOntologySchema(t, root, `
type Spec @node(paths: ["notes/*.md"]) {
  aliases: [String!] @field
}
`)
			content := "---\ntype: Spec\n" + tt.list + "\n---\n# One\n"
			writeOntologyNote(t, root, "notes/one.md", content)
			schema, err := ontoschema.LoadSchema(root)
			require.NoError(t, err)
			session := NewEditSession(obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, schema)
			require.NoError(t, session.SetScalarListField(
				NodeRef{NotePath: "notes/one.md", Kind: NodeKindNote},
				"aliases",
				[]string{"KEEP", "NEW"},
			))

			plan, conflicts, err := session.PreviewCurrent(context.Background())
			require.NoError(t, err)
			require.Empty(t, conflicts)
			require.Len(t, plan.Files, 1)
			require.Contains(t, plan.Files[0].UpdatedContentPreview, tt.want)
			onDisk, err := os.ReadFile(filepath.Join(root, "notes/one.md"))
			require.NoError(t, err)
			require.Equal(t, content, string(onDisk))
		})
	}
}

func TestEditSessionSetRootMetadataListAllowsUndeclaredNoteRootField(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
type Spec @node(paths: ["notes/*.md"]) {
  id: String @field
}
`)
	content := "---\ntype: Spec\nid: SPEC-0001\nlegacy_ids: [OLD, KEEP]\n---\n# One\n"
	writeOntologyNote(t, root, "notes/one.md", content)
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	session := NewEditSession(obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, schema)
	require.NoError(t, session.SetRootMetadataList(
		NodeRef{NotePath: "notes/one.md", Kind: NodeKindNote},
		"legacy_ids",
		[]string{"KEEP", "NEW"},
	))

	plan, conflicts, err := session.PreviewCurrent(context.Background())
	require.NoError(t, err)
	require.Empty(t, conflicts)
	require.Len(t, plan.Files, 1)
	require.Contains(t, plan.Files[0].UpdatedContentPreview, "legacy_ids: [KEEP, NEW]")
	onDisk, err := os.ReadFile(filepath.Join(root, "notes/one.md"))
	require.NoError(t, err)
	require.Equal(t, content, string(onDisk))
}

func TestEditSessionSetScalarListFieldAcceptsEnumLists(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
enum Label { alpha beta gamma }
type Spec @node(paths: ["notes/*.md"]) {
  labels: [Label!] @field
}
`)
	writeOntologyNote(t, root, "notes/one.md", "---\ntype: Spec\nlabels: [alpha]\n---\n# One\n")
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	session := NewEditSession(obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, schema)
	require.NoError(t, session.SetScalarListField(
		NodeRef{NotePath: "notes/one.md", Kind: NodeKindNote},
		"labels",
		[]string{"beta", "gamma"},
	))

	plan, err := session.Preview(context.Background())
	require.NoError(t, err)
	require.Contains(t, plan.Files[0].UpdatedContentPreview, "labels: [beta, gamma]")
}

func TestEditSessionRejectsScalarWriteOnListFieldAndDistinguishesEmptyListWitnesses(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
type Plan @node(paths: ["plans/*.md"]) {
  status: String @field
  owners: [String!] @field
}
`)
	notePath := "plans/clear.md"
	writeOntologyNote(t, root, notePath, "---\nstatus: open\nowners: [Nia, Pat]\n---\n# Clear\n")
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	ref := NodeRef{NotePath: notePath, Kind: NodeKindNote}

	scalarOnList := NewEditSession(obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, schema)
	require.NoError(t, scalarOnList.SetScalarField(ref, "owners", ""))
	_, err = scalarOnList.Preview(context.Background())
	require.ErrorContains(t, err, "list field owners requires a list value")

	writeOntologyNote(t, root, notePath, "---\nstatus: open\nowners: [\"\"]\n---\n# Clear\n")
	blankItem := NewEditSession(obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, schema)
	require.NoError(t, blankItem.SetFieldValueWithWitness(ref, "owners", []string{}, []string{}, "list", true, false, false))
	_, conflicts, err := blankItem.PreviewCurrent(context.Background())
	require.NoError(t, err)
	require.Len(t, conflicts, 1)
	require.Equal(t, ConflictKindFieldChanged, conflicts[0].Kind)
	require.Equal(t, []string{""}, conflicts[0].CurrentValues)

	clearBlankItem := NewEditSession(obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, schema)
	require.NoError(t, clearBlankItem.SetFieldValueWithWitness(ref, "owners", []string{}, []string{""}, "list", true, false, false))
	plan, conflicts, err := clearBlankItem.PreviewCurrent(context.Background())
	require.NoError(t, err)
	require.Empty(t, conflicts)
	require.Len(t, plan.Files, 1)
	require.Equal(t, "---\nstatus: open\nowners: []\n---\n# Clear\n", plan.Files[0].UpdatedContentPreview)
}
