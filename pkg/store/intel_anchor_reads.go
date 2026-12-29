package store

import (
	"context"
	"database/sql"

	"github.com/atomicobject/rhizome/pkg/anchors"
)

const intelAnchorColumns = `anchor_id, lang, kind, path, symbol, fqn, signature, doc_comment,
       start_byte, end_byte, start_line, end_line, fingerprint, updated_at`

func scanIntelAnchor(scan func(...any) error, a *codeanchor.IntelAnchor, key *string) error {
	dest := []any{
		key, &a.AnchorID, &a.Lang, &a.Kind, &a.Path, &a.Symbol, &a.FQN, &a.Signature, &a.DocComment,
		&a.StartByte, &a.EndByte, &a.StartLine, &a.EndLine, &a.Fingerprint, &a.UpdatedAt,
	}
	if key == nil {
		dest = dest[1:]
	}
	return scan(dest...)
}

// IntelAnchorsBySymbol returns intel anchors matching a symbol, across all languages/paths.
// This is intended for lightweight resolution of doc→code mentions.
func (s *Store) IntelAnchorsBySymbol(ctx context.Context, symbol string, limit int) ([]codeanchor.IntelAnchor, error) {
	if limit <= 0 {
		limit = 250
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+intelAnchorColumns+`
		FROM intel_code_anchors
		WHERE symbol = ?
		ORDER BY path, fqn, anchor_id
		LIMIT ?
	`, symbol, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanCodeToolAnchors(rows)
}

// IntelAnchorByID returns a single stored intel anchor by anchor_id.
func (s *Store) IntelAnchorByID(ctx context.Context, anchorID string) (codeanchor.IntelAnchor, bool, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+intelAnchorColumns+`
		FROM intel_code_anchors
		WHERE anchor_id = ?
	`, anchorID)

	var a codeanchor.IntelAnchor
	if err := scanIntelAnchor(row.Scan, &a, nil); err != nil {
		if err == sql.ErrNoRows {
			return codeanchor.IntelAnchor{}, false, nil
		}
		return codeanchor.IntelAnchor{}, false, err
	}
	return a, true, nil
}

// IntelAnchorsByIDs returns intel anchors for a batch of anchor IDs.
func (s *Store) IntelAnchorsByIDs(ctx context.Context, anchorIDs []string) (map[string]codeanchor.IntelAnchor, error) {
	ids := normalizeNonEmptyStrings(anchorIDs)
	if len(ids) == 0 {
		return map[string]codeanchor.IntelAnchor{}, nil
	}
	out := make(map[string]codeanchor.IntelAnchor, len(ids))
	err := queryInBatches(ctx, s.db, ids, 400, func(holders string, batch []any) (string, []any) {
		return `SELECT ` + intelAnchorColumns + ` FROM intel_code_anchors WHERE anchor_id IN (` + holders + `)`, batch
	}, func(rows *sql.Rows) error {
		var a codeanchor.IntelAnchor
		if err := scanIntelAnchor(rows.Scan, &a, nil); err != nil {
			return err
		}
		out[a.AnchorID] = a
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
