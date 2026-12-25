package noteownership

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/noteformat/builtin"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestNewSnapshot_SealsDeterministicCanonicalUniqueCandidates(t *testing.T) {
	t.Parallel()

	input := []Candidate{{Path: "z.md"}, {Path: "a.md", Owner: notediscovery.Note, Present: true}, {Path: "gone.md", Owner: notediscovery.Note}, {Path: "main.go", Owner: notediscovery.Code, Present: true}}
	snapshot, err := newSnapshot(input)
	require.NoError(t, err)
	input[1].Path = "mutated-input.md"
	candidates := snapshot.Candidates()
	require.Equal(t, []string{"a.md", "gone.md", "main.go", "z.md"}, candidatePathStrings(snapshot))
	candidates[0].Path = "changed.md"
	require.Equal(t, "a.md", snapshot.Candidates()[0].Path.String())
	require.Equal(t, []paths.NotePath{"a.md"}, snapshot.NoteKeepPaths(), "only present note owners are kept")

	_, err = newSnapshot([]Candidate{{Path: "a.md"}, {Path: "a.md"}})
	require.Error(t, err)
	_, err = newSnapshot([]Candidate{{Path: "./a.md"}})
	require.Error(t, err)
}

// scopedDiscoveryInput observes every classified path through the production
// CodeLanguage dependency, with the whole fixture root as a code root, so a walk
// beyond the requested scope is visible even if later output were filtered.
func scopedDiscoveryInput(t *testing.T, root string, observed *[]string) DiscoveryInput {
	t.Helper()
	runtime, err := builtin.NewRuntime()
	require.NoError(t, err)
	return DiscoveryInput{
		VaultDefinition: obsidian.VaultDefinition{Path: root},
		Registry:        runtime.Registry(),
		CodeRoots:       []paths.AbsPath{paths.AbsPath(root)},
		CodeLanguage: func(ref paths.CodePathRef) codeanchor.Lang {
			*observed = append(*observed, ref.Rel.String())
			return ""
		},
	}
}

func TestDiscoverScoped_ObservesOnlyRequestedPath(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "changed.md"), []byte("# changed"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "untouched.md"), []byte("# untouched"), 0o600))

	var observed []string
	snapshot, err := DiscoverScoped(context.Background(), scopedDiscoveryInput(t, root, &observed), []paths.RelPath{"notes/changed.md"})
	require.NoError(t, err)
	require.Equal(t, []string{"notes/changed.md"}, observed)
	candidates := snapshot.Candidates()
	require.Len(t, candidates, 1)
	require.Equal(t, "notes/changed.md", candidates[0].Path.String())
	require.Equal(t, notediscovery.Unowned, candidates[0].PreviousOwner)
	require.Equal(t, notediscovery.Note, candidates[0].Owner)
	require.Equal(t, MarkdownFormatID, candidates[0].Provider)
	require.True(t, candidates[0].Present)
}

func TestDiscoverScoped_WalksOnlyRequestedDirectorySubtree(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "changed", "nested"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "changed", "first.md"), []byte("# first"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "changed", "nested", "second.md"), []byte("# second"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "untouched.md"), []byte("# untouched"), 0o600))

	var observed []string
	snapshot, err := DiscoverScoped(context.Background(), scopedDiscoveryInput(t, root, &observed), []paths.RelPath{"changed"})
	require.NoError(t, err)
	require.Equal(t, []string{"changed/first.md", "changed/nested/second.md"}, observed)
	require.Equal(t, []string{"changed/first.md", "changed/nested/second.md"}, candidatePathStrings(snapshot))
}

func TestDiscoverScoped_TracksPersistedDescendantsOfRemovedDirectory(t *testing.T) {
	root := t.TempDir()
	runtime, err := builtin.NewRuntime()
	require.NoError(t, err)

	snapshot, err := DiscoverScoped(context.Background(), DiscoveryInput{
		VaultDefinition:    obsidian.VaultDefinition{Path: root},
		Registry:           runtime.Registry(),
		PersistedNotePaths: []paths.NotePath{"removed/child.md"},
		PersistedCodePaths: []paths.CodePath{"removed/main.go"},
	}, []paths.RelPath{"removed"})
	require.NoError(t, err)
	require.Equal(t, []Candidate{
		{Path: "removed/child.md", PreviousOwner: notediscovery.Note, Owner: notediscovery.Unowned},
		{Path: "removed/main.go", PreviousOwner: notediscovery.Code, Owner: notediscovery.Unowned},
	}, snapshot.Candidates())
}

func candidatePathStrings(snapshot Snapshot) []string {
	candidates := snapshot.Candidates()
	result := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		result = append(result, candidate.Path.String())
	}
	return result
}

// Both discoveries must admit the same symlinked notes. When they differ,
// validation adds a note that the next start retires, so no start is a no-op.
func TestDiscoverAdmitsTheSymlinkedNotesObsidianDiscoveryAdmits(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	for name, body := range map[string]string{
		filepath.Join(root, "notes", "real.md"): "# Real\n",
		filepath.Join(root, "src", "real.go"):   "package src\n",
		filepath.Join(outside, "secret.md"):     "# Secret\n",
	} {
		require.NoError(t, os.MkdirAll(filepath.Dir(name), 0o755))
		require.NoError(t, os.WriteFile(name, []byte(body), 0o600))
	}
	for link, target := range map[string]string{
		"linked.md":     filepath.Join("notes", "real.md"),
		"escape.md":     filepath.Join(outside, "secret.md"),
		"missing.md":    "nowhere.md",
		"src/linked.go": "real.go",
		"folder":        "src",
		"nested":        "notes",
		"notes/link.md": "real.md",
		" backup.txt":   filepath.Join("notes", "real.md"),
	} {
		if err := os.Symlink(target, filepath.Join(root, filepath.FromSlash(link))); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	runtime, err := builtin.NewRuntime()
	require.NoError(t, err)
	input := DiscoveryInput{
		VaultDefinition: obsidian.VaultDefinition{Root: root},
		Registry:        runtime.Registry(),
		CodeRoots:       []paths.AbsPath{paths.ResolveSymlinks(filepath.Join(root, "src"))},
		CodeLanguage:    func(paths.CodePathRef) codeanchor.Lang { return codeanchor.LangGo },
	}
	owned := func(snapshot Snapshot, owner notediscovery.Owner) []string {
		var out []string
		for _, candidate := range snapshot.Candidates() {
			if candidate.Owner == owner {
				out = append(out, candidate.Path.String())
			}
		}
		return out
	}
	full, err := Discover(t.Context(), input)
	require.NoError(t, err)
	want, err := obsidian.DiscoverFiles(input.VaultDefinition)
	require.NoError(t, err)
	require.Equal(t, []string{"linked.md", "notes/link.md", "notes/real.md"}, want)
	require.ElementsMatch(t, want, owned(full, notediscovery.Note))
	require.Equal(t, []string{"src/real.go"}, owned(full, notediscovery.Code))

	scoped, err := DiscoverScoped(t.Context(), input, []paths.RelPath{"linked.md", "missing.md", "src/linked.go", "folder", "nested/link.md"})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"linked.md", "notes/real.md"}, owned(scoped, notediscovery.Note))
	require.Empty(t, owned(scoped, notediscovery.Code))

	vaultPaths, err := paths.NewVaultPaths(root)
	require.NoError(t, err)
	plan, err := BuildTransitionPlan(t.Context(), TransitionInput{VaultPaths: vaultPaths, Snapshot: full, Runtime: runtime, AffectedPaths: map[string]struct{}{"linked.md": {}}})
	require.NoError(t, err)
	source, ok := plan.Source("linked.md")
	require.True(t, ok)
	require.Equal(t, "# Real\n", string(source.Bytes()))
}

// Validation indexes what obsidian.DiscoverFiles returns. A system context note
// that ownership discovery leaves out is retired and re-added on every start.
func TestDiscoverKeepsSystemContextNotesOutsideTheSelection(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"notes/a.md", "src/CONTEXT.md", "src/other.md", "private/CONTEXT.md", "private/secret.md", "node_modules/pkg/CONTEXT.md", ".kb/CONTEXT.md", ".kb/log.md", ".kb/other.md"} {
		abs := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte("# Note\n"), 0o600))
	}
	runtime, err := builtin.NewRuntime()
	require.NoError(t, err)
	definition := obsidian.VaultDefinition{Root: root, Includes: []string{"notes/**/*.md", ".kb/log.md"}, Excludes: []string{"private"}}
	discover := func(t *testing.T, definition obsidian.VaultDefinition, indexed ...paths.NotePath) (present, retired []string) {
		t.Helper()
		snapshot, err := Discover(t.Context(), DiscoveryInput{VaultDefinition: definition, Registry: runtime.Registry(), PersistedNotePaths: indexed})
		require.NoError(t, err)
		for _, candidate := range snapshot.PresentNoteCandidates() {
			present = append(present, candidate.Path.String())
		}
		for _, candidate := range snapshot.OwnershipChangeCandidates() {
			if candidate.PreviousOwner == notediscovery.Note {
				retired = append(retired, candidate.Path.String())
			}
		}
		return present, retired
	}
	validated, err := obsidian.DiscoverFiles(definition)
	require.NoError(t, err)
	outside := []string{".kb/CONTEXT.md", ".kb/log.md", "notes/a.md", "src/CONTEXT.md"}
	require.ElementsMatch(t, append([]string{"private/CONTEXT.md"}, outside...), validated)

	t.Run("added below an excluded folder", func(t *testing.T) {
		present, retired := discover(t, definition)
		require.ElementsMatch(t, outside, present, "validation finds it, so the excluded tree is not walked twice")
		require.Empty(t, retired)
		present, retired = discover(t, definition, "private/CONTEXT.md")
		require.ElementsMatch(t, validated, present, "once indexed it stays")
		require.Empty(t, retired)
	})
	t.Run("deleted below an excluded folder", func(t *testing.T) {
		present, retired := discover(t, definition, "private/gone/CONTEXT.md")
		require.ElementsMatch(t, outside, present)
		require.Equal(t, []string{"private/gone/CONTEXT.md"}, retired)
	})
	t.Run("indexed under a name the tree no longer has", func(t *testing.T) {
		if err := os.Symlink("src", filepath.Join(root, "moved")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		require.NoError(t, os.MkdirAll(filepath.Join(root, "private", "renamed"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, "private", "renamed", "context.md"), nil, 0o600))
		gone := []paths.NotePath{"moved/CONTEXT.md", "private/renamed/CONTEXT.md"}
		present, retired := discover(t, definition, gone...)
		require.ElementsMatch(t, outside, present)
		require.ElementsMatch(t, []string{"moved/CONTEXT.md", "private/renamed/CONTEXT.md"}, retired)
		scoped, err := DiscoverScoped(t.Context(), DiscoveryInput{VaultDefinition: definition, Registry: runtime.Registry(), PersistedNotePaths: gone}, []paths.RelPath{"private"})
		require.NoError(t, err)
		require.Empty(t, scoped.PresentNoteCandidates())
	})
	t.Run("folder becomes excluded, then included", func(t *testing.T) {
		present, retired := discover(t, definition, "private/CONTEXT.md", "private/secret.md")
		require.ElementsMatch(t, validated, present)
		require.Equal(t, []string{"private/secret.md"}, retired)
		open := definition
		open.Excludes = nil
		present, _ = discover(t, open)
		require.ElementsMatch(t, validated, present)
	})
}

// Observing the changed paths again gives what a second full walk gives.
func TestReobserveMatchesFullDiscovery(t *testing.T) {
	root := t.TempDir()
	write := func(path string) {
		t.Helper()
		abs := filepath.Join(root, filepath.FromSlash(path))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte("# "+path), 0o600))
	}
	for _, path := range []string{"keep.md", "notes/edited.md", "notes/removed.md", "notes/folder.md", "notes/linked.md", "notes/folder.md-not/x.md", "ignored/y.md"} {
		write(path)
	}
	write("node_modules/dep/z.md")
	var observed []string
	input := scopedDiscoveryInput(t, root, &observed)
	input.PersistedNotePaths = []paths.NotePath{"keep.md", "gone.md", "notes/edited.md", "notes/removed.md", "notes/folder.md", "notes/linked.md", "node_modules/dep/z.md"}
	before, err := Discover(t.Context(), input)
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(filepath.Join(root, "notes/edited.md"), []byte("a longer body than before"), 0o600))
	for _, path := range []string{"notes/removed.md", "notes/folder.md", "notes/linked.md"} {
		require.NoError(t, os.Remove(filepath.Join(root, path)))
	}
	write("notes/folder.md/inside.md")
	write("notes/added.md")
	require.NoError(t, os.Symlink("../keep.md", filepath.Join(root, "notes/linked.md")))
	changed := []paths.RelPath{"notes/edited.md", "notes/removed.md", "notes/folder.md", "notes/linked.md", "notes/added.md", "gone.md"}

	want, err := Discover(t.Context(), input)
	require.NoError(t, err)
	require.NotEqual(t, before.Candidates(), want.Candidates())
	observed = nil
	got, err := before.Reobserve(t.Context(), input, changed)
	require.NoError(t, err)
	require.Equal(t, want.Candidates(), got.Candidates())
	require.NotContains(t, observed, "keep.md", "an unchanged path is not observed again")
}
