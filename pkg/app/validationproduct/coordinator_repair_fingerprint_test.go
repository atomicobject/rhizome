package validationproduct

import (
	"context"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestCreateRepairReviewComputesFingerprintOnceOutsideGenerationMu(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, repoconfig.SaveLocalConfig(root, repoconfig.LocalConfig{
		Notes: repoconfig.LocalVaultConfig{Includes: []string{"*.md"}, Links: obsidian.LinkTypeBoth},
		Validation: repoconfig.LocalValidationConfig{
			Default:     repoconfig.LocalValidationSuiteConfig{Add: []string{"link-hygiene"}},
			BrokenLinks: repoconfig.LocalBrokenLinksConfig{Placeholders: repoconfig.PlaceholderLinksStrict},
		},
	}))
	require.NoError(t, os.WriteFile(filepath.Join(root, "source.md"), []byte("See [[target.md]].\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "target.md"), []byte("# Target\n"), 0o644))

	vaultDef, err := repoconfig.LoadDefinitionFromPath(root)
	require.NoError(t, err)
	metadata := testProjectionNoteMetadata(t)
	store, err := sqlitefixture.Open(repoconfig.UnifiedIndexPath(root, ""))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	// Publish generation 1 with a repairable link-hygiene action.
	first := NewRefreshCoordinator(RefreshCoordinatorOptions{
		Store: store, VaultDef: vaultDef, NoteMetadata: metadata, MaxIssues: 100,
	})
	require.NoError(t, first.Refresh(ctx))
	read, err := store.GetValidationStateSnapshot(ctx)
	require.NoError(t, err)
	require.True(t, read.HasSnapshot)
	require.NotEmpty(t, read.Snapshot.Actions)
	actionID := read.Snapshot.Actions[0].ID

	// Fresh coordinator with no in-memory authority simulates a restart that reused the snapshot.
	var totalFingerprints atomic.Int32
	var preRunFingerprints atomic.Int32
	var heldGenerationMu atomic.Bool
	var runStarted atomic.Bool

	var second *RefreshCoordinator
	second = NewRefreshCoordinator(RefreshCoordinatorOptions{
		Store: store, VaultDef: vaultDef, NoteMetadata: metadata, MaxIssues: 100,
		Run: func(runCtx context.Context) (AuthoritativeRun, error) {
			runStarted.Store(true)
			return RunLive(runCtx, metadata, vaultDef, 100, nil)
		},
	})
	second.onFingerprint = func() {
		totalFingerprints.Add(1)
		if !runStarted.Load() {
			preRunFingerprints.Add(1)
		}
		if second.generationMu.TryLock() {
			second.generationMu.Unlock()
		} else {
			heldGenerationMu.Store(true)
		}
	}

	review, err := second.CreateRepairReview(ctx, read.State.PublishedGeneration, read.Snapshot.RepairPlanFingerprint, []string{actionID})
	require.NoError(t, err)
	require.Equal(t, validate.RepairReviewPending, review.State)
	require.False(t, heldGenerationMu.Load(), "CurrentFingerprint must not be computed while holding generationMu")
	require.Equal(t, int32(1), preRunFingerprints.Load(), "CreateRepairReview must compute pre-run fingerprint once and reuse it in hydrateAuthorityOnDemand")
	require.Equal(t, int32(2), totalFingerprints.Load(), "hydration should compute only one pre-run and one post-run fingerprint")

	// Offline edit before hydration must reject after one pre-run fingerprint without running the suite.
	require.NoError(t, os.WriteFile(filepath.Join(root, "target.md"), []byte("# Changed Target\n"), 0o644))
	_, err = metadata.EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)

	var staleFingerprints atomic.Int32
	var staleRuns atomic.Int32
	var staleHeldMu atomic.Bool
	var third *RefreshCoordinator
	third = NewRefreshCoordinator(RefreshCoordinatorOptions{
		Store: store, VaultDef: vaultDef, NoteMetadata: metadata, MaxIssues: 100,
		Run: func(runCtx context.Context) (AuthoritativeRun, error) {
			staleRuns.Add(1)
			return RunLive(runCtx, metadata, vaultDef, 100, nil)
		},
	})
	third.onFingerprint = func() {
		staleFingerprints.Add(1)
		if third.generationMu.TryLock() {
			third.generationMu.Unlock()
		} else {
			staleHeldMu.Store(true)
		}
	}
	_, err = third.CreateRepairReview(ctx, read.State.PublishedGeneration, read.Snapshot.RepairPlanFingerprint, []string{actionID})
	var reviewErr *validate.RepairReviewError
	require.ErrorAs(t, err, &reviewErr)
	require.Equal(t, validate.RepairReviewErrorRevalidationRequired, reviewErr.Code)
	require.False(t, staleHeldMu.Load(), "stale rejection must not compute fingerprint under generationMu")
	require.Equal(t, int32(1), staleFingerprints.Load())
	require.Zero(t, staleRuns.Load(), "stale inputs must reject before running the suite")
}
