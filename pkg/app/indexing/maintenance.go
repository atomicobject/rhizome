package indexing

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/embeddings"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

func persistCodeEmbeddingsConfig(vaultPath string, cfg embeddings.Config, explicit bool) error {
	if cfg.Enabled {
		return repoconfig.SaveCodeEmbeddingsConfig(vaultPath, cfg)
	}

	if explicit {
		return repoconfig.SaveCodeEmbeddingsConfig(vaultPath, cfg)
	}

	return nil
}

func shouldAutoVacuum(ctx context.Context, store *semdb.Store) (bool, error) {
	if store == nil {
		return false, nil
	}
	stats, err := store.VacuumStats(ctx)
	if err != nil {
		return false, err
	}
	return vacuumStatsNeedReclaim(stats), nil
}

// Docs:
// - [[indexing-observability-maintenance-policy#^spec-0047-us3-ac2]]
// WHY: full VACUUM rewrites the DB and needs exclusive access, so automatic
// maintenance only runs it when SQLite freelist stats prove meaningful reclaim.
func vacuumStatsNeedReclaim(stats semdb.VacuumStats) bool {
	const (
		largeReclaimableBytes = 64 * 1024 * 1024
		minReclaimableBytes   = 16 * 1024 * 1024
		minFreeRatio          = 0.20
	)
	if stats.ReclaimableBytes >= largeReclaimableBytes {
		return true
	}
	return stats.ReclaimableBytes >= minReclaimableBytes && stats.FreeRatio() >= minFreeRatio
}

func recordAutoVacuum(dbPath string) error {
	if dbPath == "" {
		return nil
	}
	statePath := dbPath + ".vacuum_state"
	return os.WriteFile(statePath, []byte(fmt.Sprintf("%d", time.Now().Unix())), 0o644)
}

// fullMaintenanceInterval bounds how long damage or outdated query statistics
// go unnoticed while runs stay small. PRAGMA optimize refreshes the statistics
// of a table that outgrew them on every run.
const fullMaintenanceInterval = 24 * time.Hour

// fullMaintenanceDue decides whether this run reads the whole database to check
// it for damage and to refresh query statistics. The cost grows with the vault,
// so small runs skip it while the last full maintenance is recent and covers
// this database as it stands.
//
// Docs:
// - [[indexing-observability-maintenance-policy#^spec-0047-us3]]
func fullMaintenanceDue(ctx context.Context, store *semdb.Store, lease *indexlock.Lease, vaultPath string, now time.Time) bool {
	coverage, err := maintenanceCoverage(lease, vaultPath)
	if err != nil {
		return true
	}
	stored, _, err := store.GetMetadata(ctx, semdb.MetaKeyFullMaintenance)
	if err != nil {
		return true
	}
	at, covered, _ := strings.Cut(stored, " ")
	last, err := time.Parse(time.RFC3339, at)
	age := now.Sub(last)
	return err != nil || covered != coverage || age < 0 || age >= fullMaintenanceInterval
}

// maintenanceCoverage names what a passed check vouches for: this vault, on
// this machine since it started, since the last unclean stop or failed check.
func maintenanceCoverage(lease *indexlock.Lease, vaultPath string) (string, error) {
	runtimeID, err := indexlock.RuntimeIdentity()
	if err != nil {
		return "", err
	}
	stop, err := lease.UncleanStop()
	return fmt.Sprintf("%q %s %s", stop, runtimeID, vaultPath), err
}

func recordFullMaintenance(ctx context.Context, store *semdb.Store, lease *indexlock.Lease, vaultPath string, now time.Time) error {
	coverage, err := maintenanceCoverage(lease, vaultPath)
	if err != nil {
		return err
	}
	return store.SetMetadata(ctx, semdb.MetaKeyFullMaintenance, now.UTC().Format(time.RFC3339)+" "+coverage)
}

// recordFailedMaintenance makes the next run check again. The marker file comes
// first because the damaged database may refuse writes, and the database is the
// fallback because the folder may. A cancelled check has not passed either.
func recordFailedMaintenance(ctx context.Context, store *semdb.Store, lease *indexlock.Lease) error {
	err := lease.MarkUnclean()
	if err == nil {
		return nil
	}
	return errors.Join(err, store.SetMetadata(context.WithoutCancel(ctx), semdb.MetaKeyFullMaintenance, ""))
}

// changedMuch reports whether a run changed enough of the files that remain
// that query statistics no longer describe the index.
func changedMuch(changed, remaining int) bool {
	return changed > 0 && 10*changed >= remaining
}
