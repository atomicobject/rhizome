package store

import (
	"context"
	"database/sql"
	"fmt"
	pathutil "github.com/atomicobject/rhizome/pkg/paths"
	"sort"
)

func noteMetadataRowsByPaths(ctx context.Context, queryer noteMetadataQueryer, paths []string) (map[string]NoteMetadataRow, error) {
	if len(paths) == 0 {
		return map[string]NoteMetadataRow{}, nil
	}
	out := make(map[string]NoteMetadataRow, len(paths))
	err := queryPathBatches(ctx, queryer, paths, `
		SELECT n.id, n.path, COALESCE(n.title, ''), COALESCE(n.content_hash, ''), COALESCE(n.indexer_version, ''),
			n.mtime, n.size, n.indexed_at, COALESCE(n.format_id, 'markdown'),
			COALESCE(p.provider_version, ''), COALESCE(p.projection_version, ''), COALESCE(p.source_content_hash, ''),
			COALESCE(p.status, 'stale'), COALESCE(p.diagnostic_code, ''), COALESCE(p.diagnostic_detail, ''), COALESCE(p.updated_at, 0)
		FROM notes n
		LEFT JOIN note_projection_state p ON p.note_id = n.id
		WHERE n.indexed_at > 0 AND n.path IN (%s)
	`, func(rows *sql.Rows) error {
		var row NoteMetadataRow
		if err := scanNoteMetadataRow(rows, &row); err != nil {
			return err
		}
		out[row.Path] = row
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func canonicalNoteMetadataPaths(rawPaths []string) ([]string, error) {
	if len(rawPaths) == 0 {
		return nil, nil
	}
	paths := make([]string, 0, len(rawPaths))
	seen := make(map[string]struct{}, len(rawPaths))
	for _, rawPath := range rawPaths {
		canonical, err := pathutil.CleanNotePath(rawPath)
		if err != nil || canonical.String() != rawPath {
			return nil, fmt.Errorf("note metadata path %q must be canonical and vault-relative", rawPath)
		}
		if _, duplicate := seen[canonical.String()]; duplicate {
			return nil, fmt.Errorf("note metadata path %q is repeated", canonical)
		}
		seen[canonical.String()] = struct{}{}
		paths = append(paths, canonical.String())
	}
	sort.Strings(paths)
	return paths, nil
}
