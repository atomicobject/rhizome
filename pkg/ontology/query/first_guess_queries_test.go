package query

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
)

const firstGuessSchema = `
interface Work { status: String }
interface Labelled { title: String! }
interface Detail implements Section & Mixed { note: String }
interface Mixed { note: String }
type Chore implements Work @node(paths: ["chores/*.md"]) { status: String @field }
type Story implements Work & Labelled @node(paths: ["stories/*.md"]) {
  status: String @field
  title: String! @field
  points: [Point!] @contains(level: H2)
}
type APIContract implements Mixed @node(paths: ["contracts/*.md"]) {
  note: String @field
  notePath: String @field(source: "owner")
}
type Point implements Detail & Section & Mixed @node(locator: EMBEDDED) { note: String @field }
`

func firstGuessEnv(t *testing.T) *queryTestEnv {
	t.Helper()
	return newCustomQueryTestEnv(t, firstGuessSchema, map[string]string{
		"chores/sweep.md":   "---\nstatus: open\n---\n# Sweep\n",
		"chores/mop.md":     "---\nstatus: done\n---\n# Mop\n",
		"chores/dust.md":    "---\nstatus: parked\n---\n# Dust\n",
		"stories/login.md":  "---\nstatus: open\n---\n# Login\n",
		"contracts/user.md": "---\nnote: v1\nowner: teams/core.md\n---\n# User\n",
	})
}

func runGuess(t *testing.T, env *queryTestEnv, text string, variables map[string]any) map[string]any {
	t.Helper()
	prepared, errs := PrepareWithVariables(env.execSchema, text, variables)
	require.Empty(t, errs)
	result := Execute(t.Context(), env.deps(nil), env.schema, prepared)
	require.Empty(t, result.Errors)
	return result.Data
}

func TestInterfaceRootsIdentifyTheirNotes(t *testing.T) {
	env := firstGuessEnv(t)
	data := runGuess(t, env, `{ work(path: "chores/sweep.md") { title path notePath ref { ref } status } }`, nil)
	row := data["work"].([]any)[0].(map[string]any)
	require.Equal(t, "Sweep", row["title"])
	require.Equal(t, "chores/sweep.md", row["path"])
	require.Equal(t, "chores/sweep.md", row["notePath"])
	require.NotEmpty(t, row["ref"].(map[string]any)["ref"])

	fields := func(name string) []string {
		var names []string
		for _, field := range env.execSchema.Schema.Types[name].Fields {
			names = append(names, field.Name)
		}
		return names
	}
	require.NotContains(t, fields("Work"), "score")
	// An authored notePath stays the author's.
	require.Equal(t, "String", env.execSchema.Schema.Types["APIContract"].Fields.ForName("notePath").Type.String())
	require.NotContains(t, fields("Mixed"), "notePath")
	require.Contains(t, fields("Mixed"), "path")

	discovery, err := DiscoverSchema(env.schema, env.execSchema, SchemaDiscoveryOptions{Map: true, Type: "Work"})
	require.NoError(t, err)
	example := discovery.Map.Types[0].Example
	require.Contains(t, example, "title")
	require.Contains(t, example, "ref {")
	runGuess(t, env, example, nil)
}

func TestNotePathWorksOnNoteTypes(t *testing.T) {
	env := firstGuessEnv(t)
	data := runGuess(t, env, `{
  chore(path: "chores/sweep.md") { notePath path }
  aPIContract(path: "contracts/user.md") { notePath path }
}`, nil)
	require.Equal(t, map[string]any{"notePath": "chores/sweep.md", "path": "chores/sweep.md"}, data["chore"].([]any)[0])
	require.Equal(t, map[string]any{"notePath": "teams/core.md", "path": "contracts/user.md"}, data["aPIContract"].([]any)[0])

	env = newCustomQueryTestEnv(t, `type Chore @node(paths: ["chores/*.md"]) { status: String }`, map[string]string{"chores/a.md": "# A\n", "loose.md": "# Loose\n"})
	data = runGuess(t, env, `{ typed: note(path: "chores/a.md") { notePath } loose: note(path: "loose.md") { notePath } }`, nil)
	require.Equal(t, "chores/a.md", data["typed"].(map[string]any)["notePath"])
	require.Equal(t, "loose.md", data["loose"].(map[string]any)["notePath"])
}

func TestFiltersAcceptOneObjectAndAListInValue(t *testing.T) {
	env := firstGuessEnv(t)
	for name, test := range map[string]struct {
		query     string
		variables map[string]any
		want      int
	}{
		"one object":            {`{ chore(filters: {field: "status", op: eq, value: "open"}) { path } }`, nil, 1},
		"in with value":         {`{ chore(filters: [{field: "status", op: in, value: ["open", "done"]}]) { path } }`, nil, 2},
		"in with null values":   {`{ chore(filters: [{field: "status", op: in, value: ["open", "done"], values: null}]) { path } }`, nil, 2},
		"in with one value":     {`{ chore(filters: {field: "status", op: in, value: "open"}) { path } }`, nil, 1},
		"in with values":        {`{ chore(filters: [{field: "status", op: in, values: ["open"]}]) { path } }`, nil, 1},
		"variable filters":      {`query($f: [FieldFilterInput!]) { chore(filters: $f) { path } }`, map[string]any{"f": map[string]any{"field": "status", "op": "in", "value": []any{"open", "done"}}}, 2},
		"variable value":        {`query($v: [String!]) { chore(filters: {field: "status", op: in, value: $v}) { path } }`, map[string]any{"v": []any{"open", "done"}}, 2},
		"one variable filter":   {`query($f: FieldFilterInput!) { chore(filters: [$f]) { path } }`, map[string]any{"f": map[string]any{"field": "status", "op": "in", "value": []any{"open"}}}, 1},
		"no filters at all":     {`{ chore { path } }`, nil, 3},
		"a null filters value":  {`query($f: [FieldFilterInput!]) { chore(filters: $f) { path } }`, map[string]any{"f": nil}, 3},
		"a single sort as well": {`{ chore(sort: {field: "status"}) { path } }`, nil, 3},
	} {
		t.Run(name, func(t *testing.T) {
			require.Len(t, runGuess(t, env, test.query, test.variables)["chore"], test.want)
		})
	}
}

func TestQueryErrorsNameWhatExists(t *testing.T) {
	env := firstGuessEnv(t)
	for root, want := range map[string]string{
		"chores": "chore", "Chore": "chore", "Chores": "chore", "stories": "story", "Stories": "story",
		"apiContract": "aPIContract", "APIContract": "aPIContract", "apiContracts": "aPIContract", "api_contract": "aPIContract",
	} {
		_, errs := Prepare(env.execSchema, `{ `+root+` { path } }`)
		require.NotEmpty(t, errs, root)
		require.Contains(t, errs[0].Message, `Did you mean "`+want+`"`, root)
	}

	for query, want := range map[string]string{
		`{ chore(where: {status: "open"}) { path } }`:              `chore takes path, find, property, semantic, text, first, offset, filters, sort.`,
		`{ chore(filters: {status: {neq: "done"}}) { path } }`:     `FieldFilterInput takes {field: String!, op: FieldFilterOperator, value: String, values: [String!]}.`,
		`{ groupCounts(type: "Chore", by: ["status"]) { total } }`: `GroupKeyInput takes {field: String!, `,
	} {
		_, errs := Prepare(env.execSchema, query)
		require.NotEmpty(t, errs, query)
		messages := fmt.Sprint(errs)
		require.Equal(t, 1, strings.Count(messages, want), messages)
	}

	prepared, errs := Prepare(env.execSchema, `{ chore(filters: {field: "stage", value: "open"}) { path } }`)
	require.Empty(t, errs)
	result := Execute(t.Context(), env.deps(nil), env.schema, prepared)
	require.NotEmpty(t, result.Errors)
	require.Contains(t, result.Errors[0].Message, `unknown filter field "stage"; available fields: `)
	require.Contains(t, result.Errors[0].Message, "status")
}

func TestTypenameAndIntrospectionSitBesideOtherRoots(t *testing.T) {
	env := firstGuessEnv(t)
	data := runGuess(t, env, `{
  __typename
  __type(name: "Chore") { name fields { name } }
  __schema { queryType { name } }
  chore(path: "chores/sweep.md") { __typename }
  groupCounts(type: "Chore", by: [{field: "status"}]) { __typename total groups { __typename count } }
}`, nil)
	require.Equal(t, "Query", data["__typename"])
	require.Equal(t, "Chore", data["__type"].(map[string]any)["name"])
	require.Equal(t, "Query", data["__schema"].(map[string]any)["queryType"].(map[string]any)["name"])
	require.Equal(t, "Chore", data["chore"].([]any)[0].(map[string]any)["__typename"])
	require.NotEmpty(t, data["groupCounts"].(map[string]any)["__typename"])
}

func TestTypenameAnswersOnEveryObject(t *testing.T) {
	env := newQueryTestEnv(t)
	types := env.execSchema.Schema.Types
	// objects selects __typename under every object field that needs no argument.
	var objects func(def *ast.Definition, depth int) string
	objects = func(def *ast.Definition, depth int) string {
		text := " __typename"
		for _, field := range def.Fields {
			child := types[field.Type.Name()]
			needsArgument := slices.ContainsFunc(field.Arguments, func(arg *ast.ArgumentDefinition) bool {
				return arg.Type.NonNull && arg.DefaultValue == nil
			})
			if depth > 0 && !needsArgument && child.IsCompositeType() && !strings.HasPrefix(field.Name, "__") {
				text += " " + field.Name + " {" + objects(child, depth-1) + " }"
			}
		}
		return text
	}
	seen := map[string]bool{}
	var check func(path string, value any)
	check = func(path string, value any) {
		switch value := value.(type) {
		case []any:
			for _, item := range value {
				check(path, item)
			}
		case map[string]any:
			name, _ := value["__typename"].(string)
			require.NotEmpty(t, name, path)
			seen[name] = true
			for key, child := range value {
				check(path+"."+key, child)
			}
		}
	}
	for _, root := range []string{
		`project { %s }`, `decision { %s }`, `note(path: "notes/projects/roadmap-refresh.md") { %s }`,
		`validation { %s }`, `ontology { %s }`, `code { %s }`, `search(query: ["cache"]) { %s }`, `notes(type: "Project") { %s }`, `similarNodes(type: "Project") { %s }`, `resolve(ref: "notes/projects/roadmap-refresh.md") { %s }`,
	} {
		name := root[:strings.IndexAny(root, " (")]
		field := env.execSchema.Schema.Query.Fields.ForName(name)
		require.NotNil(t, field, name)
		data := runGuess(t, env, "{ "+fmt.Sprintf(root, objects(types[field.Type.Name()], 3))+" }", nil)
		check(name, data[name])
	}
	require.Greater(t, len(seen), 40, "the queries must reach most result types")
}

func TestOneSemanticRootFailsAlone(t *testing.T) {
	env := firstGuessEnv(t)
	prepared, errs := Prepare(env.execSchema, `{ chore { path } story(semantic: ["signing in"]) { path } }`)
	require.Empty(t, errs)
	deps := env.deps(nil)
	deps.SemanticErr = errors.New("note embeddings not enabled")
	result := Execute(t.Context(), deps, env.schema, prepared)
	require.Len(t, result.Data["chore"], 3)
	require.Len(t, result.Errors, 1)
	require.Contains(t, result.Errors[0].Message, "semantic search is unavailable: note embeddings not enabled")
	require.Contains(t, result.Errors[0].Message, "text:")
}

// An operator held in a variable is not the operator the variable is named for.
func TestFilterOperatorVariableKeepsItsValue(t *testing.T) {
	env := firstGuessEnv(t)
	prepared, errs := PrepareWithOptions(env.execSchema, `query($in: FieldFilterOperator) { chore(filters: [{field: "status", op: $in, value: "open"}]) { path } }`,
		PrepareOptions{Variables: map[string]any{"in": "eq"}})
	require.Empty(t, errs)
	result := Execute(t.Context(), env.deps(nil), env.schema, prepared)
	require.Empty(t, result.Errors)
	require.Len(t, result.Data["chore"], 1)

	open := runGuess(t, env, `query($op: FieldFilterOperator!) { chore(filters: {field: "status", op: $op, value: "open"}) { path } }`, map[string]any{"op": "IN"})
	require.Len(t, open["chore"], 1)
	open = runGuess(t, env, `query($op: FieldFilterOperator! = in) { chore(filters: {field: "status", op: $op, value: "open"}) { path } }`, nil)
	require.Len(t, open["chore"], 1)
}

func TestQueriesReadAFieldByItsStoredKeyAndEnumsInAnyCase(t *testing.T) {
	env := newCustomQueryTestEnv(t, `type Talk @node(paths: ["talks/*.md"]) {
  recordedDate: String @field(sources: ["sourceDate", "date"])
  lead: String @field(source: "owner")
  backup: String @field(source: "owner")
  next: Talk @link(source: "followup")
}`, map[string]string{"talks/a.md": "---\nsourceDate: \"2026-03-05\"\nowner: Sam\nfollowup: \"[[talks/b]]\"\n---\n# A\n", "talks/b.md": "---\nsourceDate: \"2026-03-03\"\n---\n# B\n"})
	data := runGuess(t, env, `{ talk(sort: {field: "recordedDate", direction: DESC}) { sourceDate day: date recordedDate } }`, nil)
	require.Equal(t, map[string]any{"sourceDate": "2026-03-05", "day": "2026-03-05", "recordedDate": "2026-03-05"}, data["talk"].([]any)[0])
	data = runGuess(t, env, `{ talk(path: "talks/a.md") { followup { sourceDate } } }`, nil)
	require.Equal(t, map[string]any{"followup": map[string]any{"sourceDate": "2026-03-03"}}, data["talk"].([]any)[0])

	data = runGuess(t, env, `query($f: [FieldFilterInput!]) { talk(filters: $f) { path } }`,
		map[string]any{"f": []any{map[string]any{"field": "recordedDate", "op": "IN", "value": []any{"2026-03-03"}}}})
	require.Equal(t, []any{map[string]any{"path": "talks/b.md"}}, data["talk"])

	_, errs := Prepare(env.execSchema, `{ talk { owner } }`)
	require.Len(t, errs, 1, "two fields share this key, so neither is chosen")
	require.Contains(t, errs[0].Message, `Cannot query field "owner"`)
}
