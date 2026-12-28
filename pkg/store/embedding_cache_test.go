//go:build fts5

package store

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/stretchr/testify/require"
)

func TestEmbeddingCacheSurvivesRetirementAndMatchesExactKey(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "ontology-embedding-cache.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	node := seedOntologyNodeSemanticRows(t, store) // current chunk text hash "chunk-hash"
	entry := func(hash string, vector ...float32) EmbeddingCacheEntry {
		return EmbeddingCacheEntry{Provider: "test", Model: "deterministic", TextHash: hash, Vector: vector}
	}
	require.NoError(t, store.UpsertEmbeddingCache(ctx, []EmbeddingCacheEntry{
		entry("chunk-hash", 1, 0, 0), entry("gone-hash", 0, 1, 0), entry("chunk-hash", 1, 0, 0, 0),
	}))
	cached := func() map[string]embeddings.Embedding {
		t.Helper()
		got, err := store.EmbeddingCacheVectors(ctx, "test", "deterministic", 3, []string{"chunk-hash", "gone-hash"})
		require.NoError(t, err)
		return got
	}
	require.Equal(t, embeddings.Embedding{1, 0, 0}, cached()["chunk-hash"])
	for _, key := range [][2]any{{"other", 3}, {"other", 0}, {"test", 2}} {
		got, err := store.EmbeddingCacheVectors(ctx, key[0].(string), "deterministic", key[1].(int), []string{"chunk-hash"})
		require.NoError(t, err)
		require.Empty(t, got, "provider and exact dimensions are part of the key")
	}
	unsized, err := store.EmbeddingCacheVectors(ctx, "test", "deterministic", 0, []string{"chunk-hash", "gone-hash"})
	require.NoError(t, err)
	require.Equal(t, map[string]embeddings.Embedding{"chunk-hash": {1, 0, 0, 0}}, unsized, "an unknown size means the one the provider returned last")
	got, err := store.EmbeddingCacheVectors(ctx, "test", "deterministic", 4, []string{"chunk-hash"})
	require.NoError(t, err)
	require.Equal(t, embeddings.Embedding{1, 0, 0, 0}, got["chunk-hash"], "each size is served only its own vector")

	// Ownership-transition retirement and a full catalog rebuild delete chunk
	// and state rows; neither may delete cached vectors.
	require.NoError(t, store.withWriteTx(ctx, func(tx *sql.Tx) error {
		return deleteStaleOntologyNodesForPathsTx(ctx, tx, []string{node.NotePath}, nil, false)
	}))
	require.NoError(t, store.ReplaceOntologyNodeReadModel(ctx, readmodel.NodeReadModel{FullReplace: true}))
	require.Equal(t, [3]int{}, ontologyNodeSemanticRowCounts(t, store))
	require.ElementsMatch(t, []string{"chunk-hash", "gone-hash"}, slices.Collect(maps.Keys(cached())))
}

// A database upgraded from v77 or earlier has vectors but no cache rows; the
// v78 step copies ontology vectors so the first ownership transition or
// projection bump reuses them. Plain-note vectors are copied once by
// BackfillNoteEmbeddingCache, and only when the caller's section limit makes
// the stored hashes exact.
// A vault that embeds only code has its size in the code index, which serves one
// provider and model.
func TestEmbeddingCacheDimensionsFallBackToTheCodeIndexOfTheSameModel(t *testing.T) {
	t.Parallel()
	store, err := Open(currentSchemaTestDBPath(t, "code-dimensions.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()
	_, err = store.DB().ExecContext(t.Context(), `
		CREATE TABLE code_index_meta (id INTEGER PRIMARY KEY, provider TEXT, model TEXT, dimensions INTEGER);
		INSERT INTO code_index_meta VALUES (1, 'test', 'small', 8)`)
	require.NoError(t, err)
	for key, want := range map[[2]string]int{{"test", "small"}: 8, {"other", "small"}: 0, {"test", "large"}: 0} {
		dims, err := store.EmbeddingCacheDimensions(t.Context(), key[0], key[1])
		require.NoError(t, err)
		require.Equal(t, want, dims, key)
	}
}

func TestEmbeddingCacheBackfillsExistingVectorsOnUpgrade(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	path := currentSchemaTestDBPath(t, "ontology-embedding-cache-backfill.db")
	store, err := Open(path)
	require.NoError(t, err)
	seedOntologyNodeSemanticRows(t, store) // state: test/deterministic, "chunk-hash", vector {1, 0, 0}
	seedPlainNoteSectionVector(t, store, "note-hash", embeddings.Embedding{0, 0, 1})
	for _, stmt := range []string{
		`DROP TABLE intel_embedding_cache`,
		`UPDATE rzm_migration_state SET version = 77 WHERE domain = 'intel'`,
	} {
		_, err = store.db.ExecContext(ctx, stmt)
		require.NoError(t, err)
	}
	require.NoError(t, store.Close())

	store, err = Open(path)
	require.NoError(t, err)
	defer func() { _ = store.Close() }()
	cached := func() map[string]embeddings.Embedding {
		t.Helper()
		got, err := store.EmbeddingCacheVectors(ctx, "test", "deterministic", 3, []string{"chunk-hash", "note-hash"})
		require.NoError(t, err)
		return got
	}
	require.Equal(t, map[string]embeddings.Embedding{"chunk-hash": {1, 0, 0}}, cached(), "the migration backfills only ontology vectors")

	pending, err := store.NoteEmbeddingCacheBackfillPending(ctx)
	require.NoError(t, err)
	require.True(t, pending)
	require.NoError(t, store.BackfillNoteEmbeddingCache(ctx, false))
	require.Equal(t, map[string]embeddings.Embedding{"chunk-hash": {1, 0, 0}}, cached(), "a non-default section limit copies no plain-note vectors")
	pending, err = store.NoteEmbeddingCacheBackfillPending(ctx)
	require.NoError(t, err)
	require.False(t, pending, "the skipped backfill is recorded, so it never runs later")

	_, err = store.db.ExecContext(ctx, `DELETE FROM index_metadata WHERE key = ?`, noteEmbeddingCacheBackfillKey)
	require.NoError(t, err)
	require.NoError(t, store.BackfillNoteEmbeddingCache(ctx, true))
	require.Equal(t, map[string]embeddings.Embedding{"chunk-hash": {1, 0, 0}, "note-hash": {0, 0, 1}}, cached(), "the default limit backfills plain-note vectors")

	// A run without a provider knows no limit. The vector it keeps outlives the
	// published one, and is served only once a limit accepts it.
	_, err = store.db.ExecContext(ctx, `DELETE FROM index_metadata WHERE key = ?`, noteEmbeddingCacheBackfillKey)
	require.NoError(t, err)
	_, err = store.db.ExecContext(ctx, `DELETE FROM intel_embedding_cache WHERE text_hash = 'note-hash'`)
	require.NoError(t, err)
	require.NoError(t, store.KeepUnverifiedNoteVectors(ctx))
	require.NotContains(t, cached(), "note-hash")
	_, err = store.db.ExecContext(ctx, `DELETE FROM intel_embeddings`)
	require.NoError(t, err)
	require.NoError(t, store.BackfillNoteEmbeddingCache(ctx, true))
	require.Equal(t, embeddings.Embedding{0, 0, 1}, cached()["note-hash"])
}

// A schema-recovery domain reset keeps an intact cache, like the note and code
// embedding caches, and recreates a malformed one empty.
func TestEmbeddingCacheSurvivesIntactDomainReset(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	path := currentSchemaTestDBPath(t, "ontology-embedding-cache-reset.db")
	store, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, store.UpsertEmbeddingCache(ctx, []EmbeddingCacheEntry{
		{Provider: "test", Model: "deterministic", TextHash: "kept", Vector: embeddings.Embedding{1, 0}},
	}))
	require.NoError(t, store.ResetDomain(ctx))
	require.NoError(t, store.Close())

	store, err = Open(path)
	require.NoError(t, err)
	got, err := store.EmbeddingCacheVectors(ctx, "test", "deterministic", 2, []string{"kept"})
	require.NoError(t, err)
	require.Equal(t, embeddings.Embedding{1, 0}, got["kept"], "an intact cache survives the reset")

	_, err = store.db.ExecContext(ctx, `DROP TABLE intel_embedding_cache`)
	require.NoError(t, err)
	_, err = store.db.ExecContext(ctx, `CREATE TABLE intel_embedding_cache (text_hash TEXT)`)
	require.NoError(t, err)
	require.NoError(t, store.ResetDomain(ctx))
	require.NoError(t, store.Close())

	store, err = Open(path)
	require.NoError(t, err)
	defer func() { _ = store.Close() }()
	got, err = store.EmbeddingCacheVectors(ctx, "test", "deterministic", 2, []string{"kept"})
	require.NoError(t, err)
	require.Empty(t, got, "a malformed cache is dropped and recreated")
}

// A reset of a database that never had the cache, or whose note backfill never
// ran, first copies the vectors that exist only in the vector tables. The reset
// does not know the section limit, so note vectors stay unserved until
// BackfillNoteEmbeddingCache accepts or drops them.
func TestDomainResetKeepsVectorsOnlyTheVectorTablesHold(t *testing.T) {
	t.Parallel()

	for _, defaultLimit := range []bool{true, false} {
		ctx := context.Background()
		path := currentSchemaTestDBPath(t, "embedding-cache-reset-rescue.db")
		store, err := Open(path)
		require.NoError(t, err)
		seedOntologyNodeSemanticRows(t, store) // state: test/deterministic, "chunk-hash", vector {1, 0, 0}
		seedPlainNoteSectionVector(t, store, "note-hash", embeddings.Embedding{0, 0, 1})
		_, err = store.db.ExecContext(ctx, `DROP TABLE intel_embedding_cache`)
		require.NoError(t, err)
		cached := func() map[string]embeddings.Embedding {
			t.Helper()
			got, err := store.EmbeddingCacheVectors(ctx, "test", "deterministic", 3, []string{"chunk-hash", "note-hash"})
			require.NoError(t, err)
			return got
		}

		for range 2 { // A second reset must not lose what the first one kept.
			require.NoError(t, store.ResetDomain(ctx))
			require.NoError(t, store.Close())
			store, err = Open(path)
			require.NoError(t, err)
			require.Equal(t, map[string]embeddings.Embedding{"chunk-hash": {1, 0, 0}}, cached())
		}
		require.NoError(t, store.BackfillNoteEmbeddingCache(ctx, defaultLimit))
		want := map[string]embeddings.Embedding{"chunk-hash": {1, 0, 0}}
		if defaultLimit {
			want["note-hash"] = embeddings.Embedding{0, 0, 1}
		}
		require.Equal(t, want, cached())
		var rows int
		require.NoError(t, store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_embedding_cache`).Scan(&rows))
		require.Equal(t, len(want), rows, "no unverified vector outlives the backfill")
		require.NoError(t, store.Close())
	}
}

// Earlier builds of this branch named the v78 cache ontology_embedding_cache,
// one with an extra NOT NULL last_used_at column that makes every upsert fail.
// Opening such a database moves its rows into intel_embedding_cache and
// backfills stored vectors, and the repaired database opens cleanly again. An
// older or half-migrated one goes through a domain reset, which must keep them too.
func TestEmbeddingCacheRepairsInterimV78Table(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		version int
		dirty   bool
	}{
		"current": {version: currentSchemaVersion},
		"v86":     {version: 86},
		"v80":     {version: 80}, // The seeded rows need columns that v80 added.
		"dirty":   {version: 86, dirty: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			testEmbeddingCacheRepairsInterimTable(t, test.version, test.dirty)
		})
	}
}

func testEmbeddingCacheRepairsInterimTable(t *testing.T, version int, dirty bool) {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "interim.db")
	store, err := openWithOptionsAtSchemaVersion(path, OpenOptions{}, version)
	require.NoError(t, err)
	seedOntologyNodeSemanticRows(t, store) // state: test/deterministic, "chunk-hash", vector {1, 0, 0}
	for _, stmt := range []string{
		`DROP TABLE intel_embedding_cache`,
		`CREATE TABLE ontology_embedding_cache (
			provider TEXT NOT NULL,
			model TEXT NOT NULL,
			dimensions INTEGER NOT NULL CHECK (dimensions > 0),
			text_hash TEXT NOT NULL CHECK (text_hash != ''),
			vector BLOB NOT NULL,
			last_used_at INTEGER NOT NULL,
			PRIMARY KEY (provider, model, dimensions, text_hash)
		) STRICT`,
		`INSERT INTO ontology_embedding_cache VALUES ('test', 'deterministic', 3, 'edited-away', X'0000803F0000000000000000', 1)`,
		`UPDATE rzm_migration_validation SET schema_fingerprint = 'intel-schema-v78-2026-10-31-ontology-embedding-cache'`,
	} {
		_, err = store.db.ExecContext(ctx, stmt)
		require.NoError(t, err)
	}
	if dirty {
		_, err = store.db.ExecContext(ctx, `UPDATE rzm_migration_state SET dirty = 1`)
		require.NoError(t, err)
	}
	require.NoError(t, store.Close())

	for range 2 {
		store, err = Open(path)
		require.NoError(t, err)
		require.NoError(t, store.UpsertEmbeddingCache(ctx, []EmbeddingCacheEntry{
			{Provider: "test", Model: "deterministic", TextHash: "new-hash", Vector: embeddings.Embedding{0, 1, 0}},
		}))
		// Unknown dimensions resolve to the single cached size.
		got, err := store.EmbeddingCacheVectors(ctx, "test", "deterministic", 0, []string{"chunk-hash", "new-hash", "edited-away"})
		require.NoError(t, err)
		require.Equal(t, map[string]embeddings.Embedding{"chunk-hash": {1, 0, 0}, "new-hash": {0, 1, 0}, "edited-away": {1, 0, 0}}, got,
			"the interim table's rows move, including unreferenced history, and stored ontology vectors are backfilled")
		legacy, err := tableExistsQuery(ctx, store.db, legacyEmbeddingCacheTable)
		require.NoError(t, err)
		require.False(t, legacy, "the interim table is dropped")
		require.NoError(t, store.Close())
	}
}

// A damaged index opens, and a reset on the way keeps every vector it can read.
func TestOpenDamagedSchemaKeepsPaidVectors(t *testing.T) {
	t.Parallel()
	const interim = `CREATE TABLE ontology_embedding_cache (provider, model, dimensions, text_hash, vector);
		INSERT INTO ontology_embedding_cache VALUES ('test', 'deterministic', 3, 'interim', X'0000803F0000000000000000'), ('test', 'deterministic', 1, 'text', 'abcd'), (X'74', 'deterministic', 3, 'blob', X'0000803F0000000000000000');`
	for name, test := range map[string]struct {
		damage string
		want   []string
	}{
		"both caches":          {interim, []string{"cached", "chunk-hash", "note-hash", "interim"}},
		"interim, dirty":       {interim + `UPDATE rzm_migration_state SET dirty = 1`, []string{"cached", "chunk-hash", "note-hash", "interim"}},
		"interim, incomplete":  {interim + `DROP TABLE ontology_node_embedding_state`, []string{"cached", "note-hash", "interim"}},
		"no cache, incomplete": {`DROP TABLE intel_embedding_cache; DROP TABLE ontology_published_schema`, []string{"chunk-hash", "note-hash"}},
		"cache is a view":      {`DROP TABLE intel_embedding_cache; CREATE VIEW intel_embedding_cache AS SELECT 1 AS provider`, []string{"chunk-hash", "note-hash"}},
		"orphaned region": {`PRAGMA foreign_keys = OFF;
			INSERT INTO note_search_regions(note_id, ordinal, origin, region_kind, region_text, media_type, range_present, start_byte, end_byte)
			VALUES (999, 0, 'authored', 'visible', 'text', 'text/plain', 0, 0, 0)`, []string{"cached", "chunk-hash", "note-hash"}},
		"assessments are a view": {`DROP TABLE ontology_note_assessments; CREATE VIEW ontology_note_assessments AS SELECT 1 AS note_path`, []string{"cached", "chunk-hash", "note-hash"}},
		"staging table exists":   {`CREATE TABLE note_search_regions_v86 (x)`, []string{"cached", "chunk-hash", "note-hash"}},
		"a view of assessments":  {`CREATE VIEW extra AS SELECT note_path FROM ontology_note_assessments`, []string{"cached", "chunk-hash", "note-hash"}},
	} {
		for _, version := range []int{86, currentSchemaVersion} {
			t.Run(fmt.Sprintf("%s, v%d", name, version), func(t *testing.T) {
				t.Parallel()
				ctx := t.Context()
				path := filepath.Join(t.TempDir(), "damaged.db")
				store, err := openWithOptionsAtSchemaVersion(path, OpenOptions{}, version)
				require.NoError(t, err)
				seedOntologyNodeSemanticRows(t, store)
				seedPlainNoteSectionVector(t, store, "note-hash", embeddings.Embedding{0, 0, 1})
				require.NoError(t, store.BackfillNoteEmbeddingCache(ctx, true))
				require.NoError(t, store.UpsertEmbeddingCache(ctx, []EmbeddingCacheEntry{{Provider: "test", Model: "deterministic", TextHash: "cached", Vector: embeddings.Embedding{0, 1, 0}}}))
				conn, err := store.db.Conn(ctx)
				require.NoError(t, err)
				_, err = conn.ExecContext(ctx, test.damage)
				require.NoError(t, err)
				require.NoError(t, conn.Close())
				require.NoError(t, store.Close())

				// A published vector counts too, since an index that is not reset keeps it.
				for range 2 {
					store, err = Open(path)
					require.NoError(t, err)
					var hashes string
					require.NoError(t, store.db.QueryRowContext(ctx, `SELECT group_concat(hash) FROM (
						SELECT text_hash AS hash FROM intel_embedding_cache
						UNION SELECT c.content_hash FROM intel_chunks c JOIN intel_embeddings e USING (chunk_id))`).Scan(&hashes))
					require.Subset(t, strings.Split(hashes, ","), test.want)
					require.NoError(t, store.Close())
				}
			})
		}
	}
}

// Pruning removes only vectors an earlier format produced that no current chunk
// uses: current-format history keeps revert reuse, and a vector an earlier
// format produced but a current chunk still uses stays.
func TestEmbeddingCachePrunesOnlyUnreferencedEarlierFormats(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "ontology-embedding-cache-prune.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()
	seedOntologyNodeSemanticRows(t, store) // current state hash "chunk-hash"
	entry := func(hash, format string) EmbeddingCacheEntry {
		return EmbeddingCacheEntry{Provider: "test", Model: "deterministic", TextHash: hash, Vector: embeddings.Embedding{1, 0, 0}, Format: format}
	}
	seedPlainNoteSectionVector(t, store, "note-hash", embeddings.Embedding{0, 0, 1})
	require.NoError(t, store.UpsertEmbeddingCache(ctx, []EmbeddingCacheEntry{
		entry("chunk-hash", "old"), entry("old-generation", "old"), entry("edited-away", "current"), entry("backfilled-history", ""),
		entry("note-hash", "old-note"), entry("old-note-generation", "old-note"), entry("note-edited-away", "note-current"),
	}))
	pruned, err := store.PruneEmbeddingCache(ctx, "current", "note-current")
	require.NoError(t, err)
	require.Equal(t, int64(2), pruned)
	got, err := store.EmbeddingCacheVectors(ctx, "test", "deterministic", 3, []string{"chunk-hash", "old-generation", "edited-away", "backfilled-history", "note-hash", "old-note-generation", "note-edited-away"})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"chunk-hash", "edited-away", "backfilled-history", "note-hash", "note-edited-away"}, slices.Collect(maps.Keys(got)), "only the unreferenced earlier-format vectors go; either kind's current-format history stays")
	formats := map[string]string{}
	for _, hash := range []string{"chunk-hash", "note-hash"} {
		var format string
		require.NoError(t, store.db.QueryRowContext(ctx, `SELECT format FROM intel_embedding_cache WHERE text_hash = ?`, hash).Scan(&format))
		formats[hash] = format
	}
	require.Equal(t, map[string]string{"chunk-hash": "current", "note-hash": "note-current"}, formats, "a vector a current chunk uses adopts its kind's current format")

	// Text that survived the format change is then edited away; the next
	// prune must keep it so reverting the edit still reuses it.
	_, err = store.db.ExecContext(ctx, `UPDATE ontology_node_embedding_state SET chunk_text_hash = 'edited-text'`)
	require.NoError(t, err)
	pruned, err = store.PruneEmbeddingCache(ctx, "current", "note-current")
	require.NoError(t, err)
	require.Zero(t, pruned)
	got, err = store.EmbeddingCacheVectors(ctx, "test", "deterministic", 3, []string{"chunk-hash"})
	require.NoError(t, err)
	require.Contains(t, got, "chunk-hash", "text carried across a format change keeps its revert reuse")
}

// seedPlainNoteSectionVector stores a plain note's authored-section chunk and
// its vector the way note publication does, with the note index metadata that
// names the provider and model, for a chunk whose text hashes to hash.
func seedPlainNoteSectionVector(t *testing.T, store *Store, hash string, vector embeddings.Embedding) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, store.ReplaceIntelChunks(ctx, []string{"section:guide"}, []codeanchor.IntelChunk{{
		ChunkID: "note-chunk", OwnerID: "section:guide", OwnerType: "doc_section", ChunkFamily: codeanchor.IntelChunkFamilyAuthoredSection,
		Granularity: "section", ContentHash: hash, UpdatedAt: 1,
	}}))
	require.NoError(t, store.UpsertEmbeddings(ctx, map[string]embeddings.Embedding{"note-chunk": vector}))
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS emb_index_meta (id INTEGER PRIMARY KEY CHECK (id = 1), provider TEXT, model TEXT, dimensions INTEGER)`,
		`INSERT OR REPLACE INTO emb_index_meta (id, provider, model, dimensions) VALUES (1, 'test', 'deterministic', 3)`,
	} {
		_, err := store.db.ExecContext(ctx, stmt)
		require.NoError(t, err)
	}
}
