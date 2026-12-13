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

func deleteDocLinksAndInputsBySrcPathTx(ctx context.Context, tx *sql.Tx, srcPath string) error {
	return deleteDocLinksAndInputsBySrcPathsTx(ctx, tx, []string{srcPath})
}

func deleteDocLinksAndInputsBySrcPathsTx(ctx context.Context, tx *sql.Tx, paths []string) error {
	for _, table := range []string{"doc_links", "code_link_inputs", "code_link_rescan"} {
		if err := deleteOwnershipRowsByTextIDsTx(ctx, tx, table, "src_path", "", paths); err != nil {
			return err
		}
	}
	return nil
}

func insertCodeLinkInputsTx(ctx context.Context, tx *sql.Tx, srcPath string, keys []string) error {
	if srcPath == "" || len(keys) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(keys))
	values := make([][]any, 0, len(keys))
	for _, raw := range keys {
		key := paths.LinkKey(strings.TrimSpace(raw))
		if key == "" {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		values = append(values, []any{srcPath, key})
	}
	return execValuesBatch(ctx, tx, `INSERT OR IGNORE INTO code_link_inputs(src_path, lookup_key) VALUES`, values, 2, "")
}

// ReplaceDocLinksForPath replaces doc_links rows (and clears code_link_inputs) for a given source path.
func (s *Store) ReplaceDocLinksForPath(ctx context.Context, srcPath string, links []codeanchor.DocLink) error {
	return s.ReplaceDocLinksWithInputsForPath(ctx, srcPath, links, nil)
}

// ReplaceDocLinksWithInputsForPath atomically replaces doc_links and
// code_link_inputs rows for a single source path.
func (s *Store) ReplaceDocLinksWithInputsForPath(ctx context.Context, srcPath string, links []codeanchor.DocLink, inputKeys []string) error {
	return s.ReplaceDocLinksForPathsBatch(ctx, []codeanchor.DocLinksBatch{{
		SrcPath:   srcPath,
		Links:     links,
		InputKeys: inputKeys,
	}})
}

// ReplaceDocLinksForPathsBatch replaces doc_links and code_link_inputs rows for
// multiple source paths in a single transaction.
func (s *Store) ReplaceDocLinksForPathsBatch(ctx context.Context, batches []codeanchor.DocLinksBatch) error {
	if len(batches) == 0 {
		return nil
	}
	ctx = indexingperf.WithOp(ctx, "intel.replace_doc_links")
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, `
			INSERT OR REPLACE INTO doc_links (src_type, src_path, src_id, dst_kind, dst_id, dst_path, lang, label, snippet, meta_json, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`)
		if err != nil {
			return err
		}
		defer stmt.Close()

		for _, batch := range batches {
			if err := deleteDocLinksAndInputsBySrcPathTx(ctx, tx, batch.SrcPath); err != nil {
				return err
			}
			for _, l := range batch.Links {
				if _, err := stmt.ExecContext(ctx, l.SrcType, l.SrcPath, l.SrcID, l.DstKind, l.DstID, l.DstPath, l.Lang, l.Label, l.Snippet, l.MetaJSON, l.UpdatedAt); err != nil {
					return err
				}
			}
			if err := insertCodeLinkInputsTx(ctx, tx, batch.SrcPath, batch.InputKeys); err != nil {
				return err
			}
		}
		return nil
	})
}

// DocLinksForAnchor returns links pointing to an anchor.
func (s *Store) DocLinksForAnchor(ctx context.Context, anchorID string, limit int) ([]codeanchor.DocLink, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT src_type, src_path, src_id, dst_kind, dst_id, dst_path, lang, label, snippet, meta_json, updated_at
		FROM doc_links
		WHERE dst_kind = 'anchor' AND dst_id = ?
		ORDER BY updated_at DESC, src_type, src_path
		LIMIT ?
	`, anchorID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return readDocLinks(rows)
}

// DocLinksForNote returns links pointing to a note (typically from code files via coderefs).
func (s *Store) DocLinksForNote(ctx context.Context, notePath string, limit int) ([]codeanchor.DocLink, error) {
	if limit <= 0 {
		limit = 10
	}
	notePath = normalizeNoteLookupPath(notePath)
	rows, err := s.db.QueryContext(ctx, `
		SELECT src_type, src_path, src_id, dst_kind, dst_id, dst_path, lang, label, snippet, meta_json, updated_at
		FROM doc_links
		WHERE dst_kind = 'note' AND dst_path = ?
		ORDER BY updated_at DESC, src_type, src_path
		LIMIT ?
	`, notePath, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return readDocLinks(rows)
}

// DocLinksForNotes returns links pointing to multiple notes (dst_kind = 'note'),
// grouped by dst_path. Results are ordered by updated_at desc per note and capped
// to limitPerNote for each note path.
func (s *Store) DocLinksForNotes(ctx context.Context, notePaths []string, limitPerNote int) (map[string][]codeanchor.DocLink, error) {
	out := make(map[string][]codeanchor.DocLink, len(notePaths))
	if len(notePaths) == 0 {
		return out, nil
	}
	if limitPerNote <= 0 {
		limitPerNote = 10
	}

	seen := make(map[string]struct{}, len(notePaths))
	normalized := make([]string, 0, len(notePaths))
	for _, p := range notePaths {
		p = normalizeNoteLookupPath(p)
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		normalized = append(normalized, p)
	}
	if len(normalized) == 0 {
		return out, nil
	}

	for batch := range slices.Chunk(normalized, 400) {
		holders, args := placeholders(batch)
		query := `
			SELECT src_type, src_path, src_id, dst_kind, dst_id, dst_path, lang, label, snippet, meta_json, updated_at
			FROM doc_links
			WHERE dst_kind = 'note' AND dst_path IN (` + holders + `)
			ORDER BY updated_at DESC, src_type, src_path
		`
		rows, err := s.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var l codeanchor.DocLink
			if err := rows.Scan(&l.SrcType, &l.SrcPath, &l.SrcID, &l.DstKind, &l.DstID, &l.DstPath, &l.Lang, &l.Label, &l.Snippet, &l.MetaJSON, &l.UpdatedAt); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if len(out[l.DstPath]) >= limitPerNote {
				continue
			}
			out[l.DstPath] = append(out[l.DstPath], l)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}

	return out, nil
}

// DocLinksFromCodePath returns links originating from a code file (typically coderefs) to notes/anchors.
func (s *Store) DocLinksFromCodePath(ctx context.Context, srcPath string, limit int) ([]codeanchor.DocLink, error) {
	if limit <= 0 {
		limit = 10
	}
	srcPath = normalizeCodeLookupPath(srcPath)
	rows, err := s.db.QueryContext(ctx, `
		SELECT src_type, src_path, src_id, dst_kind, dst_id, dst_path, lang, label, snippet, meta_json, updated_at
		FROM doc_links
		WHERE src_type = 'code' AND src_path = ?
		ORDER BY updated_at DESC, dst_kind, dst_path
		LIMIT ?
	`, srcPath, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return readDocLinks(rows)
}

// DocLinksForAnchors returns links pointing to multiple anchors (dst_kind = 'anchor'),
// grouped by dst_id. Results are ordered by updated_at desc per anchor and capped
// to limitPerAnchor for each anchor ID.
func (s *Store) DocLinksForAnchors(ctx context.Context, anchorIDs []string, limitPerAnchor int) (map[string][]codeanchor.DocLink, error) {
	out := make(map[string][]codeanchor.DocLink, len(anchorIDs))
	if len(anchorIDs) == 0 {
		return out, nil
	}
	if limitPerAnchor <= 0 {
		limitPerAnchor = 10
	}

	seen := make(map[string]struct{}, len(anchorIDs))
	normalized := make([]string, 0, len(anchorIDs))
	for _, id := range anchorIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		normalized = append(normalized, id)
	}
	if len(normalized) == 0 {
		return out, nil
	}

	for batch := range slices.Chunk(normalized, 400) {
		holders, args := placeholders(batch)
		query := `
			SELECT src_type, src_path, src_id, dst_kind, dst_id, dst_path, lang, label, snippet, meta_json, updated_at
			FROM doc_links
			WHERE dst_kind = 'anchor' AND dst_id IN (` + holders + `)
			ORDER BY updated_at DESC, src_type, src_path
		`
		rows, err := s.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var l codeanchor.DocLink
			if err := rows.Scan(&l.SrcType, &l.SrcPath, &l.SrcID, &l.DstKind, &l.DstID, &l.DstPath, &l.Lang, &l.Label, &l.Snippet, &l.MetaJSON, &l.UpdatedAt); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if len(out[l.DstID]) >= limitPerAnchor {
				continue
			}
			out[l.DstID] = append(out[l.DstID], l)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}

	return out, nil
}

// DeleteDocLinksByPath deletes links and code link inputs for a source path.
func (s *Store) DeleteDocLinksByPath(ctx context.Context, srcPath string) error {
	// The caller owns source classification. This neutral delete must not infer
	// note ownership from a filename extension.
	srcPath = normalizeLookupPath(srcPath)
	ctx = indexingperf.WithOp(ctx, "intel.delete_doc_links")
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		return deleteDocLinksAndInputsBySrcPathTx(ctx, tx, srcPath)
	})
}

// DeleteCodeDocLinksByNotePaths defensively deletes code-to-note doc_links rows
// pointing to any of notePaths, leaving code_link_inputs intact so recreating a
// deleted note restores the link.
func (s *Store) DeleteCodeDocLinksByNotePaths(ctx context.Context, notePaths []string) error {
	normalized := normalizeUniqueNotePaths(notePaths)
	if len(normalized) == 0 {
		return nil
	}
	ctx = indexingperf.WithOp(ctx, "intel.delete_doc_links")
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		return deleteCodeDocLinksByNotePathsTx(ctx, tx, normalized)
	})
}

func deleteCodeDocLinksByNotePathsTx(ctx context.Context, tx *sql.Tx, notePaths []string) error {
	normalized := normalizeUniqueNotePaths(notePaths)
	if len(normalized) == 0 {
		return nil
	}
	for batch := range slices.Chunk(normalized, 400) {
		holders, args := placeholders(batch)
		query := `DELETE FROM doc_links WHERE src_type = 'code' AND dst_kind = 'note' AND dst_path IN (` + holders + `)`
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return err
		}
	}
	return nil
}

func readDocLinks(rows *sql.Rows) ([]codeanchor.DocLink, error) {
	var out []codeanchor.DocLink
	for rows.Next() {
		var l codeanchor.DocLink
		if err := rows.Scan(&l.SrcType, &l.SrcPath, &l.SrcID, &l.DstKind, &l.DstID, &l.DstPath, &l.Lang, &l.Label, &l.Snippet, &l.MetaJSON, &l.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
