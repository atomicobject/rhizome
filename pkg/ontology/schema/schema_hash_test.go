package schema

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSchemaHashIgnoresOnlyTypePresentation(t *testing.T) {
	root := t.TempDir()
	dir := OntologyDir(root)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	load := func(sdl string) *Schema {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "schema.graphql"), []byte(sdl), 0o644))
		schema, err := LoadSchema(root)
		require.NoError(t, err)
		return schema
	}
	const (
		head = "\"\"\"Café – a place.\"\"\"\ntype Place @node(paths: [\"places/*.md\"])"
		body = " {\n  name: String @display(role: TITLE)\n}\n"
	)
	plain := load(head + body)

	for name, display := range map[string]string{
		"singular and plural": ` @display(singular: "Café", plural: "Cafés")`,
		"own line":            "\n  @display(singular: \"Spot\", group: \"Travel\")",
		"comment inside":      " @display(singular: \"Spot\", # shown in lists\n  plural: \"Spots\")",
		"block string":        ` @display(plural: """Many places""")`,
	} {
		t.Run(name, func(t *testing.T) {
			labelled := load(head + display + body)
			require.Equal(t, plain.Hash, labelled.Hash)
			require.NotEqual(t, plain.SourceHash, labelled.SourceHash)
			require.NotEqual(t, plain.Types["Place"].PluralLabel+plain.Types["Place"].Label,
				labelled.Types["Place"].PluralLabel+labelled.Types["Place"].Label, "a label edit must still reach readers")
		})
	}

	const labelled = head + ` @display(singular: "Spot")`
	for name, sdl := range map[string]string{
		"path":             `type Place @node(paths: ["spots/*.md"]) @display(singular: "Spot")` + body,
		"description":      "\"\"\"Elsewhere.\"\"\"\ntype Place @node(paths: [\"places/*.md\"]) @display(singular: \"Spot\")" + body,
		"directive after":  labelled + ` @semantics(kind: BEHAVIORAL)` + body,
		"field display":    labelled + " {\n  name: String @display(role: SUMMARY)\n}\n",
		"comment before":   head + " # note\n@display(singular: \"Spot\")" + body,
		"additional field": labelled + " {\n  name: String @display(role: TITLE)\n  city: String\n}\n",
	} {
		t.Run(name, func(t *testing.T) {
			require.NotEqual(t, plain.Hash, load(sdl).Hash)
		})
	}
}

// Section membership adds fields to a type, so display text that names Section
// must not count as membership.
func TestDisplayTextDoesNotImplementSection(t *testing.T) {
	root := t.TempDir()
	dir := OntologyDir(root)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	load := func(node, group string) (hash string, fields []string) {
		t.Helper()
		sdl := "interface Named {\n  name: String\n}\ntype Place implements Named @node(paths: [\"places/*.md\"]" + node + ") @display(group: \"" + group + "\") {\n  name: String\n  level: Int\n  children: [String!]\n}\n"
		require.NoError(t, os.WriteFile(filepath.Join(dir, "schema.graphql"), []byte(sdl), 0o644))
		schema, err := LoadSchema(root)
		require.NoError(t, err)
		for _, field := range schema.Types["Place"].Fields {
			fields = append(fields, field.Name)
		}
		return schema.Hash, fields
	}
	workHash, workFields := load("", "Work")
	sectionHash, sectionFields := load("", "Section")
	require.Equal(t, workHash, sectionHash)
	require.Equal(t, workFields, sectionFields)
	_, labelFields := load(`, label: "Section"`, "Work")
	require.Equal(t, workFields, labelFields)
}

func TestWithoutTypePresentationKeepsUnlexableSource(t *testing.T) {
	for _, sdl := range []string{
		"type A @display(singular: \"x\") { name: 'bad' }",
		"type A @display(singular: \"x\"",
		"type A @display(singular: \"\xff\") { name: String }",
	} {
		require.Equal(t, sdl, string(withoutTypePresentation([]byte(sdl))))
	}
}
