package sqlite

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/atomicobject/rhizome/pkg/embeddings/codeindex"
)

// AnchorIDsByPathPrefix returns up to limit anchor IDs whose stored path equals prefix or is nested under it.
// Prefix matching is directory-boundary aware (prefix "pkg" matches "pkg/foo.go" but not "pkgx/foo.go").
//
// This is used to make directory/file seed expansion efficient without scanning the entire item list.
func (s *CodeStore) AnchorIDsByPathPrefix(ctx context.Context, prefix string, limit int) ([]codeindex.AnchorID, error) {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 500
	}

	prefix = filepath.ToSlash(filepath.Clean(prefix))
	prefix = strings.TrimSuffix(prefix, "/")
	if prefix == "." || prefix == "/" {
		return nil, nil
	}
	pattern := prefix + "/%"

	rows, err := s.db.QueryContext(ctx, `
		SELECT a.anchor_id
		FROM `+tableItems+` i
		JOIN intel_code_anchors a ON a.id = i.anchor_row_id
		WHERE a.path = ? OR a.path LIKE ?
		ORDER BY a.path
		LIMIT ?
	`, prefix, pattern, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]codeindex.AnchorID, 0, min(limit, 256))
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if strings.TrimSpace(id) == "" {
			continue
		}
		out = append(out, codeindex.AnchorID(id))
	}
	return out, rows.Err()
}
