package query

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
)

func newResponseObjectsEnv(t *testing.T) *queryTestEnv {
	t.Helper()
	return newCustomQueryTestEnv(t, `
type UserStory implements Section @node(locator: EMBEDDED) {
  status: String @field
}

type UserStoriesSection implements Section {
  stories: [UserStory!] @contains(level: H3)
}

enum SpecStage {
  shaping @view(label: "Shaping", tone: "warning")
}

interface Planned {
  stage: SpecStage
}

type Memo implements Planned @node(paths: ["notes/memos/*.md"]) {
  stage: SpecStage
}

type Spec implements Planned @node(paths: ["notes/specs/*.md"]) {
  stage: SpecStage
  plans: [Planned!] @link(source: "plans")
  related: [Spec!] @link(source: "related")
  userStories: UserStoriesSection @contains(level: H2, heading: "User Stories")
}
`, map[string]string{
		"notes/specs/spec.md": `---
type: Spec
stage: shaping
related:
  - "[[notes/specs/related]]"
plans:
  - "[[notes/memos/memo]]"
  - "[[notes/specs/related]]"
---

See [[notes/specs/related]].

## User Stories

### Story without a durable locator
status:: planned

### Durable story
status:: planned
^durable
`,
		"notes/specs/related.md": "---\ntype: Spec\n---\n",
		"notes/memos/memo.md":    "---\ntype: Memo\n---\n",
	})
}

const responseRefFields = `{ ref notePath path fragment kind nodeId structural typeName }`

var responseLocatorFields = fmt.Sprintf(`{
  durability revision kind sourceLocator status wikilink markdown exists requiresFix
  ref %[1]s
  linkTarget { durability revision markdown wikilink displayLabel exists requiresFix blockId ref %[1]s }
  diagnostics { code notePath blockId message ref %[1]s }
  fixActions { blockId ref %[1]s }
}`, responseRefFields)

// responseObjectsQuery selects every built-in result object that holds a node
// ref or locator, on notes, sections, and embedded nodes.
var responseObjectsQuery = strings.NewReplacer("REF", responseRefFields, "LOCATOR", responseLocatorFields).Replace(`{
  node(ref: "notes/specs/spec.md") {
    ref REF
    locator LOCATOR
    neighborhood { truncated edges { relation source REF target REF } nodes { path ref REF } }
    localGraph { truncated nodes { id ref REF } edges { source target } }
    workspace {
      version
      noteType
      parentRef REF
      fields {
        name
        links { value ref REF }
        sectionNodes REF
        capability { typeName ownerRef REF enumOptions { value label tone stage } }
      }
      collections { name items { ref REF range { start end } } }
      bodies { title ref REF parentRef REF blocks { kind childRef REF childRefs REF } }
      sourceLinks { target resolvedRef REF }
      structure { title ref REF parentRef REF }
      relationGroups { label items { title ref REF } }
    }
  }
  spec(path: "notes/specs/spec.md") {
    title
    related { path ref REF }
    userStories { stories { title ref REF locator LOCATOR } }
  }
  resolve(ref: "notes/specs/spec.md") { input found kind path ref REF candidates REF }
  nodes(refs: ["notes/specs/spec.md", "notes/specs/missing.md"]) {
    pageInfo { returnedCount truncated }
    items { requestedRef ref REF node { path } error { code message } }
  }
}`)

// selectionStyle rewrites a selection set into another spelling of the same request.
type selectionStyle func(parent string, fields []string) string

func renderSelections(set ast.SelectionSet, alias string, split bool, style selectionStyle) string {
	var fields []string
	for _, selection := range set {
		field := selection.(*ast.Field)
		head := field.Name
		if alias != "" {
			head = alias + field.Name + ": " + field.Name
		}
		var args []string
		for _, arg := range field.Arguments {
			args = append(args, arg.Name+": "+arg.Value.String())
		}
		if len(args) > 0 {
			head += "(" + strings.Join(args, ", ") + ")"
		}
		switch {
		case len(field.SelectionSet) == 0:
			fields = append(fields, head)
		case split:
			for _, child := range field.SelectionSet {
				fields = append(fields, head+" "+renderSelections(ast.SelectionSet{child}, alias, split, style))
			}
		default:
			fields = append(fields, head+" "+renderSelections(field.SelectionSet, alias, split, style))
		}
	}
	parent := set[0].(*ast.Field).ObjectDefinition.Name
	return "{ " + style(parent, fields) + " }"
}

func executeResponseObjects(t *testing.T, env *queryTestEnv, text string) (data, ordered string) {
	t.Helper()
	prepared, errs := Prepare(env.execSchema, text)
	require.Empty(t, errs, text)
	result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
	require.Empty(t, result.Errors, text)
	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	var body struct{ Data json.RawMessage }
	require.NoError(t, json.Unmarshal(encoded, &body))
	raw, err := json.Marshal(result.Data)
	require.NoError(t, err)
	return string(raw), string(body.Data)
}

// Aliases, fragments, and repeated fields only respell a request, so each
// spelling returns the plain query's data in both Data and the ordered JSON.
func TestExecute_EquivalentSelectionsReturnTheSameObjects(t *testing.T) {
	env := newResponseObjectsEnv(t)
	prepared, errs := Prepare(env.execSchema, responseObjectsQuery)
	require.Empty(t, errs)
	wantData, wantOrdered := executeResponseObjects(t, env, responseObjectsQuery)
	require.JSONEq(t, wantOrdered, wantData, "Data holds exactly the selected fields")
	for _, covered := range []string{`"enumOptions":[{"value":"shaping"`, `"fixActions":[{"blockId":"`, `"diagnostics":[{"code":"missing_embedded_block_id"`, `"childRefs":[{"ref":"`, `"resolvedRef":{"ref":"`, `"error":{"code":"unresolved_ref"`} {
		require.Contains(t, wantOrdered, covered)
	}

	plain := func(_ string, fields []string) string { return strings.Join(fields, " ") }
	var fragments []string
	spread := func(parent string, fields []string) string {
		var out []string
		for _, field := range fields {
			name := fmt.Sprintf("F%d", len(fragments))
			fragments = append(fragments, fmt.Sprintf("fragment %s on %s { %s }", name, parent, field))
			out = append(out, "..."+name)
		}
		return strings.Join(out, " ")
	}
	inline := func(parent string, fields []string) string {
		return "... on " + parent + " { " + strings.Join(fields, " } ... on "+parent+" { ") + " }"
	}
	set := prepared.Operation.SelectionSet
	spreads := renderSelections(set, "", false, spread) + " " + strings.Join(fragments, " ")
	for name, text := range map[string]string{
		"aliases":                    renderSelections(set, "a_", false, plain),
		"inline fragments":           renderSelections(set, "", false, inline),
		"fragment spreads":           spreads,
		"repeated fields":            renderSelections(set, "", true, plain),
		"repeated aliased fragments": renderSelections(set, "a_", true, inline),
	} {
		t.Run(name, func(t *testing.T) {
			data, ordered := executeResponseObjects(t, env, text)
			require.Equal(t, wantOrdered, strings.ReplaceAll(ordered, `"a_`, `"`))
			require.JSONEq(t, wantData, strings.ReplaceAll(data, `"a_`, `"`))
		})
	}
}

func TestExecute_ResponseObjectSelections(t *testing.T) {
	env := newResponseObjectsEnv(t)
	const spec, durable = `node(ref: "notes/specs/spec.md")`, `node(ref: "notes/specs/spec.md#^durable")`
	for _, test := range []struct{ name, query, want string }{
		{"alias naming another field", `{ ` + spec + ` { ref { path: kind kind: path } } }`,
			`{"node":{"ref":{"path":"NOTE","kind":"notes/specs/spec.md"}}}`},
		{"one field under two names", `{ ` + spec + ` { ref { path p: path } } }`,
			`{"node":{"ref":{"path":"notes/specs/spec.md","p":"notes/specs/spec.md"}}}`},
		{"typename", `{ ` + spec + ` { ref { __typename } locator { t: __typename linkTarget { __typename } } } }`,
			`{"node":{"ref":{"__typename":"NodeRef"},"locator":{"t":"NodeLocator","linkTarget":{"__typename":"NodeLinkTarget"}}}}`},
		{"interface and concrete fragments share a field", `{ ` + spec + ` { ... on Node { ref { path } } ...S } } fragment S on Spec { ref { kind } }`,
			`{"node":{"ref":{"path":"notes/specs/spec.md","kind":"NOTE"}}}`},
		{"only the matching type's fields apply", `{ ` + durable + ` { ... on Spec { x: ref { v: path } } ... on UserStory { x: ref { v: typeName } } } }`,
			`{"node":{"x":{"v":"UserStory"}}}`},
		{"authored interface fragments", `{ spec(path: "notes/specs/spec.md") { plans { ... on Memo { ref { path } } ... on Spec { ref { kind } } } } }`,
			`{"spec":[{"plans":[{"ref":{"path":"notes/memos/memo.md"}},{"ref":{"kind":"NOTE"}}]}]}`},
		{"reordered equal arguments", `{ spec(first: 1, filters: [{ field: "stage", op: eq, value: "shaping" }]) { path } spec(filters: [{ value: "shaping", op: eq, field: "stage" }], first: 1) { nodeKind } }`,
			`{"spec":[{"path":"notes/specs/spec.md","nodeKind":"NOTE"}]}`},
		{"repeated root", `{ ` + spec + ` { path } ` + spec + ` { nodeKind } }`,
			`{"node":{"path":"notes/specs/spec.md","nodeKind":"NOTE"}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			data, ordered := executeResponseObjects(t, env, test.query)
			require.Equal(t, test.want, ordered)
			require.JSONEq(t, test.want, data)
		})
	}
}

func TestExecuteIntrospection_CombinesRepeatedFields(t *testing.T) {
	env := newResponseObjectsEnv(t)
	for _, text := range []string{
		`{ __schema { queryType { name } queryType { kind } } }`,
		`{ __schema { ...A ...B } } fragment A on __Schema { queryType { name } } fragment B on __Schema { queryType { kind } }`,
	} {
		prepared, errs := Prepare(env.execSchema, text)
		require.Empty(t, errs, text)
		result := ExecuteIntrospection(env.execSchema, prepared)
		require.Empty(t, result.Errors, text)
		encoded, err := json.Marshal(result)
		require.NoError(t, err)
		require.JSONEq(t, `{"data":{"__schema":{"queryType":{"name":"Query","kind":"OBJECT"}}}}`, string(encoded), text)
	}
}

// Each fragment spreads the next one twice, so collecting every spread again
// doubles the work per level and takes minutes at this depth.
func TestExecute_RepeatedFragmentSpreadsExpandOnce(t *testing.T) {
	env := newResponseObjectsEnv(t)
	for _, test := range []struct{ parent, query, leaf, want string }{
		{"NodeWorkspaceProjection", `{ node(ref: "notes/specs/spec.md") { workspace { ...F0 } } }`, "parentRef { path }", `{"node":{"workspace":{"parentRef":null}}}`},
		{"Node", `{ node(ref: "notes/specs/spec.md") { ...F0 } }`, "ref { path }", `{"node":{"ref":{"path":"notes/specs/spec.md"}}}`},
	} {
		t.Run(test.parent, func(t *testing.T) {
			const depth = 18
			var text strings.Builder
			text.WriteString(test.query)
			for i := range depth {
				fmt.Fprintf(&text, " fragment F%d on %s { ...F%d ...F%d }", i, test.parent, i+1, i+1)
			}
			fmt.Fprintf(&text, " fragment F%d on %s { %s }", depth, test.parent, test.leaf)
			_, ordered := executeResponseObjects(t, env, text.String())
			require.Equal(t, test.want, ordered)
		})
	}
}
