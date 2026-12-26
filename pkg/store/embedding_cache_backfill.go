package store

// This file fills the embedding cache from the vectors that are already
// published in the Intel vector tables.

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
)

// backfillEmbeddingCacheSchema copies ontology vectors embedded before the
// cache existed, so the first ownership transition or projection-version bump
// after an upgrade reuses them instead of calling the provider. Ontology state
// hashes are the hashes of the exact embedded text. Plain-note vectors are not
// copied here: their stored hashes depend on the configured section limit,
// which only indexing knows (BackfillNoteEmbeddingCache). A vector table that
// cannot be read is skipped; its text is embedded once later.
func backfillEmbeddingCacheSchema(ctx context.Context, tx *sql.Tx) error { // v77 -> v78
	if err := createEmbeddingCacheSchema(ctx, tx); err != nil {
		return err
	}
	dimensions, err := intelVectorSizes(ctx, tx)
	if err != nil {
		return err
	}
	for _, dims := range dimensions {
		if err := cacheVectorRows(ctx, tx, ontologyVectorRows(dims)); err != nil {
			return err
		}
	}
	return nil
}

// ontologyVectorRows and noteVectorRows select the vectors of one size
// published in Intel as cache rows: provider, model, dimensions, text_hash,
// vector, format. A note row's provider is prefixed with providerPrefix. The note
// metadata names one model for all of them, so without a recorded size, vectors
// of several sizes could be of several models, and none is selected.
func ontologyVectorRows(dims int) string {
	return fmt.Sprintf(`
		SELECT s.provider, s.model, length(v.embedding) / 4, s.chunk_text_hash, v.embedding, ''
		FROM ontology_node_embedding_state s
		JOIN intel_embeddings e ON e.chunk_id = s.chunk_id AND e.dimensions = %[1]d
		JOIN %[2]s v ON v.chunk_id = e.chunk_row_id
		WHERE COALESCE(s.provider, '') != '' AND COALESCE(s.model, '') != '' AND s.chunk_text_hash != ''
			AND length(v.embedding) = %[1]d * 4`, dims, intelVecTableName(dims))
}

func noteVectorRows(dims int, providerPrefix string) string {
	return fmt.Sprintf(`
		SELECT '%[3]s' || m.provider, m.model, length(v.embedding) / 4, c.content_hash, v.embedding, ''
		FROM emb_index_meta m
		JOIN intel_chunks c ON c.owner_type = 'doc_section' AND c.content_hash != ''
		JOIN intel_embeddings e ON e.chunk_id = c.chunk_id AND e.dimensions = %[1]d
		JOIN %[2]s v ON v.chunk_id = e.chunk_row_id
		WHERE m.id = 1 AND COALESCE(m.provider, '') != '' AND COALESCE(m.model, '') != ''
			AND (m.dimensions = %[1]d OR COALESCE(m.dimensions, 0) = 0 AND NOT EXISTS (
				SELECT 1 FROM intel_embeddings o JOIN intel_chunks oc ON oc.chunk_id = o.chunk_id
				WHERE oc.owner_type = 'doc_section' AND o.dimensions != %[1]d))
			AND length(v.embedding) = %[1]d * 4`, dims, intelVecTableName(dims), providerPrefix)
}

// PublishedVectorRows returns the queries that select, as cache rows (provider,
// model, dimensions, text_hash, vector, format), the vectors published in q that
// its cache may lack: a database older than the cache holds no other copy. Once
// both backfills ran the cache has every usable one, so there are no queries
// unless it is missing or cacheDamaged. Plain-note rows come back under
// unverifiedNoteProvider. Each query ends in a WHERE clause that can take another
// condition on e, the row of intel_embeddings.
func PublishedVectorRows(ctx context.Context, q sqlQueryer, cacheDamaged bool) ([]string, error) {
	cached, err := tableExistsQuery(ctx, q, "intel_embedding_cache")
	if err != nil {
		return nil, err
	}
	if metadata, err := tableExistsQuery(ctx, q, "index_metadata"); err != nil {
		return nil, err
	} else if metadata && cached && !cacheDamaged {
		var backfilled bool
		if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM index_metadata WHERE key = ?)`, noteEmbeddingCacheBackfillKey).Scan(&backfilled); err != nil || backfilled {
			return nil, err
		}
	}
	dimensions, err := intelVectorSizes(ctx, q)
	if err != nil {
		return nil, err
	}
	notes, err := tableExistsQuery(ctx, q, "emb_index_meta")
	if err != nil {
		return nil, err
	}
	var queries []string
	for _, dims := range dimensions {
		queries = append(queries, ontologyVectorRows(dims))
		if notes {
			queries = append(queries, noteVectorRows(dims, unverifiedNoteProvider))
		}
	}
	return queries, nil
}

// cacheVectorRows adds the rows a query selects to the cache. A vector table
// that cannot be read is skipped.
func cacheVectorRows(ctx context.Context, tx *sql.Tx, query string) error {
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO intel_embedding_cache (provider, model, dimensions, text_hash, vector, format) `+query)
	if ctx.Err() == nil && sqliteutil.IsUnreadable(err) {
		return nil
	}
	return err
}

// rescuePublishedVectors adds every published vector the cache lacks to it, also
// when the backfills say it has them all, before a domain reset drops them, replacing a cache that is absent or
// malformed. It moves the rows of an interim cache first, which may be their only
// copy. Tables that cannot be read have nothing to rescue.
func rescuePublishedVectors(ctx context.Context, db *sql.DB, intact bool) error {
	if !intact {
		if err := dropViewIfExists(ctx, db, "intel_embedding_cache"); err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, `DROP TABLE IF EXISTS intel_embedding_cache`); err != nil {
			return err
		}
	}
	return sqliteutil.ExecTxWithRetry(ctx, db, func(tx *sql.Tx) error {
		if err := createEmbeddingCacheSchema(ctx, tx); err != nil {
			return err
		}
		legacy, err := tableExistsQuery(ctx, tx, legacyEmbeddingCacheTable)
		if err != nil {
			return err
		}
		if legacy {
			if err := moveLegacyEmbeddingCache(ctx, tx); err != nil && (ctx.Err() != nil || !isStoredDataError(err)) {
				return err
			}
		}
		queries, err := PublishedVectorRows(ctx, tx, true)
		if err != nil && (ctx.Err() != nil || !sqliteutil.IsUnreadable(err)) {
			return err
		}
		for _, query := range queries {
			if err := cacheVectorRows(ctx, tx, query); err != nil {
				return err
			}
		}
		return nil
	})
}

// intelVectorSizes lists the stored Intel vector sizes whose vector table exists.
func intelVectorSizes(ctx context.Context, q sqlQueryer) ([]int, error) {
	rows, err := q.QueryContext(ctx, `SELECT DISTINCT dimensions FROM intel_embeddings WHERE dimensions > 0`)
	if err != nil {
		return nil, err
	}
	var stored []int
	for rows.Next() {
		var dims int
		if err := rows.Scan(&dims); err != nil {
			_ = rows.Close()
			return nil, err
		}
		stored = append(stored, dims)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}
	var sizes []int
	for _, dims := range stored {
		exists, err := tableExistsQuery(ctx, q, intelVecTableName(dims))
		if err != nil {
			return nil, err
		}
		if exists {
			sizes = append(sizes, dims)
		}
	}
	return sizes, nil
}

// noteEmbeddingCacheBackfillKey records in index_metadata that plain-note
// vectors stored before the cache existed have been considered.
const noteEmbeddingCacheBackfillKey = "intel_embedding_cache_note_backfill"

// unverifiedNoteProvider prefixes the provider of a plain-note vector carried
// out of a database whose note backfill never ran. Its hash names the embedded
// text only at the default section limit, which a reset or rebuild does not
// know, and no lookup asks for a prefixed provider. BackfillNoteEmbeddingCache
// accepts or drops these rows.
const unverifiedNoteProvider = "unverified-section-limit:"

// NoteEmbeddingCacheBackfillPending reports whether BackfillNoteEmbeddingCache
// has not yet run on this database.
func (s *Store) NoteEmbeddingCacheBackfillPending(ctx context.Context) (bool, error) {
	_, ok, err := s.GetMetadata(ctx, noteEmbeddingCacheBackfillKey)
	return !ok, err
}

// KeepUnverifiedNoteVectors copies published plain-note vectors into the cache
// for a later BackfillNoteEmbeddingCache to accept or drop, when nothing can say
// yet which section limit embedded them.
func (s *Store) KeepUnverifiedNoteVectors(ctx context.Context) error {
	return s.withEmbeddingWriteTx(ctx, func(tx *sql.Tx) error {
		queries, err := PublishedVectorRows(ctx, tx, false)
		if err != nil {
			return err
		}
		for _, query := range queries {
			if err := cacheVectorRows(ctx, tx, query); err != nil {
				return err
			}
		}
		return nil
	})
}

// BackfillNoteEmbeddingCache runs once per database: it copies published
// plain-note vectors into the cache under their stored chunk hashes, taking
// provider and model from the note embedding index metadata, and records that
// it ran. Builds before the cache hashed authored sections at the default
// section limit whatever limit embedded them, so the stored hash names the
// embedded text only when the effective limit is the default; any other
// caller passes copyVectors false, which drops the vectors a reset or rebuild
// carried over unverified and records the marker. A one-time cache miss is
// acceptable; a vector served for differently truncated text is not.
func (s *Store) BackfillNoteEmbeddingCache(ctx context.Context, copyVectors bool) error {
	ctx = indexingperf.WithOp(ctx, "intel.backfill_note_embedding_cache")
	return s.withEmbeddingWriteTx(ctx, func(tx *sql.Tx) error {
		noteMeta, err := tableExistsQuery(ctx, tx, "emb_index_meta")
		if err != nil {
			return err
		}
		if copyVectors && noteMeta {
			dimensions, err := intelVectorSizes(ctx, tx)
			if err != nil {
				return err
			}
			for _, dims := range dimensions {
				if err := cacheVectorRows(ctx, tx, noteVectorRows(dims, "")); err != nil {
					return err
				}
			}
		}
		if copyVectors {
			if _, err := tx.ExecContext(ctx, `UPDATE OR IGNORE intel_embedding_cache SET provider = substr(provider, length(?1) + 1)
				WHERE substr(provider, 1, length(?1)) = ?1`, unverifiedNoteProvider); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM intel_embedding_cache
			WHERE substr(provider, 1, length(?1)) = ?1`, unverifiedNoteProvider); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO index_metadata(key, value) VALUES (?, '1')
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, noteEmbeddingCacheBackfillKey)
		return err
	})
}
