package query

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func queryRepeatedItems(t *testing.T, env *queryTestEnv, source string) map[string]any {
	t.Helper()
	prepared, errs := Prepare(env.execSchema, source)
	require.Empty(t, errs)
	result := Execute(t.Context(), env.deps(nil), env.schema, prepared)
	require.Empty(t, result.Errors)
	return result.Data
}

func TestItemsThatRepeatABlockIDAreAllListed(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type Todo implements Section @node(locator: EMBEDDED) @source(shape: CHECKBOX_ITEM, marker: "#todo") { title: String! @field(sourceKind: ITEM_SUMMARY) }
type Step implements Section @node(locator: EMBEDDED) { note: String @field(sourceKind: INLINE) }
type Page @node(paths: ["p/*.md"]) { steps: [Step!] @contains(level: H2) }`, map[string]string{
		"p/a.md": "# A\n\n- [ ] one #todo ^x1\n- [ ] two #todo ^x1\n\n## First ^s1\nnote:: a\n\n## Second ^s1\nnote:: b\n",
	})
	data := queryRepeatedItems(t, env, `{
		todo { title content }
		page(path: "p/a.md") { steps { title note } }
		node(ref: "p/a.md#^x1") { ... on Todo { title } }
	}`)
	var titles []any
	for _, raw := range data["todo"].([]any) {
		titles = append(titles, raw.(map[string]any)["title"])
	}
	require.ElementsMatch(t, []any{"one", "two"}, titles)
	require.Equal(t, map[string]any{"title": "one"}, data["node"], "a link to the block ID opens the first item")
	steps := data["page"].([]any)[0].(map[string]any)["steps"].([]any)
	require.Len(t, steps, 2)
	require.Equal(t, "a", steps[0].(map[string]any)["note"])
	require.Equal(t, "b", steps[1].(map[string]any)["note"])
}

func TestEqualAndEmptyItemsAreAllRead(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type Entry implements Section @node(locator: EMBEDDED) { note: String @field(sourceKind: INLINE) }
type Page @node(paths: ["p/*.md"]) { entries: [Entry!] @contains(shape: LIST_ITEM, marker: "#e") }`, map[string]string{
		"p/a.md": "# A\n\n- same #e\n- same #e\n- #e\n- #e\n- other #e\n",
	})
	data := queryRepeatedItems(t, env, `{ page(path: "p/a.md") { entries { title content note children { title } neighborhood(first: 5) { edges { relation } } } } }`)
	var contents []any
	for _, raw := range data["page"].([]any)[0].(map[string]any)["entries"].([]any) {
		contents = append(contents, raw.(map[string]any)["content"])
	}
	require.Len(t, contents, 5)
	require.Equal(t, contents[0], contents[1])
	require.Contains(t, contents[0], "same")
	require.Contains(t, contents[4], "other")
}

func TestImpossibleYAMLDateKeepsEveryRow(t *testing.T) {
	env := newConfiguredQueryTestEnv(t, `type Service @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["data/*.yaml"], select: "services", key: {field: "id"}, title: ["id"], space: "svc", logicalKind: "service") {
  id: String! @field(path: "id")
  since: Date @field(path: "since")
}`, map[string]string{
		"data/services.yaml": "services:\n  - id: a\n    since: 2026-02-30\n  - id: b\n    since: 2026-02-03\n",
	}, []string{"data/*.yaml"})
	data := queryRepeatedItems(t, env, `{ service { id since } }`)
	require.Equal(t, []any{
		map[string]any{"id": "a", "since": nil},
		map[string]any{"id": "b", "since": "2026-02-03"},
	}, data["service"])
}
