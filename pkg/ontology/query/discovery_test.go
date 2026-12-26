package query

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/stretchr/testify/require"
)

func TestDiscoverSchemaSelectedLiveContract(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
 enum ProjectStatus { active frozen }
 type Project @node(paths: ["projects/*.md"]) { status: ProjectStatus! owner: Person @link }
 type Person @node(paths: ["people/*.md"]) { name: String! }
 `, nil)
	full, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Type: ""})
	require.NoError(t, err)
	payload, err := json.Marshal(full)
	require.NoError(t, err)
	expected, _ := json.Marshal(map[string]string{"schema": env.execSchema.SDL})
	require.JSONEq(t, string(expected), string(payload))
	selected, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Type: "Project"})
	require.NoError(t, err)
	require.Equal(t, "type-fragment", selected.Scope)
	require.Equal(t, env.schema.Hash, selected.SchemaHash)
	for _, fragment := range []string{"type Project", "status: ProjectStatus!", "owner: Person", "enum ProjectStatus", "active", "frozen", "input FieldFilterInput", "first: Int = 20", "project(path: String"} {
		require.Contains(t, selected.Schema, fragment)
	}
	require.NotContains(t, selected.Schema, "type Person")
	require.Contains(t, selected.ReferencedTypes, "Person")
	require.Len(t, selected.Roots, 1)
	require.Equal(t, "project", selected.Roots[0].Name)
	require.Equal(t, publicRootFirstMax, selected.Roots[0].MaxFirst)
	require.Equal(t, []string{"path", "find", "property", "semantic", "text"}, selected.Roots[0].ExclusiveSelectors)
	require.Less(t, len(selected.Schema), len(full.Schema))
	again, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Type: "Project"})
	require.NoError(t, err)
	require.Equal(t, selected, again)
	person, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Type: "Person"})
	require.NoError(t, err)
	require.Contains(t, person.Schema, "name: String!")
	require.False(t, strings.Contains(person.Schema, "type Project"))
	for _, name := range []string{"Missing", "__Schema", "_FallbackNote", "_FallbackSection"} {
		_, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Type: name})
		require.Error(t, err, name)
	}
}

func TestDiscoverSchemaRelatedTypesAreBoundedAndDeduplicated(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
 enum State { active frozen }
 type Project @node(paths: ["projects/*.md"]) { status: State! owner: Person @link }
 type Person @node(paths: ["people/*.md"]) { name: String! project: Project @link organization: Organization @link }
 type Organization @node(paths: ["organizations/*.md"]) { name: String! }
 `, nil)
	selected, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Type: "Project", Depth: 1})
	require.NoError(t, err)
	require.Contains(t, selected.IncludedTypes, "Person")
	require.Contains(t, selected.Schema, "type Person ")
	require.Contains(t, selected.ReferencedTypes, "Organization")
	require.NotContains(t, selected.Schema, "type Organization ")
	require.Equal(t, 1, strings.Count(selected.Schema, "type Project "))
	require.Equal(t, 1, strings.Count(selected.Schema, "enum State "))
	require.False(t, selected.Truncated)

	deeper, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Types: []string{"Person", "Project", "Person"}, Depth: 2})
	require.NoError(t, err)
	require.Contains(t, deeper.Schema, "type Organization ")
	require.Equal(t, 1, strings.Count(deeper.Schema, "type Person "))
	require.Equal(t, []string{"Person", "Project"}, deeper.Types)
	again, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Types: []string{"Project", "Person"}, Depth: 2})
	require.NoError(t, err)
	require.Equal(t, deeper, again)
}

func TestDiscoverSchemaBudgetPreservesWholeDefinitions(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
 type Project @node(paths: ["projects/*.md"]) { owner: Person @link }
 type Person @node(paths: ["people/*.md"]) { name: String! }
 `, nil)
	base, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Type: "Project"})
	require.NoError(t, err)
	limited, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Type: "Project", Depth: 1, MaxBytes: len(base.Schema)})
	require.NoError(t, err)
	require.True(t, limited.Truncated)
	require.Contains(t, limited.LimitReasons, "maxBytes")
	require.Contains(t, limited.ReferencedTypes, "Person")
	require.Equal(t, base.Schema, limited.Schema)
	require.LessOrEqual(t, len(limited.Schema), limited.Limits.MaxBytes)
	_, err = DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Type: "Project", MaxBytes: 1})
	require.ErrorContains(t, err, "selected types require")
}

func TestDiscoverSchemaRejectsInvalidExpansion(t *testing.T) {
	env := newCustomQueryTestEnv(t, `type Project @node(paths: ["projects/*.md"]) { name: String! }`, nil)
	for _, options := range []SchemaDiscoveryOptions{
		{Type: "Project", Types: []string{"Project"}},
		{Type: "Project", Depth: -1}, {Type: "Project", Depth: 3},
		{Type: "Project", MaxBytes: -1}, {Type: "Project", MaxBytes: SchemaDiscoveryMaxBytes + 1},
		{Depth: 1}, {MaxBytes: 1}, {Types: []string{""}},
	} {
		_, err := DiscoverSchema(env.schema, env.execSchema, options)
		require.Error(t, err, "%+v", options)
	}
}

func TestDiscoverSchemaTypeLimitAndAbstractMembers(t *testing.T) {
	var sdl strings.Builder
	sdl.WriteString("interface Item { name: String! }\n")
	sdl.WriteString("type Root @node(paths: [\"roots/*.md\"]) { item: Item @link ")
	for i := 0; i < 35; i++ {
		fmt.Fprintf(&sdl, "child%d: Child%d @link ", i, i)
	}
	sdl.WriteString("}\n")
	for i := 0; i < 35; i++ {
		fmt.Fprintf(&sdl, "type Child%d implements Item @node(paths: [\"child%d/*.md\"]) { name: String! }\n", i, i)
	}
	env := newCustomQueryTestEnv(t, sdl.String(), nil)
	limited, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Type: "Root", Depth: 1, MaxBytes: SchemaDiscoveryMaxBytes})
	require.NoError(t, err)
	require.True(t, limited.Truncated)
	require.Contains(t, limited.LimitReasons, "maxTypes")
	require.Len(t, limited.IncludedTypes, SchemaDiscoveryMaxTypes)
	require.NotEmpty(t, limited.ReferencedTypes)
	for _, name := range limited.IncludedTypes {
		require.NotContains(t, limited.ReferencedTypes, name)
	}
	abstract, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Type: "Item"})
	require.NoError(t, err)
	require.Contains(t, abstract.ReferencedTypes, "Child0")
	require.Contains(t, abstract.ReferencedTypes, "Child34")
}

func TestDecodeSchemaDiscoveryOptionsRejectsWrongShapes(t *testing.T) {
	for _, input := range []map[string]any{
		{"type": 3}, {"types": "Project"}, {"types": []any{3}},
		{"depth": 1.5}, {"depth": "1"}, {"maxBytes": true},
		{"map": "true"}, {"map": 1}, {"about": 42}, {"about": true},
	} {
		_, err := DecodeSchemaDiscoveryOptions(input)
		require.Error(t, err, "%v", input)
	}
	opts, err := DecodeSchemaDiscoveryOptions(map[string]any{"types": []any{"Project", "Person"}, "depth": float64(1), "maxBytes": float64(8000), "map": true, "about": "release", "sessionId": "session"})
	require.NoError(t, err)
	require.Equal(t, SchemaDiscoveryOptions{Types: []string{"Project", "Person"}, Depth: 1, MaxBytes: 8000, Map: true, About: "release"}, opts)
}

func TestDiscoverSchemaMapRootsCapabilitiesRelationsAndExecutableExamples(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
enum ReleaseState { draft ready shipped }

"""Tracks outbound shipments awaiting QA sign-off."""
type Dispatch @node(paths: ["dispatches/*.md"]) {
  code: String! @identifier
  weight: Int
  approval: [ShippingRelease!] @link
}

"""QA sign-off for outgoing shipments."""
type ShippingRelease @node(paths: ["releases/*.md"]) {
  state: ReleaseState!
  outgoing: [Dispatch!]! @reverse(field: "approval")
  reviewer: Person @link
}

type Person @node(paths: ["people/*.md"]) {
  name: String!
}
`, map[string]string{
		"people/qa.md": "---\ntype: Person\nname: QA Lead\n---\n# QA Lead\n",
		"releases/r1.md": `---
type: ShippingRelease
state: ready
reviewer: "[[people/qa]]"
---
# Release R1
`,
		"dispatches/d1.md": `---
type: Dispatch
code: DSP-1
weight: 12
approval:
  - "[[releases/r1]]"
---
# Dispatch One
`,
	})

	// Ordinary unselected and fragment modes stay unchanged.
	full, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{})
	require.NoError(t, err)
	rawFull, err := json.Marshal(full)
	require.NoError(t, err)
	expectedFull, _ := json.Marshal(map[string]string{"schema": env.execSchema.SDL})
	require.JSONEq(t, string(expectedFull), string(rawFull))

	mapped, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Types: []string{"Dispatch", "Person", "ShippingRelease"}})
	require.NoError(t, err)
	require.Equal(t, "map", mapped.Scope)
	require.Equal(t, env.schema.Hash, mapped.SchemaHash)
	require.Empty(t, mapped.Schema)
	require.NotNil(t, mapped.Map)
	require.Equal(t, 3, mapped.Map.TotalTypes)
	require.Equal(t, []string{"Dispatch", "Person", "ShippingRelease"}, mapped.IncludedTypes)
	require.False(t, mapped.Truncated)
	require.Empty(t, mapped.LimitReasons)

	// Deterministic across repeated invocations.
	again, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Types: []string{"Dispatch", "Person", "ShippingRelease"}})
	require.NoError(t, err)
	require.Equal(t, mapped, again)

	// No private/fallback types ever leak into the map.
	encoded, err := json.Marshal(mapped)
	require.NoError(t, err)
	require.LessOrEqual(t, len(encoded), SchemaDiscoveryDefaultMaxBytes)
	for _, hidden := range []string{"_FallbackNote", "_FallbackSection", "__Schema"} {
		require.NotContains(t, string(encoded), hidden)
	}

	byName := map[string]SchemaMapType{}
	for _, entry := range mapped.Map.Types {
		byName[entry.Name] = entry
	}

	dispatch := byName["Dispatch"]
	require.Equal(t, "type", dispatch.Kind)
	require.Equal(t, "NOTE", dispatch.Role)
	require.Equal(t, "code", dispatch.KeyField)
	require.NotNil(t, dispatch.Root)
	require.Equal(t, "dispatch", dispatch.Root.Name)
	require.Equal(t, publicRootFirstMax, dispatch.Root.MaxFirst)
	require.Equal(t, []string{"path", "find", "property", "semantic", "text"}, dispatch.Root.ExclusiveSelectors)
	require.True(t, dispatch.Root.SupportsFilters)
	require.True(t, dispatch.Root.SupportsSort)
	require.True(t, dispatch.Root.SupportsOffset)
	require.Len(t, dispatch.Fields, 2)
	require.Equal(t, "code", dispatch.Fields[0].Name)
	require.True(t, dispatch.Fields[0].Identifier)
	require.Equal(t, "weight", dispatch.Fields[1].Name)
	require.Contains(t, dispatch.Fields[1].IndexedFilterOps, "gte")
	require.Len(t, dispatch.Outbound, 1)
	require.Equal(t, "approval", dispatch.Outbound[0].Field)
	require.Equal(t, "ShippingRelease", dispatch.Outbound[0].Target)
	require.Equal(t, "link", dispatch.Outbound[0].Kind)
	require.True(t, dispatch.Outbound[0].List)
	require.True(t, dispatch.Outbound[0].HasFirstArg)
	require.Equal(t, []string{"eq", "in", "exists"}, dispatch.Outbound[0].IndexedFilterOps)

	release := byName["ShippingRelease"]
	require.NotNil(t, release.Root)
	require.Equal(t, "shippingRelease", release.Root.Name)
	require.Len(t, release.Fields, 1)
	require.Equal(t, "state", release.Fields[0].Name)
	require.Equal(t, []string{"draft", "ready", "shipped"}, release.Fields[0].EnumValues)
	require.Equal(t, []string{"eq", "in", "exists"}, release.Fields[0].IndexedFilterOps)
	// Declared @reverse field covers Dispatch.approval without duplicating an undeclared link entry.
	require.Len(t, release.Inbound, 1)
	require.Equal(t, SchemaMapRelation{
		Field:       "outgoing",
		ViaField:    "approval",
		Source:      "Dispatch",
		Kind:        "reverse",
		List:        true,
		Required:    true,
		HasFirstArg: true,
		CountField:  "outgoingCount",
	}, release.Inbound[0])

	// Person has no @reverse field, so inbound link from ShippingRelease.reviewer appears explicitly.
	person := byName["Person"]
	require.Len(t, person.Inbound, 1)
	require.Empty(t, person.Inbound[0].Field)
	require.Equal(t, "reviewer", person.Inbound[0].ViaField)
	require.Equal(t, "ShippingRelease", person.Inbound[0].Source)
	require.Equal(t, "link", person.Inbound[0].Kind)
	require.Equal(t, []string{"eq", "in", "exists"}, person.Inbound[0].IndexedFilterOps)

	// Every emitted example compiles with Prepare and executes cleanly against the live fixture.
	for _, entry := range mapped.Map.Types {
		require.NotEmpty(t, entry.Example, entry.Name)
		prepared, errs := Prepare(env.execSchema, entry.Example)
		require.Empty(t, errs, "%s example failed to prepare: %s", entry.Name, entry.Example)
		res := Execute(context.Background(), env.deps(nil), env.schema, prepared)
		require.Empty(t, res.Errors, "%s example failed to execute: %s", entry.Name, entry.Example)
		require.NotEmpty(t, res.Data, entry.Name)
	}
	require.Contains(t, release.Example, "shippingRelease(first: 5, filters: [{field: ")
	require.Contains(t, release.Example, "reviewer")
}

func TestDiscoverSchemaMapFocusAboutAndRecovery(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
"""Tracks outbound shipments awaiting QA sign-off."""
type Dispatch @node(paths: ["dispatches/*.md"]) {
  approval: [ShippingRelease!] @link
}
"""QA sign-off for outgoing shipments."""
type ShippingRelease @node(paths: ["releases/*.md"]) {
  outgoing: [Dispatch!]! @reverse(field: "approval")
}
type Organization @node(paths: ["orgs/*.md"]) {
  """Geographic billing jurisdiction for invoices."""
  region: String!
}
`, nil)

	// Exact type focus without depth leaves related type in referencedTypes.
	focused, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: "ShippingRelease"})
	require.NoError(t, err)
	require.Equal(t, "map", focused.Scope)
	require.Equal(t, "ShippingRelease", focused.Type)
	require.Equal(t, []string{"ShippingRelease"}, focused.IncludedTypes)
	require.Equal(t, []string{"Dispatch"}, focused.ReferencedTypes)
	require.Len(t, focused.Map.Types, 1)
	require.Contains(t, focused.Map.Types[0].Example, "outgoing(first: 5)")
	_, errs := Prepare(env.execSchema, focused.Map.Types[0].Example)
	require.Empty(t, errs)

	// Depth 1 expands the related reverse source.
	expanded, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: "ShippingRelease", Depth: 1})
	require.NoError(t, err)
	require.Equal(t, []string{"Dispatch", "ShippingRelease"}, expanded.IncludedTypes)
	require.Empty(t, expanded.ReferencedTypes)

	// Multiple exact types selector.
	multi, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Types: []string{"Organization", "Dispatch"}})
	require.NoError(t, err)
	require.Equal(t, []string{"Dispatch", "Organization"}, multi.Types)
	require.Equal(t, []string{"Dispatch", "Organization"}, multi.IncludedTypes)

	// About selector searches type/field names, descriptions, and inbound relation fields.
	aboutQA, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, About: "QA approval"})
	require.NoError(t, err)
	require.Equal(t, "map", aboutQA.Scope)
	require.Equal(t, "QA approval", aboutQA.About)
	require.Equal(t, 2, aboutQA.Map.MatchedCount)
	require.NotEmpty(t, aboutQA.Map.Types[0].Example)
	require.Empty(t, aboutQA.Map.Types[0].Fields)
	directory, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true})
	require.NoError(t, err)
	require.Len(t, directory.Map.Types, 3)
	for _, entry := range directory.Map.Types {
		require.Empty(t, entry.Example)
		require.Empty(t, entry.Fields)
		require.NotNil(t, entry.Root)
	}
	require.Equal(t, []string{"Dispatch", "ShippingRelease"}, aboutQA.IncludedTypes)
	require.NotContains(t, aboutQA.IncludedTypes, "Organization")

	aboutRelease, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, About: "shipping release"})
	require.NoError(t, err)
	require.NotEmpty(t, aboutRelease.Map.Types)
	require.Equal(t, "ShippingRelease", aboutRelease.Map.Types[0].Name)

	// About selector also matches authored field descriptions even when field prose is omitted from compact output.
	aboutFieldDesc, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, About: "billing jurisdiction"})
	require.NoError(t, err)
	require.Equal(t, []string{"Organization"}, aboutFieldDesc.IncludedTypes)

	for _, word := range []string{"interview", "refund", "print", "pathway"} {
		result, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, About: word})
		require.NoError(t, err)
		require.Empty(t, result.Map.Types, word)
	}
	// Zero-match about returns empty map cleanly with nearby public suggestions when mistyped.
	zeroMatch, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, About: "Disptch"})
	require.NoError(t, err)
	require.Equal(t, "map", zeroMatch.Scope)
	require.Empty(t, zeroMatch.Map.Types)
	require.Equal(t, 3, zeroMatch.Map.TotalTypes)
	require.Contains(t, zeroMatch.Map.Suggestions, "Dispatch")

	// Mistyped exact type errors include nearby public names (and never leak private types).
	for input, wantSuggestion := range map[string]string{
		"ShipingRelease":  "ShippingRelease",
		"shippingRelease": "ShippingRelease",
		"Disptach":        "Dispatch",
	} {
		_, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: input})
		require.Error(t, err)
		require.Contains(t, err.Error(), fmt.Sprintf("public query type %q not found", input))
		require.Contains(t, err.Error(), wantSuggestion)
		require.NotContains(t, err.Error(), "_FallbackNote")
	}

	// Private types fail explicitly without leaking internal names.
	for _, hidden := range []string{"_FallbackNote", "_FallbackSection", "__Schema"} {
		_, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: hidden})
		require.ErrorContains(t, err, fmt.Sprintf("public query type %q not found", hidden))
	}

	// Invalid option combinations fail explicitly.
	for _, opts := range []SchemaDiscoveryOptions{
		{About: "release"},
		{Map: true, Type: "Dispatch", About: "release"},
		{Map: true, Types: []string{"Dispatch"}, About: "release"},
		{Map: true, Depth: 1},
		{Map: true, Type: "Dispatch", Types: []string{"Organization"}},
		{Map: true, MaxBytes: -1},
		{Map: true, MaxBytes: SchemaDiscoveryMaxBytes + 1},
	} {
		_, err := DiscoverSchema(env.schema, env.execSchema, opts)
		require.Error(t, err, "%+v", opts)
	}
}

func TestDiscoverSchemaMapSchemaEvolutionAddChangeRemove(t *testing.T) {
	v1 := newCustomQueryTestEnv(t, `
type Project @node(paths: ["projects/*.md"]) {
  priority: String
  owner: Person @link
}
type Person @node(paths: ["people/*.md"]) {
  name: String!
}
`, nil)
	m1, err := DiscoverSchema(v1.schema, v1.execSchema, SchemaDiscoveryOptions{Map: true})
	require.NoError(t, err)
	require.Equal(t, []string{"Person", "Project"}, m1.IncludedTypes)

	// Add new types + reverse edge, change field type String -> Int (gains numeric indexed ops).
	v2 := newCustomQueryTestEnv(t, `
type Project @node(paths: ["projects/*.md"]) {
  priority: Int
  owner: Person @link
}
type Person @node(paths: ["people/*.md"]) {
  name: String!
}
type Dispatch @node(paths: ["dispatches/*.md"]) {
  approval: [ShippingRelease!] @link
}
type ShippingRelease @node(paths: ["releases/*.md"]) {
  outgoing: [Dispatch!]! @reverse(field: "approval")
}
`, nil)
	m2, err := DiscoverSchema(v2.schema, v2.execSchema, SchemaDiscoveryOptions{Map: true, Types: []string{"Dispatch", "Person", "Project", "ShippingRelease"}})
	require.NoError(t, err)
	require.NotEqual(t, m1.SchemaHash, m2.SchemaHash)
	require.Equal(t, []string{"Dispatch", "Person", "Project", "ShippingRelease"}, m2.IncludedTypes)

	byName2 := map[string]SchemaMapType{}
	for _, entry := range m2.Map.Types {
		byName2[entry.Name] = entry
		_, errs := Prepare(v2.execSchema, entry.Example)
		require.Empty(t, errs, entry.Name)
	}
	require.Contains(t, byName2["Project"].Fields[0].IndexedFilterOps, "gt")
	require.Equal(t, "reverse", byName2["ShippingRelease"].Inbound[0].Kind)
	require.Equal(t, "outgoing", byName2["ShippingRelease"].Inbound[0].Field)

	// Remove Person and remove ShippingRelease.outgoing @reverse field.
	v3 := newCustomQueryTestEnv(t, `
type Project @node(paths: ["projects/*.md"]) {
  priority: Int
}
type Dispatch @node(paths: ["dispatches/*.md"]) {
  approval: [ShippingRelease!] @link
}
type ShippingRelease @node(paths: ["releases/*.md"]) {
  notes: String
}
`, nil)
	m3, err := DiscoverSchema(v3.schema, v3.execSchema, SchemaDiscoveryOptions{Map: true, Types: []string{"Dispatch", "Project", "ShippingRelease"}})
	require.NoError(t, err)
	require.NotEqual(t, m2.SchemaHash, m3.SchemaHash)
	require.Equal(t, []string{"Dispatch", "Project", "ShippingRelease"}, m3.IncludedTypes)
	require.NotContains(t, m3.IncludedTypes, "Person")

	byName3 := map[string]SchemaMapType{}
	for _, entry := range m3.Map.Types {
		byName3[entry.Name] = entry
		_, errs := Prepare(v3.execSchema, entry.Example)
		require.Empty(t, errs, entry.Name)
	}
	// Reverse field disappeared, while the remaining Dispatch.approval inbound link stays visible.
	require.Len(t, byName3["ShippingRelease"].Inbound, 1)
	require.Equal(t, "link", byName3["ShippingRelease"].Inbound[0].Kind)
	require.Empty(t, byName3["ShippingRelease"].Inbound[0].Field)
	require.Equal(t, "approval", byName3["ShippingRelease"].Inbound[0].ViaField)
	require.NotContains(t, byName3["ShippingRelease"].Example, "outgoing")
}

func TestDiscoverSchemaMapEnforcesByteAndTypeBudgets(t *testing.T) {
	var sdl strings.Builder
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&sdl, "\"\"\"Domain record type number %02d with descriptive metadata.\"\"\"\ntype Item%02d @node(paths: [\"item%02d/*.md\"]) { label: String! rank: Int }\n", i, i, i)
	}
	env := newCustomQueryTestEnv(t, sdl.String(), nil)

	// Default map caps at SchemaDiscoveryMaxTypes (32) and marks omitted types explicitly.
	capped, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true})
	require.NoError(t, err)
	require.True(t, capped.Truncated)
	require.Contains(t, capped.LimitReasons, "maxTypes")
	require.Len(t, capped.IncludedTypes, SchemaDiscoveryMaxTypes)
	require.Equal(t, 40, capped.Map.TotalTypes)
	require.Equal(t, 8, capped.Map.OmittedCount)
	require.Len(t, capped.OmittedTypes, 8)
	rawCapped, err := json.Marshal(capped)
	require.NoError(t, err)
	require.LessOrEqual(t, len(rawCapped), SchemaDiscoveryDefaultMaxBytes)

	// Tight byte budget strictly bounds serialized JSON size even when many types are omitted.
	tight, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, MaxBytes: 1200})
	require.NoError(t, err)
	require.True(t, tight.Truncated)
	require.Contains(t, tight.LimitReasons, "maxBytes")
	require.NotEmpty(t, tight.IncludedTypes)
	require.Equal(t, 40-len(tight.IncludedTypes), tight.Map.OmittedCount)
	rawTight, err := json.Marshal(tight)
	require.NoError(t, err)
	require.LessOrEqual(t, len(rawTight), 1200)

	// Impossible byte budget fails explicitly.
	_, err = DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, MaxBytes: 1})
	require.ErrorContains(t, err, "maxBytes is 1")
	_, err = DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: "Item00", MaxBytes: 1})
	require.ErrorContains(t, err, "selected map types require")
}

func TestDiscoverSchemaMapSupportsRecordsSectionsAndInterfaces(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
interface WorkItem {
  status: String!
}
type Story implements WorkItem @node(paths: ["stories/*.md"]) {
  status: String!
  criteria: [Criterion!] @contains(level: H2, heading: "Criteria")
}
type Criterion implements Section @node(locator: EMBEDDED) {
  detail: String @field
}
type Finding @node(paths: ["findings/*.md"]) {
  code: String! @identifier
}
type Claim @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["claims/*.yaml"], select: "claims", key: {field: "id"}, title: ["title", "$key"], space: "test", logicalKind: "claim") {
  id: ID! @field(path: "id")
  subject: Finding @field(path: "subject") @references(to: ["Finding"], targetKey: "code", mode: STRICT)
}
`, nil)

	mapped, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Types: []string{"Story", "WorkItem", "Criterion", "Claim", "Finding"}})
	require.NoError(t, err)
	byName := map[string]SchemaMapType{}
	for _, entry := range mapped.Map.Types {
		byName[entry.Name] = entry
	}

	workItem := byName["WorkItem"]
	require.Equal(t, "interface", workItem.Kind)
	require.Equal(t, "INTERFACE", workItem.Role)
	require.NotNil(t, workItem.Root)
	require.Equal(t, "workItem", workItem.Root.Name)
	require.Equal(t, []string{"Story"}, workItem.Implementors)
	_, errs := Prepare(env.execSchema, workItem.Example)
	require.Empty(t, errs)

	claim := byName["Claim"]
	require.NotNil(t, claim.Root)
	require.Equal(t, "claim", claim.Root.Name)
	require.Equal(t, []string{"semantic", "text"}, claim.Root.ExclusiveSelectors)
	require.Equal(t, "id", claim.KeyField)
	require.Contains(t, claim.Lookup, "$key: String!")
	require.True(t, claim.Outbound[0].TypedOnly)

	require.Len(t, claim.Outbound, 1)
	require.Equal(t, []string{"code"}, claim.Outbound[0].TargetKeys)
	_, errs = Prepare(env.execSchema, claim.Example)
	require.Empty(t, errs)

	finding := byName["Finding"]
	require.Len(t, finding.Inbound, 1)
	require.True(t, finding.Inbound[0].TypedOnly)
	require.Equal(t, "Claim", finding.Inbound[0].Source)
	require.Equal(t, "subject", finding.Inbound[0].ViaField)
	require.Equal(t, []string{"code"}, finding.Inbound[0].TargetKeys)

	criterion := byName["Criterion"]
	require.Len(t, criterion.Inbound, 1)
	require.True(t, criterion.Inbound[0].TypedOnly)
	require.Equal(t, "contains", criterion.Inbound[0].Kind)
	require.Equal(t, "Story", criterion.Inbound[0].Source)
	require.Equal(t, "criteria", criterion.Inbound[0].ViaField)
	_, errs = Prepare(env.execSchema, criterion.Example)
	require.Empty(t, errs)
}

func TestMapSearchDistinguishesPluralsFromUnrelatedWords(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
 type Policy @node(paths:["policies/*.md"]) { status:String evidencePath:String }
 type Gap @node(paths:["gaps/*.md"]) { name:String }
 `, nil)
	for term, want := range map[string][]string{"retention policies": {"Policy"}, "gaps": {"Gap"}, "pathway": nil, "statusline": nil, "nameplate": nil} {
		result, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, About: term})
		require.NoError(t, err)
		require.Equal(t, want, result.IncludedTypes, term)
	}
}

func TestMapNamesTheStorageAndActualEdge(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
"""This summary intentionally covers many things before naming the final distinctive vocabulary inside this type's description. Merchandising."""
type Finding @node(paths: ["findings/*.md"]) {
  code: String! @identifier
  claims: [Claim!] @reverse(field:"subject")
}
type Claim @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["claims/*.yaml"], select: "claims[]", key: {field: "id"}, title: ["title", "$key"], space:"test", logicalKind:"claim") {
  recordId: ID! @field(path: "id")
  subject: Finding @field(path:"subject") @references(to:["Finding"], targetKey:"code", mode:STRICT)
  replaces: [Claim!] @field(path:"replaces") @references(to:["Claim"], values:ELEMENTS, mode:STRICT, edge:{name:"supersedes", direction:OUTBOUND})
}`, nil)
	about, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, About: "merchandising"})
	require.NoError(t, err)
	require.Equal(t, []string{"Finding"}, about.IncludedTypes)
	m, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Types: []string{"Claim", "Finding"}})
	require.NoError(t, err)
	claim, finding := m.Map.Types[0], m.Map.Types[1]
	require.Equal(t, "recordId", claim.KeyField)
	require.NotNil(t, claim.Source)
	require.Equal(t, "id", claim.Source.Key)
	require.Equal(t, "claims[]", claim.Source.Select)
	require.Equal(t, []string{"claims/*.yaml"}, claim.Source.Paths)
	require.Equal(t, "supersedes", claim.Inbound[0].Edge)
	require.Equal(t, "supersedes", claim.Outbound[0].Edge)
	require.True(t, finding.Inbound[0].TypedOnly)
}

func TestMapRecordEdgeDirectionsMatchIndexedNeighborhoods(t *testing.T) {
	env := newConfiguredQueryTestEnv(t, `
type Service @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["services.yaml"], select: "services", key: {field: "id"}, title: ["$key"], space: "test", logicalKind: "service") {
  jobs: [Job!] @contains(shape: RECORD, select: "jobs", edge: {name: "made-of"})
}
type Job @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["services.yaml"], select: "services[].jobs", key: null, title: ["$key"], container: "Service", scalarAs: "id", space: "test", logicalKind: "job") {
  id: String @field(path: "id")
}
type Collection @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["collections.yaml"], select: "collections", key: {field: "id"}, title: ["$key"], space: "test", logicalKind: "collection") {
  owner: String @field(path: "owner") @references(to: ["Service"], mode: STRICT, values: VALUE, edge: {name: "governs", direction: INBOUND})
}`, map[string]string{
		"services.yaml":    "services: [{id: S1, jobs: [first]}]\n",
		"collections.yaml": "collections: [{id: C1, owner: S1}]\n",
	}, []string{"*.yaml"})
	m, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Types: []string{"Service", "Collection", "Job"}})
	require.NoError(t, err)
	byName := map[string]SchemaMapType{}
	for _, entry := range m.Map.Types {
		byName[entry.Name] = entry
	}
	for _, tc := range []struct {
		root, edge, direction, target string
		relations                     []SchemaMapRelation
		fallback                      string
	}{
		{"collection", "governs", "INBOUND", "Service", byName["Collection"].Outbound, "OUTBOUND"},
		{"service", "governs", "OUTBOUND", "Collection", byName["Service"].Inbound, "INBOUND"},
		{"service", "made-of", "OUTBOUND", "Job", byName["Service"].Outbound, "OUTBOUND"},
		{"job", "made-of", "INBOUND", "Service", byName["Job"].Inbound, "INBOUND"},
	} {
		t.Run(tc.root+"/"+tc.edge, func(t *testing.T) {
			require.Len(t, tc.relations, 1)
			r := tc.relations[0]
			require.False(t, r.TypedOnly)
			require.Equal(t, tc.edge, r.Edge)
			direction := r.Direction
			if direction == "" {
				direction = tc.fallback
			}
			require.Equal(t, tc.direction, direction)
			q, errs := Prepare(env.execSchema, fmt.Sprintf(`{%s{neighborhood(direction:%s,relation:%q){edges{target{typeName}}}}}`, tc.root, direction, r.Edge))
			require.Empty(t, errs)
			result := Execute(t.Context(), env.deps(nil), env.schema, q)
			require.Empty(t, result.Errors)
			nodes := result.Data[tc.root].([]any)
			require.Len(t, nodes, 1)
			edges := nodes[0].(map[string]any)["neighborhood"].(map[string]any)["edges"].([]any)
			require.Len(t, edges, 1)
			require.Equal(t, tc.target, edges[0].(map[string]any)["target"].(map[string]any)["typeName"])
		})
	}
	about, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, About: "made-of"})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"Job", "Service"}, about.IncludedTypes)
}

func TestMapReverseStorageRequiresAgreementOnDirection(t *testing.T) {
	impl := func(direction ontoschema.NeighborDirection) *ontoschema.NoteType {
		return &ontoschema.NoteType{ByName: map[string]*ontoschema.Field{
			"owner": {Name: "owner", Kind: ontoschema.FieldKindLink, Record: &ontoschema.RecordFieldBinding{
				References: &ontoschema.RecordReferenceBinding{Edge: &ontoschema.RecordEdge{Name: "owner", Direction: direction}},
			}},
		}}
	}
	idx := schemaMapIndex{
		schema: &ontoschema.Schema{Types: map[string]*ontoschema.NoteType{
			"A": impl(ontoschema.NeighborDirectionInbound), "B": impl(ontoschema.NeighborDirectionOutbound),
		}},
		implementors: map[string][]string{"Owned": {"A", "B"}},
	}
	require.Equal(t, "OUTBOUND", idx.reverseStorage("A", "owner").reverseDirection)
	require.Empty(t, idx.reverseStorage("Owned", "owner").reverseDirection)
	idx.schema.Types["B"] = impl(ontoschema.NeighborDirectionInbound)
	require.Equal(t, "OUTBOUND", idx.reverseStorage("Owned", "owner").reverseDirection)
}
