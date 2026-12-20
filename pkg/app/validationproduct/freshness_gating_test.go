package validationproduct

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/stretchr/testify/require"
)

func TestRefreshIfStaleOfflineFlipLinkHygieneNonNoteFile(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()
	vaultDef, store := openFreshnessVault(t, root, map[string]string{
		".rhizome/config.yml": "notes:\n  includes: ['notes/*.md']\n  links: both\nvalidation:\n  default:\n    add: [link-hygiene]\n    skip: [ontology, identifiers, broken-links]\n",
		"notes/target.md":     "---\naliases: [diagram.png]\n---\n# Target\n",
		"notes/source.md":     "# Source\n\nSee [[diagram.png]].\n",
	})
	metadata := testProjectionNoteMetadata(t)

	runFresh := func() (bool, semdb.ValidationStateSnapshot) {
		t.Helper()
		coord := NewRefreshCoordinator(RefreshCoordinatorOptions{
			Store: store, VaultDef: vaultDef, NoteMetadata: metadata, MaxIssues: 100,
		})
		ran, err := coord.RefreshIfStale(ctx)
		require.NoError(t, err)
		read, err := store.GetValidationStateSnapshot(ctx)
		require.NoError(t, err)
		return ran, read
	}

	ran, snap1 := runFresh()
	require.True(t, ran)
	require.Equal(t, []string{"link_hygiene"}, snap1.Snapshot.SelectedChecks)
	require.Equal(t, 1, snap1.Snapshot.IssueCount, "alias wikilink must report a link_hygiene issue when no attachment exists")

	ran, _ = runFresh()
	require.False(t, ran, "unchanged restart must reuse snapshot")

	// Offline addition of the attachment resolves [[diagram.png]] as a real file
	// instead of an alias, so link_hygiene must rerun and drop the issue.
	writeFixtureFile(t, root, "assets/diagram.png", "pngbytes")
	ran, snap2 := runFresh()
	require.True(t, ran, "offline non-note attachment addition must invalidate link_hygiene snapshot")
	require.Equal(t, 0, snap2.Snapshot.IssueCount)
}

func TestRefreshIfStaleOfflineFlipStrictBrokenLinksGitHistory(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()
	runGit := func(extraEnv []string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		cmd.Env = append(append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		), extraEnv...)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, string(out))
	}
	runGit(nil, "init")
	vaultDef, store := openFreshnessVault(t, root, map[string]string{
		".rhizome/config.yml": "notes:\n  includes: ['notes/*.md']\n  links: both\nvalidation:\n  default:\n    skip: [ontology, identifiers]\n  brokenLinks:\n    placeholders: strict\n",
		"notes/a.md":          "# A\n\nSee [[Alpha]].\n",
		"notes/Zeta.md":       "# Same\n",
	})
	runGit(nil, "add", ".rhizome/config.yml", "notes/a.md", "notes/Zeta.md")
	runGit(nil, "commit", "-m", "initial without rename")

	metadata := testProjectionNoteMetadata(t)
	runFresh := func() (bool, semdb.ValidationStateSnapshot) {
		t.Helper()
		coord := NewRefreshCoordinator(RefreshCoordinatorOptions{
			Store: store, VaultDef: vaultDef, NoteMetadata: metadata, MaxIssues: 100,
		})
		ran, err := coord.RefreshIfStale(ctx)
		require.NoError(t, err)
		read, err := store.GetValidationStateSnapshot(ctx)
		require.NoError(t, err)
		return ran, read
	}

	ran, snap1 := runFresh()
	require.True(t, ran)
	require.Equal(t, 1, snap1.Snapshot.IssueCount)
	require.Len(t, snap1.Snapshot.Actions, 1)
	require.Empty(t, snap1.Snapshot.Actions[0].CandidatePaths, "without rename history no retarget candidate is proposed")

	ran, _ = runFresh()
	require.False(t, ran)

	// Rewrite git history offline so Alpha.md -> Zeta.md exists as a rename
	// while keeping the working-tree note bytes completely identical.
	runGit(nil, "checkout", "--orphan", "with-rename")
	runGit(nil, "rm", "--cached", "notes/Zeta.md")
	require.NoError(t, os.Rename(filepath.Join(root, "notes", "Zeta.md"), filepath.Join(root, "notes", "Alpha.md")))
	runGit(nil, "add", ".rhizome/config.yml", "notes/a.md", "notes/Alpha.md")
	runGit(nil, "commit", "-m", "add Alpha")
	runGit(nil, "mv", "notes/Alpha.md", "notes/Zeta.md")
	runGit(nil, "commit", "-m", "rename Alpha to Zeta")

	ran, snap2 := runFresh()
	require.True(t, ran, "offline git history change must invalidate broken_links even under placeholders: strict")
	require.Equal(t, 1, snap2.Snapshot.IssueCount)
	require.Len(t, snap2.Snapshot.Actions, 1)
	require.Equal(t, []string{"notes/Zeta.md"}, snap2.Snapshot.Actions[0].CandidatePaths, "strict broken_links must surface the git rename retarget candidate after rerun")
}

func TestRefreshIfStaleOfflineFlipIdentifiersGitProvenance(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()
	runGit := func(extraEnv []string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		cmd.Env = append(append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		), extraEnv...)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, string(out))
	}
	runGit(nil, "init")
	vaultDef, store := openFreshnessVault(t, root, map[string]string{
		".rhizome/config.yml": "notes:\n  includes: ['specs/*.md']\n  links: both\nvalidation:\n  default:\n    skip: [ontology, broken-links]\n",
		".rhizome/ontology/schema.graphql": `
type Spec @node(paths: ["specs/*.md"], propertyCase: AS_DEFINED) {
  id: String! @field @identifier(preferred: true, prefix: "SPEC", separator: "-", pad: 4)
  aliases: [String!] @field
}
`,
		"specs/a.md": "---\nid: SPEC-0001\naliases: [SPEC-0001]\n---\n",
		"specs/b.md": "---\nid: SPEC-0001\naliases: [SPEC-0001]\n---\n",
	})

	metadata := testProjectionNoteMetadata(t)
	runFresh := func() (bool, semdb.ValidationStateSnapshot) {
		t.Helper()
		coord := NewRefreshCoordinator(RefreshCoordinatorOptions{
			Store: store, VaultDef: vaultDef, NoteMetadata: metadata, MaxIssues: 100,
		})
		ran, err := coord.RefreshIfStale(ctx)
		require.NoError(t, err)
		read, err := store.GetValidationStateSnapshot(ctx)
		require.NoError(t, err)
		return ran, read
	}
	keeperPath := func(snap semdb.ValidationStateSnapshot) string {
		t.Helper()
		page, err := store.GetValidationDiagnosticsPage(ctx, semdb.ValidationDiagnosticPageRequest{
			Generation: snap.State.PublishedGeneration,
			Limit:      10,
		})
		require.NoError(t, err)
		require.NotEmpty(t, page.Diagnostics)
		var data validate.IdentifierCollisionData
		require.NoError(t, json.Unmarshal(page.Diagnostics[0].Evidence, &data))
		return data.Keeper.NodePath
	}

	ran, snap1 := runFresh()
	require.True(t, ran)
	require.Equal(t, []string{"identifiers"}, snap1.Snapshot.SelectedChecks)
	require.Equal(t, "specs/a.md", keeperPath(snap1),
		"without git provenance canonical-key fallback keeps specs/a.md")

	ran, _ = runFresh()
	require.False(t, ran)

	// Commit specs/b.md first and specs/a.md second without touching file bytes.
	runGit([]string{"GIT_AUTHOR_DATE=1700000100 +0000", "GIT_COMMITTER_DATE=1700000100 +0000"}, "add", ".rhizome/config.yml", ".rhizome/ontology/schema.graphql", "specs/b.md")
	runGit([]string{"GIT_AUTHOR_DATE=1700000100 +0000", "GIT_COMMITTER_DATE=1700000100 +0000"}, "commit", "-m", "introduce SPEC-0001 in specs/b.md")
	runGit([]string{"GIT_AUTHOR_DATE=1700000200 +0000", "GIT_COMMITTER_DATE=1700000200 +0000"}, "add", "specs/a.md")
	runGit([]string{"GIT_AUTHOR_DATE=1700000200 +0000", "GIT_COMMITTER_DATE=1700000200 +0000"}, "commit", "-m", "duplicate SPEC-0001 in specs/a.md")

	ran, snap2 := runFresh()
	require.True(t, ran, "offline git history change must invalidate identifiers snapshot")
	require.Equal(t, "specs/b.md", keeperPath(snap2),
		"with git provenance specs/b.md becomes keeper")
}
