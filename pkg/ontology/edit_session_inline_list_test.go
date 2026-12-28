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
