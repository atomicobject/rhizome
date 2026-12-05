package serve

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/bootstrap"
	initactions "github.com/atomicobject/rhizome/pkg/app/cli/init"
	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	"github.com/atomicobject/rhizome/pkg/app/runtimeview"
	"github.com/atomicobject/rhizome/pkg/app/validationproduct"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func validationFreshnessRuntime(t *testing.T, files map[string]string) *bootstrap.LiveRuntime {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	for rel, content := range files {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(content), 0o644))
	}
	live, err := bootstrap.NewLiveRuntime(t.Context(), bootstrap.LiveOptions{
		VaultName: root, DisableLeaderWork: true, DisableWatchHub: true, SkipCacheWarmup: true, DisableSessionStore: true,
		Requirements: bootstrap.RequireRuntimeCapabilities(bootstrap.RuntimeCapabilityCodeIndex),
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, live.Close()) })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	require.NoError(t, live.WaitForCodeIndex(ctx))
	require.NotNil(t, live.IntelStore())
	return live
}

func TestReadinessStartupSignalsSkipWhenCurrentAndCoalesceWhenStale(t *testing.T) {
	live := validationFreshnessRuntime(t, map[string]string{
		".rhizome/config.yml": "notes:\n  includes: ['*.md']\n  links: both\nvalidation:\n  default:\n    add: [link-hygiene]\n  brokenLinks:\n    placeholders: strict\n",
		"source.md":           "See [[target.md]].\n",
		"target.md":           "# Target\n",
	})

	runStartupSignals := func(t *testing.T, pauseFirstRun bool) (int32, *ReadinessCoordinator, *controlledValidationTimers) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		var suiteRuns atomic.Int32
		firstStarted := make(chan struct{})
		releaseFirst := make(chan struct{})
		c := NewReadinessCoordinator(func(context.Context, *indexlock.Lease, notemeta.Indexer, string, runtimeview.Snapshot, bool) error {
			return nil
		})
		timers := newControlledValidationTimers(c)
		c.usableNoteCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 1, nil }
		c.completeModelCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 1, nil }

		webRuntime := c.BindLive(ctx, live)
		require.NotNil(t, webRuntime)
		coord := validationproduct.NewRefreshCoordinator(validationproduct.RefreshCoordinatorOptions{
			Context:       ctx,
			Store:         live.IntelStore(),
			VaultDefFunc:  func() obsidian.VaultDefinition { return live.Snapshot().VaultDefinition },
			NoteMetadata:  live.NoteMetadataIndexer(),
			MaxIssues:     500,
			SkillOverlays: initactions.ValidateBundledSkillOverlays,
			Run: func(runCtx context.Context) (validationproduct.AuthoritativeRun, error) {
				if suiteRuns.Add(1) == 1 && pauseFirstRun {
					close(firstStarted)
					<-releaseFirst
				}
				return validationproduct.RunLiveOnLane(runCtx, live.NoteMetadataIndexer(), live.Snapshot().VaultDefinition, 500, initactions.ValidateBundledSkillOverlays, live.Lane())
			},
			ApplyOptions: validate.ApplyOptions{PostApplyRefresher: liveValidationProjectionRefresher{live}},
		})
		c.mu.Lock()
		c.validation = coord
		c.mu.Unlock()
		webRuntime.SetValidationRepairAuthority(coord)

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			require.NoError(t, c.BackgroundIndexer(ctx, live.NoteMetadataIndexer(), live.VaultPath, live.VaultDef, false))
		}()
		go func() {
			defer wg.Done()
			c.Bridge(ctx)
		}()
		if pauseFirstRun {
			select {
			case <-firstStarted:
			case <-time.After(5 * time.Second):
				t.Fatal("stale startup refresh did not start")
			}
			// Give the second startup signal time to arrive and coalesce.
			time.Sleep(40 * time.Millisecond)
			close(releaseFirst)
		}
		wg.Wait()
		cancel()
		c.Drain()
		return suiteRuns.Load(), c, timers
	}

	// Stale (no published snapshot yet): two startup signals coalesce into exactly 1 suite run.
	staleRuns, _, _ := runStartupSignals(t, true)
	require.Equal(t, int32(1), staleRuns, "two startup signals must coalesce into one suite run when stale")

	read, err := live.IntelStore().GetValidationStateSnapshot(t.Context())
	require.NoError(t, err)
	require.True(t, read.HasSnapshot)
	require.Equal(t, semdb.ValidationStatusOK, read.State.Status)
	require.Empty(t, read.Snapshot.StaleReason)
	require.NotEmpty(t, read.Snapshot.Actions)

	// Current (simulated restart with fresh coordinator): two startup signals execute 0 suite runs.
	currentRuns, restarted, _ := runStartupSignals(t, false)
	require.Zero(t, currentRuns, "two startup signals must execute zero suite runs when snapshot is current")

	// Repair review must still work after the restart that skipped the validation suite.
	authority := restarted.webRuntime.ValidationRepairAuthority()
	require.NotNil(t, authority)
	review, err := authority.CreateRepairReview(t.Context(), read.State.PublishedGeneration, read.Snapshot.RepairPlanFingerprint, []string{read.Snapshot.Actions[0].ID})
	require.NoError(t, err)
	require.Equal(t, validate.RepairReviewPending, review.State)
	require.Equal(t, []string{"source.md"}, review.AffectedPaths)
}

func TestGlobalEventSinkReusesCurrentSnapshotOnNoOpResyncAndUnrelatedPaths(t *testing.T) {
	live := validationFreshnessRuntime(t, map[string]string{
		".rhizome/config.yml": "notes:\n  includes: ['*.md']\n  links: both\nvalidation:\n  brokenLinks:\n    placeholders: strict\n",
		"note.md":             "# Note\n",
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var suiteRuns atomic.Int32
	c := NewReadinessCoordinator(nil)
	timers := newControlledValidationTimers(c)
	c.indexAttemptDoneOnce.Do(func() { close(c.indexAttemptDone) })
	c.BindLive(ctx, live)
	defer func() { cancel(); c.Drain() }()

	coord := validationproduct.NewRefreshCoordinator(validationproduct.RefreshCoordinatorOptions{
		Context:       ctx,
		Store:         live.IntelStore(),
		VaultDefFunc:  func() obsidian.VaultDefinition { return live.Snapshot().VaultDefinition },
		NoteMetadata:  live.NoteMetadataIndexer(),
		MaxIssues:     500,
		SkillOverlays: initactions.ValidateBundledSkillOverlays,
		Run: func(runCtx context.Context) (validationproduct.AuthoritativeRun, error) {
			suiteRuns.Add(1)
			return validationproduct.RunLiveOnLane(runCtx, live.NoteMetadataIndexer(), live.Snapshot().VaultDefinition, 500, initactions.ValidateBundledSkillOverlays, live.Lane())
		},
	})
	c.mu.Lock()
	c.validation = coord
	c.mu.Unlock()

	// Publish initial generation 1.
	c.refreshValidation(ctx, live)
	require.Equal(t, int32(1), suiteRuns.Load())
	initial, err := live.IntelStore().GetValidationStateSnapshot(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(1), initial.State.PublishedGeneration)
	require.Empty(t, initial.Snapshot.StaleReason)

	sink := c.GlobalEventSink()

	// 1. No-op resync must reuse the matching snapshot (no stale mark, no rerun).
	sink(appruntime.GlobalEventValidationInvalidated, map[string]any{"reason": "resync"})
	require.False(t, c.ValidationRefreshPending(), "no-op resync must not queue a validation rerun")
	afterResync, err := live.IntelStore().GetValidationStateSnapshot(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(1), afterResync.State.Generation)
	require.Empty(t, afterResync.Snapshot.StaleReason)

	// 2. Path-carrying invalidation for an unrelated file must not rerun.
	require.NoError(t, os.WriteFile(filepath.Join(live.VaultPath, "README.txt"), []byte("unrelated\n"), 0o644))
	sink(appruntime.GlobalEventValidationInvalidated, map[string]any{"paths": []string{"README.txt"}})
	require.False(t, c.ValidationRefreshPending(), "unrelated path invalidation must not queue a rerun")
	afterUnrelated, err := live.IntelStore().GetValidationStateSnapshot(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(1), afterUnrelated.State.Generation)
	require.Empty(t, afterUnrelated.Snapshot.StaleReason)

	// 3. Touch-only note invalidation (identical bytes) must not rerun.
	notePath := filepath.Join(live.VaultPath, "note.md")
	future := time.Now().Add(5 * time.Second)
	require.NoError(t, os.Chtimes(notePath, future, future))
	sink(appruntime.GlobalEventValidationInvalidated, map[string]any{"paths": []string{"note.md"}})
	require.False(t, c.ValidationRefreshPending(), "touch-only path invalidation must not queue a rerun")
	require.Equal(t, int32(1), suiteRuns.Load())

	// 4. Manual refresh (POST /api/v2/validate/refresh) MUST always run even when current.
	c.RequestValidationRefresh()
	require.True(t, c.ValidationRefreshPending())
	timers.next(t).fire(t)
	require.Eventually(t, func() bool { return !c.ValidationRefreshPending() }, 5*time.Second, time.Millisecond)
	require.Equal(t, int32(2), suiteRuns.Load(), "manual refresh must always run the suite")

	// 5. Real note content change in path-carrying invalidation MUST invalidate and rerun.
	require.NoError(t, os.WriteFile(notePath, []byte("# Note\n\nSee [[Missing]].\n"), 0o644))
	sink(appruntime.GlobalEventValidationInvalidated, map[string]any{"paths": []string{"note.md"}})
	require.True(t, c.ValidationRefreshPending(), "changed note path must queue a rerun")
	timers.next(t).fire(t)
	require.Eventually(t, func() bool { return !c.ValidationRefreshPending() }, 5*time.Second, time.Millisecond)
	require.Equal(t, int32(3), suiteRuns.Load(), "changed note must trigger validation rerun")
	afterEdit, err := live.IntelStore().GetValidationStateSnapshot(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, afterEdit.Snapshot.IssueCount)
}

func TestReadinessDefaultProductionWiringSkipsCurrentStartupAndHydratesRepairReview(t *testing.T) {
	live := validationFreshnessRuntime(t, map[string]string{
		".rhizome/config.yml": "notes:\n  includes: ['*.md']\n  links: both\nvalidation:\n  default:\n    add: [link-hygiene]\n  brokenLinks:\n    placeholders: strict\n",
		"source.md":           "See [[target.md]].\n",
		"target.md":           "# Target\n",
	})

	// First serve run publishes generation 1 using default ReadinessCoordinator wiring.
	ctx1, cancel1 := context.WithCancel(t.Context())
	first := NewReadinessCoordinator(nil)
	first.indexAttemptDoneOnce.Do(func() { close(first.indexAttemptDone) })
	first.BindLive(ctx1, live)
	first.refreshValidation(ctx1, live)
	cancel1()
	first.Drain()

	read1, err := live.IntelStore().GetValidationStateSnapshot(t.Context())
	require.NoError(t, err)
	require.True(t, read1.HasSnapshot)
	require.Equal(t, int64(1), read1.State.PublishedGeneration)
	require.NotEmpty(t, read1.Snapshot.Actions)

	// Simulated restart: fresh ReadinessCoordinator with default production wiring.
	ctx2, cancel2 := context.WithCancel(t.Context())
	defer cancel2()
	second := NewReadinessCoordinator(nil)
	second.indexAttemptDoneOnce.Do(func() { close(second.indexAttemptDone) })
	webRuntime := second.BindLive(ctx2, live)
	defer func() { cancel2(); second.Drain() }()
	second.refreshValidation(ctx2, live)

	// Generation must NOT advance because the startup refresh reused generation 1.
	read2, err := live.IntelStore().GetValidationStateSnapshot(t.Context())
	require.NoError(t, err)
	require.Equal(t, int64(1), read2.State.Generation)
	require.Equal(t, int64(1), read2.State.PublishedGeneration)

	// Repair authority must be wired and hydrate on demand after skipping startup.
	authority := webRuntime.ValidationRepairAuthority()
	require.NotNil(t, authority)
	review, err := authority.CreateRepairReview(t.Context(), read2.State.PublishedGeneration, read2.Snapshot.RepairPlanFingerprint, []string{read2.Snapshot.Actions[0].ID})
	require.NoError(t, err)
	require.Equal(t, validate.RepairReviewPending, review.State)
	require.Equal(t, []string{"source.md"}, review.AffectedPaths)
}

func TestGlobalEventSinkResyncDoesNotCancelMatchingInflightRefresh(t *testing.T) {
	live := validationFreshnessRuntime(t, map[string]string{
		".rhizome/config.yml": "notes:\n  includes: ['*.md']\n  links: both\nvalidation:\n  brokenLinks:\n    placeholders: strict\n",
		"note.md":             "# Note\n",
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	started := make(chan struct{})
	release := make(chan struct{})
	var suiteRuns atomic.Int32
	c := NewReadinessCoordinator(nil)
	c.indexAttemptDoneOnce.Do(func() { close(c.indexAttemptDone) })
	c.BindLive(ctx, live)
	defer func() { cancel(); c.Drain() }()

	coord := validationproduct.NewRefreshCoordinator(validationproduct.RefreshCoordinatorOptions{
		Context:       ctx,
		Store:         live.IntelStore(),
		VaultDefFunc:  func() obsidian.VaultDefinition { return live.Snapshot().VaultDefinition },
		NoteMetadata:  live.NoteMetadataIndexer(),
		MaxIssues:     500,
		SkillOverlays: initactions.ValidateBundledSkillOverlays,
		Run: func(runCtx context.Context) (validationproduct.AuthoritativeRun, error) {
			if suiteRuns.Add(1) == 1 {
				close(started)
				select {
				case <-release:
				case <-runCtx.Done():
					return validationproduct.AuthoritativeRun{}, runCtx.Err()
				}
			}
			return validationproduct.RunLiveOnLane(runCtx, live.NoteMetadataIndexer(), live.Snapshot().VaultDefinition, 500, initactions.ValidateBundledSkillOverlays, live.Lane())
		},
	})
	c.mu.Lock()
	c.validation = coord
	c.mu.Unlock()

	done := make(chan struct{})
	go func() {
		defer close(done)
		c.refreshValidation(ctx, live)
	}()
	<-started

	// Resync arrives mid-run with no input changes: must not cancel the active run or queue a second one.
	c.GlobalEventSink()(appruntime.GlobalEventValidationInvalidated, map[string]any{"reason": "resync"})
	require.False(t, c.ValidationRefreshPending())
	close(release)
	<-done

	require.Equal(t, int32(1), suiteRuns.Load())
	read, err := live.IntelStore().GetValidationStateSnapshot(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(1), read.State.PublishedGeneration)
	require.Empty(t, read.Snapshot.StaleReason)
}
