package query

import (
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit/structuralfixture"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestRecordAuthoredTextAcrossSelections(t *testing.T) {
	const schema = `type Host @node(default:true) { status:String }
type Service @node(locator:EMBEDDED) @source(shape:RECORD, paths:["*.yaml"], select:"services", key:{field:"id"}, title:["id"], space:"test", logicalKind:"service") {
  id: ID @field(path:"id")
  name: String @field(path:"name")
  status: String @field(path:"status")
  labels: [String!] @field(path:"labels")
  rank: Int @field(path:"rank")
  calls: [Service!] @field(path:"calls") @references(to:["Service"], mode:STRICT, values:ELEMENTS, matchName:"name", edge:{name:"calls"})
}`
	env := newConfiguredQueryTestEnv(t, schema, map[string]string{
		"a.yaml":  `services: [{id: a, status: "  Zulu  ", labels: [" b ", "", "  ", "a", " b "], rank: bad, calls: ["  Billing  "]}]`,
		"b.yaml":  `services: [{id: b, status: alpha, name: Billing}]`,
		"note.md": "# Unrelated\n",
	}, []string{"*.md", "*.yaml"})
	reader := &structuralfixture.Reader{Note: &obsidian.Note{}, Paths: []string{"a.yaml", "b.yaml", "note.md"}}
	deps := env.deps(nil)
	deps.NoteReader = reader
	stage := &ReadOverlay{SourceFormat: "markdown", UpdatedContentByPath: map[string]string{"note.md": "# Staged\n"}, Status: "dirty"}
	for _, tc := range []struct {
		name    string
		extra   string
		overlay *ReadOverlay
	}{
		{"indexed", "", nil},
		{"rich", "content", nil},
		{"unrelated stage", "", stage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := deps
			d.ReadOverlay = tc.overlay
			reader.Reads.Store(0)
			q, errs := Prepare(env.execSchema, `query {
  service(filters:[{field:"status", op:eq, value:"zulu"}]) { ...Details `+tc.extra+` }
}
fragment Details on Service { state:status labels rank calls { id } }`)
			require.Empty(t, errs)
			result := Execute(t.Context(), d, env.schema, q)
			require.Empty(t, result.Errors)
			rows := result.Data["service"].([]any)
			require.Len(t, rows, 1)
			row := rows[0].(map[string]any)
			require.Equal(t, "  Zulu  ", row["state"])
			require.Equal(t, []any{" b ", "", "  ", "a", " b "}, row["labels"])
			require.Contains(t, row, "rank")
			require.Nil(t, row["rank"])
			require.Equal(t, []any{map[string]any{"id": "b"}}, row["calls"])
			if tc.extra != "" {
				require.NotEmpty(t, row["content"])
				require.EqualValues(t, 1, reader.Reads.Load())
			} else if tc.overlay == nil {
				require.Zero(t, reader.Reads.Load())
			}
		})
	}

	q, errs := Prepare(env.execSchema, `{ service(sort:[{field:"status", direction:asc}]) { status } }`)
	require.Empty(t, errs)
	for _, overlay := range []*ReadOverlay{nil, stage} {
		deps.ReadOverlay = overlay
		result := Execute(t.Context(), deps, env.schema, q)
		require.Empty(t, result.Errors)
		require.Equal(t, []any{map[string]any{"status": "alpha"}, map[string]any{"status": "  Zulu  "}}, result.Data["service"])
	}

	requireGroupCounts(t, env, `{ groupCounts(type:"Service", by:[{field:"status"}], filters:[{field:"status", op:eq, value:"zulu"}]) { groups { values count } } }`,
		`{"data":{"groupCounts":{"groups":[{"values":[["Zulu"]],"count":1}]}}}`)
}
