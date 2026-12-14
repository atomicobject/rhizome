package store

import (
	"context"
	"database/sql"
)

// migrateIntelStorageIndexesAndCompactVecSchema adds missing owner/edge lookup
// indexes, drops the duplicate codeemb anchor-path index, and compacts any
// bloated intel_embeddings_vec_d* tables in the same migration transaction.
func migrateIntelStorageIndexesAndCompactVecSchema(ctx context.Context, tx *sql.Tx) error {
	for _, stmt := range []string{
		`CREATE INDEX IF NOT EXISTS idx_intel_chunks_owner_row ON intel_chunks(owner_type, owner_row_id);`,
		`CREATE INDEX IF NOT EXISTS idx_intel_edges_src_row ON intel_edges(src_type, src_row_id);`,
		`CREATE INDEX IF NOT EXISTS idx_intel_edges_dst_row ON intel_edges(dst_type, dst_row_id);`,
		`DROP INDEX IF EXISTS idx_codeemb_intel_code_anchors_path;`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	_, _, err := compactIntelVecTablesTx(ctx, tx)
	return err
}
