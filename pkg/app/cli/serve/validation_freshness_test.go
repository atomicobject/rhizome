package serve

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/bootstrap"
	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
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
			// Give the second startup signal time to arrive and observe the single owner.
			time.Sleep(40 * time.Millisecond)
			close(releaseFirst)
		}
		wg.Wait()
		cancel()
		c.Drain()
		return suiteRuns.Load(), c, timers
	}

	// Stale (no published snapshot yet): two startup signals run exactly 1 suite run.
	staleRuns, _, _ := runStartupSignals(t, true)
	require.Equal(t, int32(1), staleRuns, "startup signals must execute exactly one suite run when stale")

	read, err := live.IntelStore().GetValidationStateSnapshot(t.Context())
	require.NoError(t, err)
	require.True(t, read.HasSnapshot)
	require.Equal(t, semdb.ValidationStatusOK, read.State.Status)
	require.Empty(t, read.Snapshot.StaleReason)
	require.NotEmpty(t, read.Snapshot.Actions)

	// Current (simulated restart with fresh coordinator after successful boot reconciliation): 0 suite runs.
	currentRuns, restarted, _ := runStartupSignals(t, false)
	require.Zero(t, currentRuns, "startup signals must execute zero suite runs when snapshot is current after boot reconciliation")

	// Repair review must still work after the restart that skipped the validation suite.
	authority := restarted.webRuntime.ValidationRepairAuthority()
	require.NotNil(t, authority)
	review, err := authority.CreateRepairReview(t.Context(), read.State.PublishedGeneration, read.Snapshot.RepairPlanFingerprint, []string{read.Snapshot.Actions[0].ID})
	require.NoError(t, err)
	require.Equal(t, validate.RepairReviewPending, review.State)
	require.Equal(t, []string{"source.md"}, review.AffectedPaths)
}

func TestReadinessDefaultProductionWiringSkipsCurrentStartupAndHydratesRepairReview(t *testing.T) {
	live := validationFreshnessRuntime(t, map[string]string{
		".rhizome/config.yml": "notes:\n  includes: ['*.md']\n  links: both\nvalidation:\n  default:\n    add: [link-hygiene]\n  brokenLinks:\n    placeholders: strict\n",
		"source.md":           "See [[target.md]].\n",
		"target.md":           "# Target\n",
	})
	reconcile := func(ctx context.Context, _ *indexlock.Lease, meta notemeta.Indexer, _ string, snap runtimeview.Snapshot, _ bool) error {
		_, err := meta.EnsureIndexed(ctx, snap.VaultDefinition, &obsidian.Note{}, live.IntelStore())
		return err
	}

	// First serve run publishes generation 1 using default ReadinessCoordinator wiring.
	ctx1, cancel1 := context.WithCancel(t.Context())
	first := NewReadinessCoordinator(reconcile)
	first.usableNoteCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 1, nil }
	first.completeModelCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 1, nil }
	first.BindLive(ctx1, live)
	require.NoError(t, first.BackgroundIndexer(ctx1, live.NoteMetadataIndexer(), live.VaultPath, live.VaultDef, false))
	first.Bridge(ctx1)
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
	second := NewReadinessCoordinator(reconcile)
	second.usableNoteCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 1, nil }
	second.completeModelCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 1, nil }
	webRuntime := second.BindLive(ctx2, live)
	defer func() { cancel2(); second.Drain() }()
	require.NoError(t, second.BackgroundIndexer(ctx2, live.NoteMetadataIndexer(), live.VaultPath, live.VaultDef, false))
	second.Bridge(ctx2)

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

func TestGlobalEventSinkQueuesCoalescedForcedRefresh(t *testing.T) {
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

	c.forceValidationRefresh(ctx, live)
	require.Equal(t, int32(1), suiteRuns.Load())

	sink := c.GlobalEventSink()

	// Burst of live invalidations marks stale immediately and coalesces into one forced refresh.
	sink(appruntime.GlobalEventValidationInvalidated, map[string]any{"paths": []string{"note.md"}})
	timer := timers.next(t)
	sink(appruntime.GlobalEventValidationInvalidated, map[string]any{"reason": "resync"})
	timer.awaitReset(t)
	require.True(t, c.ValidationRefreshPending())

	staleSnap, err := live.IntelStore().GetValidationStateSnapshot(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, staleSnap.Snapshot.StaleReason)

	timer.fire(t)
	require.Eventually(t, func() bool { return !c.ValidationRefreshPending() }, 5*time.Second, time.Millisecond)
	require.Equal(t, int32(2), suiteRuns.Load(), "coalesced live invalidation burst must run one forced refresh")

	// Manual refresh always runs even when current.
	c.RequestValidationRefresh()
	timers.next(t).fire(t)
	require.Eventually(t, func() bool { return !c.ValidationRefreshPending() }, 5*time.Second, time.Millisecond)
	require.Equal(t, int32(3), suiteRuns.Load(), "manual refresh must always run the suite")
}

func TestGlobalEventSinkRecoversAfterReconcileFailedWithIdenticalInputs(t *testing.T) {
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

	c.forceValidationRefresh(ctx, live)
	require.Equal(t, int32(1), suiteRuns.Load())

	sink := c.GlobalEventSink()
	sink(appruntime.GlobalEventValidationInvalidated, map[string]any{"reason": appruntime.GlobalEventReasonReconcileFailed})
	require.False(t, c.ValidationRefreshPending())

	afterFail, err := live.IntelStore().GetValidationStateSnapshot(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, afterFail.Snapshot.StaleReason)

	// A subsequent non-failure event with identical unchanged inputs must bring validation current.
	sink(appruntime.GlobalEventValidationInvalidated, map[string]any{"reason": "resync"})
	require.True(t, c.ValidationRefreshPending())
	timers.next(t).fire(t)
	require.Eventually(t, func() bool { return !c.ValidationRefreshPending() }, 5*time.Second, time.Millisecond)
	require.Equal(t, int32(2), suiteRuns.Load())

	recovered, err := live.IntelStore().GetValidationStateSnapshot(ctx)
	require.NoError(t, err)
	require.Equal(t, semdb.ValidationStatusOK, recovered.State.Status)
	require.Equal(t, recovered.State.Generation, recovered.State.PublishedGeneration)
	require.Empty(t, recovered.Snapshot.StaleReason, "later non-failure event must recover current status even with unchanged inputs")
}

func TestStartupReuseRequiresSuccessfulBootReconciliation(t *testing.T) {
	t.Run("failed boot with offline edit runs suite instead of reusing stale snapshot", func(t *testing.T) {
		live := validationFreshnessRuntime(t, map[string]string{
			".rhizome/config.yml": "notes:\n  includes: ['*.md']\n  links: both\nvalidation:\n  brokenLinks:\n    placeholders: strict\n",
			"note.md":             "# Clean\n",
		})
		// Publish clean generation 1.
		ctx1, cancel1 := context.WithCancel(t.Context())
		first := NewReadinessCoordinator(func(ctx context.Context, _ *indexlock.Lease, meta notemeta.Indexer, _ string, snap runtimeview.Snapshot, _ bool) error {
			_, err := meta.EnsureIndexed(ctx, snap.VaultDefinition, &obsidian.Note{}, live.IntelStore())
			return err
		})
		first.usableNoteCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 1, nil }
		first.completeModelCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 1, nil }
		first.BindLive(ctx1, live)
		require.NoError(t, first.BackgroundIndexer(ctx1, live.NoteMetadataIndexer(), live.VaultPath, live.VaultDef, false))
		first.Bridge(ctx1)
		cancel1()
		first.Drain()

		snap1, err := live.IntelStore().GetValidationStateSnapshot(t.Context())
		require.NoError(t, err)
		require.Equal(t, int64(1), snap1.State.PublishedGeneration)
		require.Equal(t, 0, snap1.Snapshot.IssueCount)

		// Offline edit introduces a broken link while SQLite still holds the old clean hash.
		require.NoError(t, os.WriteFile(filepath.Join(live.VaultPath, "note.md"), []byte("# Broken\n\nSee [[Missing]].\n"), 0o644))

		// Restart with a failing BackgroundIndexer: Bridge must NOT admit snapshot reuse.
		ctx2, cancel2 := context.WithCancel(t.Context())
		defer cancel2()
		var suiteRuns atomic.Int32
		second := NewReadinessCoordinator(func(context.Context, *indexlock.Lease, notemeta.Indexer, string, runtimeview.Snapshot, bool) error {
			return errors.New("boot index failed before discovery")
		})
		second.usableNoteCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 1, nil }
		second.completeModelCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 1, nil }
		second.BindLive(ctx2, live)
		defer func() { cancel2(); second.Drain() }()
		coord := validationproduct.NewRefreshCoordinator(validationproduct.RefreshCoordinatorOptions{
			Context:       ctx2,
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
		second.mu.Lock()
		second.validation = coord
		second.mu.Unlock()

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			require.Error(t, second.BackgroundIndexer(ctx2, live.NoteMetadataIndexer(), live.VaultPath, live.VaultDef, false))
		}()
		go func() {
			defer wg.Done()
			second.Bridge(ctx2)
		}()
		wg.Wait()

		require.Equal(t, int32(1), suiteRuns.Load(), "failed boot must force a validation suite run")
		snap2, err := live.IntelStore().GetValidationStateSnapshot(t.Context())
		require.NoError(t, err)
		require.Equal(t, int64(2), snap2.State.PublishedGeneration)
		require.Equal(t, 1, snap2.Snapshot.IssueCount, "forced suite must detect the offline edit")
	})

	t.Run("successful boot reconciliation absorbs offline edit and reruns validation", func(t *testing.T) {
		live := validationFreshnessRuntime(t, map[string]string{
			".rhizome/config.yml": "notes:\n  includes: ['*.md']\n  links: both\nvalidation:\n  brokenLinks:\n    placeholders: strict\n",
			"note.md":             "# Clean\n",
		})
		reconcile := func(ctx context.Context, _ *indexlock.Lease, meta notemeta.Indexer, _ string, snap runtimeview.Snapshot, _ bool) error {
			_, err := meta.EnsureIndexed(ctx, snap.VaultDefinition, &obsidian.Note{}, live.IntelStore())
			return err
		}

		ctx1, cancel1 := context.WithCancel(t.Context())
		first := NewReadinessCoordinator(reconcile)
		first.usableNoteCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 1, nil }
		first.completeModelCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 1, nil }
		first.BindLive(ctx1, live)
		require.NoError(t, first.BackgroundIndexer(ctx1, live.NoteMetadataIndexer(), live.VaultPath, live.VaultDef, false))
		first.Bridge(ctx1)
		cancel1()
		first.Drain()

		// Offline edit before restart.
		require.NoError(t, os.WriteFile(filepath.Join(live.VaultPath, "note.md"), []byte("# Broken\n\nSee [[Missing]].\n"), 0o644))

		ctx2, cancel2 := context.WithCancel(t.Context())
		defer cancel2()
		var suiteRuns atomic.Int32
		second := NewReadinessCoordinator(reconcile)
		second.usableNoteCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 1, nil }
		second.completeModelCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 1, nil }
		second.BindLive(ctx2, live)
		defer func() { cancel2(); second.Drain() }()
		coord := validationproduct.NewRefreshCoordinator(validationproduct.RefreshCoordinatorOptions{
			Context:       ctx2,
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
		second.mu.Lock()
		second.validation = coord
		second.mu.Unlock()

		require.NoError(t, second.BackgroundIndexer(ctx2, live.NoteMetadataIndexer(), live.VaultPath, live.VaultDef, false))
		second.Bridge(ctx2)

		require.Equal(t, int32(1), suiteRuns.Load())
		snap2, err := live.IntelStore().GetValidationStateSnapshot(t.Context())
		require.NoError(t, err)
		require.Equal(t, int64(2), snap2.State.PublishedGeneration)
		require.Equal(t, 1, snap2.Snapshot.IssueCount)
	})

	t.Run("boot displaced by successful explicit index still admits snapshot reuse", func(t *testing.T) {
		live := validationFreshnessRuntime(t, map[string]string{
			".rhizome/config.yml": "notes:\n  includes: ['*.md']\n  links: both\nvalidation:\n  brokenLinks:\n    placeholders: strict\n",
			"note.md":             "# Clean\n",
		})
		executor := lane.New(lane.Options{LockPath: filepath.Join(live.VaultPath, ".rhizome", "index.lock"), PriorityPoll: 10 * time.Millisecond})
		t.Cleanup(executor.Close)
		live.SetLane(executor)

		// Publish initial clean snapshot.
		ctx1, cancel1 := context.WithCancel(t.Context())
		first := NewReadinessCoordinator(func(ctx context.Context, _ *indexlock.Lease, meta notemeta.Indexer, _ string, snap runtimeview.Snapshot, _ bool) error {
			_, err := meta.EnsureIndexed(ctx, snap.VaultDefinition, &obsidian.Note{}, live.IntelStore())
			return err
		})
		first.usableNoteCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 1, nil }
		first.completeModelCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 1, nil }
		first.BindLive(ctx1, live)
		require.NoError(t, first.BackgroundIndexer(ctx1, live.NoteMetadataIndexer(), live.VaultPath, live.VaultDef, false))
		first.Bridge(ctx1)
		cancel1()
		first.Drain()

		// On restart, boot-catch-up is preempted by a successful explicit index.
		ctx2, cancel2 := context.WithCancel(t.Context())
		defer cancel2()
		bootStarted := make(chan struct{})
		var suiteRuns atomic.Int32
		second := NewReadinessCoordinator(func(runCtx context.Context, _ *indexlock.Lease, _ notemeta.Indexer, _ string, _ runtimeview.Snapshot, _ bool) error {
			close(bootStarted)
			<-runCtx.Done()
			return runCtx.Err()
		})
		second.usableNoteCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 1, nil }
		second.completeModelCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 1, nil }
		second.BindLive(ctx2, live)
		defer func() { cancel2(); second.Drain() }()
		coord := validationproduct.NewRefreshCoordinator(validationproduct.RefreshCoordinatorOptions{
			Context:       ctx2,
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
		second.mu.Lock()
		second.validation = coord
		second.mu.Unlock()

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			require.NoError(t, second.BackgroundIndexer(ctx2, live.NoteMetadataIndexer(), live.VaultPath, live.VaultDef, false))
		}()
		go func() {
			defer wg.Done()
			second.Bridge(ctx2)
		}()

		<-bootStarted
		explicit, _, err := executor.Submit(ctx2, lane.Request{
			Kind:     lane.KindExplicitIndex,
			Coalesce: true,
			Run: func(jobCtx context.Context, _ *indexlock.Lease, _ lane.Reporter) error {
				_, idxErr := live.NoteMetadataIndexer().EnsureIndexed(jobCtx, live.Snapshot().VaultDefinition, &obsidian.Note{}, live.IntelStore())
				return idxErr
			},
		})
		require.NoError(t, err)
		<-explicit.Done()
		require.NoError(t, explicit.Err())

		wg.Wait()
		require.Zero(t, suiteRuns.Load(), "boot displaced by a successful explicit index must admit snapshot reuse")
	})
}
