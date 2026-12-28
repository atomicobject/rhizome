package ontology

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func loadStoryRefs(t *testing.T, root, path string, wantCount int) (*ontoschema.Schema, obsidian.VaultDefinition, []NodeRef) {
	t.Helper()
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	vault := obsidian.VaultDefinition{Path: root}
	snapshot, err := LoadDocumentSnapshot(context.Background(), vault, &obsidian.Note{}, path)
	require.NoError(t, err)
	nodes, err := ProjectDocumentNodesFromSnapshot(snapshot, schema)
	require.NoError(t, err)
	var refs []NodeRef
	for _, n := range nodes {
		if n.Ref.TypeName == "UserStory" {
			refs = append(refs, n.Ref)
		}
	}
	require.Len(t, refs, wantCount)
	return schema, vault, refs
}

func TestEditSessionTracksOriginalSectionsAcrossMixedEdits(t *testing.T) {
	const head = "---\ntype: Spec\nsummary: Test\n---\n\n# Spec\n\n## User Stories\n\n"
	const path = editRegressionCollectionPath

	for _, tc := range []struct {
		name    string
		stories string
		want    string
		prefix  bool
		stage   func(*testing.T, *EditSession, []NodeRef)
	}{
		{
			name:    "delete two equal sized siblings",
			stories: "### Note\nOne.\n\n### Note\nTwo.\n\n### Note\nSix.\n",
			want:    "### Note\nSix.\n",
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				require.NoError(t, s.DeleteNode(refs[0]))
				require.NoError(t, s.DeleteNode(refs[1]))
			},
		},
		{
			name:    "rename before adding an anchor",
			stories: "### A\nOne.\n\n### Story B\nTwo.\n",
			want:    "### Story B\nOne.\n\n### Story B\nTwo.\n^story-b\n",
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				require.NoError(t, s.SetScalarField(refs[0], "title", "Story B"))
				require.NoError(t, s.EnsureBlockID(refs[1], "story-b"))
			},
		},
		{
			name:    "rename before setting sibling field",
			stories: "### A\nOne.\n\n### Story B\nTwo.\n",
			want:    "### Story B\nOne.\n\n### Story B\nTwo.\nstatus:: DONE\n\n^userstory-story-b-",
			prefix:  true,
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				require.NoError(t, s.SetScalarField(refs[0], "title", "Story B"))
				require.NoError(t, s.SetScalarField(refs[1], "status", "DONE"))
			},
		},
		{
			name:    "edit both repeated paragraphs independently",
			stories: "### Story A\nSame.\nstatus:: open\nSame.\n",
			want:    "### Story A\nFirst.\nstatus:: open\nSecond.\n",
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				first := len(head + "### Story A\n")
				second := len(head + "### Story A\nSame.\nstatus:: open\n")
				require.NoError(t, s.SetNarrative(refs[0], first, first+len("Same.\n"), "Same.", "First."))
				require.NoError(t, s.SetNarrative(refs[0], second, second+len("Same.\n"), "Same.", "Second."))
			},
		},
		{
			name:    "add anchor then edit neighboring prose",
			stories: "### Story A\nOld.\n\n### Story B\nSecond.\n",
			want:    "### Story A\nOld.\n\n^story-a\n### Story B\nNew.\n",
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				start := len(head + "### Story A\nOld.\n\n### Story B\n")
				require.NoError(t, s.EnsureBlockID(refs[0], "story-a"))
				require.NoError(t, s.SetNarrative(refs[1], start, start+len("Second.\n"), "Second.", "New."))
			},
		},
		{
			name:    "add inline field on anchored story then edit its own prose",
			stories: "### Story A\nOld.\n^story-a\n",
			want:    "### Story A\nUpdated.\nstatus:: DONE\n\n^story-a\n",
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				start := len(head + "### Story A\n")
				require.NoError(t, s.SetScalarField(refs[0], "status", "DONE"))
				require.NoError(t, s.SetNarrative(refs[0], start, start+len("Old.\n"), "Old.", "Updated."))
			},
		},
		{
			name:    "follow-up narrative edit hits first paragraph when second matches new text",
			stories: "### Story A\nSame.\nstatus:: open\nNext.\n",
			want:    "### Story A\nFinal.\nstatus:: open\nNext.\n",
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				start := len(head + "### Story A\n")
				require.NoError(t, s.SetNarrative(refs[0], start, start+len("Same.\n"), "Same.", "Next."))
				require.NoError(t, s.SetNarrative(refs[0], start, start+len("Next.\n"), "Next.", "Final."))
			},
		},
		{
			name:    "unique narrative edit survives revised length of earlier story",
			stories: "### Story A\nOld A.\n\n### Story B\nOld B.\n",
			want:    "### Story A\nMuch longer Story A text.\n\n### Story B\nNew B.\n",
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				startA := len(head + "### Story A\n")
				startB := len(head + "### Story A\nOld A.\n\n### Story B\n")
				require.NoError(t, s.SetNarrative(refs[0], startA, startA+len("Old A.\n\n"), "Old A.", "Much longer Story A text."))
				// Simulate a stale preview offset from a shorter earlier edit on Story A.
				require.NoError(t, s.SetNarrative(refs[1], startB+3, startB+3+len("Old B.\n"), "Old B.", "New B."))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeOntologyTestConfig(t, root)
			writeOntologySchema(t, root, embeddedProjectionSchema)
			writeOntologyNote(t, root, path, head+tc.stories)
			schema, vault, refs := loadStoryRefs(t, root, path, strings.Count(tc.stories, "### "))
			session := NewEditSession(vault, &obsidian.Note{}, schema)
			tc.stage(t, session, refs)
			result, err := session.Commit(context.Background())
			require.NoError(t, err)
			require.Empty(t, result.Conflicts)
			require.Equal(t, CommitOutcomeCommitted, result.Outcome)
			actual, err := os.ReadFile(filepath.Join(root, path))
			require.NoError(t, err)
			if tc.prefix {
				require.True(t, strings.HasPrefix(string(actual), head+tc.want), "unexpected content:\n%s", string(actual))
			} else {
				require.Equal(t, head+tc.want, string(actual))
			}
		})
	}
}

func TestEditSessionRejectsReassignedTargets(t *testing.T) {
	const head = "---\ntype: Spec\nsummary: Test\n---\n\n# Spec\n\n## User Stories\n\n"
	const path = editRegressionCollectionPath
	for _, tc := range []struct {
		name     string
		stories  string
		wantKind ConflictKind
		stage    func(*testing.T, *EditSession, []NodeRef)
	}{
		{
			name:     "delete the same equal sized sibling twice",
			stories:  "### Note\nOne.\n\n### Note\nTwo.\n\n### Note\nSix.\n",
			wantKind: ConflictKindMissingNode,
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				require.NoError(t, s.DeleteNode(refs[0]))
				require.NoError(t, s.DeleteNode(refs[0]))
			},
		},
		{
			name:     "anchor a deleted sibling when another shifts into its offset",
			stories:  "### Note\nOne.\n\n### Note\nTwo.\n",
			wantKind: ConflictKindMissingNode,
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				require.NoError(t, s.DeleteNode(refs[0]))
				require.NoError(t, s.EnsureBlockID(refs[0], "note-1"))
			},
		},
		{
			name:     "replace the first repeated paragraph twice",
			stories:  "### Story A\nSame.\nstatus:: open\nSame.\n",
			wantKind: ConflictKindCollectionDrift,
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				start := len(head + "### Story A\n")
				for _, text := range []string{"First.", "Stale."} {
					require.NoError(t, s.SetNarrative(refs[0], start, start+len("Same.\n"), "Same.", text))
				}
			},
		},
		{
			name:     "insert duplicate heading before anchoring original",
			stories:  "### Story A\nOld.\n\n### Story B\nSecond.\n",
			wantKind: ConflictKindSourceChanged,
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				start := len(head + "### Story A\n")
				require.NoError(t, s.SetNarrative(refs[0], start, start+len("Old."), "Old.", "Old.\n\n### Story B\nCopied."))
				require.NoError(t, s.EnsureBlockID(refs[1], "story-b"))
			},
		},
		{
			name:     "adopt target section under a newly inserted parent heading",
			stories:  "### Story A\nOld.\n\n### Story B\nSecond.\n",
			wantKind: ConflictKindMissingNode,
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				start := len(head + "### Story A\n")
				require.NoError(t, s.SetNarrative(refs[0], start, start+len("Old."), "Old.", "Old.\n\n## Other\n\n### Story B\nCopied."))
				require.NoError(t, s.EnsureBlockID(refs[1], "story-b"))
			},
		},
		{
			name:     "stale repeated paragraph edit after frontmatter shift",
			stories:  "### Story A\nSame.\nstatus:: open\nSame.\n",
			wantKind: ConflictKindCollectionDrift,
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				const extra = "1234567"
				noteRef := NodeRef{NotePath: path, Kind: NodeKindNote}
				require.NoError(t, s.SetScalarField(noteRef, "summary", "Test"+extra))
				shifted := len(head+"### Story A\n") + len(extra)
				require.NoError(t, s.SetNarrative(refs[0], shifted, shifted+len("Same.\n"), "Same.", "First."))
				require.NoError(t, s.SetNarrative(refs[0], shifted, shifted+len("Same.\n"), "Same.", "Stale."))
			},
		},
		{
			name:     "frontmatter shift matching distance between identical paragraphs is ambiguous",
			stories:  "### Story A\nSame.\nstatus:: open\nSame.\n",
			wantKind: ConflictKindCollectionDrift,
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				first := len(head + "### Story A\n")
				second := len(head + "### Story A\nSame.\nstatus:: open\n")
				extra := strings.Repeat("x", second-first)
				noteRef := NodeRef{NotePath: path, Kind: NodeKindNote}
				require.NoError(t, s.SetScalarField(noteRef, "summary", "Test"+extra))
				require.NoError(t, s.SetNarrative(refs[0], second, second+len("Same.\n"), "Same.", "First."))
			},
		},
		{
			name:     "delete sibling again after file transform adds another sibling",
			stories:  "### Note\nOne.\n\n### Note\nTwo.\n",
			wantKind: ConflictKindMissingNode,
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				require.NoError(t, s.DeleteNode(refs[0]))
				require.NoError(t, s.StageFileTransform(path, func(content string) (string, error) {
					return content + "\n### Note\nThree.\n", nil
				}))
				require.NoError(t, s.DeleteNode(refs[0]))
			},
		},
		{
			name:     "stale repeated paragraph edit via newly added anchor ref",
			stories:  "### Story A\nSame.\nstatus:: open\nSame.\n",
			wantKind: ConflictKindCollectionDrift,
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				start := len(head + "### Story A\n")
				require.NoError(t, s.EnsureBlockID(refs[0], "story-a"))
				anchored := NodeRef{NotePath: path, Fragment: "^story-a", Kind: NodeKindEmbedded}
				require.NoError(t, s.SetNarrative(anchored, start, start+len("Same.\n"), "Same.", "First."))
				require.NoError(t, s.SetNarrative(anchored, start, start+len("Same.\n"), "Same.", "Stale."))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeOntologyTestConfig(t, root)
			writeOntologySchema(t, root, embeddedProjectionSchema)
			source := head + tc.stories
			writeOntologyNote(t, root, path, source)
			schema, vault, refs := loadStoryRefs(t, root, path, strings.Count(tc.stories, "### "))
			session := NewEditSession(vault, &obsidian.Note{}, schema)
			tc.stage(t, session, refs)
			result, err := session.Commit(context.Background())
			require.NoError(t, err)
			require.Equal(t, CommitOutcomeConflicted, result.Outcome)
			require.NotEmpty(t, result.Conflicts)
			require.Equal(t, tc.wantKind, result.Conflicts[0].Kind)
			actual, err := os.ReadFile(filepath.Join(root, path))
			require.NoError(t, err)
			require.Equal(t, source, string(actual))
		})
	}
}

func TestEditSessionRejectsAmbiguousExternalDrift(t *testing.T) {
	const head = "---\ntype: Spec\nsummary: Test\n---\n\n# Spec\n\n## User Stories\n\n"
	const path = editRegressionCollectionPath

	for _, tc := range []struct {
		name     string
		before   string
		external string
		wantKind ConflictKind
		stage    func(*testing.T, *EditSession, []NodeRef)
	}{
		{
			name:     "external edit replaces first repeated paragraph",
			before:   "### Story A\nSame.\nstatus:: open\nSame.\n",
			external: "### Story A\nExternal.\nstatus:: open\nSame.\n",
			wantKind: ConflictKindCollectionDrift,
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				start := len(head + "### Story A\n")
				require.NoError(t, s.SetNarrative(refs[0], start, start+len("Same.\n"), "Same.", "Edited."))
			},
		},
		{
			name:     "external edit inserts duplicate unanchored heading before target",
			before:   "### Story A\nOld.\n\n### Story B\nSecond.\n",
			external: "### Story A\nOld.\n\n### Story B\nCopied.\n\n### Story B\nSecond.\n",
			wantKind: ConflictKindMissingNode,
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				require.NoError(t, s.EnsureBlockID(refs[1], "story-b"))
			},
		},
		{
			name:     "external edit deletes first equal sized sibling",
			before:   "### Note\nOne.\n\n### Note\nTwo.\n\n### Note\nSix.\n",
			external: "### Note\nTwo.\n\n### Note\nSix.\n",
			wantKind: ConflictKindMissingNode,
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				require.NoError(t, s.DeleteNode(refs[1]))
			},
		},
		{
			name:     "external edit duplicates narrative paragraph",
			before:   "### Story A\nSame.\nstatus:: open\n",
			external: "### Story A\nSame.\nstatus:: open\nSame.\nstatus:: open\n",
			wantKind: ConflictKindCollectionDrift,
			stage: func(t *testing.T, s *EditSession, refs []NodeRef) {
				start := len(head + "### Story A\n")
				require.NoError(t, s.SetNarrative(refs[0], start, start+len("Same.\n"), "Same.", "Edited."))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeOntologyTestConfig(t, root)
			writeOntologySchema(t, root, embeddedProjectionSchema)
			writeOntologyNote(t, root, path, head+tc.before)
			schema, vault, refs := loadStoryRefs(t, root, path, strings.Count(tc.before, "### "))
			session := NewEditSession(vault, &obsidian.Note{}, schema)
			tc.stage(t, session, refs)
			_, err := session.Preview(context.Background())
			require.NoError(t, err)

			externalContent := head + tc.external
			writeOntologyNote(t, root, path, externalContent)

			result, err := session.Commit(context.Background())
			require.NoError(t, err)
			require.Equal(t, CommitOutcomeConflicted, result.Outcome)
			require.NotEmpty(t, result.Conflicts)
			require.Equal(t, tc.wantKind, result.Conflicts[0].Kind)
			actual, err := os.ReadFile(filepath.Join(root, path))
			require.NoError(t, err)
			require.Equal(t, externalContent, string(actual))
		})
	}
}

func TestEditSessionRejectsExternalDuplicateAncestorForNestedSection(t *testing.T) {
	const head = "---\ntype: Spec\nsummary: Test\n---\n\n# Spec\n\n## User Stories\n\n"
	const path = editRegressionCollectionPath
	const before = "### Story A\n#### Details\nOriginal.\n"
	const external = "### Story A\n#### Details\nCopied.\n\n### Story A\n#### Details\nOriginal.\n"

	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, embeddedProjectionSchema)
	writeOntologyNote(t, root, path, head+before)

	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	vault := obsidian.VaultDefinition{Path: root}
	snapshot, err := LoadDocumentSnapshot(context.Background(), vault, &obsidian.Note{}, path)
	require.NoError(t, err)
	nodes, err := ProjectDocumentNodesFromSnapshot(snapshot, schema)
	require.NoError(t, err)
	var detailsRef NodeRef
	for _, n := range nodes {
		if n.Ref.Kind == NodeKindSection && strings.HasPrefix(n.Ref.Fragment, "details-") {
			detailsRef = n.Ref
		}
	}
	require.False(t, detailsRef.IsZero())

	session := NewEditSession(vault, &obsidian.Note{}, schema)
	require.NoError(t, session.DeleteNode(detailsRef))
	_, err = session.Preview(context.Background())
	require.NoError(t, err)

	writeOntologyNote(t, root, path, head+external)
	result, err := session.Commit(context.Background())
	require.NoError(t, err)
	require.Equal(t, CommitOutcomeConflicted, result.Outcome)
	require.NotEmpty(t, result.Conflicts)
	require.Equal(t, ConflictKindMissingNode, result.Conflicts[0].Kind)

	actual, err := os.ReadFile(filepath.Join(root, path))
	require.NoError(t, err)
	require.Equal(t, head+external, string(actual))
}

func TestEditSessionReordersCollectionAfterRenamingParentSection(t *testing.T) {
	const nestedSchema = `
type Criterion implements Section @node(locator: EMBEDDED) {
  status: String @field
}

type UserStory implements Section @node(locator: EMBEDDED) {
  criteria: [Criterion!] @contains(level: H4)
}

type StoriesSection implements Section {
  stories: [UserStory!] @contains(level: H3)
}

type Spec @node(paths: ["specs/**/*.md"]) {
  summary: String!
  userStoriesSection: StoriesSection @contains(level: H2, heading: "User Stories")
}
`
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, nestedSchema)
	writeOntologyNote(t, root, editRegressionCollectionPath, `---
type: Spec
summary: Test
---

# Spec

## User Stories

### Story A

#### Criterion 1
status:: TODO
^crit-1

#### Criterion 2
status:: TODO
^crit-2
`)
	schema, vault, refs := loadStoryRefs(t, root, editRegressionCollectionPath, 1)
	storyRef := refs[0]

	session := NewEditSession(vault, &obsidian.Note{}, schema)
	require.NoError(t, session.SetScalarField(storyRef, "title", "Story A Renamed"))
	require.NoError(t, session.ReorderCollection(storyRef, "criteria", []string{"^crit-2", "^crit-1"}))

	result, err := session.Commit(context.Background())
	require.NoError(t, err)
	require.Empty(t, result.Conflicts)
	require.Equal(t, CommitOutcomeCommitted, result.Outcome)

	actual, err := os.ReadFile(filepath.Join(root, editRegressionCollectionPath))
	require.NoError(t, err)
	text := string(actual)
	require.Contains(t, text, "### Story A Renamed\n")
	require.Less(t, strings.Index(text, "^crit-2"), strings.Index(text, "^crit-1"))
}

func TestEditSessionRejectsExternalShiftOntoSecondIdenticalParagraph(t *testing.T) {
	const path = editRegressionCollectionPath
	const spacing = len("Same.\nstatus:: open\n")
	const body = "### Story A\nSame.\nstatus:: open\nSame.\n"
	before := "---\ntype: Spec\nsummary: " + strings.Repeat("a", spacing+4) + "\n---\n\n# Spec\n\n## User Stories\n\n" + body
	external := "---\ntype: Spec\nsummary: " + strings.Repeat("a", 4) + "\n---\n\n# Spec\n\n## User Stories\n\n" + body

	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, embeddedProjectionSchema)
	writeOntologyNote(t, root, path, before)

	schema, vault, refs := loadStoryRefs(t, root, path, 1)
	firstStart := strings.Index(before, "Same.\n")
	// Confirm the external edit moves the second paragraph onto the first's exact byte offset.
	require.Equal(t, firstStart, strings.LastIndex(external, "Same.\n"))

	session := NewEditSession(vault, &obsidian.Note{}, schema)
	require.NoError(t, session.SetNarrative(refs[0], firstStart, firstStart+len("Same.\n"), "Same.", "Edited."))
	_, err := session.Preview(context.Background())
	require.NoError(t, err)

	writeOntologyNote(t, root, path, external)
	result, err := session.Commit(context.Background())
	require.NoError(t, err)
	require.Equal(t, CommitOutcomeConflicted, result.Outcome)
	require.NotEmpty(t, result.Conflicts)
	require.Equal(t, ConflictKindCollectionDrift, result.Conflicts[0].Kind)

	actual, err := os.ReadFile(filepath.Join(root, path))
	require.NoError(t, err)
	require.Equal(t, external, string(actual))
}
