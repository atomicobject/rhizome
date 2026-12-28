package query

import (
	"context"
	"fmt"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestExecute_OntologyRuntimeQueryPlanSupportsNoteRoots(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type Person @node(paths: ["people/**/*.md"]) {
  name: String! @field
}
`, map[string]string{
		"people/alice.md": `---
type: Person
name: Alice
---
# Alice
`,
	})

	prepared, errs := Prepare(env.execSchema, `{
  ontology {
    queryPlan(
      type: "Person"
      filters: [{ field: "name", op: eq, value: "Alice" }]
      select: ["title", "name"]
    ) {
      execution
      projection
      pushedFilters
      warnings { code }
    }
  }
}`)
	require.Empty(t, errs)
	result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
	require.Empty(t, result.Errors)
	plan := result.Data["ontology"].(map[string]any)["queryPlan"].(map[string]any)
	require.Equal(t, "indexed", plan["execution"])
	require.Equal(t, "not_required", plan["projection"])
	require.Equal(t, []any{"name eq"}, plan["pushedFilters"])
	require.NotContains(t, warningCodes(plan["warnings"].([]any)), "non_embedded_root")
}

func TestExecute_OntologyRuntimeQueryPlanRejectsUnknownConcreteFilters(t *testing.T) {
	env := newQueryTestEnv(t)
	for _, tc := range []struct{ typeName, root, field string }{
		{"Project", "project", "residualSort"},
		{"Team", "team", "residualFilters"},
	} {
		t.Run(tc.typeName, func(t *testing.T) {
			filters := fmt.Sprintf(`[{field: %q}]`, tc.field)
			prepared, errs := Prepare(env.execSchema, fmt.Sprintf(`{ %s(filters: %s) { path } }`, tc.root, filters))
			require.Empty(t, errs)
			result := Execute(t.Context(), env.deps(nil), env.schema, prepared)
			require.Len(t, result.Errors, 1)
			require.Contains(t, result.Errors[0].Message, fmt.Sprintf(`unknown filter field %q`, tc.field))

			data := runGuess(t, env, fmt.Sprintf(`{
  ontology {
    queryPlan(type: %q, filters: %s) {
      execution pushedFilters residualFilters warnings { code message }
    }
  }
}`, tc.typeName, filters), nil)
			plan := data["ontology"].(map[string]any)["queryPlan"].(map[string]any)
			require.Equal(t, "projection_fallback", plan["execution"])
			require.Empty(t, plan["pushedFilters"])
			require.Empty(t, plan["residualFilters"])
			require.Equal(t, []any{map[string]any{
				"code":    "unsupported_root_constraint",
				"message": result.Errors[0].Message,
			}}, plan["warnings"])
		})
	}
}

func TestExecute_OntologyRuntimeQueryPlanClassifiesValidConcreteFilters(t *testing.T) {
	env := newQueryTestEnv(t)
	data := runGuess(t, env, `{
  ontology {
    exact: queryPlan(type: "Project", filters: [{field: "name", op: eq, value: "Roadmap Refresh"}]) {
      execution pushedFilters residualFilters
    }
    partial: queryPlan(type: "Project", filters: [{field: "name", op: contains, value: "Roadmap"}]) {
      execution pushedFilters residualFilters
    }
  }
}`, nil)
	plans := data["ontology"].(map[string]any)
	exact := plans["exact"].(map[string]any)
	require.Equal(t, "indexed", exact["execution"])
	require.Equal(t, []any{"name eq"}, exact["pushedFilters"])
	require.Empty(t, exact["residualFilters"])
	partial := plans["partial"].(map[string]any)
	require.Equal(t, "indexed_with_residual", partial["execution"])
	require.Empty(t, partial["pushedFilters"])
	require.Equal(t, []any{"name contains"}, partial["residualFilters"])
}

func TestExecute_OntologyRuntimeFieldCapabilitiesSplitIndexedAndResidualOps(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type ActionItem implements Section
  @node(locator: EMBEDDED)
  @source(shape: CHECKBOX_ITEM, marker: "#action-item") {
  done: Boolean! @field(sourceKind: CHECKBOX)
  assignee: Person @link
  summary: String @field
}

type Person @node(paths: ["people/**/*.md"]) {
  name: String! @field
}
`, map[string]string{
		"people/alice.md": `---
type: Person
name: Alice
---
`,
		"notes/tasks.md": `# Tasks

- [ ] Canonical task #action-item
  assignee:: [[people/alice]]
  summary:: Follow up
`,
	})

	prepared, errs := Prepare(env.execSchema, `{
  ontology {
    type(name: "ActionItem") {
      fields {
        name
        capability {
          valueKind
          filterOps
          indexedFilterOps
          residualFilterOps
          sortable
          targetType
        }
      }
    }
  }
}`)
	require.Empty(t, errs)
	result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
	require.Empty(t, result.Errors)
	fields := result.Data["ontology"].(map[string]any)["type"].(map[string]any)["fields"].([]any)
	summary := ontologyFieldByName(fields, "summary")
	summaryCap := summary["capability"].(map[string]any)
	require.ElementsMatch(t, []any{"eq", "in", "exists", "neq", "contains"}, summaryCap["filterOps"])
	require.ElementsMatch(t, []any{"eq", "in", "exists"}, summaryCap["indexedFilterOps"])
	require.ElementsMatch(t, []any{"neq", "contains"}, summaryCap["residualFilterOps"])
	require.True(t, summaryCap["sortable"].(bool))

	assignee := ontologyFieldByName(fields, "assignee")
	assigneeCap := assignee["capability"].(map[string]any)
	require.Equal(t, "Person", assigneeCap["targetType"])
	require.ElementsMatch(t, []any{"eq", "in", "exists"}, assigneeCap["indexedFilterOps"])
	require.Empty(t, assigneeCap["residualFilterOps"])
}

func TestExecute_OntologyRuntimeQueryPlanProjectionMatchesIndexedExecution(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type ActionItem implements Section
  @node(locator: EMBEDDED)
  @source(shape: CHECKBOX_ITEM, marker: "#action-item") {
  done: Boolean! @field(sourceKind: CHECKBOX)
}
`, map[string]string{
		"notes/actions.md": `---
title: Actions
---

- [ ] Update docs #action-item
`,
	})

	prepared, errs := Prepare(env.execSchema, `{
  actionItem(first: 1) { title }
  ontology {
    typenamePlan: queryPlan(type: "ActionItem", select: ["__typename"]) {
      projection
    }
    titlePlan: queryPlan(type: "ActionItem", select: ["title"]) {
      projection
    }
  }
}`)
	require.Empty(t, errs)
	deps := env.deps(nil)
	deps.NoteReader = contentFailingQueryNoteReader{NoteReader: &obsidian.Note{}}
	result := Execute(context.Background(), deps, env.schema, prepared)
	require.Empty(t, result.Errors)
	require.Len(t, result.Data["actionItem"].([]any), 1)
	require.Equal(t, "Update docs", result.Data["actionItem"].([]any)[0].(map[string]any)["title"])
	ontologyResult := result.Data["ontology"].(map[string]any)
	require.Equal(t, "not_required", ontologyResult["typenamePlan"].(map[string]any)["projection"])
	require.Equal(t, "not_required", ontologyResult["titlePlan"].(map[string]any)["projection"])
}

func TestExecute_OntologyRuntimeQueryPlanExplainsIndexedEmbeddedRoots(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type ActionItem implements Section
  @node(locator: EMBEDDED)
  @source(shape: CHECKBOX_ITEM, marker: "#action-item") {
  done: Boolean! @field(sourceKind: CHECKBOX)
  due: Date @field
  assignee: String @field
}
`, map[string]string{
		"notes/actions.md": `---
title: Actions
---

- [ ] Update docs #action-item
  due:: 2026-05-10
  assignee:: Gabe
`,
	})

	prepared, errs := Prepare(env.execSchema, `{
  ontology {
    queryPlan(
      type: "ActionItem"
      filters: [
        { field: "assignee", op: eq, value: "Gabe" }
        { field: "title", op: contains, value: "docs" }
      ]
      sort: [{ field: "due", direction: asc }]
      select: ["title", "due", "assignee"]
    ) {
      type
      root
      execution
      projection
      first
      pushedFilters
      residualFilters
      pushedSort
      residualSort
      warnings { code }
    }
  }
}`)
	require.Empty(t, errs)

	result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
	require.Empty(t, result.Errors)
	plan := result.Data["ontology"].(map[string]any)["queryPlan"].(map[string]any)
	require.Equal(t, "ActionItem", plan["type"])
	require.Equal(t, "actionItem", plan["root"])
	require.Equal(t, "indexed_with_residual", plan["execution"])
	require.Equal(t, "not_required", plan["projection"])
	require.Equal(t, []any{"assignee eq"}, plan["pushedFilters"])
	require.Equal(t, []any{"title contains"}, plan["residualFilters"])
	require.Equal(t, []any{"due asc"}, plan["pushedSort"])
	require.Empty(t, plan["residualSort"])
	warnings := plan["warnings"].([]any)
	require.Len(t, warnings, 1)
	require.Equal(t, "residual_constraints", warnings[0].(map[string]any)["code"])
}
