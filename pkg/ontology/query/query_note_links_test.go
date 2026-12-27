package query

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExecuteNoteLinksIncludeDeclaredTargets(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type Person @node(paths: ["people/*.md"]) { name: String }
type Doc @node(paths: ["n/*.md"]) { owner: Person @link }
`, map[string]string{
		"people/ann.md": "---\nname: Ann\n---\n",
		"n/front.md":    "---\nowner: \"[[ann]]\"\n---\n",
		"n/body.md":     "See [[ann]].\n",
	})
	prepared, errs := Prepare(env.execSchema, `{
		doc(path: "n/front.md") {
			owner { path }
			linked(type: "Person") { path }
			connected(type: "Person") { path }
		}
		person(path: "people/ann.md") { backlinked(type: "Doc") { path } }
	}`)
	require.Empty(t, errs)
	result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
	require.Empty(t, result.Errors)
	doc := result.Data["doc"].([]any)[0].(map[string]any)
	person := result.Data["person"].([]any)[0].(map[string]any)
	ann := map[string]any{"path": "people/ann.md"}
	require.Equal(t, ann, doc["owner"])
	require.ElementsMatch(t, []any{map[string]any{"path": "n/body.md"}, map[string]any{"path": "n/front.md"}}, person["backlinked"])
	require.Equal(t, []any{ann}, doc["linked"])
	require.Equal(t, []any{ann}, doc["connected"])
}
