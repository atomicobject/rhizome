package query

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRecordSortExcludesNullAndContainersWhileKeepingEmptyString(t *testing.T) {
	const schema = `type Host @node(default: true) {
  title: String
}
type Service @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["data/*.yaml"], select: "services", key: { field: "id" }, title: ["name", "id"], space: "svc", logicalKind: "service") {
  id: ID @field(path: "id")
  name: String @field(path: "name")
  status: String @field(path: "status")
  size: Int @field(path: "size")
  since: Date @field(path: "since")
  labels: [String!] @field(path: "labels")
}`
	env := newConfiguredQueryTestEnv(t, schema, map[string]string{
		"host.md": "---\ntitle: Host\n---\n",
		"data/services.yaml": `services:
  - id: pay
    name: Pay
    status: ready
    size: 0
    since: 2025-12-31
    labels: [b, a]
  - id: emoji
    name: "🎉 done"
    status: ready
    size: -7
    since: yesterday
    labels: [1, ~]
  - id: empty
    name: ""
    status: ready
    size: ""
    since: 2026-02-28
    labels: ["", z]
  - id: nullA
    name: ~
    status: ready
    size: ~
    since: ~
    labels: []
  - id: mapping
    name: {er: 1}
    status: ready
    size: {er: 1}
    labels: [~]
  - id: emptyArr
    name: []
    status: ready
    labels: ~
  - id: missing
    status: ready
`,
	}, []string{"*.md", "data/*.yaml"})

	execIDsWithDeps := func(t *testing.T, deps Deps, queryText string) ([]string, []map[string]any) {
		t.Helper()
		q, errs := Prepare(env.execSchema, queryText)
		require.Empty(t, errs, queryText)
		res := Execute(context.Background(), deps, env.schema, q)
		require.Empty(t, res.Errors, queryText)
		raw := res.Data["service"].([]any)
		ids := make([]string, 0, len(raw))
		rows := make([]map[string]any, 0, len(raw))
		for _, item := range raw {
			row := item.(map[string]any)
			ids = append(ids, row["id"].(string))
			rows = append(rows, row)
		}
		return ids, rows
	}
	execIDs := func(t *testing.T, queryText string) ([]string, []map[string]any) {
		return execIDsWithDeps(t, env.deps(nil), queryText)
	}

	// Capture SQL's deterministic tie-break order (note_path, start_byte, node_id)
	// so every sort assertion verifies exact tie-break agreement across paths.
	baseOrder, _ := execIDs(t, `{ service { id } }`)
	tieOrder := func(subset ...string) []string {
		allowed := make(map[string]bool, len(subset))
		for _, id := range subset {
			allowed[id] = true
		}
		out := make([]string, 0, len(subset))
		for _, id := range baseOrder {
			if allowed[id] {
				out = append(out, id)
			}
		}
		require.Len(t, out, len(subset))
		return out
	}

	// Negative control: GraphQL selection and exists agree on null vs explicit "".
	ids, rows := execIDs(t, `{ service(sort: [{field: "id"}]) { id name } }`)
	require.Equal(t, []string{"emoji", "empty", "emptyArr", "mapping", "missing", "nullA", "pay"}, ids)
	byID := map[string]any{}
	for _, row := range rows {
		byID[row["id"].(string)] = row["name"]
	}
	require.Equal(t, "", byID["empty"])
	require.Equal(t, "Pay", byID["pay"])
	require.Equal(t, "🎉 done", byID["emoji"])
	require.Nil(t, byID["nullA"])
	require.Nil(t, byID["mapping"])
	require.Nil(t, byID["emptyArr"])
	require.Nil(t, byID["missing"])

	existsIDs, _ := execIDs(t, `{ service(filters: [{field: "name", op: exists}], sort: [{field: "id"}]) { id } }`)
	require.NotContains(t, existsIDs, "nullA")
	require.NotContains(t, existsIDs, "missing")
	require.Contains(t, existsIDs, "empty")
	require.Contains(t, existsIDs, "pay")
	require.Contains(t, existsIDs, "emoji")

	// Direct SQL sort, residual secondary-sort, residual text selector, and
	// overlay/projection-backed residual sort must all place explicit "" first
	// in ASC, non-empty values next, and null/object/empty-array/missing last
	// in SQL's (note_path, start_byte, node_id) tie-break order.
	nullTail := tieOrder("nullA", "mapping", "emptyArr", "missing")
	wantAsc := append([]string{"empty", "pay", "emoji"}, nullTail...)
	wantDesc := append([]string{"emoji", "pay", "empty"}, nullTail...)
	overlayDeps := func() Deps {
		deps := env.deps(nil)
		deps.ReadOverlay = &ReadOverlay{
			SourceFormat:         "markdown",
			UpdatedContentByPath: map[string]string{"host.md": "---\ntitle: Updated Host\n---\n"},
			Status:               "dirty",
		}
		return deps
	}
	for _, tc := range []struct {
		dir  string
		want []string
	}{
		{"asc", wantAsc},
		{"desc", wantDesc},
	} {
		for _, variant := range []struct {
			name string
			args string
			deps func() Deps
		}{
			{"direct", fmt.Sprintf(`sort: [{field: "name", direction: %s}]`, tc.dir), func() Deps { return env.deps(nil) }},
			{"residual_secondary_list", fmt.Sprintf(`sort: [{field: "name", direction: %s}, {field: "labels"}]`, tc.dir), func() Deps { return env.deps(nil) }},
			{"residual_text", fmt.Sprintf(`text: "ready", sort: [{field: "name", direction: %s}]`, tc.dir), func() Deps { return env.deps(nil) }},
			{"overlay_direct", fmt.Sprintf(`sort: [{field: "name", direction: %s}]`, tc.dir), overlayDeps},
			{"overlay_residual_projection", fmt.Sprintf(`sort: [{field: "name", direction: %s}, {field: "labels"}]`, tc.dir), overlayDeps},
		} {
			t.Run("name/"+tc.dir+"/"+variant.name, func(t *testing.T) {
				got, _ := execIDsWithDeps(t, variant.deps(), `{ service(`+variant.args+`) { id name } }`)
				require.Equal(t, tc.want, got)
			})
		}

		// Paging across the direct SQL boundary must match the full ordered list.
		t.Run("name/"+tc.dir+"/paged", func(t *testing.T) {
			var paged []string
			for offset := 0; offset < len(tc.want); offset += 2 {
				got, _ := execIDs(t, fmt.Sprintf(`{ service(sort: [{field: "name", direction: %s}], first: 2, offset: %d) { id } }`, tc.dir, offset))
				paged = append(paged, got...)
			}
			require.Equal(t, tc.want, paged)
		})
	}

	// Declared secondary sort breaks ties among missing/null values before SQL tie-breaks.
	for _, variant := range []struct {
		name string
		args string
	}{
		{"direct", `sort: [{field: "name", direction: asc}, {field: "id", direction: desc}]`},
		{"residual_text", `text: "ready", sort: [{field: "name", direction: asc}, {field: "id", direction: desc}]`},
	} {
		t.Run("tiebreak_secondary/"+variant.name, func(t *testing.T) {
			got, _ := execIDs(t, `{ service(`+variant.args+`) { id } }`)
			require.Equal(t, []string{"empty", "pay", "emoji", "nullA", "missing", "mapping", "emptyArr"}, got)
		})
	}

	// List field sort (always residual): min in ASC, max in DESC, empty/null arrays last.
	t.Run("list_labels/asc", func(t *testing.T) {
		got, _ := execIDs(t, `{ service(sort: [{field: "labels", direction: asc}]) { id } }`)
		require.Equal(t, append([]string{"empty", "emoji", "pay"}, nullTail...), got)
	})
	t.Run("list_labels/desc", func(t *testing.T) {
		got, _ := execIDs(t, `{ service(sort: [{field: "labels", direction: desc}]) { id } }`)
		require.Equal(t, append([]string{"empty", "pay", "emoji"}, nullTail...), got)
	})
	t.Run("list_labels/overlay_projection_asc", func(t *testing.T) {
		got, _ := execIDsWithDeps(t, overlayDeps(), `{ service(sort: [{field: "labels", direction: asc}]) { id } }`)
		require.Equal(t, append([]string{"empty", "emoji", "pay"}, nullTail...), got)
	})

	// Typed Int and Date negative controls: nulls, empty strings, mappings, invalid dates last.
	sizeNullTail := tieOrder("empty", "nullA", "mapping", "emptyArr", "missing")
	sinceNullTail := tieOrder("emoji", "nullA", "mapping", "emptyArr", "missing")
	for _, variant := range []struct {
		name string
		args string
		want []string
	}{
		{"size_direct_asc", `sort: [{field: "size", direction: asc}]`, append([]string{"emoji", "pay"}, sizeNullTail...)},
		{"size_residual_asc", `text: "ready", sort: [{field: "size", direction: asc}]`, append([]string{"emoji", "pay"}, sizeNullTail...)},
		{"since_direct_asc", `sort: [{field: "since", direction: asc}]`, append([]string{"pay", "empty"}, sinceNullTail...)},
		{"since_residual_asc", `text: "ready", sort: [{field: "since", direction: asc}]`, append([]string{"pay", "empty"}, sinceNullTail...)},
	} {
		t.Run(variant.name, func(t *testing.T) {
			got, _ := execIDs(t, `{ service(`+variant.args+`) { id } }`)
			require.Equal(t, variant.want, got)
		})
	}
}

func TestPathScalarSortExcludesMappingAndPreservesLists(t *testing.T) {
	const schema = `type Project @node(paths: ["projects/*.md"]) {
  title: String!
  deep: String @field(path: "meta.deep")
}`
	env := newCustomQueryTestEnv(t, schema, map[string]string{
		"projects/a-missing.md": "---\ntitle: Project\n---\n",
		"projects/b-list.md":    "---\ntitle: Project\nmeta: {deep: [a, z]}\n---\n",
		"projects/c-mapping.md": "---\ntitle: Project\nmeta: {deep: {er: 1}}\n---\n",
		"projects/d-scalar.md":  "---\ntitle: Project\nmeta: {deep: m}\n---\n",
		"projects/e-null.md":    "---\ntitle: Project\nmeta: {deep: null}\n---\n",
		"projects/f-mixed.md":   "---\ntitle: Project\nmeta: {deep: ['123', {er: 1}]}\n---\n",
	})

	for _, tc := range []struct {
		dir  string
		want []string
	}{
		{"asc", []string{"projects/b-list.md", "projects/d-scalar.md", "projects/a-missing.md", "projects/c-mapping.md", "projects/e-null.md", "projects/f-mixed.md"}},
		{"desc", []string{"projects/b-list.md", "projects/d-scalar.md", "projects/a-missing.md", "projects/c-mapping.md", "projects/e-null.md", "projects/f-mixed.md"}},
	} {
		for _, prefix := range []string{"", `find: "Project", `, `property: {name: "title", value: "Project"}, `} {
			for _, extraSort := range []string{"", `, {field: "ref"}`} {
				name := fmt.Sprintf("%s/%s%s", tc.dir, prefix, extraSort)
				t.Run(name, func(t *testing.T) {
					q, errs := Prepare(env.execSchema, fmt.Sprintf(`{ project(%ssort: [{field: "deep", direction: %s}%s]) { path } }`, prefix, tc.dir, extraSort))
					require.Empty(t, errs)
					for _, staged := range []bool{false, true} {
						deps := env.deps(nil)
						if staged {
							deps.ReadOverlay = &ReadOverlay{
								SourceFormat: "markdown",
								UpdatedContentByPath: map[string]string{
									"projects/c-mapping.md": "---\ntitle: Project\nmeta: {deep: {er: 2}}\n---\n",
								},
								Status: "dirty",
							}
						}
						res := Execute(context.Background(), deps, env.schema, q)
						require.Empty(t, res.Errors, "staged=%t", staged)
						raw := res.Data["project"].([]any)
						got := make([]string, 0, len(raw))
						for _, item := range raw {
							got = append(got, item.(map[string]any)["path"].(string))
						}
						require.Equal(t, tc.want, got, "staged=%t", staged)
					}
				})
			}
		}
	}
}
