package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"
	"sort"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
)

// CodeRefFileRow stores incremental sync metadata for a non-anchor code file
// scanned for code-to-note references.
type CodeRefFileRow struct {
	Path           string
	Mtime          int64
	Size           int64
	ContentHash    string
	IndexerVersion string
	UpdatedAt      int64
}

// IndexedCodeNoteRefsForFiles returns occurrence-level persisted code-to-note
// references grouped by normalized code path. Legacy rows without occurrence
// metadata fall back to one occurrence per row.
func (s *Store) IndexedCodeNoteRefsForFiles(ctx context.Context, codePaths []string) (map[string][]codeanchor.IndexedCodeNoteRef, error) {
	out := make(map[string][]codeanchor.IndexedCodeNoteRef, len(codePaths))
	normalized := normalizeUniqueCodePaths(codePaths)
	if len(normalized) == 0 {
		return out, nil
	}
	for batch := range slices.Chunk(normalized, 400) {
		holders, args := placeholders(batch)
		rows, err := s.db.QueryContext(ctx, `
			SELECT src_path, dst_path, COALESCE(lang, ''), COALESCE(snippet, ''), COALESCE(meta_json, ''), updated_at
			FROM doc_links
			WHERE src_type = 'code' AND dst_kind = 'note' AND src_path IN (`+holders+`)
			ORDER BY src_path, dst_path
		`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var srcPath, dstPath, lang, snippet, metaJSON string
			var updatedAt int64
			if err := rows.Scan(&srcPath, &dstPath, &lang, &snippet, &metaJSON, &updatedAt); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[srcPath] = append(out[srcPath], expandCodeNoteRefsRow(srcPath, dstPath, lang, snippet, metaJSON, updatedAt)...)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	for codePath := range out {
		refs := out[codePath]
		slices.SortStableFunc(refs, func(a, b codeanchor.IndexedCodeNoteRef) int {
			if c := cmp.Compare(a.Line, b.Line); c != 0 {
				return c
			}
			return cmp.Compare(a.NotePath, b.NotePath)
		})
		out[codePath] = refs
	}
	return out, nil
}

// IndexedCodeNoteRefsForNotes returns occurrence-level persisted code-to-note
// references grouped by normalized note path. Legacy rows without occurrence
// metadata fall back to one occurrence per row.
func (s *Store) IndexedCodeNoteRefsForNotes(ctx context.Context, notePaths []string) (map[string][]codeanchor.IndexedCodeNoteRef, error) {
	out := make(map[string][]codeanchor.IndexedCodeNoteRef, len(notePaths))
	normalized := normalizeUniqueNotePaths(notePaths)
	if len(normalized) == 0 {
		return out, nil
	}
	for batch := range slices.Chunk(normalized, 400) {
		holders, args := placeholders(batch)
		rows, err := s.db.QueryContext(ctx, `
			SELECT src_path, dst_path, COALESCE(lang, ''), COALESCE(snippet, ''), COALESCE(meta_json, ''), updated_at
			FROM doc_links
			WHERE src_type = 'code' AND dst_kind = 'note' AND dst_path IN (`+holders+`)
			ORDER BY dst_path, src_path
		`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var srcPath, dstPath, lang, snippet, metaJSON string
			var updatedAt int64
			if err := rows.Scan(&srcPath, &dstPath, &lang, &snippet, &metaJSON, &updatedAt); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[dstPath] = append(out[dstPath], expandCodeNoteRefsRow(srcPath, dstPath, lang, snippet, metaJSON, updatedAt)...)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	for notePath := range out {
		refs := out[notePath]
		slices.SortStableFunc(refs, func(a, b codeanchor.IndexedCodeNoteRef) int {
			if c := cmp.Compare(a.CodePath, b.CodePath); c != 0 {
				return c
			}
			return cmp.Compare(a.Line, b.Line)
		})
		out[notePath] = refs
	}
	return out, nil
}

// IndexedCodeNoteRefCounts maps normalized note path to total persisted code
// reference occurrences across all code files. Legacy rows without occurrence
// metadata count as 1 occurrence.
func (s *Store) IndexedCodeNoteRefCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT dst_path,
		       SUM(
		           CASE
		               WHEN meta_json IS NOT NULL
		                AND meta_json != ''
		                AND json_valid(meta_json)
		                AND json_type(meta_json, '$.refs') = 'array'
		                AND json_array_length(meta_json, '$.refs') > 0
		               THEN json_array_length(meta_json, '$.refs')
		               ELSE 1
		           END
		       )
		FROM doc_links
		WHERE src_type = 'code' AND dst_kind = 'note'
		GROUP BY dst_path
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]int)
	for rows.Next() {
		var dstPath string
		var count int
		if err := rows.Scan(&dstPath, &count); err != nil {
			return nil, err
		}
		notePath := normalizeNoteLookupPath(dstPath)
		if notePath == "" {
			continue
		}
		out[notePath] += count
	}
	return out, rows.Err()
}

// CodeLinkInputSources returns sorted persisted code source paths whose
// code_link_inputs match any supplied normalized lookup key.
func (s *Store) CodeLinkInputSources(ctx context.Context, keys []string) ([]string, error) {
	normalized := normalizeUniqueLinkKeys(keys)
	if len(normalized) == 0 {
		return nil, nil
	}
	result := make(map[string]struct{})
	for batch := range slices.Chunk(normalized, 400) {
		holders, args := placeholders(batch)
		rows, err := s.db.QueryContext(ctx, `
			SELECT DISTINCT src_path
			FROM code_link_inputs
			WHERE lookup_key IN (`+holders+`)
		`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var srcPath string
			if err := rows.Scan(&srcPath); err != nil {
				_ = rows.Close()
				return nil, err
			}
			result[srcPath] = struct{}{}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	out := make([]string, 0, len(result))
	for p := range result {
		out = append(out, p)
	}
	sort.Strings(out)
	return out, nil
}

// AllCodeLinkInputSources returns all distinct persisted source paths present
// in code_link_inputs in sorted order.
func (s *Store) AllCodeLinkInputSources(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT src_path FROM code_link_inputs ORDER BY src_path`)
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

// HasCodeRefFiles reports whether any non-anchor code_ref_files rows exist.
func (s *Store) HasCodeRefFiles(ctx context.Context) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM code_ref_files LIMIT 1`).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// LoadCodeRefFiles returns all persisted non-anchor code_ref_files rows keyed by path.
func (s *Store) LoadCodeRefFiles(ctx context.Context) (map[string]CodeRefFileRow, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT path, mtime, size, content_hash, indexer_version, updated_at
		FROM code_ref_files
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]CodeRefFileRow)
	for rows.Next() {
		var r CodeRefFileRow
		if err := rows.Scan(&r.Path, &r.Mtime, &r.Size, &r.ContentHash, &r.IndexerVersion, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out[r.Path] = r
	}
	return out, rows.Err()
}

// UpsertCodeRefFilesBatch inserts or updates code_ref_files rows in one transaction.
func (s *Store) UpsertCodeRefFilesBatch(ctx context.Context, rows []CodeRefFileRow) error {
	if len(rows) == 0 {
		return nil
	}
	ctx = indexingperf.WithOp(ctx, "intel.upsert_code_ref_files")
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, `
			INSERT OR REPLACE INTO code_ref_files (path, mtime, size, content_hash, indexer_version, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
		`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, r := range rows {
			p := normalizeCodeLookupPath(r.Path)
			if p == "" {
				continue
			}
			if _, err := stmt.ExecContext(ctx, p, r.Mtime, r.Size, r.ContentHash, r.IndexerVersion, r.UpdatedAt); err != nil {
				return err
			}
		}
		return nil
	})
}

// DeleteCodeRefFiles deletes metadata rows from code_ref_files for the given paths.
func (s *Store) DeleteCodeRefFiles(ctx context.Context, rawPaths []string) error {
	normalized := normalizeUniqueCodePaths(rawPaths)
	if len(normalized) == 0 {
		return nil
	}
	ctx = indexingperf.WithOp(ctx, "intel.delete_code_ref_files")
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		for batch := range slices.Chunk(normalized, 400) {
			holders, args := placeholders(batch)
			if _, err := tx.ExecContext(ctx, `DELETE FROM code_ref_files WHERE path IN (`+holders+`)`, args...); err != nil {
				return err
			}
		}
		return nil
	})
}

// DeleteCodeRefFilesWithLinks atomically deletes code_ref_files rows together
// with their doc_links and code_link_inputs rows.
func (s *Store) DeleteCodeRefFilesWithLinks(ctx context.Context, rawPaths []string) error {
	normalized := normalizeUniqueCodePaths(rawPaths)
	if len(normalized) == 0 {
		return nil
	}
	ctx = indexingperf.WithOp(ctx, "intel.delete_code_ref_files")
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		for _, p := range normalized {
			if err := deleteDocLinksAndInputsBySrcPathTx(ctx, tx, p); err != nil {
				return err
			}
		}
		for batch := range slices.Chunk(normalized, 400) {
			holders, args := placeholders(batch)
			if _, err := tx.ExecContext(ctx, `DELETE FROM code_ref_files WHERE path IN (`+holders+`)`, args...); err != nil {
				return err
			}
		}
		return nil
	})
}

// ClearAllCodeRefFiles deletes all rows from code_ref_files along with their
// doc_links and code_link_inputs rows. If code_ref_files is empty, it performs
// no write transaction.
func (s *Store) ClearAllCodeRefFiles(ctx context.Context) error {
	has, err := s.HasCodeRefFiles(ctx)
	if err != nil || !has {
		return err
	}
	ctx = indexingperf.WithOp(ctx, "intel.clear_code_ref_files")
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM doc_links WHERE src_type = 'code' AND src_path IN (SELECT path FROM code_ref_files)`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM code_link_inputs WHERE src_path IN (SELECT path FROM code_ref_files)`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM code_link_rescan WHERE src_path IN (SELECT path FROM code_ref_files)`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM code_ref_files`); err != nil {
			return err
		}
		return nil
	})
}

func expandCodeNoteRefsRow(codePath, notePath, lang, snippet, metaJSON string, updatedAt int64) []codeanchor.IndexedCodeNoteRef {
	occurrences := codeanchor.DecodeDocLinkOccurrences(metaJSON)
	if len(occurrences) == 0 {
		return []codeanchor.IndexedCodeNoteRef{{
			CodePath:  codePath,
			NotePath:  notePath,
			Lang:      lang,
			Snippet:   snippet,
			UpdatedAt: updatedAt,
		}}
	}
	out := make([]codeanchor.IndexedCodeNoteRef, 0, len(occurrences))
	for _, occ := range occurrences {
		occSnippet := occ.Snippet
		if occSnippet == "" {
			occSnippet = snippet
		}
		out = append(out, codeanchor.IndexedCodeNoteRef{
			CodePath:  codePath,
			NotePath:  notePath,
			Lang:      lang,
			Line:      occ.Line,
			Kind:      occ.Kind,
			Fragment:  occ.Fragment,
			RawTarget: occ.RawTarget,
			Snippet:   occSnippet,
			UpdatedAt: updatedAt,
		})
	}
	return out
}

func normalizeUniqueCodePaths(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, p := range in {
		p = normalizeCodeLookupPath(p)
		if p == "" {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

func normalizeUniqueNotePaths(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, p := range in {
		p = normalizeNoteLookupPath(p)
		if p == "" {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}
