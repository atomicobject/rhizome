package schema

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadSchema_AllowsInterfaceImplementingAuthoredNoteAndRejectsNonNoteImplementors(t *testing.T) {
	t.Run("note sub-interface with file-backed note implementor", func(t *testing.T) {
		s, err := loadSDL(t, `
interface Note { id: ID }
interface Tracked implements Note { id: ID status: String }
type Doc implements Tracked & Note @node(paths: ["docs/*.md"]) { id: ID status: String }
`)
		require.NoError(t, err)
		require.True(t, s.NoteInterfaceAuthored)
		require.Contains(t, s.Interfaces["Tracked"].Implements, "Note")
		require.Contains(t, s.Types["Doc"].Implements, "Tracked")
	})

	for _, tc := range []struct {
		name string
		sdl  string
	}{
		{
			name: "record implements Note directly",
			sdl: `
interface Note { id: ID }
type Job implements Note @node(locator: EMBEDDED) ` + recordTestSource + ` {
  id: ID @field(path: "id")
}
`,
		},
		{
			name: "record implements Note through sub-interface",
			sdl: `
interface Note { id: ID }
interface Tracked implements Note { id: ID status: String }
type Job implements Tracked & Note @node(locator: EMBEDDED) ` + recordTestSource + ` {
  id: ID @field(path: "id")
  status: String @field(path: "status")
}
`,
		},
		{
			name: "section implements Note",
			sdl: `
interface Note { summary: String }
type Details implements Note & Section {
  summary: String @field
}
`,
		},
		{
			name: "embedded section implements Note through sub-interface",
			sdl: `
interface Note { summary: String }
interface Tracked implements Note { summary: String status: String }
type Item implements Tracked & Note & Section @node(locator: EMBEDDED) {
  summary: String @field
  status: String @field
}
`,
		},
		{
			name: "interface implements both Note and Section",
			sdl: `
interface Note { summary: String }
interface Mixed implements Note & Section {
  summary: String
}
`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadSDL(t, tc.sdl)
			requireCompileError(t, err, "interface_note_role")
		})
	}
}

func TestLoadSchema_ValidatesNodeBuiltinFieldCompatibilityOnSectionAndEmbeddedTypes(t *testing.T) {
	const jobSource = `@source(shape: RECORD, paths: ["jobs.yaml"], select: "jobs", key: {field: "id"}, title: ["id"], space: "jobs", logicalKind: "job")`

	t.Run("rejects nullable title on RECORD type with migration guidance", func(t *testing.T) {
		_, err := loadSDL(t, `
interface Work { status: String }
type Job implements Work @node(locator: EMBEDDED) `+jobSource+` {
  id: String! @field(path: "id")
  status: String @field(path: "status")
  title: String @field(path: "title")
}
`)
		compileErr := requireCompileError(t, err, "node_builtin_field_conflict")
		require.Equal(t, "Job", compileErr.TypeName)
		require.Equal(t, "title", compileErr.FieldName)
		require.Contains(t, compileErr.Message, "Node.title: String!")
		require.Contains(t, compileErr.Message, "@source(title:")
	})

	for _, tc := range []struct {
		name      string
		sdl       string
		typeName  string
		fieldName string
	}{
		{
			name:      "record non-string title",
			sdl:       `type Job @node(locator: EMBEDDED) ` + jobSource + ` { id: String! @field(path: "id") title: Int @field(path: "title") }`,
			typeName:  "Job",
			fieldName: "title",
		},
		{
			name:      "record list title",
			sdl:       `type Job @node(locator: EMBEDDED) ` + jobSource + ` { id: String! @field(path: "id") title: [String!]! @field(path: "title") }`,
			typeName:  "Job",
			fieldName: "title",
		},
		{
			name:      "record nullable nodeId",
			sdl:       `type Job @node(locator: EMBEDDED) ` + jobSource + ` { id: String! @field(path: "id") nodeId: String @field(path: "node_id") }`,
			typeName:  "Job",
			fieldName: "nodeId",
		},
		{
			name:      "record nullable nodeKind",
			sdl:       `type Job @node(locator: EMBEDDED) ` + jobSource + ` { id: String! @field(path: "id") nodeKind: String @field(path: "kind") }`,
			typeName:  "Job",
			fieldName: "nodeKind",
		},
		{
			name:      "record non-string path",
			sdl:       `type Job @node(locator: EMBEDDED) ` + jobSource + ` { id: String! @field(path: "id") path: Int @field(path: "path") }`,
			typeName:  "Job",
			fieldName: "path",
		},
		{
			name:      "record non-string resolvedType",
			sdl:       `type Job @node(locator: EMBEDDED) ` + jobSource + ` { id: String! @field(path: "id") resolvedType: Int @field(path: "resolved") }`,
			typeName:  "Job",
			fieldName: "resolvedType",
		},
		{
			name:      "record ref collision",
			sdl:       `type Job @node(locator: EMBEDDED) ` + jobSource + ` { id: String! @field(path: "id") ref: String @field(path: "ref") }`,
			typeName:  "Job",
			fieldName: "ref",
		},
		{
			name:      "record locator collision",
			sdl:       `type Job @node(locator: EMBEDDED) ` + jobSource + ` { id: String! @field(path: "id") locator: String @field(path: "locator") }`,
			typeName:  "Job",
			fieldName: "locator",
		},
		{
			name:      "record workspace collision",
			sdl:       `type Job @node(locator: EMBEDDED) ` + jobSource + ` { id: String! @field(path: "id") workspace: String @field(path: "workspace") }`,
			typeName:  "Job",
			fieldName: "workspace",
		},
		{
			name:      "embedded section nullable nodeId",
			sdl:       `type Item implements Section @node(locator: EMBEDDED) { nodeId: String @field }`,
			typeName:  "Item",
			fieldName: "nodeId",
		},
		{
			name:      "plain section ref collision",
			sdl:       `type Details implements Section { ref: String @field }`,
			typeName:  "Details",
			fieldName: "ref",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadSDL(t, tc.sdl)
			compileErr := requireCompileError(t, err, "node_builtin_field_conflict")
			require.Equal(t, tc.typeName, compileErr.TypeName)
			require.Equal(t, tc.fieldName, compileErr.FieldName)
		})
	}

	t.Run("accepts compatible Node field declarations and migration paths", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			sdl  string
		}{
			{
				name: "record non-null title",
				sdl: `
interface Work { status: String }
type Job implements Work @node(locator: EMBEDDED) ` + jobSource + ` {
  id: String! @field(path: "id")
  status: String @field(path: "status")
  title: String! @field(path: "title")
}
`,
			},
			{
				name: "record omits title and uses source title fallback",
				sdl: `
interface Work { status: String }
type Job implements Work @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["jobs.yaml"], select: "jobs", key: {field: "id"}, title: ["title", "id"], space: "jobs", logicalKind: "job") {
  id: String! @field(path: "id")
  status: String @field(path: "status")
}
`,
			},
			{
				name: "record renames optional title field",
				sdl: `
interface Work { status: String }
type Job implements Work @node(locator: EMBEDDED) ` + jobSource + ` {
  id: String! @field(path: "id")
  status: String @field(path: "status")
  jobTitle: String @field(path: "title")
}
`,
			},
			{
				name: "record compatible scalar Node fields",
				sdl: `
type Job @node(locator: EMBEDDED) ` + jobSource + ` {
  id: String! @field(path: "id")
  nodeId: String! @field(path: "node_id")
  nodeKind: String! @field(path: "kind")
  path: String @field(path: "path")
  resolvedType: String! @field(path: "resolved")
}
`,
			},
			{
				name: "record keeps argument-bearing Node names like neighborhood and localGraph",
				sdl: `
type Job @node(locator: EMBEDDED) ` + jobSource + ` {
  id: String! @field(path: "id")
  neighborhood: String @field(path: "neighborhood")
  localGraph: String @field(path: "localGraph")
}
`,
			},
			{
				name: "file-backed note keeps nullable title",
				sdl: `
type Doc @node(paths: ["docs/*.md"]) {
  title: String
}
`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := loadSDL(t, tc.sdl)
				require.NoError(t, err)
			})
		}
	})
}
