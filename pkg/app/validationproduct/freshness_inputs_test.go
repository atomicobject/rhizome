package validationproduct

import (
	"context"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func writeFixtureFile(t *testing.T, root, rel, content string) {
	t.Helper()
	abs := filepath.Join(root, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
	require.NoError(t, os.WriteFile(abs, []byte(content), 0o644))
}

func openFreshnessVault(t *testing.T, root string, files map[string]string) (obsidian.VaultDefinition, *semdb.Store) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	for rel, content := range files {
		writeFixtureFile(t, root, rel, content)
	}
	vaultDef, err := repoconfig.LoadDefinitionFromPath(root)
	require.NoError(t, err)
	store, err := sqlitefixture.Open(repoconfig.UnifiedIndexPath(root, ""))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	return vaultDef, store
}

func TestRefreshIfStaleOfflineFlipNonNoteAttachmentAndIgnoredNote(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()
	vaultDef, store := openFreshnessVault(t, root, map[string]string{
		".rhizome/config.yml": "notes:\n  includes: ['notes/*.md']\n  links: both\nvalidation:\n  brokenLinks:\n    placeholders: strict\n",
		".rhizome/ignore":     "ignored/\n",
		"notes/a.md":          "# A\n\nSee [[report.pdf]] and [[ref#Target]].\n",
		"ignored/ref.md":      "# OldSec\n",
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
	require.Equal(t, 2, snap1.Snapshot.IssueCount, "missing attachment and missing ignored-note heading must both be reported")

	// Unchanged restart reuses snapshot.
	ran, _ = runFresh()
	require.False(t, ran)

	// Offline add of non-note attachment flips fingerprint and resolves one issue.
	writeFixtureFile(t, root, "assets/report.pdf", "pdfbytes")
	ran, snap2 := runFresh()
	require.True(t, ran, "offline attachment addition must force revalidation")
	require.Equal(t, 1, snap2.Snapshot.IssueCount)

	// Offline same-size edit to ignored note flips fingerprint and resolves the second issue.
	writeFixtureFile(t, root, "ignored/ref.md", "# Target\n")
	ran, snap3 := runFresh()
	require.True(t, ran, "offline same-size ignored-note edit must force revalidation")
	require.Equal(t, 0, snap3.Snapshot.IssueCount)
}

func TestRefreshIfStaleOfflineFlipNestedGitRepoIndexAndShallow(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repoRoot := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repoRoot}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, string(out))
	}
	runGit("init")
	vaultRoot := filepath.Join(repoRoot, "docs", "vault")
	vaultDef, store := openFreshnessVault(t, vaultRoot, map[string]string{
		".rhizome/config.yml": "notes:\n  includes: ['notes/*.md']\n  links: both\n",
		"notes/a.md":          "# A\n\nSee [[Missing]].\n",
	})
	runGit("add", "docs/vault/notes/a.md", "docs/vault/.rhizome/config.yml")
	runGit("commit", "-m", "initial")

	metadata := testProjectionNoteMetadata(t)
	runFresh := func() bool {
		t.Helper()
		coord := NewRefreshCoordinator(RefreshCoordinatorOptions{
			Store: store, VaultDef: vaultDef, NoteMetadata: metadata, MaxIssues: 100,
		})
		ran, err := coord.RefreshIfStale(ctx)
		require.NoError(t, err)
		return ran
	}

	require.True(t, runFresh())
	require.False(t, runFresh(), "unchanged nested git vault must reuse snapshot")

	// Staging a file changes .git/index in parent repo without changing HEAD.
	writeFixtureFile(t, repoRoot, "staged.txt", "content\n")
	runGit("add", "staged.txt")
	require.True(t, runFresh(), "offline .git/index change must force revalidation")
	require.False(t, runFresh())

	// Flipping .git/shallow in parent repo changes shallow status without changing HEAD.
	require.NoError(t, os.WriteFile(filepath.Join(repoRoot, ".git", "shallow"), []byte("0000000000000000000000000000000000000000\n"), 0o644))
	require.True(t, runFresh(), "offline .git/shallow change must force revalidation")
}

func TestRefreshIfStaleOfflineFlipStarterTemplateYAML(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()
	vaultDef, store := openFreshnessVault(t, root, map[string]string{
		".rhizome/config.yml":            "notes:\n  includes: ['**/*.md']\n  links: both\nvalidation:\n  brokenLinks:\n    placeholders: strict\n",
		"starters/demo/agents/AGENTS.md": "See [[Recipient]].\n",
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
	require.Equal(t, 1, snap1.Snapshot.IssueCount, "without template.yaml starter AGENTS.md is not exempt")
	ran, _ = runFresh()
	require.False(t, ran)

	// Offline creation of starter template.yaml exempts starters/demo/agents/AGENTS.md.
	writeFixtureFile(t, root, "starters/demo/template.yaml", "id: demo\n")
	ran, snap2 := runFresh()
	require.True(t, ran, "offline starter template.yaml creation must force revalidation")
	require.Equal(t, 0, snap2.Snapshot.IssueCount)
}

func TestRefreshIfStaleOfflineFlipCodeScanWhenCodeDisabled(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()
	vaultDef, store := openFreshnessVault(t, root, map[string]string{
		".rhizome/config.yml":              "notes:\n  includes: ['notes/*.md']\ncode:\n  enabled: false\n  scan: ['scripts/*.sh']\nvalidation:\n  brokenLinks:\n    placeholders: strict\n",
		".rhizome/ontology/schema.graphql": "type Doc @node(paths: [\"notes/*.md\"]) { title: String }\n",
		"notes/a.md":                       "# A\n",
		"scripts/check.sh":                 "#!/bin/sh\necho ok\n",
	})
	metadata := testProjectionNoteMetadata(t)
	runFresh := func() bool {
		t.Helper()
		coord := NewRefreshCoordinator(RefreshCoordinatorOptions{
			Store: store, VaultDef: vaultDef, NoteMetadata: metadata, MaxIssues: 100,
		})
		ran, err := coord.RefreshIfStale(ctx)
		require.NoError(t, err)
		return ran
	}

	require.True(t, runFresh())
	require.False(t, runFresh())

	writeFixtureFile(t, root, "scripts/check.sh", "#!/bin/sh\n# [[notes/a#^blk1]]\n")
	require.True(t, runFresh(), "offline edit to code.scan file must force revalidation even when code.enabled is false")
}

func TestRefreshIfStaleOfflineFlipOntologyReadiness(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()
	vaultDef, store := openFreshnessVault(t, root, map[string]string{
		".rhizome/config.yml":              "notes:\n  includes: ['notes/*.md']\nvalidation:\n  brokenLinks:\n    placeholders: strict\n",
		".rhizome/ontology/schema.graphql": "type Doc @node(paths: [\"notes/*.md\"]) { title: String }\n",
		"notes/a.md":                       "---\ntitle: A\n---\n# A\n",
	})
	metadata := testProjectionNoteMetadata(t)
	runFresh := func() bool {
		t.Helper()
		coord := NewRefreshCoordinator(RefreshCoordinatorOptions{
			Store: store, VaultDef: vaultDef, NoteMetadata: metadata, MaxIssues: 100,
		})
		ran, err := coord.RefreshIfStale(ctx)
		require.NoError(t, err)
		return ran
	}

	require.True(t, runFresh())
	require.False(t, runFresh())

	// Clearing ontology_readiness offline must invalidate the cached snapshot.
	_, err := store.DB().ExecContext(ctx, `DELETE FROM ontology_readiness`)
	require.NoError(t, err)
	require.True(t, runFresh(), "cleared ontology_readiness must force revalidation")
}

func TestApplicabilityDriftBetweenPrepareAndPublishRejectsSnapshot(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()
	vaultDef, store := openFreshnessVault(t, root, map[string]string{
		".rhizome/config.yml": "notes:\n  includes: ['notes/*.md']\nvalidation:\n  brokenLinks:\n    placeholders: strict\n",
		"notes/a.md":          "# A\n",
	})
	metadata := testProjectionNoteMetadata(t)

	// Publish generation 1 cleanly (no .rhizome/tasks directory yet).
	initial := NewRefreshCoordinator(RefreshCoordinatorOptions{
		Store: store, VaultDef: vaultDef, NoteMetadata: metadata, MaxIssues: 100,
	})
	require.NoError(t, initial.Refresh(ctx))

	// During generation 2, add .rhizome/tasks after RunLive already called
	// Prepare (so observed applicability has TasksPresent=false while postFP
	// sees TasksPresent=true).
	raced := NewRefreshCoordinator(RefreshCoordinatorOptions{
		Store: store, VaultDef: vaultDef, NoteMetadata: metadata, MaxIssues: 100,
		Run: func(runCtx context.Context) (AuthoritativeRun, error) {
			run, err := RunLive(runCtx, metadata, vaultDef, 100, nil)
			if err != nil {
				return AuthoritativeRun{}, err
			}
			writeFixtureFile(t, root, ".rhizome/tasks/daily.md", "---\nschedule: '0 9 * * *'\n---\n# Daily\n")
			return run, nil
		},
	})
	err := raced.Refresh(ctx)
	require.ErrorIs(t, err, ErrRefreshSuperseded)
	require.ErrorIs(t, err, ErrValidationInputsChanged)

	after, err := store.GetValidationStateSnapshot(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(1), after.State.PublishedGeneration, "applicability-drifted run must not publish")
	require.NotEmpty(t, after.Snapshot.StaleReason)
}

func TestCopiedVaultReusesSnapshotAndRebindsRepairReviewIdentity(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	base := t.TempDir()
	srcRoot := filepath.Join(base, "vault-alpha")
	dstRoot := filepath.Join(base, "vault-beta")

	srcDef, srcStore := openFreshnessVault(t, srcRoot, map[string]string{
		".rhizome/config.yml": "notes:\n  includes: ['*.md']\n  links: both\nvalidation:\n  default:\n    add: [link-hygiene]\n  brokenLinks:\n    placeholders: strict\n",
		"source.md":           "See [[target.md]].\n",
		"target.md":           "# Target\n",
	})
	srcDef.Name = "vault-alpha"
	metadata := testProjectionNoteMetadata(t)

	first := NewRefreshCoordinator(RefreshCoordinatorOptions{
		Store: srcStore, VaultDef: srcDef, NoteMetadata: metadata, MaxIssues: 100,
	})
	require.NoError(t, first.Refresh(ctx))
	snap1, err := srcStore.GetValidationStateSnapshot(ctx)
	require.NoError(t, err)
	require.Equal(t, "vault-alpha", snap1.Snapshot.VaultIdentity)
	require.NotEmpty(t, snap1.Snapshot.Actions)

	// Flush WAL into db.sqlite by closing srcStore before copying the vault tree.
	require.NoError(t, srcStore.Close())
	copyDirTree(t, srcRoot, dstRoot)

	dstDef, err := repoconfig.LoadDefinitionFromPath(dstRoot)
	require.NoError(t, err)
	dstDef.Name = "vault-beta"
	dstStore, err := sqlitefixture.Open(repoconfig.UnifiedIndexPath(dstRoot, ""))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, dstStore.Close()) })

	var suiteRuns atomic.Int32
	second := NewRefreshCoordinator(RefreshCoordinatorOptions{
		Store: dstStore, VaultDef: dstDef, NoteMetadata: metadata, MaxIssues: 100,
		Run: func(runCtx context.Context) (AuthoritativeRun, error) {
			suiteRuns.Add(1)
			return RunLive(runCtx, metadata, dstDef, 100, nil)
		},
		ApplyOptions: validate.ApplyOptions{
			PostApplyRefresher: ValidationProjectionPostApplyRefresher{
				VaultPath: dstRoot, VaultDef: dstDef, NoteMetadata: metadata, NoteReader: &obsidian.Note{},
			},
		},
	})

	// Copied vault at a new path and name must reuse the snapshot without running validation.
	ran, err := second.RefreshIfStale(ctx)
	require.NoError(t, err)
	require.False(t, ran, "copied vault must reuse the published validation snapshot")
	require.Zero(t, suiteRuns.Load())

	// Creating a repair review must hydrate on demand and rebind VaultIdentity to vault-beta.
	review, err := second.CreateRepairReview(ctx, snap1.State.PublishedGeneration, snap1.Snapshot.RepairPlanFingerprint, []string{snap1.Snapshot.Actions[0].ID})
	require.NoError(t, err)
	require.Equal(t, "vault-beta", review.VaultIdentity)
	require.Equal(t, validate.RepairReviewPending, review.State)
	require.Equal(t, int32(1), suiteRuns.Load())

	// Applying the review must mutate only dstRoot/source.md and leave srcRoot untouched.
	_, execRes, err := second.ApplyRepairReview(ctx, review.ID, validate.RepairReviewApplyRequest{
		Generation:           snap1.State.PublishedGeneration,
		PlanFingerprint:      review.PlanFingerprint,
		SelectionFingerprint: review.SelectionFingerprint,
	})
	require.NoError(t, err)
	require.NotNil(t, execRes)
	require.Len(t, execRes.Applied, 1)

	srcBytes, err := os.ReadFile(filepath.Join(srcRoot, "source.md"))
	require.NoError(t, err)
	require.Equal(t, "See [[target.md]].\n", string(srcBytes), "source vault must remain untouched")
	dstBytes, err := os.ReadFile(filepath.Join(dstRoot, "source.md"))
	require.NoError(t, err)
	require.NotEqual(t, "See [[target.md]].\n", string(dstBytes), "destination vault must receive the repair")
}

func TestMtimeOnlyNoteTouchDuringRunPublishesWithoutDrift(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()
	vaultDef, store := openFreshnessVault(t, root, map[string]string{
		".rhizome/config.yml": "notes:\n  includes: ['*.md']\n  links: both\nvalidation:\n  brokenLinks:\n    placeholders: strict\n",
		"note.md":             "# Clean\n",
	})
	metadata := testProjectionNoteMetadata(t)

	coord := NewRefreshCoordinator(RefreshCoordinatorOptions{
		Store: store, VaultDef: vaultDef, NoteMetadata: metadata, MaxIssues: 100,
		Run: func(runCtx context.Context) (AuthoritativeRun, error) {
			run, err := RunLive(runCtx, metadata, vaultDef, 100, nil)
			if err != nil {
				return AuthoritativeRun{}, err
			}
			future := time.Now().Add(5 * time.Second)
			if touchErr := os.Chtimes(filepath.Join(root, "note.md"), future, future); touchErr != nil {
				return AuthoritativeRun{}, touchErr
			}
			return run, nil
		},
	})
	require.NoError(t, coord.Refresh(ctx), "mtime-only touch with identical content must not cause false drift")
	snap, err := store.GetValidationStateSnapshot(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(1), snap.State.PublishedGeneration)
	require.Empty(t, snap.Snapshot.StaleReason)
}

func copyDirTree(t *testing.T, src, dst string) {
	t.Helper()
	require.NoError(t, filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, in)
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}))
}
