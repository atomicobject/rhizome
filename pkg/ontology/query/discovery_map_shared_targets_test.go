package query

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDiscoverSchemaMapSharedNoteLinkMatchesLiveNeighborhoodAndFiltersInapplicableTargets(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
interface WorkItem {
  status: String!
}

type Memo @node(paths: ["memos/*.md"]) {
  related: [Note!] @link
}

type Project @node(paths: ["projects/*.md"]) {
  summary: String!
}

type Story implements WorkItem @node(paths: ["stories/*.md"]) {
  status: String!
  criteria: [Criterion!] @contains(level: H2, heading: "Criteria")
}

type Review @node(paths: ["reviews/*.md"]) {
  item: WorkItem @link
}

type Journal @node(paths: ["journals/*.md"]) {
  notes: [Section!] @contains(level: H2)
}

type Criterion implements Section @node(locator: EMBEDDED) {
  detail: String @field
}

type Claim @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["claims/*.yaml"], select: "claims", key: {field: "id"}, title: ["$key"], space: "test", logicalKind: "claim") {
  id: ID! @field(path: "id")
}
`, map[string]string{
		"projects/atlas.md": "---\ntype: Project\nsummary: Atlas\n---\n# Atlas\n",
		"memos/m1.md":       "---\ntype: Memo\nrelated:\n  - \"[[projects/atlas]]\"\n---\n# Memo One\n",
	})

	prepared, errs := Prepare(env.execSchema, `{ project(path: "projects/atlas.md") { neighborhood(direction: INBOUND, relation: "related") { edges { relation target { typeName } } } } }`)
	require.Empty(t, errs)
	result := Execute(t.Context(), env.deps(nil), env.schema, prepared)
	require.Empty(t, result.Errors)
	projects := result.Data["project"].([]any)
	require.Len(t, projects, 1)
	edges := projects[0].(map[string]any)["neighborhood"].(map[string]any)["edges"].([]any)
	require.Len(t, edges, 1)
	edge := edges[0].(map[string]any)
	require.Equal(t, "related", edge["relation"])
	require.Equal(t, "Memo", edge["target"].(map[string]any)["typeName"])

	wantMemoRelated := SchemaMapRelation{
		ViaField:         "related",
		Source:           "Memo",
		Kind:             "link",
		List:             true,
		IndexedFilterOps: []string{"eq", "in", "exists"},
	}

	projectMap, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: "Project"})
	require.NoError(t, err)
	require.Len(t, projectMap.Map.Types, 1)
	require.Equal(t, []SchemaMapRelation{wantMemoRelated}, projectMap.Map.Types[0].Inbound)
	require.Contains(t, projectMap.ReferencedTypes, "Memo")

	expanded, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: "Project", Depth: 1})
	require.NoError(t, err)
	require.Contains(t, expanded.IncludedTypes, "Memo")

	storyMap, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: "Story"})
	require.NoError(t, err)
	require.Equal(t, []SchemaMapRelation{
		{
			ViaField:         "item",
			Source:           "Review",
			Kind:             "link",
			IndexedFilterOps: []string{"eq", "in", "exists"},
		},
		wantMemoRelated,
	}, storyMap.Map.Types[0].Inbound)

	for _, applicable := range []string{"Memo", "Note", "NoteNode", "UntypedNote"} {
		focused, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: applicable})
		require.NoError(t, err, applicable)
		require.Contains(t, focused.Map.Types[0].Inbound, wantMemoRelated, applicable)
	}

	for _, inapplicable := range []string{"Claim", "Criterion", "Section", "UntypedSection", "CodeFile", "CodeSymbol", "Node", "WorkItem"} {
		focused, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: inapplicable})
		require.NoError(t, err, inapplicable)
		require.NotContains(t, focused.Map.Types[0].Inbound, wantMemoRelated, inapplicable)
	}

	criterionMap, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: "Criterion"})
	require.NoError(t, err)
	require.Equal(t, []SchemaMapRelation{{
		ViaField:  "criteria",
		Source:    "Story",
		Kind:      "contains",
		TypedOnly: true,
		List:      true,
	}}, criterionMap.Map.Types[0].Inbound)

	sectionMap, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: "Section"})
	require.NoError(t, err)
	require.Equal(t, []SchemaMapRelation{{
		ViaField:  "notes",
		Source:    "Journal",
		Kind:      "contains",
		TypedOnly: true,
		List:      true,
	}}, sectionMap.Map.Types[0].Inbound)

	workItemMap, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: "WorkItem"})
	require.NoError(t, err)
	require.Equal(t, []SchemaMapRelation{{
		ViaField:         "item",
		Source:           "Review",
		Kind:             "link",
		IndexedFilterOps: []string{"eq", "in", "exists"},
	}}, workItemMap.Map.Types[0].Inbound)
}

func TestDiscoverSchemaMapSharedTargetAuthoredNoteInterfaceAndReverseCoverage(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
interface Note {
  summary: String
}

type Memo @node(paths: ["memos/*.md"]) {
  related: [Note!] @link
}

type Project @node(paths: ["projects/*.md"]) {
  memos: [Memo!] @reverse(field: "related")
}

type Person @node(paths: ["people/*.md"]) {
  name: String!
}

type Criterion implements Section @node(locator: EMBEDDED) {
  detail: String @field
}

type Claim @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["claims/*.yaml"], select: "claims", key: {field: "id"}, title: ["$key"], space: "test", logicalKind: "claim") {
  id: ID! @field(path: "id")
}
`, nil)

	projectMap, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: "Project"})
	require.NoError(t, err)
	require.Equal(t, []SchemaMapRelation{{
		Field:       "memos",
		ViaField:    "related",
		Source:      "Memo",
		Kind:        "reverse",
		List:        true,
		HasFirstArg: true,
		CountField:  "memosCount",
	}}, projectMap.Map.Types[0].Inbound)

	personMap, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: "Person"})
	require.NoError(t, err)
	require.Equal(t, []SchemaMapRelation{{
		ViaField:         "related",
		Source:           "Memo",
		Kind:             "link",
		List:             true,
		IndexedFilterOps: []string{"eq", "in", "exists"},
	}}, personMap.Map.Types[0].Inbound)

	noteMap, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: "Note"})
	require.NoError(t, err)
	require.Equal(t, []string{"Memo", "Person", "Project"}, noteMap.Map.Types[0].Implementors)
	require.Equal(t, []SchemaMapRelation{{
		ViaField:         "related",
		Source:           "Memo",
		Kind:             "link",
		List:             true,
		IndexedFilterOps: []string{"eq", "in", "exists"},
	}}, noteMap.Map.Types[0].Inbound)

	for _, inapplicable := range []string{"Criterion", "Claim"} {
		focused, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: inapplicable})
		require.NoError(t, err, inapplicable)
		require.Empty(t, focused.Map.Types[0].Inbound, inapplicable)
	}
}

func TestDiscoverSchemaMapAboutDoesNotDrownOutSpecificMatchesWithSharedNoteLinks(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
interface WorkItem {
  status: String!
}

type Memo @node(paths: ["memos/*.md"]) {
  related: [Note!] @link
}

type ActionItem @node(paths: ["actions/*.md"]) {
  memo: Memo @link
}

type Decision @node(paths: ["decisions/*.md"]) {
  related: [Project!] @link
}

type Project @node(paths: ["projects/*.md"]) {
  summary: String!
}

type Story implements WorkItem @node(paths: ["stories/*.md"]) {
  status: String!
}

type Review @node(paths: ["reviews/*.md"]) {
  target: WorkItem @link
}

type Person @node(paths: ["people/*.md"]) {
  name: String!
}

type Organization @node(paths: ["orgs/*.md"]) {
  region: String!
}

type Vendor @node(paths: ["vendors/*.md"]) {
  tier: String!
}
`, nil)

	aboutMemo, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, About: "memo"})
	require.NoError(t, err)
	require.Equal(t, 2, aboutMemo.Map.MatchedCount)
	require.Equal(t, "Memo", aboutMemo.Map.Types[0].Name)
	require.ElementsMatch(t, []string{"Memo", "ActionItem"}, aboutMemo.IncludedTypes)

	aboutRelated, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, About: "related"})
	require.NoError(t, err)
	require.Equal(t, 3, aboutRelated.Map.MatchedCount)
	require.ElementsMatch(t, []string{"Decision", "Memo", "Project"}, aboutRelated.IncludedTypes)

	aboutProject, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, About: "project"})
	require.NoError(t, err)
	require.NotEmpty(t, aboutProject.Map.Types)
	require.Equal(t, "Project", aboutProject.Map.Types[0].Name)
	require.Equal(t, []SchemaMapRelation{
		{ViaField: "related", Source: "Decision", Kind: "link", List: true},
		{ViaField: "related", Source: "Memo", Kind: "link", List: true},
	}, aboutProject.Map.Types[0].Inbound)

	aboutReview, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, About: "review"})
	require.NoError(t, err)
	require.Equal(t, "Review", aboutReview.Map.Types[0].Name)
	require.ElementsMatch(t, []string{"Review", "WorkItem", "Story"}, aboutReview.IncludedTypes)
}

func TestDiscoverSchemaMapSharedTargetPreservesDedupeOrderingAndRelationBudget(t *testing.T) {
	t.Run("dedupe and transitive custom interfaces", func(t *testing.T) {
		env := newCustomQueryTestEnv(t, `
interface WorkItem {
  status: String!
}

interface SubWork implements WorkItem {
  status: String!
}

type Story implements SubWork & WorkItem @node(paths: ["stories/*.md"]) {
  status: String!
  code: String! @identifier
}

type Review @node(paths: ["reviews/*.md"]) {
  target: WorkItem @link
}

type Claim @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["claims/*.yaml"], select: "claims", key: {field: "id"}, title: ["$key"], space: "test", logicalKind: "claim") {
  id: ID! @field(path: "id")
  subject: String @field(path: "subject") @references(to: ["WorkItem"], encoding: TYPED, targets: [{tag: "story", type: "Story"}], targetKey: "code", mode: STRICT)
}
`, nil)

		storyMap, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: "Story"})
		require.NoError(t, err)
		require.Equal(t, []SchemaMapRelation{
			{
				ViaField:         "subject",
				Source:           "Claim",
				Kind:             "reference",
				TypedOnly:        true,
				IndexedFilterOps: []string{"eq", "in", "exists"},
				TargetKeys:       []string{"code"},
			},
			{
				ViaField:         "target",
				Source:           "Review",
				Kind:             "link",
				IndexedFilterOps: []string{"eq", "in", "exists"},
			},
		}, storyMap.Map.Types[0].Inbound)

		subWorkMap, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: "SubWork"})
		require.NoError(t, err)
		require.Len(t, subWorkMap.Map.Types[0].Inbound, 2)
		require.Equal(t, "subject", subWorkMap.Map.Types[0].Inbound[0].ViaField)
		require.Equal(t, "target", subWorkMap.Map.Types[0].Inbound[1].ViaField)
	})

	t.Run("budget ordering and non-eager storage", func(t *testing.T) {
		var sdl strings.Builder
		sdl.WriteString(`type Project @node(paths: ["projects/*.md"]) { memos: [Memo!] @reverse(field: "pinned") }` + "\n")
		sdl.WriteString(`type Memo @node(paths: ["memos/*.md"]) { pinned: [Note!] @link zSpecific: [Project!] @link `)
		for i := 0; i < 35; i++ {
			fmt.Fprintf(&sdl, "rel%02d: [Note!] @link ", i)
		}
		sdl.WriteString("}\n")
		sdl.WriteString(`type Person @node(paths: ["people/*.md"]) { name: String! }` + "\n")
		env := newCustomQueryTestEnv(t, sdl.String(), nil)

		projectMap, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: "Project"})
		require.NoError(t, err)
		entry := projectMap.Map.Types[0]
		require.Len(t, entry.Inbound, schemaMapMaxRelationsPerDirection)
		require.Equal(t, "memos", entry.Inbound[0].Field)
		require.Equal(t, "reverse", entry.Inbound[0].Kind)
		require.Equal(t, "zSpecific", entry.Inbound[1].ViaField)
		require.Equal(t, "rel00", entry.Inbound[2].ViaField)
		require.Equal(t, 5, entry.OmittedRelations)
		require.True(t, projectMap.Truncated)
		require.Contains(t, projectMap.LimitReasons, "maxRelations")

		idx := newSchemaMapIndex(env.schema, env.execSchema)
		idx.collectInboundEdges()
		require.Len(t, idx.inboundLinks["Note"], 36)
		require.Len(t, idx.inboundLinks["Project"], 1)
		require.Empty(t, idx.inboundLinks["Person"])
	})
}
