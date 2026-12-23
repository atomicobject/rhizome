package query

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDeclaredTypeAliasNeverBecomesAGraphQLType(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type RawTranscript @node(paths: ["raw/*.md"], declaredTypes: ["raw-transcript", "raw-file"]) { summary: String }
type RawAudio @node(paths: ["raw/*.md"], declaredTypes: ["raw-file"]) { summary: String }
`, map[string]string{
		"raw/a.md":   "---\ntype: raw-transcript\nsummary: resolved\n---\n",
		"raw/b.md":   "---\ntype: raw-file\nsummary: ambiguous\n---\n",
		"other/c.md": "---\ntype: raw-transcript\nsummary: no selector\n---\n",
	})
	for path, want := range map[string]string{"raw/a.md": "RawTranscript", "raw/b.md": "UntypedNote", "other/c.md": "UntypedNote"} {
		prepared, errs := Prepare(env.execSchema, `{ note(path: "`+path+`") { __typename } }`)
		require.Empty(t, errs)
		result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
		require.Empty(t, result.Errors)
		require.Equal(t, want, result.Data["note"].(map[string]any)["__typename"], path)
	}
}
