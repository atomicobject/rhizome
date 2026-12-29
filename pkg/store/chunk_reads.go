package store

import (
	"context"
	"database/sql"
	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
)

// IntelChunksByOwners orders chunks by owner_id and ord within each batch of 100 owner IDs.
func (s *Store) IntelChunksByOwners(ctx context.Context, ownerIDs []string) ([]codeanchor.IntelChunk, error) {
	if len(ownerIDs) == 0 {
		return nil, nil
	}
	var out []codeanchor.IntelChunk
	err := queryInBatches(ctx, s.db, ownerIDs, 100, func(holders string, batch []any) (string, []any) {
		return `
			SELECT chunk_id, owner_id, owner_type, chunk_family, ord, granularity, breadcrumb, heading, content_hash, start_byte, end_byte, updated_at
			FROM intel_chunks
			WHERE owner_id IN (` + holders + `)
			ORDER BY owner_id, ord
		`, batch
	}, func(rows *sql.Rows) error {
		var c codeanchor.IntelChunk
		if err := rows.Scan(&c.ChunkID, &c.OwnerID, &c.OwnerType, &c.ChunkFamily, &c.Ord, &c.Granularity, &c.Breadcrumb, &c.Heading, &c.ContentHash, &c.StartByte, &c.EndByte, &c.UpdatedAt); err != nil {
			return err
		}
		out = append(out, c)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// IntelChunks returns all chunks in the store, ordered by owner_id then ord.
func (s *Store) IntelChunks(ctx context.Context) ([]codeanchor.IntelChunk, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT chunk_id, owner_id, owner_type, chunk_family, ord, granularity, breadcrumb, heading, content_hash, start_byte, end_byte, updated_at
		FROM intel_chunks
		ORDER BY owner_id, ord
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []codeanchor.IntelChunk
	for rows.Next() {
		var c codeanchor.IntelChunk
		if err := rows.Scan(&c.ChunkID, &c.OwnerID, &c.OwnerType, &c.ChunkFamily, &c.Ord, &c.Granularity, &c.Breadcrumb, &c.Heading, &c.ContentHash, &c.StartByte, &c.EndByte, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
