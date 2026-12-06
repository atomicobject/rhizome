package store

import (
	"context"
	"database/sql"
)

// createCodeNoteRefsSchema adds schema v82 support for persisted occurrence-level
// code-to-note references, candidate link inputs for note-topology re-resolution,
// durable code-link rescan debt, and non-anchor code_ref_files tracking.
func createCodeNoteRefsSchema(ctx context.Context, tx *sql.Tx) error {
	for _, stmt := range []string{
		`CREATE INDEX IF NOT EXISTS idx_doc_links_dst_path ON doc_links(dst_kind, dst_path);`,
		`CREATE INDEX IF NOT EXISTS idx_doc_links_src_path ON doc_links(src_path);`,
		`CREATE TABLE IF NOT EXISTS code_link_inputs (
			src_path TEXT NOT NULL,
			lookup_key TEXT NOT NULL CHECK (lookup_key != ''),
			PRIMARY KEY(src_path, lookup_key)
		) WITHOUT ROWID, STRICT;`,
		`CREATE INDEX IF NOT EXISTS idx_code_link_inputs_lookup ON code_link_inputs(lookup_key, src_path);`,
		`CREATE TABLE IF NOT EXISTS code_link_rescan (
			src_path TEXT PRIMARY KEY CHECK (src_path != '')
		) WITHOUT ROWID, STRICT;`,
		`CREATE TABLE IF NOT EXISTS code_ref_files (
			path TEXT PRIMARY KEY,
			mtime INTEGER NOT NULL,
			size INTEGER NOT NULL,
			content_hash TEXT NOT NULL,
			indexer_version TEXT NOT NULL,
			updated_at INTEGER NOT NULL
		) STRICT;`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}
