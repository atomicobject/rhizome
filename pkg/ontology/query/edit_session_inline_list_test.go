package query

import (
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEditSessionInlineListUsesNotePropertyNames(t *testing.T) {
	const path = "notes/tasks.md"
	const schema = `type Report @node(paths: ["notes/*.md"]) {
  waiting: [String!] @field(sourceKind: INLINE, sources: ["pending", "legacy"])
 }`
	for _, tc := range []struct {
		name, source, expected string
		values                 []string
		want                   []any
	}{
		{
			name:     "grow existing alias",
			source:   "  legacy::  old  \n",
			expected: "  legacy::  new  \nlegacy:: more\n",
			values:   []string{"new", "more"},
			want:     []any{"new", "more"},
		},
		{
			name:     "reuse mixed keys",
			source:   "legacy:: old\nowner:: Sam\npending::\tlater\n",
			expected: "legacy:: new\nowner:: Sam\nlegacy::\tmore\n",
			values:   []string{"new", "more"},
			want:     []any{"new", "more"},
		},
		{
			name:     "shrink mixed keys",
			source:   "legacy:: old\nowner:: Sam\npending::\tlater\n",
			expected: "legacy:: only\nowner:: Sam\n",
			values:   []string{"only"},
			want:     []any{"only"},
		},
		{
			name:     "add primary key",
			source:   "# Report\n",
			expected: "# Report\npending:: new\npending:: more\n",
			values:   []string{"new", "more"},
			want:     []any{"new", "more"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newCustomQueryTestEnv(t, schema, map[string]string{path: tc.source})
			session := ontology.NewEditSession(env.deps(nil).VaultDef, &obsidian.Note{}, env.schema)
			ref := ontology.NodeRef{NotePath: path, Kind: ontology.NodeKindNote}
			require.NoError(t, session.SetScalarListField(ref, "waiting", tc.values))
			plan, err := session.Preview(t.Context())
			require.NoError(t, err)
			require.Len(t, plan.Files, 1)
			assert.Equal(t, tc.expected, plan.Files[0].UpdatedContentPreview)
			result, err := session.Commit(t.Context())
			require.NoError(t, err)
			require.True(t, result.Applied)
			env.reindex(t)
			prepared, errs := Prepare(env.execSchema, `{ report { waiting } }`)
			require.Empty(t, errs)
			data := Execute(t.Context(), env.deps(nil), env.schema, prepared)
			require.Empty(t, data.Errors)
			require.Equal(t, []any{map[string]any{"waiting": tc.want}}, data.Data["report"])
		})
	}
}
