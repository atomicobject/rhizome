package schema

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/atomicobject/rhizome/pkg/paths"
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
		"comment before":      " # note\n@display(singular: \"Spot\")",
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
		"directive after":  labelled + ` @semantics(kind: BEHAVIORAL)` + body,
		"field display":    labelled + " {\n  name: String @display(role: SUMMARY)\n}\n",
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

// The edit that rewrote 77,687 rows: the Knowledge Base starter's areas.graphql
// before and after #350, which changed only descriptions, @guidance and @policy.
func TestSchemaHashIgnoresStarterDocumentationEdit(t *testing.T) {
	root := t.TempDir()
	load := func(areas string) *Schema {
		t.Helper()
		writeOntologyFile(t, root, "areas.graphql", areas)
		schema, err := LoadSchema(root)
		require.NoError(t, err)
		return schema
	}
	writeOntologyFile(t, root, "kb.graphql", "type Concept @node(paths: [\"concepts/*.md\"]) { name: String }\ntype Assertion @node(paths: [\"assertions/*.md\"]) { name: String }\n")
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("testdata", name))
		require.NoError(t, err)
		return string(data)
	}
	beforeSDL, afterSDL := read("areas-before-350.graphql"), read("areas-after-350.graphql")
	before, after := load(beforeSDL), load(afterSDL)
	require.Equal(t, before.Hash, after.Hash)
	require.NotEqual(t, before.SourceHash, after.SourceHash)
	require.NotNil(t, before.Types["Area"].ByName["parent"].Policy)
	require.Nil(t, after.Types["Area"].ByName["parent"].Policy, "@policy acts from the schema on disk")

	for name, edit := range map[string][2]string{
		"path selector":   {`paths: ["areas/**/*.md"]`, `paths: ["regions/**/*.md"]`},
		"field source":    {`@field(source: "domains")`, `@field(source: "tags")`},
		"link rule":       {"parent: Area @display(role: PARENT)\n    @link(includeBodyLinks: false", "parent: Area @display(role: PARENT)\n    @link(includeBodyLinks: true"},
		"section heading": {`heading: "Findings"`, `heading: "Results"`},
		"field type":      {"patches: Int ", "patches: String "},
	} {
		t.Run(name, func(t *testing.T) {
			edited := strings.Replace(afterSDL, edit[0], edit[1], 1)
			require.NotEqual(t, afterSDL, edited)
			require.NotEqual(t, after.Hash, load(edited).Hash)
		})
	}
}

func TestSchemaHashIgnoresDocumentation(t *testing.T) {
	root := t.TempDir()
	load := func(sdl string) *Schema {
		t.Helper()
		writeOntologyFile(t, root, "schema.graphql", sdl)
		schema, err := LoadSchema(root)
		require.NoError(t, err)
		return schema
	}
	const plainSDL = `enum Kind { OPEN CLOSED }
type Part implements Section @node(locator: EMBEDDED) { note: String @field }
type Place @node(paths: ["places/*.md"]) {
  name: String @field(source: "name")
  kind: Kind
  related(first: Int = 5): [Place!] @link
  parts: [Part!] @contains(level: H2)
}
`
	plain := load(plainSDL)
	for name, sdl := range map[string]string{
		"every documented position": `# about kinds { "
"""Kinds."""
enum Kind @guidance(meaning: "kinds") {
  "Open." OPEN @policy(requiresUserConfirmation: true)
  """Closed.""" CLOSED @guidance(meaning: "done") }
"""
type Ghost implements Section {
  level: of detail
"""
type Part implements Section @node(locator: EMBEDDED) { # it's a "part
  """
  level: a word at the start of a line
  title: another
  """
  note: String @field }
"A place."
type Place @guidance(meaning: "a", authoring: """b""") @node(paths: ["places/*.md"]) {
  "Name." name: String @guidance(meaning: "m") @field(source: "name") @policy(requiresUserConfirmation: true, reason: "r)")
  kind: Kind # trailing
  related("How many." first: Int = 5): [Place!] @link @guidance(meaning: "near")
  parts: [Part!] @contains(level: H2)
}
`,
		"line endings": strings.ReplaceAll(plainSDL, "\n", "\r\n"),
		"formatting":   strings.ReplaceAll(strings.ReplaceAll(plainSDL, "\n  ", "\n\t\t"), ")", " )"),
	} {
		t.Run(name, func(t *testing.T) {
			documented := load(sdl)
			require.Equal(t, plain.Hash, documented.Hash)
			require.NotEqual(t, plain.SourceHash, documented.SourceHash)
			for typeName, noteType := range plain.Types {
				names := func(noteType *NoteType) (out []string) {
					for _, field := range noteType.Fields {
						out = append(out, field.Name)
					}
					return out
				}
				require.ElementsMatch(t, names(noteType), names(documented.Types[typeName]), "documentation must not change what %s compiles to", typeName)
			}
		})
	}

	for name, edit := range map[string][2]string{
		"directive string argument": {`source: "name"`, `source: "title"`},
		"list string argument":      {`["places/*.md"]`, `["places/*.md", "spots/*.md"]`},
		"default value":             {"first: Int = 5", "first: Int = 6"},
		"enum value":                {"OPEN CLOSED", "OPEN SHUT"},
		"nullability":               {"name: String", "name: String!"},
	} {
		t.Run(name, func(t *testing.T) {
			edited := strings.Replace(plainSDL, edit[0], edit[1], 1)
			require.NotEqual(t, plainSDL, edited)
			require.NotEqual(t, plain.Hash, load(edited).Hash)
		})
	}
}

// SDL that does not lex is hashed as written.
func TestMaterializationHashKeepsUnlexableSource(t *testing.T) {
	hash := func(sdl string) string {
		return materializationHash([]AuthoredFile{{Path: "schema.graphql", SDL: []byte(sdl)}}, paths.CaseExact)
	}
	for _, sdl := range []string{
		"type A @display(singular: \"x\") { name: 'bad' }",
		"type A @guidance(meaning: \"x) { name: String }",
		"type A @display(singular: \"\xff\") { name: String }",
	} {
		require.NotEqual(t, hash(sdl), hash(sdl+" # note"))
	}
}

func writeOntologyFile(t *testing.T, root, name, sdl string) {
	t.Helper()
	dir := OntologyDir(root)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(sdl), 0o644))
}
