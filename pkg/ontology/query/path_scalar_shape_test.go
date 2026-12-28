package query

import (
	"context"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/stretchr/testify/require"
)

func TestPathScalarListRejectsStructuredMembers(t *testing.T) {
	const content = "---\nconnections:\n  supports: [plain, {target: claim}]\n---\n# Claim\n"
	env := newCustomQueryTestEnv(t, `type Assertion @node(paths: ["notes/*.md"]) { targets: [String!] @field(path: "connections.supports") }`, map[string]string{"notes/claim.md": content})
	prepared, errs := Prepare(env.execSchema, `{ assertion(first: 1) { targets } }`)
	require.Empty(t, errs)
	assessment, ok, err := ontology.NewService(env.store, env.schema).Assessment(context.Background(), "notes/claim.md")
	require.NoError(t, err)
	require.True(t, ok)
	field, ok := assessment.Field("targets")
	require.True(t, ok)
	require.Equal(t, "field_shape_mismatch", field.Issues[0].Code)
	for _, staged := range []bool{false, true} {
		deps := env.deps(nil)
		if staged {
			deps.ReadOverlay = &ReadOverlay{SourceFormat: "markdown", UpdatedContentByPath: map[string]string{"notes/claim.md": content}, Status: "dirty"}
		}
		result := Execute(context.Background(), deps, env.schema, prepared)
		require.Empty(t, result.Errors)
		row := result.Data["assertion"].([]any)[0].(map[string]any)
		require.Nil(t, row["targets"], "structured list members must not become Go map text or a partial list")

	}
}

func TestPathScalarInvalidMappingExcludedFromRangeFilter(t *testing.T) {
	env := newCustomQueryTestEnv(t, `type Project @node(paths: ["projects/*.md"]) { deep: String @field(path: "meta.deep") }`, map[string]string{
		"projects/Alpha.md": "---\nmeta: {deep: {er: 1}}\n---\n",
	})
	prepared, errs := Prepare(env.execSchema, `{ project(filters:[{field:"deep",op:lt,value:"[[Q1 Plan#Nope]]"}]) { path } }`)
	require.Empty(t, errs)
	for _, staged := range []bool{false, true} {
		deps := env.deps(nil)
		if staged {
			deps.ReadOverlay = &ReadOverlay{
				SourceFormat:         "markdown",
				UpdatedContentByPath: map[string]string{"projects/Alpha.md": "---\nmeta: {deep: {er: 1}}\n---\n"},
				Status:               "dirty",
			}
		}
		result := Execute(context.Background(), deps, env.schema, prepared)
		require.Empty(t, result.Errors)
		require.Empty(t, result.Data["project"], "staged=%t", staged)
	}
	assessment, ok, err := ontology.NewService(env.store, env.schema).Assessment(context.Background(), "projects/Alpha.md")
	require.NoError(t, err)
	require.True(t, ok)
	field, ok := assessment.Field("deep")
	require.True(t, ok)
	require.NotEmpty(t, field.Issues)
	require.Equal(t, "field_shape_mismatch", field.Issues[0].Code)
}

func TestPathScalarFilterParity(t *testing.T) {
	env := newCustomQueryTestEnv(t, `type Project @node(paths: ["projects/*.md"]) {
  key: String @field
  deep: String @field(path: "meta.deep")
}`, map[string]string{
		"projects/Alpha.md": "---\ntitle: Project\nkey: mapping\nmeta: {deep: {er: 1}}\n---\n",
		"projects/B.md":     "---\ntitle: Project\nkey: mixed\nmeta: {deep: ['123', {er: 1}]}\n---\n",
		"projects/C.md":     "---\ntitle: Project\nkey: emptyList\nmeta: {deep: []}\n---\n",
		"projects/D.md":     "---\ntitle: Project\nkey: blank\nmeta: {deep: ''}\n---\n",
		"projects/E.md":     "---\ntitle: Project\nkey: whitespace\nmeta: {deep: '   '}\n---\n",
		"projects/F.md":     "---\ntitle: Project\nkey: nullValue\nmeta: {deep: null}\n---\n",
		"projects/G.md":     "---\ntitle: Project\nkey: missing\nmeta: {}\n---\n",
		"projects/H.md":     "---\ntitle: Project\nkey: valid\nmeta: {deep: '123'}\n---\n",
	})

	svc := ontology.NewService(env.store, env.schema)
	for _, note := range []struct {
		path      string
		issueCode string
	}{
		{"projects/Alpha.md", "field_shape_mismatch"},
		{"projects/B.md", "field_shape_mismatch"},
		{"projects/C.md", ""},
		{"projects/D.md", ""},
		{"projects/E.md", ""},
		{"projects/F.md", ""},
		{"projects/G.md", ""},
		{"projects/H.md", ""},
	} {
		assessment, ok, err := svc.Assessment(context.Background(), note.path)
		require.NoError(t, err)
		require.True(t, ok)
		field, ok := assessment.Field("deep")
		require.True(t, ok)
		if note.issueCode == "" {
			require.Empty(t, field.Issues, note.path)
		} else {
			require.NotEmpty(t, field.Issues, note.path)
			require.Equal(t, note.issueCode, field.Issues[0].Code, note.path)
		}
	}

	allExceptValid := []string{"mapping", "mixed", "emptyList", "blank", "whitespace", "nullValue", "missing"}
	for _, test := range []struct {
		args string
		keys []string
	}{
		{`filters: [{field: "deep", op: lt, value: "[[Q1 Plan#Nope]]"}]`, []string{"valid"}},
		{`filters: [{field: "deep", op: lte, value: "123"}]`, []string{"valid"}},
		{`filters: [{field: "deep", op: gt, value: ""}]`, []string{"valid"}},
		{`filters: [{field: "deep", op: gte, value: ""}]`, []string{"valid"}},
		{`filters: [{field: "deep", op: lt, value: ""}]`, []string{}},
		{`filters: [{field: "deep", op: eq, value: ""}]`, []string{}},
		{`filters: [{field: "deep", op: eq, value: "123"}]`, []string{"valid"}},
		{`filters: [{field: "deep", op: in, values: ["", " "]}]`, []string{}},
		{`filters: [{field: "deep", op: in, values: ["", "123"]}]`, []string{"valid"}},
		{`filters: [{field: "deep", op: contains, value: "12"}]`, []string{"valid"}},
		{`filters: [{field: "deep", op: contains, value: ""}]`, []string{"valid"}},
		{`filters: [{field: "deep", op: neq, value: "123"}], sort: [{field: "path"}]`, allExceptValid},
		{`filters: [{field: "deep", op: neq, value: ""}], sort: [{field: "path"}]`, []string{"mapping", "mixed", "emptyList", "blank", "whitespace", "nullValue", "missing", "valid"}},
		{`filters: [{field: "deep", op: exists}]`, []string{"valid"}},
		{`sort: [{field: "deep", direction: asc}]`, []string{"mapping", "mixed", "emptyList", "blank", "whitespace", "valid", "nullValue", "missing"}},
		{`sort: [{field: "deep", direction: desc}]`, []string{"valid", "mapping", "mixed", "emptyList", "blank", "whitespace", "nullValue", "missing"}},
	} {
		for _, prefix := range []string{"", `find: "Project", `, `property: {name: "title", value: "Project"}, `} {
			t.Run(prefix+test.args, func(t *testing.T) {
				rows := executeScalarParityRows(t, env, "project", prefix+test.args, "deep")
				require.Equal(t, test.keys, scalarParityKeys(rows))
				for _, row := range rows {
					m := row.(map[string]any)
					if m["key"] == "valid" {
						require.Equal(t, "123", m["deep"])
					} else {
						require.Nil(t, m["deep"], "key=%v", m["key"])
					}
				}
			})
		}
	}
}

func TestRecordEmptyStringFilterPreserved(t *testing.T) {
	const schema = `type Host @node(default:true) { status:String }
type Service @node(locator:EMBEDDED) @source(shape:RECORD, paths:["*.yaml"], select:"services", key:{field:"id"}, title:["id"], space:"test", logicalKind:"service") {
  id: ID @field(path:"id")
  note: String @field(path:"note")
}`
	env := newConfiguredQueryTestEnv(t, schema, map[string]string{
		"a.yaml": `services:
  - {id: empty, note: ""}
  - {id: valid, note: "123"}
  - {id: nullValue, note: null}
  - {id: mapping, note: {er: 1}}
  - {id: missing}
`,
	}, []string{"*.md", "*.yaml"})
	for _, tc := range []struct {
		args string
		ids  []string
	}{
		{`filters:[{field:"note", op:eq, value:""}]`, []string{"empty"}},
		{`filters:[{field:"note", op:lt, value:"[[Q1 Plan#Nope]]"}]`, []string{"empty", "valid"}},
		{`filters:[{field:"note", op:exists}]`, []string{"empty", "valid", "mapping"}},
	} {
		t.Run(tc.args, func(t *testing.T) {
			q, errs := Prepare(env.execSchema, `{ service(`+tc.args+`, sort:[{field:"id"}]) { id } }`)
			require.Empty(t, errs)
			result := Execute(context.Background(), env.deps(nil), env.schema, q)
			require.Empty(t, result.Errors)
			rows := result.Data["service"].([]any)
			got := make([]string, 0, len(rows))
			for _, row := range rows {
				got = append(got, row.(map[string]any)["id"].(string))
			}
			require.ElementsMatch(t, tc.ids, got)
		})
	}
}
