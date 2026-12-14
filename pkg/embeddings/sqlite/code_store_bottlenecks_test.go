package sqlite

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/embeddings/codeindex"
	"github.com/atomicobject/rhizome/pkg/sqliteutil/migration"
	"github.com/stretchr/testify/require"
)

func TestUpsertItemMetaBatchSkipsNoOpUpdates(t *testing.T) {
	ctx := context.Background()
	store, err := OpenCode(ctx, File(filepath.Join(t.TempDir(), "noop-upsert.db")), Options{Access: WriteIndex, Dimensions: 4})
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	require.NoError(t, store.ValidateOrInitMetadata(ctx, embeddings.IndexMetadata{
		Provider: "test", Model: "det", Dimensions: 4,
	}))

	items := []codeindex.Item{
		{AnchorID: "a1", Lang: "go", Path: "pkg/a.go", Kind: "function", Symbol: "A1", FQN: "pkg.A1", Fingerprint: "fp1"},
		{AnchorID: "a2", Lang: "go", Path: "pkg/a.go", Kind: "function", Symbol: "A2", FQN: "pkg.A2", Fingerprint: "fp2"},
	}
	require.NoError(t, store.UpsertItemMetaBatch(ctx, items))

	// Install UPDATE counter triggers on intel_code_anchors and code_items.
	_, err = store.db.ExecContext(ctx, `
		CREATE TABLE test_update_counts (tbl TEXT PRIMARY KEY, n INTEGER NOT NULL DEFAULT 0);
		INSERT INTO test_update_counts(tbl, n) VALUES ('intel_code_anchors', 0), ('code_items', 0);
		CREATE TRIGGER trg_count_anchor_updates AFTER UPDATE ON intel_code_anchors
		BEGIN
			UPDATE test_update_counts SET n = n + 1 WHERE tbl = 'intel_code_anchors';
		END;
		CREATE TRIGGER trg_count_item_updates AFTER UPDATE ON code_items
		BEGIN
			UPDATE test_update_counts SET n = n + 1 WHERE tbl = 'code_items';
		END;
	`)
	require.NoError(t, err)

	countUpdates := func(tbl string) int {
		t.Helper()
		var n int
		require.NoError(t, store.db.QueryRowContext(ctx, `SELECT n FROM test_update_counts WHERE tbl = ?`, tbl).Scan(&n))
		return n
	}

	// Re-upserting identical items must trigger zero updates on both tables.
	require.NoError(t, store.UpsertItemMetaBatch(ctx, items))
	require.Zero(t, countUpdates("intel_code_anchors"), "unchanged anchors must not trigger UPDATE")
	require.Zero(t, countUpdates("code_items"), "unchanged code_items must not trigger UPDATE")

	// Also verify single-item UpsertItemMeta skips no-op updates.
	require.NoError(t, store.UpsertItemMeta(ctx, items[0]))
	require.Zero(t, countUpdates("intel_code_anchors"))
	require.Zero(t, countUpdates("code_items"))

	// Advancing sync generation updates code_items while still skipping unchanged anchors.
	_, err = store.IncrementSyncGeneration(ctx)
	require.NoError(t, err)
	require.NoError(t, store.UpsertItemMetaBatch(ctx, items))
	require.Zero(t, countUpdates("intel_code_anchors"))
	require.Equal(t, 2, countUpdates("code_items"))

	// Changing an anchor field updates only the changed anchor row.
	items[0].Symbol = "A1Renamed"
	items[0].Fingerprint = "fp1-v2"
	require.NoError(t, store.UpsertItemMetaBatch(ctx, items))
	require.Equal(t, 1, countUpdates("intel_code_anchors"))
	require.Equal(t, 3, countUpdates("code_items"))
}

func TestDeleteItemsForPathsNotInTransactionalAndLargeBatch(t *testing.T) {
	ctx := context.Background()
	store, err := OpenCode(ctx, File(filepath.Join(t.TempDir(), "delete-paths-tx.db")), Options{Access: WriteIndex, Dimensions: 4})
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	require.NoError(t, store.ValidateOrInitMetadata(ctx, embeddings.IndexMetadata{
		Provider: "test", Model: "det", Dimensions: 4,
	}))

	// Seed 1,050 items under pkg/big.go (exceeding SQLite's 999 variable limit) + 2 items under pkg/other.go.
	const bigCount = 1050
	items := make([]codeindex.Item, 0, bigCount+2)
	keepBig := make([]codeindex.AnchorID, 0, 1005)
	for i := range bigCount {
		id := codeindex.AnchorID(fmt.Sprintf("big-%04d", i))
		items = append(items, codeindex.Item{
			AnchorID: id, Lang: "go", Path: "pkg/big.go", Kind: "function", Symbol: string(id), Fingerprint: "fp",
		})
		if i < 1005 {
			keepBig = append(keepBig, id)
		}
	}
	items = append(items,
		codeindex.Item{AnchorID: "other-keep", Lang: "go", Path: "pkg/other.go", Kind: "function", Symbol: "Keep", Fingerprint: "fp"},
		codeindex.Item{AnchorID: "other-drop", Lang: "go", Path: "pkg/other.go", Kind: "function", Symbol: "Drop", Fingerprint: "fp"},
	)
	require.NoError(t, store.UpsertItemMetaBatch(ctx, items))

	// Inject a failure on deleting pkg/other.go's item to prove atomicity (single tx rolls back pkg/big.go deletes too).
	_, err = store.db.ExecContext(ctx, `
		CREATE TRIGGER fail_other_delete BEFORE DELETE ON code_items
		WHEN OLD.anchor_row_id = (SELECT id FROM intel_code_anchors WHERE anchor_id = 'other-drop')
		BEGIN
			SELECT RAISE(ABORT, 'injected delete failure');
		END
	`)
	require.NoError(t, err)

	err = store.DeleteItemsForPathsNotIn(ctx, map[string][]codeindex.AnchorID{
		"pkg/big.go":   keepBig,
		"pkg/other.go": {"other-keep"},
	})
	require.ErrorContains(t, err, "injected delete failure")

	beforeRollback, err := store.ListItems(ctx)
	require.NoError(t, err)
	require.Len(t, beforeRollback, bigCount+2, "failed multi-path delete must roll back atomically")

	_, err = store.db.ExecContext(ctx, `DROP TRIGGER fail_other_delete`)
	require.NoError(t, err)

	require.NoError(t, store.DeleteItemsForPathsNotIn(ctx, map[string][]codeindex.AnchorID{
		"pkg/big.go":   keepBig,
		"pkg/other.go": {"other-keep"},
	}))
	after, err := store.ListItems(ctx)
	require.NoError(t, err)
	require.Len(t, after, 1005+1)
}

func TestCodeSchemaV14DropsRedundantIndexes(t *testing.T) {
	ctx := context.Background()
	store, err := OpenCode(ctx, File(filepath.Join(t.TempDir(), "code-v14-indexes.db")), Options{Access: WriteIndex, Dimensions: 4})
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	require.NoError(t, store.ValidateOrInitMetadata(ctx, embeddings.IndexMetadata{
		Provider: "test", Model: "det", Dimensions: 4,
	}))

	redundant := []string{
		"idx_codeemb_intel_code_anchors_path",
		"idx_code_item_embeddings_item_row_id",
		"idx_code_items_anchor_row_id",
	}

	indexExists := func(name string) bool {
		t.Helper()
		var n int
		require.NoError(t, store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, name).Scan(&n))
		return n > 0
	}

	// Fresh v14 schema must not create any of the redundant indexes.
	for _, idx := range redundant {
		require.False(t, indexExists(idx), "fresh v14 schema should not create redundant index %s", idx)
	}
	require.True(t, indexExists("idx_intel_code_anchors_path"))

	// Simulate an upgraded v13 DB that still has all 3 legacy redundant indexes.
	for _, stmt := range []string{
		`CREATE INDEX IF NOT EXISTS idx_codeemb_intel_code_anchors_path ON intel_code_anchors(path)`,
		`CREATE INDEX IF NOT EXISTS idx_code_item_embeddings_item_row_id ON ` + tableItemEmbeddings + `(item_row_id)`,
		`CREATE INDEX IF NOT EXISTS idx_code_items_anchor_row_id ON ` + tableItems + `(anchor_row_id)`,
	} {
		_, err = store.db.ExecContext(ctx, stmt)
		require.NoError(t, err)
	}
	_, err = store.db.ExecContext(ctx, `UPDATE rzm_migration_state SET version = 13, dirty = 0 WHERE domain = ?`, string(migration.DomainCodeEmbeddings))
	require.NoError(t, err)
	require.NoError(t, store.ensureDomainMigrations(ctx))

	for _, idx := range redundant {
		require.False(t, indexExists(idx), "v14 migration must drop redundant index %s", idx)
	}
	require.True(t, indexExists("idx_intel_code_anchors_path"), "shared idx_intel_code_anchors_path must remain intact")
}
