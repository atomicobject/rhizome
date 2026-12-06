package store

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/paths"
)

func normalizeUniqueLinkKeys(keys []string) []string {
	seen := make(map[string]struct{}, len(keys))
	out := make([]string, 0, len(keys))
	for _, raw := range keys {
		key := paths.LinkKey(strings.TrimSpace(raw))
		if key == "" {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, key)
	}
	return out
}

func queueCodeLinkRescansForDeltaTx(ctx context.Context, tx *sql.Tx, delta NoteMetadataDelta) error {
	if delta.FullLinkRebuild {
		_, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO code_link_rescan(src_path)
			SELECT DISTINCT src_path
			FROM code_link_inputs
			WHERE src_path != ''
		`)
		return err
	}
	keys := normalizeUniqueLinkKeys(delta.AffectedLinkKeys)
	if len(keys) == 0 {
		return nil
	}
	for batch := range slices.Chunk(keys, 400) {
		holders, args := placeholders(batch)
		query := `
			INSERT OR IGNORE INTO code_link_rescan(src_path)
			SELECT DISTINCT src_path
			FROM code_link_inputs
			WHERE src_path != '' AND lookup_key IN (` + holders + `)
		`
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return err
		}
	}
	return nil
}

// PendingCodeLinkRescans returns all code source paths queued for link
// re-resolution after a note metadata topology change, in sorted order.
func (s *Store) PendingCodeLinkRescans(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT src_path FROM code_link_rescan ORDER BY src_path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var srcPath string
		if err := rows.Scan(&srcPath); err != nil {
			return nil, err
		}
		out = append(out, srcPath)
	}
	return out, rows.Err()
}

// ClearCodeLinkRescans removes completed, retired, or missing source paths from
// code_link_rescan in a single transaction.
func (s *Store) ClearCodeLinkRescans(ctx context.Context, srcPaths []string) error {
	normalized := normalizeUniqueCodePaths(srcPaths)
	if len(normalized) == 0 {
		return nil
	}
	ctx = indexingperf.WithOp(ctx, "intel.clear_code_link_rescans")
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		for batch := range slices.Chunk(normalized, 400) {
			holders, args := placeholders(batch)
			if _, err := tx.ExecContext(ctx, `DELETE FROM code_link_rescan WHERE src_path IN (`+holders+`)`, args...); err != nil {
				return err
			}
		}
		return nil
	})
}

// CodeRefFilesByPaths returns persisted non-anchor code_ref_files rows for the
// requested normalized code paths using chunked IN queries.
func (s *Store) CodeRefFilesByPaths(ctx context.Context, rawPaths []string) (map[string]CodeRefFileRow, error) {
	normalized := normalizeUniqueCodePaths(rawPaths)
	out := make(map[string]CodeRefFileRow, len(normalized))
	if len(normalized) == 0 {
		return out, nil
	}
	for batch := range slices.Chunk(normalized, 400) {
		holders, args := placeholders(batch)
		rows, err := s.db.QueryContext(ctx, `
			SELECT path, mtime, size, content_hash, indexer_version, updated_at
			FROM code_ref_files
			WHERE path IN (`+holders+`)
		`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var r CodeRefFileRow
			if err := rows.Scan(&r.Path, &r.Mtime, &r.Size, &r.ContentHash, &r.IndexerVersion, &r.UpdatedAt); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[r.Path] = r
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// CodeFileStat holds the persisted hash and mtime for an anchor-owned file.
type CodeFileStat struct {
	Hash  string
	Mtime int64
}

// CodeFileStatsByPaths returns stored hashes and mtimes from the anchor-owned
// files table for the requested normalized code paths using chunked IN queries.
func (s *Store) CodeFileStatsByPaths(ctx context.Context, rawPaths []string) (map[string]CodeFileStat, error) {
	normalized := normalizeUniqueCodePaths(rawPaths)
	out := make(map[string]CodeFileStat, len(normalized))
	if len(normalized) == 0 {
		return out, nil
	}
	for batch := range slices.Chunk(normalized, 400) {
		holders, args := placeholders(batch)
		rows, err := s.db.QueryContext(ctx, `
			SELECT path, COALESCE(hash, ''), COALESCE(mtime, 0)
			FROM files
			WHERE path IN (`+holders+`)
		`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var p string
			var stat CodeFileStat
			if err := rows.Scan(&p, &stat.Hash, &stat.Mtime); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[p] = stat
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// CodeFileHashesByPaths returns stored hashes from the anchor-owned files table
// for the requested normalized code paths using chunked IN queries.
func (s *Store) CodeFileHashesByPaths(ctx context.Context, rawPaths []string) (map[string]string, error) {
	stats, err := s.CodeFileStatsByPaths(ctx, rawPaths)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(stats))
	for p, stat := range stats {
		out[p] = stat.Hash
	}
	return out, nil
}

// SyncNonAnchorCodeRefBatch atomically commits non-anchor code_ref_files
// upserts and deletes, doc_links and code_link_inputs replacements/deletes,
// and code_link_rescan cleanup for replaced or deleted paths in one transaction.
func (s *Store) SyncNonAnchorCodeRefBatch(
	ctx context.Context,
	upserts []CodeRefFileRow,
	docLinkBatches []codeanchor.DocLinksBatch,
	deletePaths []string,
) error {
	normalizedDeletes := normalizeUniqueCodePaths(deletePaths)
	if len(upserts) == 0 && len(docLinkBatches) == 0 && len(normalizedDeletes) == 0 {
		return nil
	}
	ctx = indexingperf.WithOp(ctx, "intel.sync_non_anchor_code_refs")
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		for batch := range slices.Chunk(normalizedDeletes, 400) {
			holders, args := placeholders(batch)
			if _, err := tx.ExecContext(ctx, `DELETE FROM doc_links WHERE src_type = 'code' AND src_path IN (`+holders+`)`, args...); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM code_link_inputs WHERE src_path IN (`+holders+`)`, args...); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM code_link_rescan WHERE src_path IN (`+holders+`)`, args...); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM code_ref_files WHERE path IN (`+holders+`)`, args...); err != nil {
				return err
			}
		}

		if len(docLinkBatches) > 0 {
			linkStmt, err := tx.PrepareContext(ctx, `
				INSERT OR REPLACE INTO doc_links (src_type, src_path, src_id, dst_kind, dst_id, dst_path, lang, label, snippet, meta_json, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			`)
			if err != nil {
				return err
			}
			defer linkStmt.Close()
			for _, batch := range docLinkBatches {
				srcPath := normalizeCodeLookupPath(batch.SrcPath)
				if srcPath == "" {
					continue
				}
				if err := deleteDocLinksAndInputsBySrcPathTx(ctx, tx, srcPath); err != nil {
					return err
				}
				for _, l := range batch.Links {
					if _, err := linkStmt.ExecContext(ctx, l.SrcType, l.SrcPath, l.SrcID, l.DstKind, l.DstID, l.DstPath, l.Lang, l.Label, l.Snippet, l.MetaJSON, l.UpdatedAt); err != nil {
						return err
					}
				}
				if err := insertCodeLinkInputsTx(ctx, tx, srcPath, batch.InputKeys); err != nil {
					return err
				}
			}
		}

		if len(upserts) > 0 {
			upsertStmt, err := tx.PrepareContext(ctx, `
				INSERT OR REPLACE INTO code_ref_files (path, mtime, size, content_hash, indexer_version, updated_at)
				VALUES (?, ?, ?, ?, ?, ?)
			`)
			if err != nil {
				return err
			}
			defer upsertStmt.Close()
			for _, r := range upserts {
				p := normalizeCodeLookupPath(r.Path)
				if p == "" {
					continue
				}
				if _, err := upsertStmt.ExecContext(ctx, p, r.Mtime, r.Size, r.ContentHash, r.IndexerVersion, r.UpdatedAt); err != nil {
					return err
				}
			}
		}

		return nil
	})
}
