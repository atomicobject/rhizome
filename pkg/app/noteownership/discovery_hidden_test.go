package noteownership

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/atomicobject/rhizome/pkg/noteformat/builtin"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

// Index discovery reaches a hidden directory only through an include that names
// a path inside it, as obsidian discovery does; broad globs stay out.
func TestDiscoverReachesHiddenDirectoryOnlyThroughExplicitInclude(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"notes/a.md", ".kb/curation/_conflicts.md", ".kb/config/vault.md", ".github/notes.md"} {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, rel), []byte("# x\n"), 0o600))
	}
	runtime, err := builtin.NewRuntime()
	require.NoError(t, err)
	snapshot, err := Discover(context.Background(), DiscoveryInput{
		VaultDefinition: obsidian.VaultDefinition{Root: root, Includes: []string{"**/*.md", ".kb/curation/_conflicts.md"}},
		Registry:        runtime.Registry(),
	})
	require.NoError(t, err)
	var notes []string
	for _, candidate := range snapshot.Candidates() {
		if candidate.Owner == notediscovery.Note {
			notes = append(notes, candidate.Path.String())
		}
	}
	require.Equal(t, []string{".kb/curation/_conflicts.md", "notes/a.md"}, notes)
}

// Obsidian discovery and the ownership selector agree that a scoped include
// selects a default-format file whatever its extension's case, through a
// brace list and inside an explicitly included hidden directory too. The root holds only a letterless
// entry, so its case policy stays exact, as on a case-sensitive filesystem.
func TestScopedIncludeSelectsDefaultExtensionInAnyCase(t *testing.T) {
	root := t.TempDir()
	files := []string{"1/docs/Guide.HTML", "1/docs/deep/Page.Htm", "1/.kb/Board.HTML", "1/docs/notes.txt", "1/brace/Report.HTM", "1/brace/Skip.txt"}
	for _, rel := range files {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, rel), []byte("<p>x</p>\n"), 0o600))
	}
	def := obsidian.VaultDefinition{Root: root, Includes: []string{"1/docs/**/*.html", "1/docs/**/*.htm", "1/.kb/*.html", "1/brace/*.{html,htm}"}}
	want := []string{"1/.kb/Board.HTML", "1/brace/Report.HTM", "1/docs/Guide.HTML", "1/docs/deep/Page.Htm"}

	discovered, err := obsidian.DiscoverFiles(def)
	require.NoError(t, err)
	slices.Sort(discovered)
	require.Equal(t, want, discovered)

	runtime, err := builtin.NewRuntime()
	require.NoError(t, err)
	selector, err := CompileSelector(SelectorInput{VaultDefinition: def, Registry: runtime.Registry()})
	require.NoError(t, err)
	var owned []string
	for _, rel := range files {
		selection, err := selector.Select(paths.RelPath(rel))
		require.NoError(t, err)
		if selection.Owner == notediscovery.Note {
			owned = append(owned, rel)
		}
	}
	slices.Sort(owned)
	require.Equal(t, want, owned)
}
