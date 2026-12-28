package operations

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestPlannedExpressionLoadsUniverseOnlyWhenNoIndexCanNarrow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	entry := func(path string, frontmatter map[string]any, tags ...string) testNoteEntry {
		return testNoteEntry{Path: path, Frontmatter: frontmatter, Tags: tags, ModTime: time.Unix(1, 0)}
	}
	note := &metadataSnapshotNote{entries: []testNoteEntry{
		entry("specs/search.md", map[string]any{"aliases": []any{"SPEC-001", "Shared"}, "status": "active"}, "area/one"),
		entry("specs/other.md", map[string]any{"aliases": []any{"shared", "Cafe\u0301"}, "status": "done"}, "area"),
		entry("notes/foo-bar.md", map[string]any{"status": "active"}, "areas"),
		entry("notes/foo-xbar.md", nil),
	}}
	for i := range 30 {
		note.entries = append(note.entries, entry(fmt.Sprintf("unrelated/n%02d.md", i), nil))
	}
	for i := range note.entries {
		content := "---\n"
		for key, value := range note.entries[i].Frontmatter {
			if list, ok := value.([]any); ok {
				content += key + ":\n"
				for _, item := range list {
					content += fmt.Sprintf("  - %v\n", item)
				}
				continue
			}
			content += fmt.Sprintf("%s: %v\n", key, value)
		}
		content += "---\n"
		for _, tag := range note.entries[i].Tags {
			content += "#" + tag + "\n"
		}
		note.entries[i].Content = content
	}
	_, err = testkit.NoteMetadataIndexer(t).EnsureIndexed(ctx, obsidian.VaultDefinition{Path: root}, note, store)
	require.NoError(t, err)

	allPaths, err := store.CurrentNoteMetadataPaths(ctx)
	require.NoError(t, err)
	require.Len(t, allPaths, len(note.entries))
	allRows, err := store.CurrentNoteMetadataRowsByPaths(ctx, allPaths)
	require.NoError(t, err)

	for _, test := range []struct {
		args         []string
		want         []string
		wantUniverse bool
	}{
		{args: []string{"find:SPEC-001"}, want: []string{"specs/search.md"}},
		{args: []string{"find:spec-001"}, want: []string{"specs/search.md"}},
		{args: []string{"find:[[SPEC-001|label]]"}, want: []string{"specs/search.md"}},
		{args: []string{"find:CAFÉ"}, want: []string{"specs/other.md"}},
		{args: []string{"find:missing"}, want: []string{}},
		{args: []string{"find:Shared"}, want: []string{"specs/other.md", "specs/search.md"}},
		{args: []string{"find:foo-bar"}, want: []string{"notes/foo-bar.md"}},
		{args: []string{"tag:area"}, want: []string{"specs/other.md", "specs/search.md"}},
		{args: []string{"status:active"}, want: []string{"notes/foo-bar.md", "specs/search.md"}},
		{args: []string{"specs/search.md"}, want: []string{"specs/search.md"}},
		{args: []string{"specs"}, want: []string{"specs/other.md", "specs/search.md"}},
		{args: []string{"tag:area", "OR", "find:foo-bar"}, want: []string{"notes/foo-bar.md", "specs/other.md", "specs/search.md"}},
		{args: []string{"status:active", "AND", "NOT", "tag:area"}, want: []string{"notes/foo-bar.md"}},
		{args: []string{"status:active", "AND", "find:foo*bar"}, want: []string{"notes/foo-bar.md"}},
		{args: []string{"NOT", "unrelated"}, want: []string{"notes/foo-bar.md", "notes/foo-xbar.md", "specs/other.md", "specs/search.md"}, wantUniverse: true},
		{args: []string{"find:foo*bar"}, want: []string{"notes/foo-bar.md", "notes/foo-xbar.md"}, wantUniverse: true},
		{args: []string{"*"}, want: allPaths, wantUniverse: true},
	} {
		_, expr, err := ParseInputsWithExpression(test.args)
		require.NoError(t, err, test.args)

		state := &storePlannerState{store: store}
		matches, ok, err := evalPlannedExpressionSet(ctx, state, buildPlannedExpression(expr), nil)
		require.NoError(t, err, test.args)
		require.True(t, ok, test.args)
		require.Equal(t, test.want, pathSetToSortedSlice(matches), test.args)
		require.Equal(t, test.wantUniverse, state.universe != nil, "%v loaded the vault's path list", test.args)

		full, err := evalExpressionSet(ctx, store, expr, allRows, sliceToPathSet(allPaths))
		require.NoError(t, err, test.args)
		require.Equal(t, pathSetToSortedSlice(full), pathSetToSortedSlice(matches), test.args)

		scoped, ok, err := evaluatePlannedExpressionMatchesWithStore(ctx, store, buildPlannedExpression(expr), []string{"specs/search.md"})
		require.NoError(t, err, test.args)
		require.True(t, ok, test.args)
		require.Equal(t, pathSetToSortedSlice(intersectPathSets(full, sliceToPathSet([]string{"specs/search.md"}))), scoped, test.args)
	}
}

func TestListFilesMixedSpacedPathWithReadyIndex(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()
	original := map[string]string{
		"Inbox/a.md":  "---\nold: regular\ntags: [normal]\n---\nregular sentinel\n",
		" Inbox/a.md": "---\nold: literal\n---\nliteral sentinel\n",
	}
	writeVaultFiles(t, root, map[string]string{"Inbox/a.md": original["Inbox/a.md"]})

	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	note := &obsidian.Note{}
	vaultDef := obsidian.VaultDefinition{Path: root}
	_, err = testkit.NoteMetadataIndexer(t).EnsureIndexed(ctx, vaultDef, note, store)
	require.NoError(t, err)
	require.True(t, metadataStoreReady(ctx, vaultDef, note, store))

	writeVaultFiles(t, root, map[string]string{" Inbox/a.md": original[" Inbox/a.md"]})

	for _, args := range [][]string{
		{" Inbox/a.md", "tag:nomatch"},
		{"./ Inbox/a.md", "tag:nomatch"},
	} {
		inputs, expr, err := ParseInputsWithExpression(args)
		require.NoError(t, err, args)

		files, err := ListFiles(stubVault{path: root}, note, ListParams{
			Inputs:       inputs,
			Expression:   expr,
			SessionStore: store,
		})
		require.NoError(t, err, args)
		require.Equal(t, []string{" Inbox/a.md"}, files, args)

		_, err = DeletePropertiesWithWorkers(ctx, stubVault{path: root}, note, []string{"old"}, files, false, 1)
		require.ErrorContains(t, err, `" Inbox/a.md"`, args)

		for name, want := range original {
			data, readErr := os.ReadFile(filepath.Join(root, name))
			require.NoError(t, readErr, name)
			require.Equal(t, want, string(data), "%v %q", args, name)
		}
	}
}
