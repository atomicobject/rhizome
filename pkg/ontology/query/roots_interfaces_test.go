package query

import (
	"context"
	"fmt"
	"testing"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/search"
	"github.com/atomicobject/rhizome/pkg/search/semantic"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

const meetingRootSchema = `
interface Dated { date: Date }
interface Meeting implements Dated { date: Date who: [String!] clientRef: String }
interface Empty { name: String }
type GeneralMeeting implements Meeting & Dated @node(paths: ["general/*.md"]) {
  date: Date @field
  who: [String!] @field
  clientRef: String @field(source: "client")
  privateField: String @field
}
type CoachingSession implements Meeting & Dated @node(paths: ["coaching/*.md"]) {
  date: Date @field(source: "sessiondate")
  who: [String!] @field
  clientRef: String @field(source: "customer")
}
type Other @node(paths: ["other/*.md"]) { name: String }
`

func meetingRootEnv(t *testing.T) *queryTestEnv {
	t.Helper()
	return newCustomQueryTestEnv(t, meetingRootSchema, map[string]string{
		"general/a.md":  "---\ntitle: Meeting A\ndate: 2026-01-04\nwho: [Drew]\nclient: Acme\ngroup: common\n---\n",
		"general/b.md":  "---\ntitle: Meeting B\ndate: 2026-01-02\nwho: [Drew]\nclient: Other\ngroup: common\n---\n",
		"coaching/a.md": "---\ntitle: Meeting C\nsessiondate: 2026-01-03\nwho: [Drew]\ncustomer: Acme\ngroup: common\n---\n",
		"coaching/b.md": "---\ntitle: Meeting D\nsessiondate: 2026-01-01\nwho: [Drew]\ncustomer: Acme\ngroup: common\n---\n",
		"other/a.md":    "---\nname: Other\n---\n",
	})
}

func executeMeetingRoot(t *testing.T, env *queryTestEnv, text string) Result {
	t.Helper()
	prepared, errs := Prepare(env.execSchema, text)
	require.Empty(t, errs)
	result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
	require.Empty(t, result.Errors)
	return result
}

func TestInterfaceRootSchemaDiscoveryAndBounds(t *testing.T) {
	env := meetingRootEnv(t)
	requireSchemaField(t, env.execSchema, "Query", "meeting", "[Meeting!]!")
	requireSchemaField(t, env.execSchema, "Query", "dated", "[Dated!]!")
	for _, name := range []string{"empty", "section", "noteNode"} {
		require.Nil(t, env.execSchema.Schema.Query.Fields.ForName(name))
	}
	discovery, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Type: "Meeting"})
	require.NoError(t, err)
	require.Equal(t, []DiscoveredRoot{{Name: "meeting", MaxFirst: publicRootFirstMax, ExclusiveSelectors: []string{"path", "find", "property", "semantic", "text"}}}, discovery.Roots)
	require.Contains(t, discovery.Schema, "offset: Int = 0")
	for _, query := range []string{
		`{ meeting(first: 5001) { date } }`,
		`{ meeting(offset: -1) { date } }`,
		`{ meeting(path: "general/a.md", find: "Meeting") { date } }`,
	} {
		_, errs := Prepare(env.execSchema, query)
		require.NotEmpty(t, errs, query)
	}
	prepared, errs := Prepare(env.execSchema, `{ __type(name: "Query") { fields { name } } }`)
	require.Empty(t, errs)
	result := ExecuteIntrospection(env.execSchema, prepared)
	require.Empty(t, result.Errors)
	fields := result.Data["__type"].(map[string]any)["fields"].([]any)
	names := make([]string, 0, len(fields))
	for _, field := range fields {
		names = append(names, field.(map[string]any)["name"].(string))
	}
	require.Contains(t, names, "meeting")
}

func TestInterfaceRootGlobalPagesAndConcreteBindings(t *testing.T) {
	env := meetingRootEnv(t)
	result := executeMeetingRoot(t, env, `{
	  first: meeting(first: 2, sort: [{field: "date", direction: desc}]) { date ... on NoteNode { path resolvedType } }
	  next: meeting(first: 2, offset: 2, sort: [{field: "date", direction: desc}]) { date ... on NoteNode { path resolvedType } }
	  filtered: meeting(filters: [{field: "clientRef", value: "Acme"}], sort: [{field: "date", direction: desc}]) { date who clientRef ... on NoteNode { resolvedType } }
	  parent: dated(first: 1, sort: [{field: "date", direction: desc}]) { date }
	}`)
	require.Equal(t, []any{
		map[string]any{"date": "2026-01-04", "path": "general/a.md", "resolvedType": "GeneralMeeting"},
		map[string]any{"date": "2026-01-03", "path": "coaching/a.md", "resolvedType": "CoachingSession"},
	}, result.Data["first"])
	require.Equal(t, []any{
		map[string]any{"date": "2026-01-02", "path": "general/b.md", "resolvedType": "GeneralMeeting"},
		map[string]any{"date": "2026-01-01", "path": "coaching/b.md", "resolvedType": "CoachingSession"},
	}, result.Data["next"])
	require.Len(t, result.Data["filtered"].([]any), 3)
	require.Equal(t, []any{map[string]any{"date": "2026-01-04"}}, result.Data["parent"])
	coverage := result.Extensions["typedRoots"].(map[string]typedRootCoverage)
	require.Equal(t, "capped", coverage["first"].Status)
	require.Equal(t, 2, *coverage["first"].NextOffset)
	require.Equal(t, "complete", coverage["next"].Status)
	require.False(t, *coverage["next"].HasMore)
}

func TestInterfaceRootReturnsConcreteTypeNames(t *testing.T) {
	env := meetingRootEnv(t)
	result := executeMeetingRoot(t, env, `{
      meeting(first: 2, sort: [{field: "date", direction: desc}]) {
        kind: __typename
        date
      }
    }`)
	require.Equal(t, []any{
		map[string]any{"kind": "GeneralMeeting", "date": "2026-01-04"},
		map[string]any{"kind": "CoachingSession", "date": "2026-01-03"},
	}, result.Data["meeting"])
}

func TestInterfaceRootSelectorsResidualSortAndOverlayParity(t *testing.T) {
	env := meetingRootEnv(t)
	for _, selector := range []string{"", `find: "Meeting",`, `property: {name: "group", value: "common"},`} {
		text := fmt.Sprintf(`{ meeting(%s first: 1, offset: 1, filters: [{field: "clientRef", value: "Acme"}], sort: [{field: "title", direction: desc}]) { date ... on NoteNode { path } } }`, selector)
		prepared, errs := Prepare(env.execSchema, text)
		require.Empty(t, errs)
		for _, overlay := range append([]*ReadOverlay{nil}, scalarParityOverlays(t, env)...) {
			deps := env.deps(nil)
			deps.ReadOverlay = overlay
			result := Execute(context.Background(), deps, env.schema, prepared)
			require.Empty(t, result.Errors)
			require.Equal(t, []any{map[string]any{"date": "2026-01-03", "path": "coaching/a.md"}}, result.Data["meeting"], selector)
			page := result.Extensions["typedRoots"].(map[string]typedRootCoverage)["meeting"]
			require.Equal(t, "capped", page.Status)
			require.Equal(t, 2, *page.NextOffset)
		}
	}
}

func TestInterfaceRootPathAndPrivateFieldRejection(t *testing.T) {
	env := meetingRootEnv(t)
	result := executeMeetingRoot(t, env, `{
	  found: meeting(path: "coaching/a.md") { date }
	  wrong: meeting(path: "other/a.md") { date }
	  past: meeting(path: "general/a.md", offset: 1) { date }
	}`)
	require.Equal(t, []any{map[string]any{"date": "2026-01-03"}}, result.Data["found"])
	require.Empty(t, result.Data["wrong"])
	require.Empty(t, result.Data["past"])
	for _, constraint := range []string{`filters: [{field: "privateField", value: "x"}]`, `sort: [{field: "privateField"}]`} {
		prepared, errs := Prepare(env.execSchema, `{ meeting(`+constraint+`) { date } }`)
		require.Empty(t, errs)
		result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
		require.NotEmpty(t, result.Errors)
		require.Contains(t, result.Errors[0].Message, "not a shared interface field")
	}
}

func TestInterfaceRootsExcludeMixedNodeKindsAndDetectCollisions(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
interface Mixed { name: String }
interface EmbeddedOnly { name: String }
interface Note { summary: String }
type Entry implements Mixed @node(paths: ["entries/*.md"]) { name: String }
type Item implements Mixed & EmbeddedOnly & Section @node(locator: EMBEDDED) @source(shape: LIST_ITEM, marker: "#item") { name: String @field }
`, nil)
	for _, root := range []string{"mixed", "embeddedOnly"} {
		require.Nil(t, env.execSchema.Schema.Query.Fields.ForName(root))
	}
	require.Equal(t, "NoteNode", env.execSchema.Schema.Query.Fields.ForName("note").Type.Name())
	for _, iface := range []string{"Search", "Entry"} {
		schema := *env.schema
		schema.Interfaces = map[string]*ontoschema.InterfaceType{iface: {Name: iface, Fields: []*ontoschema.Field{}}}
		schema.Types = map[string]*ontoschema.NoteType{"entry": {Name: "entry", Role: ontoschema.TypeRoleNote, Implements: []string{iface}}}
		_, err := BuildExecutableSchema(&schema)
		require.Error(t, err)
		require.Contains(t, err.Error(), "conflicts")
	}
}

func TestInterfaceRootSemanticTypeScopeAndQueryPlan(t *testing.T) {
	env := meetingRootEnv(t)
	prepared, errs := Prepare(env.execSchema, `{ meeting(semantic: ["coaching"], first: 1) { date ... on NoteNode { resolvedType score } } }`)
	require.Empty(t, errs)
	searcher := &interfaceSemanticSearcher{t: t}
	result := Execute(context.Background(), env.deps(searcher), env.schema, prepared)
	require.Empty(t, result.Errors)
	require.Equal(t, []any{map[string]any{"date": "2026-01-03", "resolvedType": "CoachingSession", "score": 0.9}}, result.Data["meeting"])
	indexedQuery, errs := Prepare(env.execSchema, `{ meeting(filters: [{field: "clientRef", value: "Acme"}], sort: [{field: "date", direction: desc}]) { date } }`)
	require.Empty(t, errs)
	deps := env.deps(nil)
	deps.NoteReader = contentFailingQueryNoteReader{NoteReader: &obsidian.Note{}}
	indexedResult := Execute(context.Background(), deps, env.schema, indexedQuery)
	require.Empty(t, indexedResult.Errors)
	require.Equal(t, []any{
		map[string]any{"date": "2026-01-04"},
		map[string]any{"date": "2026-01-03"},
		map[string]any{"date": "2026-01-01"},
	}, indexedResult.Data["meeting"])
	result = executeMeetingRoot(t, env, `{ ontology { queryPlan(type: "Meeting", filters: [{field: "clientRef", value: "Acme"}], sort: [{field: "date", direction: desc}], select: ["date"]) { root execution projection pushedFilters pushedSort warnings { code } } } }`)
	plan := result.Data["ontology"].(map[string]any)["queryPlan"].(map[string]any)
	require.Equal(t, "meeting", plan["root"])
	require.Equal(t, "indexed", plan["execution"])
	require.Equal(t, "not_required", plan["projection"])
	require.Equal(t, []any{"clientRef eq"}, plan["pushedFilters"])
	require.Equal(t, []any{"date desc"}, plan["pushedSort"])
	require.Empty(t, plan["warnings"])
}

type interfaceSemanticSearcher struct{ t *testing.T }

func (s *interfaceSemanticSearcher) Search(context.Context, semantic.SearchRequest) ([]semantic.Result, error) {
	s.t.Fatal("interface root must use type-scoped semantic retrieval")
	return nil, nil
}

func (s *interfaceSemanticSearcher) SurveyNodesByType(_ context.Context, req semantic.SurveyNodesByTypeRequest) ([]semantic.Result, error) {
	require.Equal(s.t, []string{"CoachingSession", "GeneralMeeting"}, req.TypeNames)
	return []semantic.Result{{SourceRef: search.SourceRef{NoteID: "coaching/a.md"}, Score: 0.9}}, nil
}

func TestInterfaceRootLinkFiltersUseSharedTargetContract(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
interface Party { name: String }
type Person implements Party @node(paths: ["people/*.md"]) { name: String }
type Team implements Party @node(paths: ["teams/*.md"]) { name: String }
interface Meeting { owner: Party @link }
type GeneralMeeting implements Meeting @node(paths: ["general/*.md"]) { owner: Team @link }
type CoachingSession implements Meeting @node(paths: ["coaching/*.md"]) { owner: Person @link }
`, map[string]string{
		"people/alex.md":   "---\nname: Alex\naliases: [Shared]\n---\n",
		"teams/example.md": "---\nname: Example\naliases: [Shared]\n---\n",
		"general/a.md":     "---\ntitle: Meeting A\nowner: '[[teams/example]]'\n---\n",
		"coaching/b.md":    "---\ntitle: Meeting B\nowner: '[[people/alex]]'\n---\n",
	})
	for _, mode := range []string{"", `sort: [{field: "title"}],`, `find: "Meeting",`, `path: "coaching/b.md",`} {
		prepared, errs := Prepare(env.execSchema, `{
		  person: meeting(`+mode+` filters: [{field: "owner", value: "people/alex.md"}]) { ... on NoteNode { path } }
		  either: meeting(`+mode+` filters: [{field: "owner", op: in, values: ["people/alex.md", "teams/example.md"]}]) { ... on NoteNode { path } }
		}`)
		require.Empty(t, errs)
		for _, overlay := range append([]*ReadOverlay{nil}, scalarParityOverlays(t, env)...) {
			deps := env.deps(nil)
			deps.ReadOverlay = overlay
			result := Execute(context.Background(), deps, env.schema, prepared)
			require.Empty(t, result.Errors, mode)
			require.Equal(t, []any{map[string]any{"path": "coaching/b.md"}}, result.Data["person"], mode)
			count := 2
			if mode == `path: "coaching/b.md",` {
				count = 1
			}
			require.Len(t, result.Data["either"].([]any), count, mode)
		}
	}
	for _, value := range []string{"missing.md", "Shared"} {
		prepared, errs := Prepare(env.execSchema, `{ meeting(filters: [{field: "owner", value: "`+value+`"}]) { ... on NoteNode { path } } }`)
		require.Empty(t, errs)
		result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
		require.NotEmpty(t, result.Errors, value)
		require.Empty(t, result.Data["meeting"], value)
	}
}

func TestNoteLinkPresenceAcrossRootSelectors(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type Person @node(paths: ["people/*.md"]) { name: String }
interface Owned { owner: Person @link(source: "owner", includeBodyLinks: false) }
type Project implements Owned @node(paths: ["projects/*.md"]) {
  owner: Person @link(source: "owner", includeBodyLinks: false)
}
`, map[string]string{
		"people/Nia.md":               "# Nia\n",
		"people/Pat Q.md":             "# Pat Q\n",
		"projects/Alpha.md":           "---\nowner: [\"[[mo's plan]]\", \"[[Nia]]\", \"[[Pat Q]]\"]\n---\nowner:: [[pat q]]\n",
		"projects/Alpha Missing.md":   "---\nowner: '[[Missing]]'\n---\n",
		"projects/Alpha Valid.md":     "---\nowner: '[[Nia]]'\n---\n",
		"projects/Alpha Inline.md":    "# Alpha Inline\nowner:: [[Pat Q]]\n",
		"projects/Alpha Empty.md":     "---\nowner: []\n---\n",
		"projects/Alpha Blank.md":     "---\nowner: '   '\n---\n",
		"projects/Alpha EmptyLink.md": "---\nowner: '[[]]'\n---\n",
		"projects/Alpha AliasLink.md": "---\nowner: '[[ | alias]]'\n---\n",
		"projects/Alpha Null.md":      "---\nowner: null\n---\n",
		"projects/Alpha Absent.md":    "# Alpha Absent\n",
	})
	const exists = `{field: "owner", op: exists}`
	for _, root := range []string{"project", "owned"} {
		t.Run(root, func(t *testing.T) {
			prepared, errs := Prepare(env.execSchema, fmt.Sprintf(`{
			  indexed: %[1]s(filters: [%[2]s]) { ... on Project { path } }
			  indexedWithOwner: %[1]s(filters: [%[2]s]) { ... on Project { path owner { path } } }
			  found: %[1]s(find: "Alpha", filters: [%[2]s]) { ... on Project { path } }
			  foundWithOwner: %[1]s(find: "Alpha", filters: [%[2]s]) { ... on Project { path owner { path } } }
			  exact: %[1]s(path: "projects/Alpha.md", filters: [%[2]s]) { ... on Project { path owner { path } } }
			  exactAbsent: %[1]s(path: "projects/Alpha Absent.md", filters: [%[2]s]) { ... on Project { path } }
			  eq: %[1]s(find: "Alpha", filters: [%[2]s, {field: "owner", op: eq, value: "people/Nia.md"}]) { ... on Project { path } }
			  member: %[1]s(find: "Alpha", filters: [%[2]s, {field: "owner", op: in, values: ["people/Nia.md"]}]) { ... on Project { path } }
			}`, root, exists))
			require.Empty(t, errs)
			for _, overlay := range append([]*ReadOverlay{nil}, scalarParityOverlays(t, env)...) {
				deps := env.deps(nil)
				deps.ReadOverlay = overlay
				result := Execute(context.Background(), deps, env.schema, prepared)
				require.Empty(t, result.Errors)
				valid := map[string]any{"path": "projects/Alpha Valid.md"}
				want := []any{valid, map[string]any{"path": "projects/Alpha.md"}, map[string]any{"path": "projects/Alpha Missing.md"}}
				wantWithOwner := []any{
					map[string]any{"path": "projects/Alpha Valid.md", "owner": map[string]any{"path": "people/Nia.md"}},
					map[string]any{"path": "projects/Alpha.md", "owner": nil},
					map[string]any{"path": "projects/Alpha Missing.md", "owner": nil},
				}
				require.ElementsMatch(t, want, result.Data["indexed"])
				require.ElementsMatch(t, wantWithOwner, result.Data["indexedWithOwner"])
				require.ElementsMatch(t, want, result.Data["found"])
				require.ElementsMatch(t, wantWithOwner, result.Data["foundWithOwner"])
				require.Equal(t, []any{map[string]any{"path": "projects/Alpha.md", "owner": nil}}, result.Data["exact"])
				require.Empty(t, result.Data["exactAbsent"])
				require.Equal(t, []any{valid}, result.Data["eq"])
				require.Equal(t, []any{valid}, result.Data["member"])
			}
		})
	}
}

func TestNoteLinkPresenceEdgeCasesAcrossQueryPlans(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type Person @node(paths: ["people/*.md"]) { name: String }
interface Tracked {
  owner: Person @link(includeBodyLinks: false)
  code: String
}
type Project implements Tracked @node(paths: ["projects/*.md"]) {
  owner: Person @link(sources: ["owner", "lead"], includeBodyLinks: false)
  bodyOwner: Person @link(source: "owner", sourceKind: INLINE, includeBodyLinks: false)
  code: String @identifier
  projectLead: Person @link(sourceKind: INLINE, includeBodyLinks: false)
  manager: Person @link(sources: ["manager", "project-lead"], sourceKind: INLINE, includeBodyLinks: false)
  nestedOwner: Person @link(path: "meta.owner", includeBodyLinks: false)
  sponsor: Person @link(source: "sponsor", includeBodyLinks: true)
}
type Initiative implements Tracked @node(paths: ["initiatives/*.md"]) {
  owner: Person @link(source: "lead", includeBodyLinks: false)
  code: String @field
}
`, map[string]string{
		"people/Nia.md":                    "# Nia\n",
		"projects/Alpha Alias.md":          "---\nowner: null\nlead: '[[Nia]]'\ncode: '[[A]]'\n---\nproject-lead:: [[Missing]]\n",
		"projects/Alpha Manager.md":        "---\nowner: '[[Nia]]'\ncode: '[[C]]'\n---\nmanager:: [[Nia]]\n",
		"projects/Alpha InlineFallback.md": "---\ncode: '[[D]]'\n---\nmanager:: [[]]\nproject-lead:: [[Missing]]\n",
		"projects/Alpha Nested.md":         "---\ncode: '[[B]]'\nmeta:\n  owner: ['[[Missing]]', '[[Nia]]']\nsponsor: '[[Missing]]'\n---\n",
		"projects/Alpha BodyOnly.md":       "---\ncode: '[[A]]'\nmeta:\n  owner: []\n---\nSee [[Nia]] in prose.\n",
		"initiatives/Alpha Init.md":        "---\nlead: '[[Missing]]'\ncode: '[[A]]'\n---\n",
		"initiatives/Alpha InitNone.md":    "---\ncode: '[[A]]'\n---\n# No owner\n",
	})

	prepared, errs := Prepare(env.execSchema, `{
	  aliasIndexed: project(filters: [{field: "owner", op: exists}]) { path }
	  aliasFound: project(find: "Alpha", filters: [{field: "owner", op: exists}]) { path }
	  bodyOwnerIndexed: project(filters: [{field: "bodyOwner", op: exists}]) { path }
	  bodyOwnerFound: project(find: "Alpha", filters: [{field: "bodyOwner", op: exists}]) { path }
	  inlineIndexed: project(filters: [{field: "projectLead", op: exists}]) { path }
	  inlineFound: project(find: "Alpha", filters: [{field: "projectLead", op: exists}]) { path }
	  managerIndexed: project(filters: [{field: "manager", op: exists}]) { path }
	  managerFound: project(find: "Alpha", filters: [{field: "manager", op: exists}]) { path }
	  nestedIndexed: project(filters: [{field: "nestedOwner", op: exists}]) { path }
	  nestedFound: project(find: "Alpha", filters: [{field: "nestedOwner", op: exists}]) { path }
	  bodyLinksIndexed: project(filters: [{field: "sponsor", op: exists}]) { path }
	  bodyLinksFound: project(find: "Alpha", filters: [{field: "sponsor", op: exists}]) { path }
	  divergentInterface: tracked(filters: [{field: "owner", op: exists}, {field: "code", value: "[[A]]"}]) { ... on NoteNode { path } }
	  divergentPlan: ontology { queryPlan(type: "Tracked", filters: [{field: "owner", op: exists}, {field: "code", value: "[[A]]"}], select: ["path"]) { execution pushedFilters } }
	}`)
	require.Empty(t, errs)

	for _, overlay := range append([]*ReadOverlay{nil}, scalarParityOverlays(t, env)...) {
		deps := env.deps(nil)
		deps.ReadOverlay = overlay
		result := Execute(context.Background(), deps, env.schema, prepared)
		require.Empty(t, result.Errors)

		aliasRow := map[string]any{"path": "projects/Alpha Alias.md"}
		managerRow := map[string]any{"path": "projects/Alpha Manager.md"}
		fallbackRow := map[string]any{"path": "projects/Alpha InlineFallback.md"}
		ownerWant := []any{aliasRow, managerRow}
		inlineWant := []any{aliasRow, fallbackRow}
		managerWant := []any{aliasRow, managerRow, fallbackRow}
		nestedWant := []any{map[string]any{"path": "projects/Alpha Nested.md"}}
		interfaceWant := []any{
			aliasRow,
			map[string]any{"path": "initiatives/Alpha Init.md"},
		}
		require.ElementsMatch(t, ownerWant, result.Data["aliasIndexed"])
		require.ElementsMatch(t, ownerWant, result.Data["aliasFound"])
		require.Empty(t, result.Data["bodyOwnerIndexed"])
		require.Empty(t, result.Data["bodyOwnerFound"])
		require.ElementsMatch(t, inlineWant, result.Data["inlineIndexed"])
		require.ElementsMatch(t, inlineWant, result.Data["inlineFound"])
		require.ElementsMatch(t, managerWant, result.Data["managerIndexed"])
		require.ElementsMatch(t, managerWant, result.Data["managerFound"])
		require.ElementsMatch(t, nestedWant, result.Data["nestedIndexed"])
		require.ElementsMatch(t, nestedWant, result.Data["nestedFound"])
		require.ElementsMatch(t, nestedWant, result.Data["bodyLinksIndexed"])
		require.ElementsMatch(t, nestedWant, result.Data["bodyLinksFound"])
		require.ElementsMatch(t, interfaceWant, result.Data["divergentInterface"])
		plan := result.Data["divergentPlan"].(map[string]any)["queryPlan"].(map[string]any)
		require.Equal(t, "indexed_with_residual", plan["execution"])
		require.Empty(t, plan["pushedFilters"])
	}
}
