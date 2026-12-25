package query

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// A typed field must show, sort, filter and group by one value.
func TestExecute_DeclaredFieldsAnswerWithOneValue(t *testing.T) {
	t.Parallel()
	env := newCustomQueryTestEnv(t, `
interface Rated { score: Float }
type Project @node(paths: ["projects/*.md"]) { title: String! }
type Report @node(paths: ["reports/*.md"]) { title: String headline: String @display(role: TITLE) }
type Person implements Rated @node(paths: ["people/*.md"]) { score: Float boss: Person @link friends: [Person!] @link }
type Level @node(paths: ["levels/*.md"]) { score: Int! }
type Todo implements Section @node(locator: EMBEDDED) @source(shape: CHECKBOX_ITEM, marker: "#todo", paths: ["people/*.md"]) { who: Person @link }
`, map[string]string{
		"projects/x.md": "# Bo\n",
		"projects/y.md": "---\ntitle: Al\n---\n# Heading\n",
		"projects/z.md": "No heading.\n",
		"reports/r.md":  "---\ntitle: Written\nheadline: Shown\n---\n# Heading\n",
		"levels/one.md": "---\nscore: 3\n---\n# One\n",
		"people/ada.md": "---\nscore: 7.5\n---\n# Ada\n",
		"people/bea.md": `---
boss: "[Ada](ada.md)"
friends: ["[Ada](../people/ada.md)", "[Cy](<cy d.md>)", "[Gone](gone.md)", "[Web](https://example.com/ada.md)"]
---
# Bea

- [ ] beside #todo who:: [Ada](ada.md)
- [ ] titled #todo who:: [Ada](ada.md "Ada")
- [ ] from the root #todo who:: [Ada](/people/ada.md)
- [ ] missing #todo who:: [Ada](other/ada.md)
`,
		"people/cy d.md": "# Cy\n",
	})
	for _, test := range []struct{ name, query, want string }{
		{"title filter finds the heading", `{ project(filters: [{field: "title", value: "Bo"}]) { title } }`, `{"project":[{"title":"Bo"}]}`},
		{"title filter finds the file name", `{ project(filters: [{field: "title", value: "z"}]) { path } }`, `{"project":[{"path":"projects/z.md"}]}`},
		{"title sort", `{ project(sort: [{field: "title", direction: desc}]) { title } }`, `{"project":[{"title":"z"},{"title":"Bo"},{"title":"Al"}]}`},
		{"title groups", `{ groupCounts(type: "Project", by: [{field: "title"}]) { groups { values } } }`, `{"groupCounts":{"groups":[{"values":[["Al"]]},{"values":[["Bo"]]},{"values":[["z"]]}]}}`},
		{"title from the display role", `{ report(filters: [{field: "title", value: "Shown"}]) { title } }`, `{"report":[{"title":"Shown"}]}`},
		{"score", `{ person(filters: [{field: "score", op: gt, value: "7"}]) { score } }`, `{"person":[{"score":7.5}]}`},
		{"whole score", `{ level { score } }`, `{"level":[{"score":3}]}`},
		{"score through an interface", `{ note(path: "people/ada.md") { ... on Rated { score } } }`, `{"note":{"score":7.5}}`},
		{"score on any note is relevance", `{ note(path: "people/ada.md") { ... on NoteNode { score } } }`, `{"note":{"score":null}}`},
		{"Markdown links", `{ person(filters: [{field: "boss", value: "people/ada.md"}]) { boss { path } friends { path } } }`, `{"person":[{"boss":{"path":"people/ada.md"},"friends":[{"path":"people/ada.md"},{"path":"people/cy d.md"}]}]}`},
		{"Markdown links in list items", `{ todo { title who { path } } }`, `{"todo":[{"title":"beside","who":{"path":"people/ada.md"}},{"title":"titled","who":{"path":"people/ada.md"}},{"title":"from the root","who":{"path":"people/ada.md"}},{"title":"missing","who":null}]}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			prepared, errs := Prepare(env.execSchema, test.query)
			require.Empty(t, errs)
			got, err := json.Marshal(Execute(context.Background(), env.deps(nil), env.schema, prepared).Data)
			require.NoError(t, err)
			require.JSONEq(t, test.want, string(got))
		})
	}
}
