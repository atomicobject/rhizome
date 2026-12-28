package ontology

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const taskListPath = "notes/tasks.md"

func newInlineListSession(t *testing.T, source string) (obsidian.VaultDefinition, *EditSession, NodeRef) {
	t.Helper()
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
type Task implements Section
  @node(locator: EMBEDDED)
  @source(shape: LIST_ITEM, marker: "#task", paths: ["**/*.md"]) {
  waiting: [String!] @field @authoring(style: INLINE_PROPERTY)
  blocked: [String!] @field
  state: String @field @authoring(style: INLINE_PROPERTY)
}
`)
	writeOntologyNote(t, root, taskListPath, source)
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	snapshot, err := BuildDocumentSnapshot(taskListPath, source, time.Time{})
	require.NoError(t, err)
	refs, err := GlobalSourceNodeRefsFromSnapshot(snapshot, schema)
	require.NoError(t, err)
	require.Len(t, refs, 1)
	vault := obsidian.VaultDefinition{Path: root}
	return vault, NewEditSession(vault, &obsidian.Note{}, schema), refs[0]
}

func TestEditSessionInlineListRoundTrip(t *testing.T) {
	const item = "- Report #task\n  state:: pending\n"
	for _, tc := range []struct {
		name, source, expected string
		values                 []string
	}{
		{
			name:     "add two values",
			source:   item,
			expected: item + "  waiting:: Avery Stone: pick a format\n  waiting:: Blake Reed: confirm totals\n",
			values:   []string{"Avery Stone: pick a format", "Blake Reed: confirm totals"},
		},
		{
			name:     "shrink to a single value with a literal comma",
			source:   item + "  waiting:: first\n  owner:: Someone\n  waiting:: second\n",
			expected: item + "  waiting:: Reed, Blake\n  owner:: Someone\n",
			values:   []string{"Reed, Blake"},
		},
		{
			name:     "clear packed and standalone occurrences",
			source:   "- Report #task (waiting:: first)  [state:: open]\r\n  waiting:: second\r\n",
			expected: "- Report #task   [state:: open]\r\n",
		},
		{
			name:     "grow beside other fields",
			source:   "- Report #task (waiting:: old)\t [state:: open] ^report\r\n",
			expected: "- Report #task (waiting:: one, two)\t [state:: open] ^report\r\n  waiting:: three\r\n",
			values:   []string{"one, two", "three"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			vault, session, ref := newInlineListSession(t, tc.source)
			require.NoError(t, session.SetScalarListField(ref, "waiting", tc.values))
			plan, err := session.Preview(ctx)
			require.NoError(t, err)
			require.Len(t, plan.Files, 1)
			assert.Equal(t, tc.expected, plan.Files[0].UpdatedContentPreview)
			result, err := session.Commit(ctx)
			require.NoError(t, err)
			require.True(t, result.Applied)
			written, err := os.ReadFile(filepath.Join(vault.Path, taskListPath))
			require.NoError(t, err)
			assert.Equal(t, tc.expected, string(written))

			store, err := semdb.Open(filepath.Join(vault.Path, ".rhizome", "db.sqlite"))
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, store.Close()) })
			_, err = ensureIndexedForTest(ctx, testkit.NoteMetadataIndexer(t), vault, &obsidian.Note{}, store)
			require.NoError(t, err)
			nodes, err := store.OntologyNodesByPaths(ctx, []string{taskListPath})
			require.NoError(t, err)
			for _, node := range nodes {
				if node.TypeName != "Task" {
					continue
				}
				rows, err := store.OntologyNodeFieldValuesByNodeIDs(ctx, []string{node.NodeID}, []string{"waiting"})
				require.NoError(t, err)
				var got []string
				for _, row := range rows {
					got = append(got, row.ValueText)
				}
				require.Equal(t, tc.values, got)
				return
			}
			t.Fatal("missing indexed Task")
		})
	}
}

func TestEditSessionInlineListReplay(t *testing.T) {
	const item = "- Report #task ^report\n"
	const fields = "  waiting:: one\n  waiting:: two\n"
	for _, tc := range []struct {
		name, current, expected string
		conflict                bool
	}{
		{"keep another field edit", item + fields + "  state:: closed\n", item + "  waiting:: new\n  state:: closed\n", false},
		{"reject a change to the second value", item + "  waiting:: one\n  waiting:: changed\n  state:: open\n", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault, session, ref := newInlineListSession(t, item+fields+"  state:: open\n")
			require.NoError(t, session.SetScalarListField(ref, "waiting", []string{"new"}))
			_, err := session.Preview(t.Context())
			require.NoError(t, err)
			writeOntologyNote(t, vault.Path, taskListPath, tc.current)
			result, err := session.Commit(t.Context())
			require.NoError(t, err)
			written, err := os.ReadFile(filepath.Join(vault.Path, taskListPath))
			require.NoError(t, err)
			if tc.conflict {
				require.False(t, result.Applied)
				require.Len(t, result.Conflicts, 1)
				require.Equal(t, ConflictKindFieldChanged, result.Conflicts[0].Kind)
				require.Equal(t, tc.current, string(written))
				return
			}
			require.True(t, result.Applied)
			require.Equal(t, tc.expected, string(written))
		})
	}
}

func TestEditSessionInlineListBatch(t *testing.T) {
	const source = "- Report #task [waiting::  old]  state:: open\n  waiting::\tolder\n"
	_, session, ref := newInlineListSession(t, source)
	require.NoError(t, session.SetScalarListField(ref, "waiting", []string{"one", "two", "three"}))
	require.NoError(t, session.SetScalarField(ref, "state", "done"))
	plan, err := session.Preview(t.Context())
	require.NoError(t, err)
	require.Len(t, plan.Files, 1)
	require.Equal(t, "- Report #task [waiting::  one]  state:: done\n  waiting::\ttwo\n  waiting:: three\n", plan.Files[0].UpdatedContentPreview)
}

func TestEditSessionInlineListRejectsLossyValues(t *testing.T) {
	for _, value := range []string{"", "a\nb", "first state:: lost", "ends #tag"} {
		t.Run(value, func(t *testing.T) {
			const source = "- Report #task\n"
			vault, session, ref := newInlineListSession(t, source)
			require.NoError(t, session.SetScalarListField(ref, "waiting", []string{"ok", value}))
			result, err := session.Commit(t.Context())
			require.NoError(t, err)
			require.False(t, result.Applied)
			require.Len(t, result.Conflicts, 1)
			require.Equal(t, ConflictKindUnsupportedTarget, result.Conflicts[0].Kind)
			written, err := os.ReadFile(filepath.Join(vault.Path, taskListPath))
			require.NoError(t, err)
			require.Equal(t, source, string(written))
		})
	}
}

func TestEditSessionInlineListClearAbsent(t *testing.T) {
	const source = "- Report #task"
	_, session, ref := newInlineListSession(t, source)
	require.NoError(t, session.SetScalarListField(ref, "waiting", []string{}))
	plan, err := session.Preview(t.Context())
	require.NoError(t, err)
	require.Len(t, plan.Files, 1)
	require.False(t, plan.Files[0].HasMaterialChange)
	require.Equal(t, source, plan.Files[0].UpdatedContentPreview)
}

func TestEditSessionInlineListProtectsPackedFields(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		values       []string
	}{
		{"clearing exposes prose to a neighbor", "- Report #task owner:: Sam (waiting:: x) (waiting:: y) by Friday\n", nil},
		{"a shared bracket does not protect a trailing tag", "- Report #task [waiting:: old state:: open]\n", []string{"new #tag"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault, session, ref := newInlineListSession(t, tc.source)
			require.NoError(t, session.SetScalarListField(ref, "waiting", tc.values))
			result, err := session.Commit(t.Context())
			require.NoError(t, err)
			require.False(t, result.Applied)
			require.Len(t, result.Conflicts, 1)
			require.Equal(t, ConflictKindUnsupportedTarget, result.Conflicts[0].Kind)
			written, err := os.ReadFile(filepath.Join(vault.Path, taskListPath))
			require.NoError(t, err)
			require.Equal(t, tc.source, string(written))
		})
	}
}

func TestEditSessionInlineListKeepsBulletText(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
type Details implements Section { waiting: [String!] @field }
type Report @node(paths: ["notes/*.md"]) {
 details: Details @contains(level: H2, heading: "Details")
}
`)
	const source = "# Report\n\n## Details\n- Contacts\n    - waiting:: old\n    - waiting:: later\n"
	writeOntologyNote(t, root, taskListPath, source)
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	vault := obsidian.VaultDefinition{Path: root}
	note, err := ProjectNote(t.Context(), vault, &obsidian.Note{}, schema, taskListPath)
	require.NoError(t, err)
	refs := note.Fields["details"].ChildRefs
	require.Len(t, refs, 1)
	session := NewEditSession(vault, &obsidian.Note{}, schema)
	require.NoError(t, session.SetScalarListField(refs[0], "waiting", []string{"see owner:: Sam", "later"}))
	plan, err := session.Preview(t.Context())
	require.NoError(t, err)
	require.Len(t, plan.Files, 1)
	require.Equal(t, "# Report\n\n## Details\n- Contacts\n    - waiting:: see owner:: Sam\n    - waiting:: later\n", plan.Files[0].UpdatedContentPreview)
}

func TestEditSessionInlineListPreservesSectionKeyCasing(t *testing.T) {
	const schemaText = `
type Details implements Section { waiting: [String!] @field }
type Report @node(paths: ["notes/*.md"]) {
  details: Details @contains(level: H2, heading: "Details")
}
`
	for _, tc := range []struct{ name, source, expected string }{
		{
			name:     "grow capitalized key",
			source:   "# Report\n\n## Details\nWaiting:: old\n",
			expected: "# Report\n\n## Details\nWaiting:: new\nWaiting:: more\n",
		},
		{
			name:     "unify mixed key casing",
			source:   "# Report\n\n## Details\nWaiting:: old\nwaiting:: later\n",
			expected: "# Report\n\n## Details\nWaiting:: new\nWaiting:: more\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeOntologyTestConfig(t, root)
			writeOntologySchema(t, root, schemaText)
			writeOntologyNote(t, root, taskListPath, tc.source)
			schema, err := ontoschema.LoadSchema(root)
			require.NoError(t, err)
			vault := obsidian.VaultDefinition{Path: root}
			note, err := ProjectNote(t.Context(), vault, &obsidian.Note{}, schema, taskListPath)
			require.NoError(t, err)
			refs := note.Fields["details"].ChildRefs
			require.Len(t, refs, 1)

			session := NewEditSession(vault, &obsidian.Note{}, schema)
			require.NoError(t, session.SetScalarListField(refs[0], "waiting", []string{"new", "more"}))
			plan, err := session.Preview(t.Context())
			require.NoError(t, err)
			require.Len(t, plan.Files, 1)
			assert.Equal(t, tc.expected, plan.Files[0].UpdatedContentPreview)

			result, err := session.Commit(t.Context())
			require.NoError(t, err)
			require.True(t, result.Applied)
			written, err := os.ReadFile(filepath.Join(vault.Path, taskListPath))
			require.NoError(t, err)
			assert.Equal(t, tc.expected, string(written))

			snapshot, err := BuildDocumentSnapshot(taskListPath, string(written), time.Time{})
			require.NoError(t, err)
			require.Len(t, snapshot.Sections, 1)
			require.Len(t, snapshot.Sections[0].Children, 1)
			props := SectionInlineProperties(SectionOwnContent(snapshot.Sections[0].Children[0]))
			require.Equal(t, map[string][]string{"Waiting": {"new", "more"}}, props)
		})
	}
}

func TestEditSessionInlineListBatchClearPreservesNeighbor(t *testing.T) {
	const source = "- Report #task owner:: Sam (waiting:: x) (blocked:: y) by Friday\n"
	vault, session, ref := newInlineListSession(t, source)
	for _, field := range []string{"waiting", "blocked"} {
		require.NoError(t, session.SetScalarListField(ref, field, nil))
	}
	result, err := session.Commit(t.Context())
	require.NoError(t, err)
	require.False(t, result.Applied)
	require.Len(t, result.Conflicts, 1)
	require.Equal(t, ConflictKindUnsupportedTarget, result.Conflicts[0].Kind)
	written, err := os.ReadFile(filepath.Join(vault.Path, taskListPath))
	require.NoError(t, err)
	require.Equal(t, source, string(written))
}

func TestEditSessionInlineListRejectsHiddenProperty(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		values       []string
	}{
		{"new values pair backticks", "# Report\n", []string{"a ` b", "c ` d"}},
		{"clearing leaves indented code", "# Report\n\n[waiting:: a]  [waiting:: b]  [owner:: Sam]\n", nil},
		{"replacement hides the next property", "# Report\n\nwaiting:: a\nowner:: Sam\nwaiting:: b\n", []string{"a ` b", "c ` d"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeOntologyTestConfig(t, root)
			writeOntologySchema(t, root, `type Report @node(paths: ["notes/*.md"]) {
 waiting: [String!] @field(sourceKind: INLINE)
 }`)
			writeOntologyNote(t, root, taskListPath, tc.source)
			schema, err := ontoschema.LoadSchema(root)
			require.NoError(t, err)
			session := NewEditSession(obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, schema)
			require.NoError(t, session.SetScalarListField(NodeRef{NotePath: taskListPath, Kind: NodeKindNote}, "waiting", tc.values))
			result, err := session.Commit(t.Context())
			require.NoError(t, err)
			require.False(t, result.Applied)
			require.Len(t, result.Conflicts, 1)
			require.Equal(t, ConflictKindUnsupportedTarget, result.Conflicts[0].Kind)
			written, err := os.ReadFile(filepath.Join(root, taskListPath))
			require.NoError(t, err)
			require.Equal(t, tc.source, string(written))
		})
	}
}
