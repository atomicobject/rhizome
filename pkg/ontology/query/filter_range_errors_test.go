package query

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRootFiltersRejectMalformedTypedRangeBounds(t *testing.T) {
	const schema = `
interface WorkItem {
  due: Date
  rank: Int
}
type Task implements WorkItem @node(paths: ["notes/*.md"]) {
  due: Date @field
  at: DateTime @field
  rank: Int @field
  score: Float @field
  ready: Boolean @field
  label: String @field
  ranks: [Int!] @field
}
type TaskItem implements Section @node(locator: EMBEDDED)
  @source(shape: CHECKBOX_ITEM, marker: "#task-item") {
  due: Date @field
  rank: Int @field
}
`
	notes := map[string]string{
		"notes/A.md": "---\ntype: Task\ntitle: Task A\ndue: 2025-01-11\nat: 2025-01-11T08:00:00Z\nrank: 1\nscore: 1.5\nready: false\nlabel: \"10\"\nranks: [1, 2]\n---\n# A\n",
		"notes/B.md": "---\ntype: Task\ntitle: Task B\ndue: 2028-04-29\nat: 2028-04-29T12:30:00+02:00\nrank: 99\nscore: 9.5\nready: true\nlabel: \"3\"\nranks: [50]\n---\n# B\n",
		"notes/C.md": "---\ntype: Task\ntitle: Task C\ndue: 2026-03-20\nat: 2026-03-20\nrank: 5\nscore: 5.0\nready: true\nlabel: \"2\"\nranks: [5]\n---\n# C\n",
		"notes/D.md": "---\ntype: Task\ntitle: Task D\ndue: \"2025-02-30\"\nrank: \"lots\"\n---\n# D\n",
		"items/list.md": "# Items\n\n" +
			"- [ ] One #task-item\n  due:: 2025-01-11\n  rank:: 1\n  ^one\n\n" +
			"- [ ] Two #task-item\n  due:: 2028-04-29\n  rank:: 99\n  ^two\n",
	}
	env := newCustomQueryTestEnv(t, schema, notes)
	emptyEnv := newCustomQueryTestEnv(t, schema, map[string]string{})

	run := func(t *testing.T, target *queryTestEnv, raw string, overlay *ReadOverlay) Result {
		t.Helper()
		prepared, errs := Prepare(target.execSchema, raw)
		require.Empty(t, errs, raw)
		deps := target.deps(nil)
		deps.ReadOverlay = overlay
		return Execute(context.Background(), deps, target.schema, prepared)
	}

	t.Run("rejects malformed bounds before returning any result", func(t *testing.T) {
		for _, tc := range []struct {
			name, filter, want string
		}{
			{"date natural language", `{field: "due", op: lte, value: "next week"}`, `Task: filter "due" lte needs a valid Date bound`},
			{"date impossible calendar", `{field: "due", op: lte, value: "2025-02-30"}`, `Task: filter "due" lte needs a valid Date bound`},
			{"date blank", `{field: "due", op: gte, value: ""}`, `Task: filter "due" gte needs a valid Date bound`},
			{"date omitted value", `{field: "due", op: lt}`, `Task: filter "due" lt needs a valid Date bound`},
			{"date timestamp", `{field: "due", op: gt, value: "2026-03-20T00:00:00Z"}`, `Task: filter "due" gt needs a valid Date bound`},
			{"datetime natural language", `{field: "at", op: lte, value: "next week"}`, `Task: filter "at" lte needs a valid DateTime bound`},
			{"datetime month", `{field: "at", op: gt, value: "2026-03"}`, `Task: filter "at" gt needs a valid DateTime bound`},
			{"int text", `{field: "rank", op: lte, value: "lots"}`, `Task: filter "rank" lte needs a valid Int bound`},
			{"int float", `{field: "rank", op: gt, value: "1.5"}`, `Task: filter "rank" gt needs a valid Int bound`},
			{"int inf", `{field: "rank", op: lt, value: "+Inf"}`, `Task: filter "rank" lt needs a valid Int bound`},
			{"int list text", `{field: "ranks", op: gte, value: "lots"}`, `Task: filter "ranks" gte needs a valid Int bound`},
			{"float text", `{field: "score", op: lte, value: "lots"}`, `Task: filter "score" lte needs a valid Float bound`},
			{"float nan", `{field: "score", op: lte, value: "NaN"}`, `Task: filter "score" lte needs a valid Float bound`},
			{"boolean text", `{field: "ready", op: lte, value: "maybe"}`, `Task: filter "ready" lte needs a valid Boolean bound`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				queries := []struct {
					label string
					env   *queryTestEnv
					q     string
				}{
					{"indexed", env, fmt.Sprintf(`{ task(filters: [%s]) { path rank due } }`, tc.filter)},
					{"capped", env, fmt.Sprintf(`{ task(first: 1, filters: [%s]) { path } }`, tc.filter)},
					{"empty", emptyEnv, fmt.Sprintf(`{ task(filters: [%s]) { path } }`, tc.filter)},
					{"path-scoped", env, fmt.Sprintf(`{ task(path: "notes/A.md", filters: [%s]) { path } }`, tc.filter)},
					{"path-offset", env, fmt.Sprintf(`{ task(path: "notes/A.md", offset: 1, filters: [%s]) { path } }`, tc.filter)},
					{"path-missing", env, fmt.Sprintf(`{ task(path: "notes/missing.md", filters: [%s]) { path } }`, tc.filter)},
					{"find-residual", env, fmt.Sprintf(`{ task(find: "Task", filters: [%s]) { path } }`, tc.filter)},
					{"property-residual", env, fmt.Sprintf(`{ task(property: {name: "title", value: "Task A"}, filters: [%s]) { path } }`, tc.filter)},
					{"text-residual", env, fmt.Sprintf(`{ task(text: "A", filters: [%s]) { path } }`, tc.filter)},
					{"groupCounts", env, fmt.Sprintf(`{ groupCounts(type: "Task", by: [{field: "label"}], filters: [%s]) { total } }`, tc.filter)},
					{"groupCounts-empty", emptyEnv, fmt.Sprintf(`{ groupCounts(type: "Task", by: [{field: "label"}], filters: [%s]) { total } }`, tc.filter)},
					{"similarNodes", env, fmt.Sprintf(`{ similarNodes(type: "Task", filters: [%s]) { seedCount } }`, tc.filter)},
				}
				for _, entry := range queries {
					res := run(t, entry.env, entry.q, nil)
					require.NotEmpty(t, res.Errors, "%s: %s", entry.label, entry.q)
					require.Contains(t, res.Errors[0].Message, tc.want, "%s", entry.label)
					require.Empty(t, res.Data, "%s must not return partial root data", entry.label)
				}
			})
		}
	})

	t.Run("rejects malformed bounds across overlays, embedded roots, interfaces, and queryPlan", func(t *testing.T) {
		overlay := &ReadOverlay{
			SourceFormat:         "markdown",
			UpdatedContentByPath: map[string]string{"notes/A.md": notes["notes/A.md"] + "\nEdited.\n"},
			Status:               "dirty",
		}
		for _, tc := range []struct {
			name, q, want string
			target        *queryTestEnv
			overlay       *ReadOverlay
		}{
			{"overlay", `{ task(filters: [{field: "due", op: lte, value: "next week"}]) { path } }`, `Task: filter "due" lte needs a valid Date bound`, env, overlay},
			{"embedded", `{ taskItem(filters: [{field: "due", op: lte, value: "next week"}]) { path } }`, `TaskItem: filter "due" lte needs a valid Date bound`, env, nil},
			{"embedded-empty", `{ taskItem(filters: [{field: "rank", op: lte, value: "lots"}]) { path } }`, `TaskItem: filter "rank" lte needs a valid Int bound`, emptyEnv, nil},
			{"interface", `{ workItem(filters: [{field: "due", op: lte, value: "next week"}]) { ... on NoteNode { path } } }`, `WorkItem: filter "due" lte needs a valid Date bound`, env, nil},
			{"interface-empty", `{ workItem(filters: [{field: "rank", op: gt, value: "lots"}]) { ... on NoteNode { path } } }`, `WorkItem: filter "rank" gt needs a valid Int bound`, emptyEnv, nil},
			{"interface-groupCounts", `{ groupCounts(type: "WorkItem", by: [{field: "due"}], filters: [{field: "due", op: lte, value: "2025-02-30"}]) { total } }`, `WorkItem: filter "due" lte needs a valid Date bound`, env, nil},
		} {
			res := run(t, tc.target, tc.q, tc.overlay)
			require.NotEmpty(t, res.Errors, tc.name)
			require.Contains(t, res.Errors[0].Message, tc.want, tc.name)
			require.Empty(t, res.Data, tc.name)
		}

		planRes := run(t, env, `{ ontology { queryPlan(type: "Task", filters: [{field: "due", op: lte, value: "next week"}]) { execution pushedFilters residualFilters warnings { code message } } } }`, nil)
		require.Empty(t, planRes.Errors)
		qp := planRes.Data["ontology"].(map[string]any)["queryPlan"].(map[string]any)
		require.Equal(t, "projection_fallback", qp["execution"])
		require.Empty(t, qp["pushedFilters"])
		require.Empty(t, qp["residualFilters"])
		warnings := qp["warnings"].([]any)
		var codes []string
		for _, item := range warnings {
			codes = append(codes, item.(map[string]any)["code"].(string))
		}
		require.Contains(t, codes, "invalid_range_bound")
	})

	t.Run("preserves valid typed ranges, text ordering, and raw equality", func(t *testing.T) {
		for _, tc := range []struct {
			name, q string
			paths   []string
		}{
			{"date iso", `{ task(filters: [{field: "due", op: lte, value: "2026-03-20"}], sort: [{field: "path"}]) { path } }`, []string{"notes/A.md", "notes/C.md"}},
			{"date slash", `{ task(filters: [{field: "due", op: lte, value: "2026/03/20"}], sort: [{field: "path"}]) { path } }`, []string{"notes/A.md", "notes/C.md"}},
			{"datetime space", `{ task(filters: [{field: "at", op: lte, value: "2026-03-20 09:00"}], sort: [{field: "path"}]) { path } }`, []string{"notes/A.md", "notes/C.md"}},
			// A date bounds a DateTime at midnight UTC, the instant C's authored date has.
			{"datetime from date", `{ task(filters: [{field: "at", op: gte, value: "2026-03-20"}], sort: [{field: "path"}]) { path } }`, []string{"notes/B.md", "notes/C.md"}},
			{"datetime after date", `{ task(filters: [{field: "at", op: gt, value: "2026/03/20"}], sort: [{field: "path"}]) { path } }`, []string{"notes/B.md"}},
			{"datetime before date residual", `{ task(find: "Task", filters: [{field: "at", op: lt, value: "2026-03-20"}], sort: [{field: "path"}]) { path } }`, []string{"notes/A.md"}},
			{"int valid", `{ task(filters: [{field: "rank", op: lte, value: "5"}], sort: [{field: "path"}]) { path } }`, []string{"notes/A.md", "notes/C.md"}},
			{"float inf", `{ task(filters: [{field: "score", op: lt, value: "+Inf"}], sort: [{field: "path"}]) { path } }`, []string{"notes/A.md", "notes/B.md", "notes/C.md"}},
			{"string text ordering", `{ task(filters: [{field: "label", op: lt, value: "2"}], sort: [{field: "path"}]) { path } }`, []string{"notes/A.md"}},
			{"path text ordering", `{ task(filters: [{field: "path", op: lt, value: "notes/C.md"}], sort: [{field: "path"}]) { path } }`, []string{"notes/A.md", "notes/B.md"}},
			{"raw date equality", `{ task(filters: [{field: "due", op: eq, value: "2025-02-30"}]) { path } }`, []string{"notes/D.md"}},
			{"raw int equality", `{ task(filters: [{field: "rank", op: eq, value: "lots"}]) { path } }`, []string{"notes/D.md"}},
			{"raw date in", `{ task(filters: [{field: "due", op: in, values: ["2025-02-30", "2025-01-11"]}], sort: [{field: "path"}]) { path } }`, []string{"notes/A.md", "notes/D.md"}},
		} {
			res := run(t, env, tc.q, nil)
			require.Empty(t, res.Errors, tc.name)
			rows := res.Data["task"].([]any)
			got := make([]string, 0, len(rows))
			for _, row := range rows {
				got = append(got, row.(map[string]any)["path"].(string))
			}
			require.Equal(t, tc.paths, got, tc.name)
		}
	})
}
