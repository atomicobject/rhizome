package ontology

import (
	"context"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	codeanchorsqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

const derivedIdentifierSchema = `
type AcceptanceCriterion implements Section @node(locator: EMBEDDED) {
  id: ID! @field @identifier(preferred: true, derivedSuffix: "AC")
}

type AcceptanceCriteriaSection implements Section {
  criteria: [AcceptanceCriterion!] @contains(level: H5)
}

type UserStory implements Section @node(locator: EMBEDDED) {
  id: ID! @field @identifier(preferred: true, derivedSuffix: "US")
  acceptanceCriteria: AcceptanceCriteriaSection @contains(level: H4, heading: "Acceptance Criteria")
}

type UserStoriesSection implements Section {
  stories: [UserStory!] @contains(level: H3)
}

type Spec @node(paths: ["specs/*/spec.md"]) {
  summary: String!
  id: String! @field(source: "id") @identifier(preferred: true, prefix: "SPEC")
  userStoriesSection: UserStoriesSection @contains(level: H2, heading: "User Stories")
}
`

// TestProjection_DerivesEmbeddedIdsFromStructure confirms that when an embedded
// preferred-identifier field is `derivable` (default for @node(locator: EMBEDDED)
// types per SPEC-0023.US8), the projection layer surfaces a synthesized id
// matching `${parent.id}-${derivedSuffix}${n}` for nodes whose `id::` line is
// not authored.
func TestProjection_DerivesEmbeddedIdsFromStructure(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, derivedIdentifierSchema)
	writeOntologyNote(t, root, "specs/001-test/spec.md", `---
type: Spec
id: SPEC-0042
summary: Test
aliases:
  - SPEC-0042
---

# Spec

## User Stories

### Story Alpha

#### Acceptance Criteria

##### Alpha first criterion
##### Alpha second criterion

### Story Beta

#### Acceptance Criteria

##### Beta only criterion
`)

	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	snapshot, err := LoadDocumentSnapshot(context.Background(), obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, "specs/001-test/spec.md")
	require.NoError(t, err)

	cases := []struct {
		title       string
		expectedID  string
		expectedDer bool
	}{
		{"Story Alpha", "SPEC-0042-US1", true},
		{"Story Beta", "SPEC-0042-US2", true},
		{"Alpha first criterion", "SPEC-0042-US1-AC1", true},
		{"Alpha second criterion", "SPEC-0042-US1-AC2", true},
		{"Beta only criterion", "SPEC-0042-US2-AC1", true},
	}

	for _, tc := range cases {
		t.Run(tc.title, func(t *testing.T) {
			ref := mustFindEmbeddedNodeByTitle(t, snapshot, schema, tc.title)
			proj, err := ProjectNodeFromSnapshot(snapshot, schema, ref)
			require.NoError(t, err)
			require.Equal(t, []string{tc.expectedID}, proj.Fields["id"].Values)
			require.Equal(t, tc.expectedDer, proj.Fields["id"].Derived)
		})
	}
}

// TestProjection_DerivedIdsRespectAuthoredSiblings exercises the increment-max
// rule: when some siblings have authored `id::` lines, derived ids fill the
// lowest-unused integers and never reassign authored numbers.
func TestProjection_DerivedIdsRespectAuthoredSiblings(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, derivedIdentifierSchema)
	writeOntologyNote(t, root, "specs/001-test/spec.md", `---
type: Spec
id: SPEC-0042
summary: Test
aliases:
  - SPEC-0042
---

# Spec

## User Stories

### Story Alpha
id:: ^SPEC-0042-US3

#### Acceptance Criteria

##### Alpha first criterion
##### Alpha second criterion
id:: ^SPEC-0042-US3-AC5
##### Alpha third criterion
`)

	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	snapshot, err := LoadDocumentSnapshot(context.Background(), obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, "specs/001-test/spec.md")
	require.NoError(t, err)

	cases := []struct {
		title       string
		expectedID  string
		expectedDer bool
	}{
		{"Story Alpha", "SPEC-0042-US3", false},
		{"Alpha first criterion", "SPEC-0042-US3-AC1", true},
		{"Alpha second criterion", "SPEC-0042-US3-AC5", false},
		{"Alpha third criterion", "SPEC-0042-US3-AC2", true},
	}

	for _, tc := range cases {
		t.Run(tc.title, func(t *testing.T) {
			ref := mustFindEmbeddedNodeByTitle(t, snapshot, schema, tc.title)
			proj, err := ProjectNodeFromSnapshot(snapshot, schema, ref)
			require.NoError(t, err)
			require.Equal(t, []string{tc.expectedID}, proj.Fields["id"].Values)
			require.Equal(t, tc.expectedDer, proj.Fields["id"].Derived)
		})
	}
}

func TestProjection_ProjectsMarkerGatedCheckboxItems(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
type ActionItem implements Section @node(locator: EMBEDDED) {
  done: Boolean! @field(sourceKind: CHECKBOX)
  assignee: String @field
}

type Conversation @node(paths: ["meetings/*.md"]) {
  title: String!
  actionItems: [ActionItem!] @contains(shape: CHECKBOX_ITEM, marker: "#action-item")
}
`)
	writeOntologyNote(t, root, "meetings/sync.md", `---
type: Conversation
title: Sync
---

## Action Items

- [ ] Update docs #action-item
  assignee:: Gabe
  - nested detail #action-item
- [x] Already done assignee:: Maya #action-item ^done-1
- [ ] Ordinary checkbox
`)

	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	snapshot, err := LoadDocumentSnapshot(context.Background(), obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, "meetings/sync.md")
	require.NoError(t, err)

	note, err := ProjectNodeFromSnapshot(snapshot, schema, NodeRef{NotePath: "meetings/sync.md", Kind: NodeKindNote})
	require.NoError(t, err)
	binding := note.Fields["actionItems"]
	require.Len(t, binding.ChildRefs, 2)

	first, err := ProjectNodeFromSnapshot(snapshot, schema, binding.ChildRefs[0])
	require.NoError(t, err)
	require.Equal(t, NodeKindEmbedded, first.Ref.Kind)
	require.Equal(t, "ActionItem", first.ResolvedType)
	require.Equal(t, []string{"false"}, first.Fields["done"].Values)
	require.Equal(t, []string{"Gabe"}, first.Fields["assignee"].Values)
	require.Contains(t, first.Ref.Fragment, "item-")
	require.NotEmpty(t, first.Ref.ParentID)
	require.NotEmpty(t, first.Ref.Structural)

	second, err := ProjectNodeFromSnapshot(snapshot, schema, binding.ChildRefs[1])
	require.NoError(t, err)
	require.Equal(t, []string{"true"}, second.Fields["done"].Values)
	require.Equal(t, "^done-1", second.Ref.Fragment)
	require.Equal(t, []string{"Maya"}, second.Fields["assignee"].Values)
}

func TestProjection_ItemMarkerGateIgnoresNestedChildMarkers(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
type ActionItem implements Section @node(locator: EMBEDDED) {
  done: Boolean! @field(sourceKind: CHECKBOX)
}

type Conversation @node(paths: ["meetings/*.md"]) {
  title: String!
  actionItems: [ActionItem!] @contains(shape: CHECKBOX_ITEM, marker: "#action-item")
}
`)
	writeOntologyNote(t, root, "meetings/sync.md", `---
type: Conversation
title: Sync
---

## Action Items

- [ ] Parent coordination
  - [ ] Nested follow-up #action-item
`)

	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	snapshot, err := LoadDocumentSnapshot(context.Background(), obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, "meetings/sync.md")
	require.NoError(t, err)

	note, err := ProjectNodeFromSnapshot(snapshot, schema, NodeRef{NotePath: "meetings/sync.md", Kind: NodeKindNote})
	require.NoError(t, err)
	binding := note.Fields["actionItems"]
	require.Len(t, binding.ChildRefs, 1)

	item, err := ProjectNodeFromSnapshot(snapshot, schema, binding.ChildRefs[0])
	require.NoError(t, err)
	require.Equal(t, "Nested follow-up", item.Snapshot.SourceSpansByID[item.Ref.NodeID].Title)
	require.Equal(t, []string{"false"}, item.Fields["done"].Values)
}

func mustFindEmbeddedNodeByTitle(t *testing.T, snapshot *DocumentSnapshot, schema *ontoschema.Schema, title string) NodeRef {
	t.Helper()
	resolver, err := newProjectionResolver(snapshot, schema)
	require.NoError(t, err)
	for _, section := range allSections(snapshot.Sections) {
		if section.Title == title {
			return resolver.sectionNodeRef(section)
		}
	}
	t.Fatalf("section %q not found", title)
	return NodeRef{}
}

func allSections(nodes []*SectionNode) []*SectionNode {
	out := []*SectionNode{}
	for _, n := range nodes {
		if n == nil {
			continue
		}
		out = append(out, n)
		out = append(out, allSections(n.Children)...)
	}
	return out
}

const noteLevelItemSchema = `
type Item implements Section @node(locator: EMBEDDED) {
  id: ID! @field @identifier(preferred: true, derivedSuffix: "I")
  parts: [Part!] @contains(level: H3)
  points: [Point!] @contains(shape: LIST_ITEM)
}

type Part implements Section @node(locator: EMBEDDED) {
  id: ID! @field @identifier(preferred: true, derivedSuffix: "P")
}

type Steps implements Section {
  status: String! @field
}

type Point implements Section @node(locator: EMBEDDED) {
  id: ID! @field @identifier(preferred: true, derivedSuffix: "L")
  points: [Point!] @contains(shape: LIST_ITEM)
}

type List @node(paths: ["lists/*.md"]) {
  listId: ID @field(sources: ["listId", "key"]) @identifier(preferred: true)
  steps: Steps @contains(level: H5, heading: "Steps")
  items: [Item!] @contains(level: H2)
  appendix: Item @contains(level: H4, heading: "Appendix")
}
`

// A note that holds its items directly must index whether or not they, or the
// note, carry an ID: one failure here stops the whole vault.
func TestSyncPaths_DerivesIDsForItemsHeldDirectlyByANote(t *testing.T) {
	const items = "## One\n\ntext\n\n## Two\n\n- id:: ^L-1-I1\n\n## Three\n\n#### Appendix\n"
	derived := map[string]string{"One": "L-1-I2", "Two": "L-1-I1", "Three": "L-1-I3"}
	for name, tc := range map[string]struct {
		content string
		ids     map[string]string
		missing int
	}{
		"below the note title":                     {"---\nlistId: L-1\n---\n# T\n\n" + items, derived, 0},
		"without a note title":                     {"---\nlistId: L-1\n---\n" + items, derived, 0},
		"below several titles":                     {"---\nlistId: L-1\n---\n# T\n\n#### Appendix\n\n# U\n", map[string]string{"Appendix": "L-1-I1"}, 0},
		"block ID repeated by a nested section":    {"---\nlistId: L-1\n---\n# T\n\n## One\n^same-1\n\n### Part\n^same-1\n", nil, 0},
		"block ID repeated by a nested item":       {"---\nlistId: L-1\n---\n# T\n\n## One\n\n- a ^same-1\n  - b ^same-1\n", nil, 0},
		"titled like a list item":                  {"---\nlistId: L-1\n---\n# T\n\n## Item\n\n## Item 1\n\n### Item 2\n", map[string]string{"Item": "L-1-I1", "Item 1": "L-1-I2", "Item 2": "L-1-I2-P1"}, 0},
		"note ID under its other name":             {"---\nkey: L-1\n---\n# T\n\n## One\n", map[string]string{"One": "L-1-I1"}, 0},
		"plain section without its required field": {"---\nlistId: L-1\n---\n# T\n\n##### Steps\n\ntext\n", nil, 0},
		"in a note without IDs":                    {"# T\n\n" + items, map[string]string{"Two": "L-1-I1"}, 3},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeOntologyTestConfig(t, root)
			writeOntologySchema(t, root, noteLevelItemSchema)
			writeOntologyNote(t, root, "lists/a.md", tc.content)
			store, err := codeanchorsqlite.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
			require.NoError(t, err)
			defer func() { _ = store.Close() }()

			ctx := context.Background()
			vault, paths := obsidian.VaultDefinition{Path: root}, []string{"lists/a.md"}
			require.NoError(t, testkit.NoteMetadataIndexer(t).SyncPaths(ctx, vault, &obsidian.Note{}, store, paths, nil))
			_, err = syncPathsForTest(ctx, testkit.NoteMetadataIndexer(t), vault, &obsidian.Note{}, store, nil, paths, nil)
			require.NoError(t, err)

			schema, err := ontoschema.LoadSchema(root)
			require.NoError(t, err)
			snapshot, err := LoadDocumentSnapshot(ctx, vault, &obsidian.Note{}, "lists/a.md")
			require.NoError(t, err)
			for title, id := range tc.ids {
				proj, err := ProjectNodeFromSnapshot(snapshot, schema, mustFindEmbeddedNodeByTitle(t, snapshot, schema, title))
				require.NoError(t, err)
				require.Equal(t, []string{id}, proj.Fields["id"].Values, title)
			}

			result, err := buildIndexFromCanonicalSourcesForTest(t, ctx, vault, &obsidian.Note{}, schema, "notes-hash")
			require.NoError(t, err)
			missing := 0
			for _, issue := range result.ValidationIssues {
				if issue.Code == "missing_required_field" && issue.TypeName == "Item" && issue.FieldName == "id" {
					missing++
				}
			}
			require.Equal(t, tc.missing, missing)
		})
	}
}

func TestProjection_DerivedIDsSkipAuthoredIDsInAnySpelling(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
type Item implements Section @node(locator: EMBEDDED) {
  itemId: ID! @field @identifier(preferred: true, derivedSuffix: "I")
}
type List @node(paths: ["lists/*.md"], propertyCase: SNAKE) {
  listId: ID @field(source: "list_id") @identifier(preferred: true)
  items: [Item!] @contains(level: H2)
}
`)
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	for _, authored := range []string{"^L-1-I1", "^l-1-i1", "[[L-1-I1]]"} {
		writeOntologyNote(t, root, "lists/a.md", "---\nlist_id: '[[L-1|List]]'\n---\n# T\n\n## One\n\n## Two\n\n- item_id:: "+authored+"\n")
		snapshot, err := LoadDocumentSnapshot(context.Background(), obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, "lists/a.md")
		require.NoError(t, err)
		proj, err := ProjectNodeFromSnapshot(snapshot, schema, mustFindEmbeddedNodeByTitle(t, snapshot, schema, "One"))
		require.NoError(t, err)
		require.Equal(t, []string{"L-1-I2"}, proj.Fields["itemId"].Values, authored)
	}
}

// A heading titled "Item" or "Item 1" is named much as a list item is. Once it
// moves, its old name can belong to something else, so an edit must not follow.
func TestProjection_MovedItemHeadingIsRefused(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, noteLevelItemSchema)
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	load := func(content string) *DocumentSnapshot {
		writeOntologyNote(t, root, "lists/a.md", content)
		snapshot, err := LoadDocumentSnapshot(context.Background(), obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, "lists/a.md")
		require.NoError(t, err)
		return snapshot
	}
	for _, title := range []string{"Item", "Item 1"} {
		before := load("# T\n\n## " + title + "\n\nFirst\n")
		ref := mustFindEmbeddedNodeByTitle(t, before, schema, title)
		_, err = ProjectNodeFromSnapshot(before, schema, ref)
		require.NoError(t, err)
		for _, content := range []string{
			"# T\n\n- urgent\n\n## " + title + "\n",
			"# T\n\nNew text\n\n## " + title + "\n\nSecond\n",
		} {
			_, err = ProjectNodeFromSnapshot(load(content), schema, ref)
			require.ErrorContains(t, err, "structural fingerprint did not resolve", content)
		}
	}
}
