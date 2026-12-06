package ontology

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestRecordBindingPlanRebindsTheWholeHostSourceSetOnly(t *testing.T) {
	// Evidence has no path restriction, so every note is a potential target.
	records := newRecordBinding(recordFixtureSchema(t, recordRowsSDL+`
type Evidence @node(matches: ["evidence"]) { aoId: String @field(source: "id") }
extend type Row { evidence: [Evidence!] @field(path: "evidence") @references(to: ["Evidence"], targetKey: ["$fileStem", "aoId"], mode: STRICT, values: ELEMENTS) }`))
	require.Equal(t, []string{"Evidence"}, records.targetTypes)
	require.Equal(t, []string{"aoId"}, records.keyFields)
	current := []string{"a.native", "b.native", "evidence/one.md", "unrelated.md"}

	plan := &syncPlan{LoadPaths: []string{"unrelated.md"}}
	require.False(t, expandRecordBindingPlan(plan, records, current, false), "a non-host plan leaves hosts alone")
	require.Equal(t, []string{"unrelated.md"}, plan.LoadPaths)
	require.Empty(t, plan.ForcePaths)

	plan = &syncPlan{LoadPaths: []string{"evidence/one.md"}}
	require.True(t, expandRecordBindingPlan(plan, records, current, true), "a binding-key change rebinds hosts")
	require.Equal(t, []string{"a.native", "b.native", "evidence/one.md"}, plan.LoadPaths)
	require.Equal(t, map[string]struct{}{"a.native": {}, "b.native": {}}, plan.ForcePaths, "targets bind from published roots, not reprojection")

	plan = &syncPlan{LoadPaths: []string{"a.native"}}
	require.True(t, expandRecordBindingPlan(plan, records, current, false), "a planned host pulls in its source set")
	require.Equal(t, []string{"a.native", "b.native"}, plan.LoadPaths)

	plan = &syncPlan{DeletePaths: []string{"a.native"}}
	require.True(t, expandRecordBindingPlan(plan, records, current[1:], false), "a deleted host renumbers the rest")
	require.Equal(t, []string{"b.native"}, plan.LoadPaths)
}

func TestRecordSelectorWrongShapeIsInspectableWithoutParsingFailure(t *testing.T) {
	schema := recordFixtureSchema(t, `type Row @node(locator:EMBEDDED) @source(shape:RECORD,paths:["*.native"],select:"rows[].items",key:{field:"id"},title:["$key"],space:"test",logicalKind:"row") { name:String @field(path:"name") }`)
	p, err := PrepareDocument(recordFixtureRoot(t, "model.native", map[string]any{"rows": "wrong shape"}), schema)
	require.NoError(t, err)
	require.Empty(t, p.records)
	require.Len(t, p.Diagnostics(), 1)
	require.Equal(t, "record_selector_shape", p.Diagnostics()[0].Code)
	require.Equal(t, "/rows", p.Diagnostics()[0].Address)
}
