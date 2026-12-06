package ontology

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestRecordBindingRebindReprojectsHostsAndInboundTargetsOnly(t *testing.T) {
	// Evidence has no path restriction, so every note is a potential target.
	records := newRecordBinding(recordFixtureSchema(t, recordRowsSDL+`
type Evidence @node(matches: ["evidence"]) { aoId: String @field(source: "id") }
type Claim @node(matches: ["claims"]) { aoId: String @field(source: "id") }
extend type Row {
  evidence: [Evidence!] @field(path: "evidence") @references(to: ["Evidence"], targetKey: ["$fileStem", "aoId"], mode: STRICT, values: ELEMENTS)
  claims: [Claim!] @field(path: "claims") @references(to: ["Claim"], mode: STRICT, values: ELEMENTS, edge: {name: "cites", direction: INBOUND})
}`))
	require.Equal(t, []string{"Claim", "Evidence"}, records.targetTypes)
	require.Equal(t, []string{"aoId"}, records.keyFields)
	require.Equal(t, map[string]bool{"Claim": true}, records.inboundTypes)
	current := []string{"a.native", "b.native", "claims/c.md", "evidence/one.md", "unrelated.md"}
	targets := []publishedRecordTarget{
		{ref: NodeRef{NotePath: "claims/c.md"}, typ: records.schema.Types["Claim"]},
		{ref: NodeRef{NotePath: "evidence/one.md"}, typ: records.schema.Types["Evidence"]},
	}

	plan := &syncPlan{LoadPaths: []string{"evidence/one.md"}}
	records.expand(plan, current, targets, nil)
	require.Equal(t, []string{"a.native", "b.native", "claims/c.md", "evidence/one.md"}, plan.LoadPaths)
	require.Equal(t, map[string]struct{}{"a.native": {}, "b.native": {}, "claims/c.md": {}}, plan.ForcePaths,
		"Evidence binds from published roots; INBOUND edges are stored under the claims")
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
