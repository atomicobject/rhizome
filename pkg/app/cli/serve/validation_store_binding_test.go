package serve

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/bootstrap"
	"github.com/atomicobject/rhizome/pkg/app/runtimeview"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func TestBindLiveDuringWarmReadOnlyStoreWindowUsesWritableStoreForValidation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(root, ".rhizome", "config.yml"),
		[]byte("notes:\n  includes: ['*.md']\n  links: both\nnoteEmbeddings: {enabled: false}\ncodeEmbeddings: {enabled: false}\nvalidation:\n  brokenLinks:\n    placeholders: strict\n"),
		0o644,
	))
	require.NoError(t, os.WriteFile(filepath.Join(root, "note.md"), []byte("# Note\n"), 0o644))

	// Pre-create a valid database so phase 1 publishes a warm read-only handle.
	dbPath := repoconfig.UnifiedIndexPath(root, "")
	seedStore, err := semdb.Open(dbPath)
	require.NoError(t, err)
	require.NoError(t, seedStore.Close())

	// Hold the schema-init lock so phase 1 publishes the warm read-only store
	// while phase 3 waits before opening and publishing the writable store.
	releaseSchemaLock, err := sqliteutil.LockSchemaInit(ctx, dbPath)
	require.NoError(t, err)
	released := false
	releaseLock := func() {
		if !released {
			released = true
			releaseSchemaLock()
		}
	}
	defer releaseLock()

	live, err := bootstrap.NewLiveRuntime(ctx, bootstrap.LiveOptions{
		VaultName: root, DisableLeaderWork: true, DisableWatchHub: true, SkipCacheWarmup: true, DisableSessionStore: true,
		Requirements: bootstrap.RequireRuntimeCapabilities(bootstrap.RuntimeCapabilitySearch, bootstrap.RuntimeCapabilityCodeIndex),
	})
	require.NoError(t, err)
	defer func() {
		releaseLock()
		require.NoError(t, live.Close())
	}()

	require.NoError(t, live.WaitForSearch(ctx))
	warmStore := live.IntelStore()
	require.NotNil(t, warmStore, "phase 1 must publish the warm read-only store handle")
	require.False(t, live.Snapshot().Code.Ready, "writable code index store must still be blocked behind schema lock")
	_, readOnlyErr := warmStore.SetValidationRunning(ctx)
	require.Error(t, readOnlyErr, "warm startup store handle must be read-only")

	// Call BindLive during the intervening window while IntelStore is read-only.
	reconcile := func(runCtx context.Context, _ *indexlock.Lease, meta notemeta.Indexer, _ string, snap runtimeview.Snapshot, _ bool) error {
		_, idxErr := meta.EnsureIndexed(runCtx, snap.VaultDefinition, &obsidian.Note{}, live.IntelStore())
		return idxErr
	}
	c := NewReadinessCoordinator(reconcile)
	timers := newControlledValidationTimers(c)
	c.usableNoteCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 1, nil }
	c.completeModelCount = func(context.Context, *bootstrap.LiveRuntime) (int64, error) { return 1, nil }
	serveCtx, stopServe := context.WithCancel(ctx)
	webRuntime := c.BindLive(serveCtx, live)
	require.NotNil(t, webRuntime)
	defer func() {
		stopServe()
		c.Drain()
	}()

	// Now allow phase 3 to publish the writable store handle.
	releaseLock()
	require.NoError(t, live.WaitForCodeIndex(ctx))
	writableStore := live.IntelStore()
	require.NotNil(t, writableStore)
	require.NotSame(t, warmStore, writableStore, "phase 3 must replace the warm read-only store with a writable handle")

	require.NoError(t, c.BackgroundIndexer(serveCtx, live.NoteMetadataIndexer(), live.VaultPath, live.VaultDef, false))
	c.Bridge(serveCtx)

	snap1, err := writableStore.GetValidationStateSnapshot(ctx)
	require.NoError(t, err)
	require.True(t, snap1.HasSnapshot, "startup validation must publish through the writable store")
	require.Equal(t, semdb.ValidationStatusOK, snap1.State.Status, "error: %s", snap1.State.Error)
	require.Equal(t, int64(1), snap1.State.PublishedGeneration)
	require.NotNil(t, webRuntime.ValidationRepairAuthority(), "repair authority must be installed once writable store is ready")

	// Later manual refresh must also write through the writable store.
	c.RequestValidationRefresh()
	timers.next(t).fire(t)
	require.Eventually(t, func() bool { return !c.ValidationRefreshPending() }, 5*time.Second, time.Millisecond)

	snap2, err := writableStore.GetValidationStateSnapshot(ctx)
	require.NoError(t, err)
	require.Equal(t, semdb.ValidationStatusOK, snap2.State.Status, "error: %s", snap2.State.Error)
	require.Equal(t, int64(2), snap2.State.PublishedGeneration)
}
