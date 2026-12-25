package store

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/atomicobject/rhizome/pkg/sqliteutil/migration"
	"github.com/stretchr/testify/require"
)

func TestVacuumStatsReadsSQLiteFreelistMetrics(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "intel.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	stats, err := store.VacuumStats(ctx)
	require.NoError(t, err)
	require.Positive(t, stats.PageCount)
	require.Positive(t, stats.PageSize)
	require.GreaterOrEqual(t, stats.FreelistCount, int64(0))
	require.Equal(t, stats.FreelistCount*stats.PageSize, stats.ReclaimableBytes)
	require.GreaterOrEqual(t, stats.FreeRatio(), 0.0)
	require.LessOrEqual(t, stats.FreeRatio(), 1.0)
}

func TestMaintenancePreservesManagedReadAccess(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		run  func(*Store, context.Context) error
	}{
		{"analyze", (*Store).Analyze},
		{"optimize", (*Store).Optimize},
		{"vacuum", (*Store).Vacuum},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := currentSchemaTestDBPath(t, "intel.db")
			store, err := Open(path)
			require.NoError(t, err)
			defer store.Close()
			err = tc.run(store, t.Context())
			require.NoError(t, err)
			reader, err := OpenReadOnlyExisting(path, t.Context(), sqliteutil.Options{})
			require.NoError(t, err)
			defer reader.Close()
		})
	}
}

func TestMaintenanceDoesNotApproveSchemaDrift(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "intel.db")
	store, err := Open(path)
	require.NoError(t, err)
	defer store.Close()
	_, err = store.db.ExecContext(t.Context(), `DROP INDEX idx_files_call_edges_stale`)
	require.NoError(t, err)
	var drift *migration.ErrSchemaDrift
	require.ErrorAs(t, store.Analyze(t.Context()), &drift)
	reader, err := OpenReadOnlyExisting(path, t.Context(), sqliteutil.Options{})
	if reader != nil {
		defer reader.Close()
	}
	require.ErrorAs(t, err, &drift, "maintenance must not publish proof for an invalid schema")
}

// A small run skips ANALYZE, so Optimize alone must notice a table that outgrew
// its statistics, whichever connection wrote it.
func TestOptimizeRefreshesStatisticsOfATableThatOutgrewThem(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	path := currentSchemaTestDBPath(t, "intel.db")
	store, err := Open(path)
	require.NoError(t, err)
	defer store.Close()
	fill := func(count int) {
		t.Helper()
		_, err := store.DB().ExecContext(ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
			INSERT OR IGNORE INTO graph_doc_edges(src_path, dst_path, kind) SELECT 'a' || i || '.md', 'b.md', 'wikilink' FROM n`, count)
		require.NoError(t, err)
	}
	estimate := func() string {
		t.Helper()
		var stat string
		require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT stat FROM sqlite_stat1 WHERE idx = 'idx_graph_doc_edges_dst'`).Scan(&stat))
		return stat
	}
	fill(2)
	require.NoError(t, store.Analyze(ctx))
	require.Equal(t, "2 2", estimate())
	fill(500)
	require.NoError(t, store.Close())
	store, err = Open(path)
	require.NoError(t, err)
	defer store.Close()
	require.NoError(t, store.Optimize(ctx))
	require.Equal(t, "500 500", estimate())
}
