package query

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

const groupCountsSchema = `
type Source @node(paths: ["sources/*.md"]) {
  label: String
  claims: [Claim!] @reverse(field: "source")
}

type Concept @node(paths: ["concepts/*.md"]) { label: String }

type Claim @node(paths: ["claims/*.md"]) {
  kind: String
  confidence: String
  createdAt: String
  recordedOn: Date
  priority: Int
  lenses: [String!]
  source: Source @link
  concepts: [Concept!] @neighbors(direction: BOTH, type: "Concept")
  outConcepts: [Concept!] @neighbors(direction: OUTBOUND, type: "Concept")
  citedBy: [Concept!] @neighbors(direction: INBOUND, type: "Concept")
}

type Service @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/*.yaml"], select: "services", key: {field: "id"}, title: ["name"], space: "test", logicalKind: "service") {
  id: ID @field(path: "id")
  name: String @field(path: "name")
  tier: String @field(path: "tier")
}
`

func newGroupCountsEnv(t *testing.T) *queryTestEnv {
	t.Helper()
	return newConfiguredQueryTestEnv(t, groupCountsSchema, map[string]string{
		"sources/s1.md":       "---\ntype: Source\nlabel: S1\n---\n# S1\n",
		"concepts/c1.md":      "---\ntype: Concept\nlabel: C1\n---\n# C1\n\nSee [[claims/c]].\n",
		"concepts/c2.md":      "---\ntype: Concept\nlabel: C2\n---\n# C2\n\nSee [[claims/b]].\n",
		"claims/a.md":         "---\ntype: Claim\nkind: risk\nconfidence: high\ncreated-at: 2026-11-03T10:00:00Z\nrecorded-on: 2026-11-03\npriority: 1\nlenses: [x, y]\nsource: \"[[sources/s1]]\"\ntags: [domain/system, alpha]\n---\n# A\n\nAbout [[concepts/c1]].\n",
		"claims/b.md":         "---\ntype: Claim\nkind: risk\nconfidence: low\ncreated-at: 2026-10-30\nrecorded-on: 2026-10-30\ntags: [domain/system]\n---\n# B\n\nAbout [[concepts/c2]].\n",
		"claims/c.md":         "---\ntype: Claim\nkind: decision\ncreated-at: someday\nlenses: [x]\n---\n# C\n",
		"model/services.yaml": "services:\n  - id: S1\n    name: Checkout\n    tier: core\n  - id: S2\n    name: Billing\n    tier: core\n  - id: S3\n    name: Ledger\n    tier: edge\n",
	}, []string{"**/*.md", "model/*.yaml"})
}

func groupCountsJSON(t *testing.T, env *queryTestEnv, query string) (string, []Error) {
	t.Helper()
	prepared, errs := Prepare(env.execSchema, query)
	require.Empty(t, errs)
	result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
	if len(result.Errors) > 0 {
		return "", result.Errors
	}
	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	return string(encoded), nil
}

func requireGroupCounts(t *testing.T, env *queryTestEnv, query, want string) {
	t.Helper()
	got, errs := groupCountsJSON(t, env, query)
	require.Empty(t, errs)
	require.JSONEq(t, want, got)
}

func TestGroupCountsGroupsIndexedValues(t *testing.T) {
	env := newGroupCountsEnv(t)

	// EACH keys: one value each, an empty list when missing; ties sort by values.
	requireGroupCounts(t, env, `{ groupCounts(type: "Claim", by: [{field: "kind"}, {field: "confidence"}]) { total truncated groups { values count } } }`,
		`{"data":{"groupCounts":{"total":3,"truncated":false,"groups":[
			{"values":[["decision"],[]],"count":1},
			{"values":[["risk"],["high"]],"count":1},
			{"values":[["risk"],["low"]],"count":1}]}}}`)
}

func TestGroupCountsModesRelationsAndTags(t *testing.T) {
	env := newGroupCountsEnv(t)

	// EACH explodes list values; total stays distinct records.
	requireGroupCounts(t, env, `{ groupCounts(type: "Claim", by: [{field: "lenses"}]) { total groups { values count } } }`,
		`{"data":{"groupCounts":{"total":3,"groups":[
			{"values":[["x"]],"count":2},
			{"values":[[]],"count":1},
			{"values":[["y"]],"count":1}]}}}`)

	// SET keys a record by its sorted set; BOTH neighbors include notes that
	// link the claim, and native tags read without '#'.
	requireGroupCounts(t, env, `{ groupCounts(type: "Claim", by: [{field: "concepts", mode: SET}, {field: "tags", mode: SET}]) { total groups { values count } } }`,
		`{"data":{"groupCounts":{"total":3,"groups":[
			{"values":[["concepts/c1.md"],[]],"count":1},
			{"values":[["concepts/c1.md"],["alpha","domain/system"]],"count":1},
			{"values":[["concepts/c2.md"],["domain/system"]],"count":1}]}}}`)

	// Declared directions hold: OUTBOUND misses c (only linked by c1), INBOUND sees it.
	requireGroupCounts(t, env, `{ out: groupCounts(type: "Claim", by: [{field: "outConcepts"}]) { groups { values count } } in: groupCounts(type: "Claim", by: [{field: "citedBy"}]) { groups { values count } } }`,
		`{"data":{
			"out":{"groups":[{"values":[[]],"count":1},{"values":[["concepts/c1.md"]],"count":1},{"values":[["concepts/c2.md"]],"count":1}]},
			"in":{"groups":[{"values":[[]],"count":1},{"values":[["concepts/c1.md"]],"count":1},{"values":[["concepts/c2.md"]],"count":1}]}}}`)

	// @link groups by the resolved target note path; EACH tags explode.
	requireGroupCounts(t, env, `{ link: groupCounts(type: "Claim", by: [{field: "source"}]) { groups { values count } } tags: groupCounts(type: "Claim", by: [{field: "tags"}]) { groups { values count } } }`,
		`{"data":{
			"link":{"groups":[{"values":[[]],"count":2},{"values":[["sources/s1.md"]],"count":1}]},
			"tags":{"groups":[{"values":[["domain/system"]],"count":2},{"values":[[]],"count":1},{"values":[["alpha"]],"count":1}]}}}`)
}

func TestGroupCountsUsesConcreteLinkTargets(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
interface Party { name: String }
type Person implements Party @node(paths: ["people/*.md"]) { name: String }
type Team implements Party @node(paths: ["teams/*.md"]) { name: String }
interface Work { owner: Party @link }
type Todo implements Work @node(paths: ["todos/*.md"]) { owner: Person @link }
type Project implements Work @node(paths: ["projects/*.md"]) { owner: Party @link }
`, map[string]string{
		"people/p.md":   "# Pat\n",
		"teams/t.md":    "# Team\n",
		"todos/a.md":    "---\nowner: '[[teams/t]]'\n---\n",
		"todos/b.md":    "---\nowner: '[[people/p]]'\n---\n",
		"projects/c.md": "---\nowner: '[[teams/t]]'\n---\n",
	})

	requireGroupCounts(t, env, `{
		todos: groupCounts(type: "Todo", by: [{field: "owner"}]) { total groups { values count } }
		work: groupCounts(type: "Work", by: [{field: "owner", required: true}]) { total groups { values count } }
	}`, `{"data":{
		"todos":{"total":2,"groups":[{"values":[[]],"count":1},{"values":[["people/p.md"]],"count":1}]},
		"work":{"total":2,"groups":[{"values":[["people/p.md"]],"count":1},{"values":[["teams/t.md"]],"count":1}]}
	}}`)
}

func TestGroupCountsEmbeddedLinksStayWithTheirOwner(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type Person @node(paths: ["people/*.md"]) { name: String }
type Project @node(paths: ["projects/*.md"]) { name: String }
type Task implements Section @node(locator: EMBEDDED) @source(shape: CHECKBOX_ITEM, marker: "#task") {
  assignee: Person @link
}
`, map[string]string{
		"people/p.md":   "# Pat\n",
		"projects/x.md": "# Project\n",
		"tasks.md":      "- [ ] First #task\n  assignee:: [[people/p]]\n- [ ] Second #task\n  assignee:: [[projects/x]]\n",
	})

	requireGroupCounts(t, env, `{ groupCounts(type: "Task", by: [{field: "assignee"}]) { total groups { values count } } }`,
		`{"data":{"groupCounts":{"total":2,"groups":[{"values":[[]],"count":1},{"values":[["people/p.md"]],"count":1}]}}}`)
}

func TestGroupCountsSeparatesLinksFromInboundRecordReferences(t *testing.T) {
	env := newConfiguredQueryTestEnv(t, `
type Host @node(default: true) { status: String }
type Assertion @node(paths: ["evidence/*.md"]) { supports: [Assertion!] @link }
type Row @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["*.yaml"], select: "rows", key: {field: "id"}, title: ["id"], space: "test", logicalKind: "row") {
  id: ID @field(path: "id")
  evidence: [Assertion!] @field(path: "evidence") @references(to: ["Assertion"], targetKey: ["$fileStem"], mode: STRICT, values: ELEMENTS, edge: {name: "supports", direction: INBOUND})
}
`, map[string]string{
		"a.yaml":          "rows: [{id: A, evidence: [one]}]\n",
		"evidence/one.md": "# One\n",
	}, []string{"*.yaml", "evidence/*.md"})

	requireGroupCounts(t, env, `{
		links: groupCounts(type: "Assertion", by: [{field: "supports", required: true}]) { total }
		refs: groupCounts(type: "Row", by: [{field: "evidence"}]) { groups { values count } }
	}`, `{"data":{"links":{"total":0},"refs":{"groups":[{"values":[["evidence/one.md"]],"count":1}]}}}`)
}

func TestGroupCountsClassesAndAlso(t *testing.T) {
	env := newGroupCountsEnv(t)
	classes := `[{label: "sys", values: ["domain/system"]}, {label: "one", values: ["concepts/c1.md"]}, {label: "two", values: ["concepts/c2.md", "alpha"]}]`

	// also joins tags to the concepts; classes replace the values with labels,
	// so a counts once per label it holds (EACH) or by its label set (SET).
	requireGroupCounts(t, env, `{
		each: groupCounts(type: "Claim", by: [{field: "concepts", also: ["tags", "concepts"], classes: `+classes+`}]) { total groups { values count } }
		set: groupCounts(type: "Claim", by: [{field: "concepts", also: ["tags"], mode: SET, classes: `+classes+`}]) { total groups { values count } }
		pairs: groupCounts(type: "Claim", by: [{field: "concepts", also: ["tags"], classes: `+classes+`}, {field: "tags", also: ["concepts"], classes: `+classes+`}], filters: [{field: "kind", value: "risk"}]) { total groups { values count } }
	}`, `{"data":{
		"each":{"total":3,"groups":[{"values":[["one"]],"count":2},{"values":[["sys"]],"count":2},{"values":[["two"]],"count":2}]},
		"set":{"total":3,"groups":[{"values":[["one"]],"count":1},{"values":[["one","sys","two"]],"count":1},{"values":[["sys","two"]],"count":1}]},
		"pairs":{"total":2,"groups":[
			{"values":[["sys"],["sys"]],"count":2},{"values":[["sys"],["two"]],"count":2},{"values":[["two"],["sys"]],"count":2},{"values":[["two"],["two"]],"count":2},
			{"values":[["one"],["one"]],"count":1},{"values":[["one"],["sys"]],"count":1},{"values":[["one"],["two"]],"count":1},
			{"values":[["sys"],["one"]],"count":1},{"values":[["two"],["one"]],"count":1}]}}}`)

	// firstClass keeps the earliest class a record takes, so each record
	// counts once: the record holding all three lands in sys, then in two
	// once the list is reversed.
	reversed := `[{label: "two", values: ["concepts/c2.md", "alpha"]}, {label: "one", values: ["concepts/c1.md"]}, {label: "sys", values: ["domain/system"]}]`
	requireGroupCounts(t, env, `{
		first: groupCounts(type: "Claim", by: [{field: "concepts", also: ["tags"], classes: `+classes+`, firstClass: true}]) { total groups { values count } }
		reversed: groupCounts(type: "Claim", by: [{field: "concepts", also: ["tags"], classes: `+reversed+`, firstClass: true}]) { total groups { values count } }
	}`, `{"data":{
		"first":{"total":3,"groups":[{"values":[["sys"]],"count":2},{"values":[["one"]],"count":1}]},
		"reversed":{"total":3,"groups":[{"values":[["two"]],"count":2},{"values":[["one"]],"count":1}]}}}`)

	// Values in no class drop out, so a record with none counts as missing;
	// buckets apply before classes.
	requireGroupCounts(t, env, `{
		system: groupCounts(type: "Claim", by: [{field: "tags", classes: [{label: "sys", values: ["domain/system"]}]}]) { groups { values count } }
		fall: groupCounts(type: "Claim", by: [{field: "createdAt", bucket: MONTH, classes: [{label: "fall", values: ["2026-10-01", "2026-11-01"]}]}]) { groups { values count } }
		none: groupCounts(type: "Claim", by: [{field: "kind", classes: []}]) { groups { values count } }
	}`, `{"data":{
		"system":{"groups":[{"values":[["sys"]],"count":2},{"values":[[]],"count":1}]},
		"fall":{"groups":[{"values":[["fall"]],"count":2},{"values":[[]],"count":1}]},
		"none":{"groups":[{"values":[[]],"count":3}]}}}`)
}

func TestGroupCountsDistinct(t *testing.T) {
	env := newGroupCountsEnv(t)
	// distinct counts the values a group's records carry, after classes; it
	// is null when the root names no distinct key.
	requireGroupCounts(t, env, `{
		tags: groupCounts(type: "Claim", by: [{field: "kind"}], distinct: {field: "tags"}) { groups { values count distinct } }
		labels: groupCounts(type: "Claim", by: [{field: "tags", classes: [{label: "sys", values: ["domain/system"]}]}], distinct: {field: "concepts", classes: [{label: "any", values: ["concepts/c1.md", "concepts/c2.md"]}]}) { total groups { values count distinct } }
		plain: groupCounts(type: "Claim", by: [{field: "kind"}]) { groups { values distinct } }
	}`, `{"data":{
		"tags":{"groups":[{"values":[["risk"]],"count":2,"distinct":2},{"values":[["decision"]],"count":1,"distinct":0}]},
		"labels":{"total":3,"groups":[{"values":[["sys"]],"count":2,"distinct":1},{"values":[[]],"count":1,"distinct":1}]},
		"plain":{"groups":[{"values":[["risk"]],"distinct":null},{"values":[["decision"]],"distinct":null}]}}}`)

	// A scope that holds records naming y and records naming nothing (as the kb
	// outline scopes by product, shared records included) must count a value
	// shared across both once; required drops the records outside it, from the
	// total too. Keyed by the raw set, b (none) and a (x, y)
	// split into two groups that both carry risk, and summing double counts it.
	requireGroupCounts(t, env, `{
		scoped: groupCounts(type: "Claim", by: [{field: "lenses", classes: [{label: "y", values: ["y"], missing: true}]}], distinct: {field: "kind"}) { groups { values count distinct } }
		split: groupCounts(type: "Claim", by: [{field: "lenses", mode: SET}], distinct: {field: "kind"}) { groups { values count distinct } }
		required: groupCounts(type: "Claim", by: [{field: "kind"}, {field: "lenses", classes: [{label: "y", values: ["y"], missing: true}], required: true}], distinct: {field: "kind"}) { total groups { values count distinct } }
	}`, `{"data":{
		"scoped":{"groups":[{"values":[["y"]],"count":2,"distinct":1},{"values":[[]],"count":1,"distinct":1}]},
		"required":{"total":2,"groups":[{"values":[["risk"],["y"]],"count":2,"distinct":1}]},
		"split":{"groups":[{"values":[[]],"count":1,"distinct":1},{"values":[["x"]],"count":1,"distinct":1},{"values":[["x","y"]],"count":1,"distinct":1}]}}}`)
}

func TestGroupCountsDateBucketsAndFilters(t *testing.T) {
	env := newGroupCountsEnv(t)

	// String date text buckets by its authored date; non-dates count as missing.
	requireGroupCounts(t, env, `{
		month: groupCounts(type: "Claim", by: [{field: "createdAt", bucket: MONTH}]) { groups { values count } }
		quarter: groupCounts(type: "Claim", by: [{field: "createdAt", bucket: QUARTER}]) { groups { values count } }
		week: groupCounts(type: "Claim", by: [{field: "recordedOn", bucket: WEEK}]) { groups { values count } }
		day: groupCounts(type: "Claim", by: [{field: "createdAt", bucket: DAY}]) { groups { values count } }
	}`, `{"data":{
		"month":{"groups":[{"values":[[]],"count":1},{"values":[["2026-10-01"]],"count":1},{"values":[["2026-11-01"]],"count":1}]},
		"quarter":{"groups":[{"values":[["2026-10-01"]],"count":2},{"values":[[]],"count":1}]},
		"week":{"groups":[{"values":[[]],"count":1},{"values":[["2026-10-26"]],"count":1},{"values":[["2026-11-02"]],"count":1}]},
		"day":{"groups":[{"values":[[]],"count":1},{"values":[["2026-10-30"]],"count":1},{"values":[["2026-11-03"]],"count":1}]}}}`)

	// Indexed filters narrow the counted records, including range filters on dates and link membership.
	requireGroupCounts(t, env, `{
		risks: groupCounts(type: "Claim", by: [{field: "createdAt", bucket: MONTH}, {field: "tags"}], filters: [{field: "kind", value: "risk"}]) { total groups { values count } }
		recent: groupCounts(type: "Claim", by: [{field: "kind"}], filters: [{field: "recordedOn", op: gt, value: "2026-11-01"}]) { total groups { values count } }
		sourced: groupCounts(type: "Claim", by: [{field: "kind"}], filters: [{field: "source", value: "sources/s1"}]) { total }
	}`, `{"data":{
		"risks":{"total":2,"groups":[{"values":[["2026-10-01"],["domain/system"]],"count":1},{"values":[["2026-11-01"],["alpha"]],"count":1},{"values":[["2026-11-01"],["domain/system"]],"count":1}]},
		"recent":{"total":1,"groups":[{"values":[["risk"]],"count":1}]},
		"sourced":{"total":1}}}`)
}

func TestGroupCountsTruncatesAndCountsRecords(t *testing.T) {
	env := newGroupCountsEnv(t)
	requireGroupCounts(t, env, `{ groupCounts(type: "Claim", by: [{field: "kind"}], first: 1) { total truncated groups { values count } } }`,
		`{"data":{"groupCounts":{"total":3,"truncated":true,"groups":[{"values":[["risk"]],"count":2}]}},
		 "extensions":{"truncated":[{"path":["groupCounts"],"returned":1,"limit":1}]}}`)

	requireGroupCounts(t, env, `{
		risks: groupCounts(type: "Claim", by: [{field: "kind"}], first: 1) { rows: groups { count } }
		allKinds: groupCounts(type: "Claim", by: [{field: "kind"}], first: 2) { groups { count } }
		records: groupCounts(type: "Claim", by: [{field: "kind"}], first: 1) { total }
	}`, `{"data":{
		"risks":{"rows":[{"count":2}]},
		"allKinds":{"groups":[{"count":2},{"count":1}]},
		"records":{"total":3}},
		"extensions":{"truncated":[{"path":["risks"],"returned":1,"limit":1}]}}`)

	// RECORD-backed embedded types group by their indexed fields.
	requireGroupCounts(t, env, `{ groupCounts(type: "Service", by: [{field: "tier"}]) { __typename total groups { __typename values count } } }`,
		`{"data":{"groupCounts":{"__typename":"GroupCountResult","total":3,"groups":[
			{"__typename":"GroupCount","values":[["core"]],"count":2},
			{"__typename":"GroupCount","values":[["edge"]],"count":1}]}}}`)
}

func TestGroupCountsErrors(t *testing.T) {
	env := newGroupCountsEnv(t)
	for name, tc := range map[string]struct{ query, want string }{
		"unknown type":    {`{ groupCounts(type: "Nope", by: [{field: "kind"}]) { total } }`, `type "Nope" has no typed root`},
		"unknown field":   {`{ groupCounts(type: "Claim", by: [{field: "nope"}]) { total } }`, `unknown field "nope" on Claim`},
		"not groupable":   {`{ groupCounts(type: "Source", by: [{field: "claims"}]) { total } }`, `field "claims" on Source is not groupable`},
		"bucket on ID":    {`{ groupCounts(type: "Service", by: [{field: "tags"}, {field: "id", bucket: DAY}]) { total } }`, `bucket DAY needs a Date, DateTime, or String field; "id" on Service is not one`},
		"bucket on Int":   {`{ groupCounts(type: "Claim", by: [{field: "priority", bucket: MONTH}]) { total } }`, `"priority" on Claim is not one`},
		"bucket on tags":  {`{ groupCounts(type: "Claim", by: [{field: "tags", bucket: MONTH}]) { total } }`, `"tags" on Claim is not one`},
		"residual filter": {`{ groupCounts(type: "Claim", by: [{field: "kind"}], filters: [{field: "kind", op: contains, value: "ri"}]) { total } }`, `filters [kind contains] cannot be evaluated from the index`},
		"unknown filter":  {`{ groupCounts(type: "Claim", by: [{field: "kind"}], filters: [{field: "nope", value: "x"}]) { total } }`, `unknown filter field "nope"`},
		"unknown also":    {`{ groupCounts(type: "Claim", by: [{field: "kind", also: ["nope"]}]) { total } }`, `unknown field "nope" on Claim`},
		"bucket on also":  {`{ groupCounts(type: "Claim", by: [{field: "createdAt", also: ["tags"], bucket: DAY}]) { total } }`, `"tags" on Claim is not one`},
		"firstClass bare": {`{ groupCounts(type: "Claim", by: [{field: "kind", firstClass: true}]) { total } }`, `firstClass on "kind" needs classes`},
	} {
		t.Run(name, func(t *testing.T) {
			_, errs := groupCountsJSON(t, env, tc.query)
			require.Len(t, errs, 1)
			require.Contains(t, errs[0].Message, tc.want)
			require.Equal(t, []string{"groupCounts"}, errs[0].Path)
		})
	}

	_, errs := Prepare(env.execSchema, `{ groupCounts(type: "Claim", by: [{field: "kind"}], first: 10001) { total } }`)
	require.Len(t, errs, 1)
	require.Contains(t, errs[0].Message, "groupCounts(...) first must be <= 10000")
}

func TestGroupCountsFragments(t *testing.T) {
	env := newGroupCountsEnv(t)
	query := `
		fragment ResultFields on GroupCountResult {
			total
			truncated
			groups {
				...RowFields
				... on GroupCount {
					__typename
					count
				}
			}
		}
		fragment RowFields on GroupCount {
			values
			distinct
		}
		query {
			groupCounts(type: "Claim", by: [{field: "kind"}], distinct: {field: "tags"}) {
				... on GroupCountResult { __typename }
				...ResultFields
			}
		}`
	requireGroupCounts(t, env, query, `{"data":{"groupCounts":{
		"__typename":"GroupCountResult",
		"total":3,
		"truncated":false,
		"groups":[
			{"__typename":"GroupCount","values":[["risk"]],"count":2,"distinct":2},
			{"__typename":"GroupCount","values":[["decision"]],"count":1,"distinct":0}
		]}}}`)
}

func TestGroupCountsWorkLimitsAndCancellation(t *testing.T) {
	env := newGroupCountsEnv(t)

	t.Run("combination limit", func(t *testing.T) {
		orig := groupCountsMaxCombinations
		groupCountsMaxCombinations = 3
		t.Cleanup(func() { groupCountsMaxCombinations = orig })

		_, errs := groupCountsJSON(t, env, `{ groupCounts(type: "Claim", by: [{field: "tags"}, {field: "lenses"}]) { total groups { values count } } }`)
		require.Len(t, errs, 1)
		require.Contains(t, errs[0].Message, "group combinations exceeded limit (3)")
		require.Equal(t, []string{"groupCounts"}, errs[0].Path)
	})

	t.Run("distinct groups limit", func(t *testing.T) {
		orig := groupCountsMaxGroups
		groupCountsMaxGroups = 1
		t.Cleanup(func() { groupCountsMaxGroups = orig })

		_, errs := groupCountsJSON(t, env, `{ groupCounts(type: "Claim", by: [{field: "kind"}]) { total groups { values count } } }`)
		require.Len(t, errs, 1)
		require.Contains(t, errs[0].Message, "distinct groups exceeded limit (1)")
		require.Equal(t, []string{"groupCounts"}, errs[0].Path)
	})

	t.Run("cancellation during counting", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, _, err := countGroups(ctx, 2, []groupKey{{}}, [][][]string{{{"a"}, {"b"}}}, groupKey{}, nil)
		require.ErrorIs(t, err, context.Canceled)
	})
}
