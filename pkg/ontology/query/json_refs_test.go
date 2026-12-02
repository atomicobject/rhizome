package query

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReturnedRefsRoundTripWhenNotePathContainsHash(t *testing.T) {
	const path = "notes/Budget#USD.md"
	const schema = `
type Focus implements Section {}
type Budget @node(paths: ["notes/*.md"]) { focus: Focus @contains(level: H2, heading: "Focus") }
type Project @node(paths: ["projects/*.md"]) { budget: Budget @link }
`
	notes := map[string]string{
		"projects/office.md": "---\nbudget: '[[Dollar Budget]]'\n---\n# Office\n",
		path:                 "---\naliases: [Dollar Budget]\n---\n# Budget\n\n## Focus\n\nTotal.\n",
	}
	env := newCustomQueryTestEnv(t, schema, notes)
	lookup, errs := PrepareWithVariables(env.execSchema, `query($path: String!) {
  budget(path: $path) { ref { ref } workspace { bodies { ref { ref } } } focus { ref { ref } } }
  project(path: "projects/office.md") { workspace { fields { links { ref { ref } } } } }
}`, map[string]any{"path": path})
	require.Empty(t, errs)
	result := Execute(context.Background(), env.deps(nil), env.schema, lookup)
	require.Empty(t, result.Errors)
	rows := result.Data["budget"].([]any)
	require.Len(t, rows, 1)
	budget := rows[0].(map[string]any)
	rootRef := budget["ref"].(map[string]any)["ref"]
	bodies := budget["workspace"].(map[string]any)["bodies"].([]any)
	require.NotEmpty(t, bodies)
	require.Equal(t, rootRef, bodies[0].(map[string]any)["ref"].(map[string]any)["ref"])
	project := result.Data["project"].([]any)[0].(map[string]any)
	fields := project["workspace"].(map[string]any)["fields"].([]any)
	var links []any
	for _, field := range fields {
		links = append(links, field.(map[string]any)["links"].([]any)...)
	}
	require.Len(t, links, 1)
	require.Equal(t, rootRef, links[0].(map[string]any)["ref"].(map[string]any)["ref"])

	notes[path] = strings.Replace(notes[path], "## Focus", "More background.\n\n## Focus", 1)
	updated := newCustomQueryTestEnv(t, schema, notes)

	for title, record := range map[string]any{"Budget": budget, "Focus": budget["focus"]} {
		t.Run(title, func(t *testing.T) {
			locator := record.(map[string]any)["ref"].(map[string]any)["ref"]
			read, errs := PrepareWithVariables(updated.execSchema, `query($ref: String!) {
  node(ref: $ref) { title }
  nodes(refs: [$ref]) { items { node { title } error { message } } }
}`, map[string]any{"ref": locator})
			require.Empty(t, errs)
			next := Execute(context.Background(), updated.deps(nil), updated.schema, read)
			require.Empty(t, next.Errors)
			want := map[string]any{"title": title}
			require.Equal(t, want, next.Data["node"])
			items := next.Data["nodes"].(map[string]any)["items"].([]any)
			require.Equal(t, []any{map[string]any{"node": want, "error": nil}}, items)
		})
	}
}

func TestNodeRootsResolveSerializedRefsBeforeExplicitPaths(t *testing.T) {
	env := newCustomQueryTestEnv(t, `type Focus implements Section {} type Source @node(paths: ["notes/source.md"]) { focus: Focus @contains(level: H2, heading: "Focus") }`, map[string]string{
		"notes/source.md": "# Source\n\n## Focus\n\nFocused body.\n",
	})
	prepared, errs := Prepare(env.execSchema, `{ node(ref: "notes/source.md") { ... on Source { focus { ref { notePath kind fragment nodeId structural typeName } } } } }`)
	require.Empty(t, errs)
	initial := Execute(context.Background(), env.deps(nil), env.schema, prepared)
	require.Empty(t, initial.Errors)
	focus := initial.Data["node"].(map[string]any)["focus"].(map[string]any)["ref"].(map[string]any)
	require.NotEmpty(t, focus["structural"], "structural fixture must carry a selector")
	focus["structuralFingerprint"] = focus["structural"]
	for _, tc := range []struct {
		name  string
		ref   map[string]any
		title string
	}{
		{"note", map[string]any{"notePath": "notes/source.md", "kind": "NOTE", "typeName": "Source"}, "Source"},
		{"section", focus, "Focus"},
		{"structural", map[string]any{"notePath": "notes/source.md", "kind": "SECTION", "structuralFingerprint": focus["structural"], "typeName": "Focus"}, "Focus"},
		{"stale structural", map[string]any{"notePath": "notes/source.md", "kind": "SECTION", "structuralFingerprint": "stale", "typeName": "Focus"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			serialized, err := json.Marshal(tc.ref)
			require.NoError(t, err)
			prepared, errs := PrepareWithVariables(env.execSchema, `query($ref: String!) {
  single: node(ref: $ref) { title }
  batch: nodes(refs: [$ref]) { items { node { title } error { message } } }
}`, map[string]any{"ref": string(serialized)})
			require.Empty(t, errs)
			result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
			item := result.Data["batch"].(map[string]any)["items"].([]any)[0].(map[string]any)
			if tc.title == "" {
				require.NotEmpty(t, result.Errors, "stale selectors remain read errors")
				require.Nil(t, result.Data["single"])
				require.Nil(t, item["node"], "a stale selector must never widen to its whole note")
				require.NotNil(t, item["error"])
				return
			}
			require.Empty(t, result.Errors)
			require.NotNil(t, result.Data["single"], "serialized ref must not become a literal filename")
			require.Equal(t, tc.title, result.Data["single"].(map[string]any)["title"])
			require.Nil(t, item["error"])
			require.Equal(t, tc.title, item["node"].(map[string]any)["title"])
		})
	}
}

func TestHashPathLocatorsKeepPositionalRecordsDistinctAndRevisionBound(t *testing.T) {
	const path = "steps#current.yaml"
	const schema = `type Host @node(default:true) { status:String }
type Step @node(locator:EMBEDDED) @source(shape:RECORD,paths:["*.yaml"],select:"steps",key:null,title:["name"],space:"test",logicalKind:"step") {
  name:String @field(path:"name")
}`
	content := "steps: [{name: Same}, {name: Same}]\n"
	vault := func(content string) *queryTestEnv {
		return newConfiguredQueryTestEnv(t, schema, map[string]string{path: content}, []string{"*.yaml"})
	}
	env := vault(content)
	list, errs := Prepare(env.execSchema, `{ step { ref { ref } } }`)
	require.Empty(t, errs)
	rows := Execute(t.Context(), env.deps(nil), env.schema, list)
	require.Empty(t, rows.Errors)
	steps := rows.Data["step"].([]any)
	require.Len(t, steps, 2)
	locator := func(record any) string {
		return record.(map[string]any)["ref"].(map[string]any)["ref"].(string)
	}
	first, second := locator(steps[0]), locator(steps[1])
	require.NotEqual(t, first, second)

	read := func(env *queryTestEnv) Result {
		q, errs := PrepareWithVariables(env.execSchema, `query($a:String!, $b:String!) {
  node(ref:$a) { ref { ref } }
  nodes(refs:[$a, $b]) { items { node { ref { ref } } error { code } } }
}`, map[string]any{"a": first, "b": second})
		require.Empty(t, errs)
		return Execute(t.Context(), env.deps(nil), env.schema, q)
	}
	current := read(env)
	require.Empty(t, current.Errors)
	require.Equal(t, first, locator(current.Data["node"]))
	items := current.Data["nodes"].(map[string]any)["items"].([]any)
	require.Len(t, items, 2)
	for i, want := range []string{first, second} {
		item := items[i].(map[string]any)
		require.Nil(t, item["error"])
		require.Equal(t, want, locator(item["node"]))
	}

	stale := read(vault(content + "# new revision\n"))
	require.Nil(t, stale.Data["node"])
	items = stale.Data["nodes"].(map[string]any)["items"].([]any)
	require.Len(t, items, 2)
	for _, row := range items {
		item := row.(map[string]any)
		require.Nil(t, item["node"])
		require.NotNil(t, item["error"])
	}
}
