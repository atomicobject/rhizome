package indexing

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/stretchr/testify/require"
)

func TestFullMaintenanceIsDueUnlessARecentOneCoversTheDatabase(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := semdb.Open(filepath.Join(root, "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	lease, acquired, err := indexlock.TryAcquireLease(root, indexlock.AcquireOptions{})
	require.NoError(t, err)
	require.True(t, acquired)
	t.Cleanup(func() { _ = lease.Release() })
	now := time.Now()
	due := func(at time.Time) bool { return fullMaintenanceDue(ctx, store, lease, root, at) }

	require.True(t, due(now), "a new database has no check")
	require.NoError(t, recordFullMaintenance(ctx, store, lease, root, now))
	require.False(t, due(now.Add(time.Hour)))
	require.True(t, due(now.Add(fullMaintenanceInterval)), "the check is a day old")
	require.True(t, due(now.Add(-time.Hour)), "the clock went back")
	require.True(t, fullMaintenanceDue(ctx, store, lease, root+"-copy", now), "the database came from another vault")

	require.NoError(t, recordFailedMaintenance(ctx, store, lease))
	require.True(t, due(now), "a check that did not pass repeats")

	marker := filepath.Join(root, ".rhizome", "index.lock.unclean")
	require.NoError(t, os.Remove(marker))
	require.NoError(t, recordFullMaintenance(ctx, store, lease, root, now))
	require.False(t, due(now))
	require.NoError(t, os.MkdirAll(filepath.Join(marker, "in the way"), 0o755))
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	require.Error(t, recordFailedMaintenance(cancelled, store, lease))
	require.NoError(t, os.RemoveAll(marker))
	require.True(t, due(now), "a failure counts even when its marker cannot be written")

	require.NoError(t, recordFullMaintenance(ctx, store, lease, root, now))
	stored, _, err := store.GetMetadata(ctx, semdb.MetaKeyFullMaintenance)
	require.NoError(t, err)
	runtimeID, err := indexlock.RuntimeIdentity()
	require.NoError(t, err)
	require.NoError(t, store.SetMetadata(ctx, semdb.MetaKeyFullMaintenance, strings.Replace(stored, runtimeID, "host:boot-1", 1)))
	require.True(t, due(now), "the machine restarted since the check")

	// The vault can switch between databases, and each must see the stop.
	other, err := semdb.Open(filepath.Join(root, "other.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = other.Close() })
	require.NoError(t, recordFullMaintenance(ctx, store, lease, root, now))
	require.NoError(t, lease.MarkUnclean())
	require.NoError(t, recordFullMaintenance(ctx, other, lease, root, now))
	require.False(t, fullMaintenanceDue(ctx, other, lease, root, now))
	require.True(t, due(now), "the stop came after this database's check")
}

func TestIndexFindsDamageAfterAWriterDied(t *testing.T) {
	ctx := context.Background()
	root, definition := indexedTouchParityVault(t)
	opts := UnifiedOptions{VaultPath: root, VaultDef: definition, NoteMetadata: testkit.NoteMetadataIndexer(t), SkipConfigPersistence: true}
	checks := func() (run, failed int64) {
		t.Helper()
		collector := indexingperf.New()
		require.NoError(t, runUnifiedCoreForTest(t, indexingperf.WithCollector(ctx, collector), opts))
		for _, metric := range collector.Snapshot().Counters {
			switch indexingperf.MetricName(metric.Name) {
			case indexingperf.DBIntegrityChecks:
				run += metric.Total
			case indexingperf.DBIntegrityFailures:
				failed += metric.Total
			}
		}
		return run, failed
	}
	withStore := func(statement string) {
		t.Helper()
		store, err := semdb.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
		require.NoError(t, err)
		_, err = store.DB().ExecContext(ctx, statement)
		require.NoError(t, err)
		require.NoError(t, store.Close())
	}
	checks() // the vault was copied here, so its database is checked once
	run, _ := checks()
	require.Zero(t, run, "a recent check covers an unchanged vault")

	withStore(`CREATE TABLE damage_backup AS SELECT * FROM intel_fts_data; DELETE FROM intel_fts_data WHERE id > 10`)
	host, err := os.Hostname()
	require.NoError(t, err)
	runtimeID, err := indexlock.RuntimeIdentity()
	require.NoError(t, err)
	dead, err := json.Marshal(indexlock.LockData{PID: 999999, Host: host, Runtime: runtimeID, Started: time.Now().UTC().Format(time.RFC3339Nano), Token: "dead"})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "index.lock"), dead, 0o600))

	for range 2 {
		run, failed := checks()
		require.EqualValues(t, 1, run)
		require.EqualValues(t, 1, failed, "damage is reported until it is gone")
	}
	withStore(`INSERT INTO intel_fts_data SELECT * FROM damage_backup WHERE id > 10; DROP TABLE damage_backup`)
	run, failed := checks()
	require.EqualValues(t, 1, run)
	require.Zero(t, failed)
	run, _ = checks()
	require.Zero(t, run, "a passed check covers the unclean stop")
}

func TestChangedMuchCountsEveryKindOfFile(t *testing.T) {
	require.False(t, changedMuch(0, 0))
	require.False(t, changedMuch(1, 13))
	require.True(t, changedMuch(1, 1))
	require.True(t, changedMuch(2, 0), "every file was deleted")
}
