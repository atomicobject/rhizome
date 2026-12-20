package query

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
)

const indexedItemSchema = `
type Doc @node(paths: ["docs/*.md"]) {
  summary: String
}

type Citation implements Section @node(locator: EMBEDDED) {
  recordedLink: String @field(sourceKind: ITEM_SUMMARY)
  docs: [Doc!] @neighbors(direction: OUTBOUND, type: "Doc", scope: SUBTREE)
}

type Check implements Section @node(locator: EMBEDDED) {
  done: Boolean! @field(sourceKind: CHECKBOX)
}

type SourcesSection implements Section @node(locator: EMBEDDED) {
  citations: [Citation!] @contains(shape: LIST_ITEM)
  checks: [Check!] @contains(shape: CHECKBOX_ITEM)
}

type EvidenceSection implements Section @node(locator: EMBEDDED) {
  citations: [Citation!] @contains(shape: LIST_ITEM)
}

type Task implements Section @node(locator: EMBEDDED) {
  done: Boolean! @field(sourceKind: CHECKBOX)
  summary: String @field(sourceKind: ITEM_SUMMARY)
  steps: [Step!] @contains(shape: LIST_ITEM)
}

type Step implements Section @node(locator: EMBEDDED) {
  text: String @field(sourceKind: ITEM_SUMMARY)
}

type Claim @node(paths: ["claims/*.md"]) {
  sources: SourcesSection @contains(level: H2, heading: "Sources")
  evidence: EvidenceSection @contains(level: H2, heading: "Evidence")
}

type Plan @node(paths: ["plans/*.md"]) {
  tasks: [Task!] @contains(shape: CHECKBOX_ITEM, marker: "#task")
}
`

const indexedItemClaim = `---
type: Claim
---

# Claim

- stray bullet before any section

## Sources

- [[d1]]
- [[d1]]
- [[missing-doc]]
-
- plain text citation
  - nested [[d2]] under a citation
- [x] verified check
- [ ] open check
- [ ]
- anchored citation ^cite-a

### Notes

- [[d2]] under a subsection

## Evidence

- [[d2]] evidence bullet
- [ ] evidence check
`

const indexedItemPlan = `---
type: Plan
---

# Plan

- [ ] first #task
  - step one
  - step two
    - deep sub step
- [ ] untagged checkbox
- plain bullet #task
## Later

- [x] second #task
  - [ ] nested #task
    - nested step
`

// itemQuery selects only indexed fields; extra adds a field that forces the
// whole selection onto disk projection, giving the reference answer.
func itemQuery(extra string) string {
	return `{
		claim(path: "claims/c1.md") {
			path
			sources {
				title
				citations { __typename id nodeId notePath path resolvedType updatedAt issueCount ref { kind notePath fragment nodeId structural typeName } recordedLink docs { path title } ` + extra + ` }
				first: citations { recordedLink }
				again: citations { id }
				checks { done ... on Check { id } ` + extra + ` }
			}
			evidence { citations { recordedLink docs { path } ` + extra + ` } }
		}
		plan(path: "plans/p1.md") { tasks { id done summary ` + extra + ` } }
	}`
}

func stripField(value any, name string) any {
	switch v := value.(type) {
	case map[string]any:
		delete(v, name)
		for _, child := range v {
			stripField(child, name)
		}
	case []any:
		for _, child := range v {
			stripField(child, name)
		}
	}
	return value
}

func runCountingQuery(t *testing.T, env *queryTestEnv, query string) (Result, int64) {
	t.Helper()
	prepared, errs := Prepare(env.execSchema, query)
	require.Empty(t, errs)
	reader := &atomicCountingNoteReader{Note: &obsidian.Note{}}
	deps := env.deps(nil)
	deps.NoteReader = reader
	return Execute(context.Background(), deps, env.schema, prepared), reader.contents.Load()
}

// requireIndexedItemsMatchProjection runs the indexed query and the
// projection-forcing variant and requires identical data and warnings, with
// zero note reads for the indexed one.
func requireIndexedItemsMatchProjection(t *testing.T, env *queryTestEnv) map[string]any {
	t.Helper()
	indexed, indexedReads := runCountingQuery(t, env, itemQuery(""))
	require.Empty(t, indexed.Errors)
	require.Zero(t, indexedReads, "indexed item sections must not read note files")

	projected, projectedReads := runCountingQuery(t, env, itemQuery("content"))
	require.Empty(t, projected.Errors)
	require.Positive(t, projectedReads, "content forces disk projection")

	require.Equal(t, stripField(projected.Data, "content"), indexed.Data)
	require.Equal(t, projected.Extensions["warnings"], indexed.Extensions["warnings"])
	return indexed.Data
}

func TestIndexedItemSectionsMatchProjectionAndFollowEdits(t *testing.T) {
	env := newCustomQueryTestEnv(t, indexedItemSchema, map[string]string{
		"docs/d1.md":   "---\ntype: Doc\nsummary: one\n---\n# D1\n",
		"docs/d2.md":   "---\ntype: Doc\nsummary: two\n---\n# D2\n",
		"claims/c1.md": indexedItemClaim,
		"plans/p1.md":  indexedItemPlan,
	})

	data := requireIndexedItemsMatchProjection(t, env)
	claim := data["claim"].([]any)[0].(map[string]any)
	citations := claim["sources"].(map[string]any)["citations"].([]any)
	links := make([]any, 0, len(citations))
	for _, c := range citations {
		links = append(links, c.(map[string]any)["recordedLink"])
	}
	// Source order, repeats and unresolved items stay; a bare "-" is not an
	// item; nested and subsection bullets and checkboxes are not citations.
	require.Len(t, citations, 5, "%v", links)
	require.Len(t, claim["sources"].(map[string]any)["checks"].([]any), 3)
	require.Len(t, claim["evidence"].(map[string]any)["citations"].([]any), 1)
	// Note-level matching includes the nested #task checkbox in both paths.
	tasks := data["plan"].([]any)[0].(map[string]any)["tasks"].([]any)
	require.Len(t, tasks, 3)

	// After an edit and reindex the indexed answer follows the file.
	notePath := filepath.Join(env.root, "claims", "c1.md")
	edited := "---\ntype: Claim\n---\n\n# Claim\n\n## Sources\n\n- [[d2]]\n- [ ] new check\n"
	require.NoError(t, os.WriteFile(notePath, []byte(edited), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(env.root, "plans", "p1.md"), []byte("---\ntype: Plan\n---\n# Plan\n\n- [x] only #task\n"), 0o644))
	env.reindex(t)
	data = requireIndexedItemsMatchProjection(t, env)
	claim = data["claim"].([]any)[0].(map[string]any)
	citations = claim["sources"].(map[string]any)["citations"].([]any)
	require.Len(t, citations, 1)
	require.Equal(t, "[[d2]]", citations[0].(map[string]any)["recordedLink"])
	require.Len(t, claim["sources"].(map[string]any)["checks"].([]any), 1)
	require.Nil(t, claim["evidence"])
	tasks = data["plan"].([]any)[0].(map[string]any)["tasks"].([]any)
	require.Len(t, tasks, 1)
	require.Equal(t, true, tasks[0].(map[string]any)["done"])
}

func TestIndexedItemSectionsProjectStagedReads(t *testing.T) {
	env := newCustomQueryTestEnv(t, indexedItemSchema, map[string]string{
		"docs/d1.md":   "---\ntype: Doc\nsummary: one\n---\n# D1\n",
		"claims/c1.md": indexedItemClaim,
	})
	prepared, errs := Prepare(env.execSchema, `{ claim(path: "claims/c1.md") { sources { citations { recordedLink } } } }`)
	require.Empty(t, errs)
	deps := env.deps(nil)
	deps.ReadOverlay = &noderead.ReadOverlay{
		SourceFormat:         "markdown",
		UpdatedContentByPath: map[string]string{"claims/c1.md": "---\ntype: Claim\n---\n# Claim\n\n## Sources\n\n- staged [[d1]]\n"},
	}
	result := Execute(context.Background(), deps, env.schema, prepared)
	require.Empty(t, result.Errors)
	citations := result.Data["claim"].([]any)[0].(map[string]any)["sources"].(map[string]any)["citations"].([]any)
	require.Equal(t, []any{map[string]any{"recordedLink": "staged [[d1]]"}}, citations)
}

func TestItemSectionIndexClassification(t *testing.T) {
	classify := func(t *testing.T, schemaBody, typeName, query, fieldName string) bool {
		t.Helper()
		env := newCustomQueryTestEnv(t, schemaBody, nil)
		prepared, errs := Prepare(env.execSchema, query)
		require.Empty(t, errs)
		rootField := prepared.Operation.SelectionSet[0].(*ast.Field)
		parentDef := env.execSchema.Schema.Types[typeName]
		for _, sel := range rootField.SelectionSet {
			if f, ok := sel.(*ast.Field); ok && f.Alias == fieldName {
				return SectionSelectionReadsIndexOnly(env.schema, prepared.Document, parentDef, f)
			}
		}
		t.Fatalf("field %s not found", fieldName)
		return false
	}
	const head = `
type Doc @node(paths: ["docs/*.md"]) { summary: String }
type Citation implements Section @node(locator: EMBEDDED) {
  recordedLink: String @field(sourceKind: ITEM_SUMMARY)
}
`
	allowed := []struct{ name, schema, typ, query, field string }{
		{"nested list items", indexedItemSchema, "Claim", `{ claim(first: 1) { sources { title citations { id recordedLink docs { path } } } } }`, "sources"},
		{"note checkbox items", indexedItemSchema, "Plan", `{ plan(first: 1) { tasks { id done summary } } }`, "tasks"},
		{"aliases and fragments", indexedItemSchema, "Claim", `fragment C on Citation { recordedLink } { claim(first: 1) { s: sources { a: citations { ...C } b: citations { t: id } checks { ... on Check { done } } } } }`, "s"},
	}
	for _, tc := range allowed {
		t.Run("allows "+tc.name, func(t *testing.T) {
			require.True(t, classify(t, tc.schema, tc.typ, tc.query, tc.field))
		})
	}

	rejected := []struct{ name, schema, query string }{
		{"non-indexed item field", indexedItemSchema, `{ claim(first: 1) { sources { citations { id content } } } }`},
		// The catalog stores the file stem for an item with no text.
		{"item title", indexedItemSchema, `{ claim(first: 1) { sources { checks { title done } } } }`},
		{"item title in a fragment", indexedItemSchema, `fragment T on Check { title } { claim(first: 1) { sources { checks { ...T } } } }`},
		// Note-level items nest, so an outer task's range holds inner steps.
		{"item field under a note-level item", head + `
type Step implements Section @node(locator: EMBEDDED) { text: String @field(sourceKind: ITEM_SUMMARY) }
type Task implements Section @node(locator: EMBEDDED) { steps: [Step!] @contains(shape: LIST_ITEM) }
type Claim @node(paths: ["claims/*.md"]) { sources: [Task!] @contains(shape: CHECKBOX_ITEM, marker: "#task") }
`, `{ claim(first: 1) { sources { steps { text } } } }`},
		// Item projections have no heading children.
		{"heading field under an item", head + `
type Step implements Section @node(locator: EMBEDDED) { text: String @field }
type Task implements Section @node(locator: EMBEDDED) { headings: [Step!] @contains(level: H3) }
type Claim @node(paths: ["claims/*.md"]) { sources: [Task!] @contains(shape: CHECKBOX_ITEM, marker: "#task") }
`, `{ claim(first: 1) { sources { headings { text } } } }`},
		// Nested execution checks every owning note type, so admission must too.
		{"shared section type colliding under another note type", head + `
type S implements Section @node(locator: EMBEDDED) { citations: [Citation!] @contains(shape: LIST_ITEM) }
type Claim @node(paths: ["claims/*.md"]) { sources: S @contains(level: H2, heading: "Sources") }
type Other @node(paths: ["other/*.md"]) {
  sources: S @contains(level: H2, heading: "Sources")
  extras: [Citation!] @contains(shape: LIST_ITEM, marker: "#extra")
}
`, `{ claim(first: 1) { sources { citations { recordedLink } } } }`},
		{"recursive item type", head + `
type Item implements Section @node(locator: EMBEDDED) { subitems: [Item!] @contains(shape: LIST_ITEM) }
type S implements Section @node(locator: EMBEDDED) { items: [Item!] @contains(shape: LIST_ITEM) }
type Claim @node(paths: ["claims/*.md"]) { sources: S @contains(level: H2, heading: "Sources") }
`, `{ claim(first: 1) { sources { items { title } } } }`},
		{"global source on the item type", head + `
type Task implements Section @node(locator: EMBEDDED) @source(shape: CHECKBOX_ITEM, marker: "#task", paths: ["**/*.md"]) { done: Boolean! @field(sourceKind: CHECKBOX) }
type Claim @node(paths: ["claims/*.md"]) { sources: [Task!] @contains(shape: CHECKBOX_ITEM, marker: "#task") }
`, `{ claim(first: 1) { sources { title } } }`},
		{"global source with a same-shape item field", head + `
type Wrap implements Section @node(locator: EMBEDDED) @source(shape: CHECKBOX_ITEM, marker: "#wrap", paths: ["**/*.md"]) { inner: [Other!] @contains(shape: LIST_ITEM) }
type Other implements Section @node(locator: EMBEDDED) { note: String @field }
type S implements Section @node(locator: EMBEDDED) { citations: [Citation!] @contains(shape: LIST_ITEM) }
type Claim @node(paths: ["claims/*.md"]) { sources: S @contains(level: H2, heading: "Sources") }
`, `{ claim(first: 1) { sources { citations { title } } } }`},
		{"two same-shape item fields on one parent", head + `
type Other implements Section @node(locator: EMBEDDED) { note: String @field }
type S implements Section @node(locator: EMBEDDED) {
  citations: [Citation!] @contains(shape: LIST_ITEM, marker: "#cite")
  others: [Other!] @contains(shape: LIST_ITEM, marker: "#other")
}
type Claim @node(paths: ["claims/*.md"]) { sources: S @contains(level: H2, heading: "Sources") }
`, `{ claim(first: 1) { sources { citations { title } } } }`},
		{"same type across shapes", head + `
type S implements Section @node(locator: EMBEDDED) {
  citations: [Citation!] @contains(shape: LIST_ITEM)
  checked: [Citation!] @contains(shape: CHECKBOX_ITEM)
}
type Claim @node(paths: ["claims/*.md"]) { sources: S @contains(level: H2, heading: "Sources") }
`, `{ claim(first: 1) { sources { citations { title } } } }`},
		{"same item type in a nested subsection", head + `
type Sub implements Section @node(locator: EMBEDDED) { citations: [Citation!] @contains(shape: LIST_ITEM) }
type S implements Section @node(locator: EMBEDDED) {
  citations: [Citation!] @contains(shape: LIST_ITEM)
  subs: [Sub!] @contains(level: H3)
}
type Claim @node(paths: ["claims/*.md"]) { sources: S @contains(level: H2, heading: "Sources") }
`, `{ claim(first: 1) { sources { citations { title } } } }`},
		{"checkbox fields at note level and in a section", head + `
type Check implements Section @node(locator: EMBEDDED) { done: Boolean! @field(sourceKind: CHECKBOX) }
type Task implements Section @node(locator: EMBEDDED) { done: Boolean! @field(sourceKind: CHECKBOX) }
type S implements Section @node(locator: EMBEDDED) { checks: [Check!] @contains(shape: CHECKBOX_ITEM) }
type Claim @node(paths: ["claims/*.md"]) {
  sources: S @contains(level: H2, heading: "Sources")
  tasks: [Task!] @contains(shape: CHECKBOX_ITEM, marker: "#task")
}
`, `{ claim(first: 1) { sources { checks { title } } } }`},
		{"item type used as a heading section", head + `
type S implements Section @node(locator: EMBEDDED) { citations: [Citation!] @contains(shape: LIST_ITEM) }
type Claim @node(paths: ["claims/*.md"]) {
  sources: S @contains(level: H2, heading: "Sources")
  headed: [Citation!] @contains(level: H3)
}
`, `{ claim(first: 1) { sources { citations { title } } } }`},
	}
	for _, tc := range rejected {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			require.False(t, classify(t, tc.schema, "Claim", tc.query, "sources"))
		})
	}
}

// A section type shared by two note types, where only one of them has a
// colliding H3, must classify the same way at the top level as nested
// execution does, or the nested field projects from a catalog row with no
// children and returns null.
func TestSharedSectionTypeAdmissionMatchesNestedExecution(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type Citation implements Section @node(locator: EMBEDDED) { text: String @field(sourceKind: ITEM_SUMMARY) }
type Details implements Section @node(locator: EMBEDDED) {
  note: String @field
  citations: [Citation!] @contains(shape: LIST_ITEM)
}
type Group implements Section @node(locator: EMBEDDED) { details: Details @contains(level: H3, heading: "Details") }
type Alternate implements Section { note: String @field }
type Claim @node(paths: ["claims/*.md"]) { group: Group @contains(level: H2, heading: "Group") }
type Other @node(paths: ["other/*.md"]) {
  group: Group @contains(level: H2, heading: "Group")
  direct: Alternate @contains(level: H3, heading: "Details")
}
`, map[string]string{"claims/c1.md": "---\ntype: Claim\n---\n# C\n\n## Group\n\n### Details\n\nnote:: hello\n\n- evidence\n"})
	for _, selection := range []string{"note", "citations { text }"} {
		query := `{ claim(path: "claims/c1.md") { group { details { ` + selection + ` %s } } } }`
		prepared, errs := Prepare(env.execSchema, fmt.Sprintf(query, ""))
		require.Empty(t, errs)
		groupField := prepared.Operation.SelectionSet[0].(*ast.Field).SelectionSet[0].(*ast.Field)
		require.False(t, SectionSelectionReadsIndexOnly(env.schema, prepared.Document, env.execSchema.Schema.Types["Claim"], groupField), selection)

		got, _ := runCountingQuery(t, env, fmt.Sprintf(query, ""))
		want, _ := runCountingQuery(t, env, fmt.Sprintf(query, "content"))
		require.Empty(t, got.Errors)
		require.Equal(t, stripField(want.Data, "content"), got.Data, selection)
		require.NotNil(t, got.Data["claim"].([]any)[0].(map[string]any)["group"].(map[string]any)["details"], selection)
	}
}
