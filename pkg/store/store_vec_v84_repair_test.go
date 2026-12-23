package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	embeddingstypes "github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/atomicobject/rhizome/pkg/sqliteutil/migration"
	"github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
)

func makeUnitEmbedding(dims int) embeddingstypes.Embedding {
	vec := make(embeddingstypes.Embedding, dims)
	if dims > 0 {
		vec[0] = 1
	}
	return vec
}

func TestFreshSchemaV84FingerprintAndPublish(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "fresh-v84.sqlite")

	s, err := openWithOptionsAtSchemaVersion(dbPath, OpenOptions{}, 84)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	var version int
	require.NoError(t, s.db.QueryRowContext(ctx, `SELECT version FROM rzm_migration_state WHERE domain = 'intel'`).Scan(&version))
	require.Equal(t, 84, version)

	anchor := codeanchor.IntelAnchor{AnchorID: "a-fresh", Lang: codeanchor.LangGo, Kind: "function", Path: "pkg/fresh.go", Symbol: "Fresh", FQN: "pkg.Fresh", Fingerprint: "fresh"}
	require.NoError(t, s.ReplaceIntelCodeFile(ctx, anchor.Path, []codeanchor.IntelAnchor{anchor}, nil, nil))
	require.NoError(t, s.ReplaceIntelChunks(ctx, []string{anchor.AnchorID}, []codeanchor.IntelChunk{
		{ChunkID: "chunk-fresh-1024", OwnerID: anchor.AnchorID, OwnerType: "anchor", Granularity: "symbol", ContentHash: "hf"},
	}))
	vec1024 := makeUnitEmbedding(1024)
	require.NoError(t, s.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{"chunk-fresh-1024": vec1024}))

	ready, err := vecOwnerPartitionReadyQuery(ctx, s.db, intelVecTableName(1024))
	require.NoError(t, err)
	require.True(t, ready)

	hits, skipped, err := s.SearchEmbeddings(ctx, vec1024, 5, EmbeddingSearchFilters{OwnerTypes: []string{"anchor"}})
	require.NoError(t, err)
	require.Zero(t, skipped)
	require.Equal(t, []string{"chunk-fresh-1024"}, scoredChunkIDs(hits))
}

func TestFreshSchemaV86FingerprintAndPublish(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "fresh-v86.sqlite")

	s, err := Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	var version int
	require.NoError(t, s.db.QueryRowContext(ctx, `SELECT version FROM rzm_migration_state WHERE domain = 'intel'`).Scan(&version))
	require.Equal(t, currentSchemaVersion, version)
	require.Equal(t, 86, currentSchemaVersion)

	var validatedVersion int
	var fingerprint string
	require.NoError(t, s.db.QueryRowContext(ctx, `SELECT target_version, schema_fingerprint FROM rzm_migration_validation WHERE domain = 'intel'`).Scan(&validatedVersion, &fingerprint))
	require.Equal(t, currentSchemaVersion, validatedVersion)
	require.Equal(t, currentIntelSchemaFingerprint, fingerprint)

	anchor := codeanchor.IntelAnchor{AnchorID: "a-fresh", Lang: codeanchor.LangGo, Kind: "function", Path: "pkg/fresh.go", Symbol: "Fresh", FQN: "pkg.Fresh", Fingerprint: "fresh"}
	require.NoError(t, s.ReplaceIntelCodeFile(ctx, anchor.Path, []codeanchor.IntelAnchor{anchor}, nil, nil))
	require.NoError(t, s.ReplaceIntelChunks(ctx, []string{anchor.AnchorID}, []codeanchor.IntelChunk{
		{ChunkID: "chunk-fresh-1024", OwnerID: anchor.AnchorID, OwnerType: "anchor", Granularity: "symbol", ContentHash: "hf"},
	}))
	vec1024 := makeUnitEmbedding(1024)
	require.NoError(t, s.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{"chunk-fresh-1024": vec1024}))

	ready, err := vecOwnerPartitionReadyQuery(ctx, s.db, intelVecTableName(1024))
	require.NoError(t, err)
	require.True(t, ready)

	hits, skipped, err := s.SearchEmbeddings(ctx, vec1024, 5, EmbeddingSearchFilters{OwnerTypes: []string{"anchor"}})
	require.NoError(t, err)
	require.Zero(t, skipped)
	require.Equal(t, []string{"chunk-fresh-1024"}, scoredChunkIDs(hits))
}

func TestSchemaV83ToV84RepairsEmptyLegacyVec1024AndAllowsSubsequentPublish(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "upgrade-v83-empty-vec1024.sqlite")

	v83, err := openWithOptionsAtSchemaVersion(dbPath, OpenOptions{}, 83)
	require.NoError(t, err)

	// Seed an empty legacy vec0 table with no owner_type and zero intel_embeddings metadata rows.
	legacyTable := intelVecTableName(1024)
	_, err = v83.db.ExecContext(ctx, fmt.Sprintf(
		`CREATE VIRTUAL TABLE %s USING vec0(chunk_id integer primary key, embedding float[1024] distance_metric=cosine)`,
		legacyTable,
	))
	require.NoError(t, err)

	// Seed non-canonical / shadow-like regular tables to confirm enumeration ignores them.
	_, err = v83.db.ExecContext(ctx, `CREATE TABLE intel_embeddings_vec_d04 (id INTEGER PRIMARY KEY)`)
	require.NoError(t, err)
	_, err = v83.db.ExecContext(ctx, `CREATE TABLE intel_embeddings_vec_d1024_extra (id INTEGER PRIMARY KEY)`)
	require.NoError(t, err)

	hasOwnerBefore, err := v83.tableHasColumn(ctx, legacyTable, "owner_type")
	require.NoError(t, err)
	require.False(t, hasOwnerBefore)
	var metaCount int
	require.NoError(t, v83.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_embeddings`).Scan(&metaCount))
	require.Zero(t, metaCount)
	require.NoError(t, v83.Close())

	// Upgrade v83 -> v84.
	repaired, err := Open(dbPath)
	require.NoError(t, err)

	var version int
	require.NoError(t, repaired.db.QueryRowContext(ctx, `SELECT version FROM rzm_migration_state WHERE domain = 'intel'`).Scan(&version))
	require.Equal(t, currentSchemaVersion, version)

	var fingerprint string
	require.NoError(t, repaired.db.QueryRowContext(ctx, `SELECT schema_fingerprint FROM rzm_migration_validation WHERE domain = 'intel'`).Scan(&fingerprint))
	require.Equal(t, currentIntelSchemaFingerprint, fingerprint)

	hasOwnerAfter, err := repaired.tableHasColumn(ctx, legacyTable, "owner_type")
	require.NoError(t, err)
	require.True(t, hasOwnerAfter)
	ready, err := vecOwnerPartitionReadyQuery(ctx, repaired.db, legacyTable)
	require.NoError(t, err)
	require.True(t, ready)

	for _, ignored := range []string{"intel_embeddings_vec_d04", "intel_embeddings_vec_d1024_extra"} {
		exists, err := repaired.tableExists(ctx, ignored)
		require.NoError(t, err)
		require.True(t, exists, "non-canonical table %s should remain untouched", ignored)
	}

	// Reopening exercises committed validation proof without re-running migration.
	require.NoError(t, repaired.Close())
	reopened, err := Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = reopened.Close() })

	// Subsequent publish into the repaired 1024-dim vec0 table must succeed.
	anchor := codeanchor.IntelAnchor{AnchorID: "a-pub", Lang: codeanchor.LangGo, Kind: "function", Path: "pkg/pub.go", Symbol: "Pub", FQN: "pkg.Pub", Fingerprint: "pub"}
	require.NoError(t, reopened.ReplaceIntelCodeFile(ctx, anchor.Path, []codeanchor.IntelAnchor{anchor}, nil, nil))
	require.NoError(t, reopened.ReplaceIntelChunks(ctx, []string{anchor.AnchorID}, []codeanchor.IntelChunk{
		{ChunkID: "chunk-pub-1024", OwnerID: anchor.AnchorID, OwnerType: "anchor", Granularity: "symbol", ContentHash: "hp"},
	}))
	vec1024 := makeUnitEmbedding(1024)
	require.NoError(t, reopened.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{"chunk-pub-1024": vec1024}))

	got, err := reopened.EmbeddingsByChunkIDs(ctx, []string{"chunk-pub-1024"})
	require.NoError(t, err)
	require.Equal(t, vec1024, got["chunk-pub-1024"])

	hits, skipped, err := reopened.SearchEmbeddings(ctx, vec1024, 5, EmbeddingSearchFilters{OwnerTypes: []string{"anchor"}})
	require.NoError(t, err)
	require.Zero(t, skipped)
	require.Equal(t, []string{"chunk-pub-1024"}, scoredChunkIDs(hits))
}

func TestSchemaV83ToV84PreservesPopulatedVectorsAndOrphans(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "upgrade-v83-populated.sqlite")

	v83, err := openWithOptionsAtSchemaVersion(dbPath, OpenOptions{}, 83)
	require.NoError(t, err)

	// 1) Already-partitioned populated d4 table with metadata.
	anchor4 := codeanchor.IntelAnchor{AnchorID: "a-keep-4", Lang: codeanchor.LangGo, Kind: "function", Path: "pkg/keep4.go", Symbol: "Keep4", FQN: "pkg.Keep4", Fingerprint: "keep4"}
	require.NoError(t, v83.ReplaceIntelCodeFile(ctx, anchor4.Path, []codeanchor.IntelAnchor{anchor4}, nil, nil))
	anchor6 := codeanchor.IntelAnchor{AnchorID: "a-keep-6", Lang: codeanchor.LangGo, Kind: "function", Path: "pkg/keep6.go", Symbol: "Keep6", FQN: "pkg.Keep6", Fingerprint: "keep6"}
	require.NoError(t, v83.ReplaceIntelCodeFile(ctx, anchor6.Path, []codeanchor.IntelAnchor{anchor6}, nil, nil))
	section := codeanchor.IntelDocSection{SectionID: "s-keep", Path: "docs/keep.md", Title: "Keep", Level: 1, Content: "keep", Fingerprint: "skeep"}
	require.NoError(t, v83.ReplaceIntelDocSections(ctx, section.Path, []codeanchor.IntelDocSection{section}, nil, nil))
	require.NoError(t, v83.ReplaceIntelChunks(ctx, []string{anchor4.AnchorID, anchor6.AnchorID, section.SectionID}, []codeanchor.IntelChunk{
		{ChunkID: "chunk-d4", OwnerID: anchor4.AnchorID, OwnerType: "anchor", Granularity: "symbol", ContentHash: "h4"},
		{ChunkID: "chunk-d6", OwnerID: anchor6.AnchorID, OwnerType: "anchor", Granularity: "symbol", ContentHash: "h6"},
		{ChunkID: "chunk-d8-nometa", OwnerID: section.SectionID, OwnerType: "doc_section", Granularity: "section", ContentHash: "h8"},
	}))
	require.NoError(t, v83.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{
		"chunk-d4": {1, 0, 0, 0},
		"chunk-d6": {0, 1, 0, 0, 0, 0},
	}))

	var d4RowID, d6RowID, d8RowID int64
	require.NoError(t, v83.db.QueryRowContext(ctx, `SELECT id FROM intel_chunks WHERE chunk_id = 'chunk-d4'`).Scan(&d4RowID))
	require.NoError(t, v83.db.QueryRowContext(ctx, `SELECT id FROM intel_chunks WHERE chunk_id = 'chunk-d6'`).Scan(&d6RowID))
	require.NoError(t, v83.db.QueryRowContext(ctx, `SELECT id FROM intel_chunks WHERE chunk_id = 'chunk-d8-nometa'`).Scan(&d8RowID))

	// 2) Legacy unpartitioned d6 table WITH metadata + an orphan row.
	_, err = v83.db.ExecContext(ctx, `DROP TABLE `+intelVecTableName(6))
	require.NoError(t, err)
	_, err = v83.db.ExecContext(ctx, fmt.Sprintf(`CREATE VIRTUAL TABLE %s USING vec0(chunk_id integer primary key, embedding float[6] distance_metric=cosine)`, intelVecTableName(6)))
	require.NoError(t, err)
	_, err = v83.db.ExecContext(ctx, `INSERT INTO `+intelVecTableName(6)+`(chunk_id, embedding) VALUES (?, ?), (?, ?)`,
		d6RowID, embedToBytes(embeddingstypes.Embedding{0, 1, 0, 0, 0, 0}),
		int64(66666), embedToBytes(embeddingstypes.Embedding{0, 0, 1, 0, 0, 0}),
	)
	require.NoError(t, err)

	// 3) Legacy unpartitioned d8 table WITHOUT any intel_embeddings metadata rows,
	// containing both a chunk-backed row and an orphan row.
	_, err = v83.db.ExecContext(ctx, fmt.Sprintf(`CREATE VIRTUAL TABLE %s USING vec0(chunk_id integer primary key, embedding float[8] distance_metric=cosine)`, intelVecTableName(8)))
	require.NoError(t, err)
	_, err = v83.db.ExecContext(ctx, `INSERT INTO `+intelVecTableName(8)+`(chunk_id, embedding) VALUES (?, ?), (?, ?)`,
		d8RowID, embedToBytes(embeddingstypes.Embedding{1, 0, 0, 0, 0, 0, 0, 0}),
		int64(88888), embedToBytes(embeddingstypes.Embedding{0, 0, 0, 0, 0, 0, 0, 1}),
	)
	require.NoError(t, err)

	beforeD4 := readVecLogicalRows(t, ctx, v83.db, intelVecTableName(4))
	beforeD6 := readVecLogicalRows(t, ctx, v83.db, intelVecTableName(6))
	beforeD8 := readVecLogicalRows(t, ctx, v83.db, intelVecTableName(8))
	require.Len(t, beforeD4, 1)
	require.Len(t, beforeD6, 2)
	require.Len(t, beforeD8, 2)
	require.NoError(t, v83.Close())

	// Upgrade v83 -> v84.
	upgraded, err := Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = upgraded.Close() })

	for _, dims := range []int{4, 6, 8} {
		ready, err := vecOwnerPartitionReadyQuery(ctx, upgraded.db, intelVecTableName(dims))
		require.NoError(t, err)
		require.True(t, ready, "vec table for dims=%d must have owner_type partition", dims)
	}

	require.Equal(t, beforeD4, readVecLogicalRows(t, ctx, upgraded.db, intelVecTableName(4)))
	require.Equal(t, beforeD6, readVecLogicalRows(t, ctx, upgraded.db, intelVecTableName(6)))
	require.Equal(t, beforeD8, readVecLogicalRows(t, ctx, upgraded.db, intelVecTableName(8)))

	readOwnerTypes := func(dims int) map[int64]string {
		t.Helper()
		rows, err := upgraded.db.QueryContext(ctx, `SELECT chunk_id, owner_type FROM `+intelVecTableName(dims)+` ORDER BY chunk_id`)
		require.NoError(t, err)
		defer rows.Close()
		out := map[int64]string{}
		for rows.Next() {
			var id int64
			var owner string
			require.NoError(t, rows.Scan(&id, &owner))
			out[id] = owner
		}
		require.NoError(t, rows.Err())
		return out
	}

	require.Equal(t, map[int64]string{d4RowID: "anchor"}, readOwnerTypes(4))
	require.Equal(t, map[int64]string{d6RowID: "anchor", 66666: ""}, readOwnerTypes(6))
	require.Equal(t, map[int64]string{d8RowID: "doc_section", 88888: ""}, readOwnerTypes(8))

	hits4, skipped, err := upgraded.SearchEmbeddings(ctx, embeddingstypes.Embedding{1, 0, 0, 0}, 5, EmbeddingSearchFilters{OwnerTypes: []string{"anchor"}})
	require.NoError(t, err)
	require.Zero(t, skipped)
	require.Equal(t, []string{"chunk-d4"}, scoredChunkIDs(hits4))

	hits6, skipped, err := upgraded.SearchEmbeddings(ctx, embeddingstypes.Embedding{0, 1, 0, 0, 0, 0}, 5, EmbeddingSearchFilters{OwnerTypes: []string{"anchor"}})
	require.NoError(t, err)
	require.Zero(t, skipped)
	require.Equal(t, []string{"chunk-d6"}, scoredChunkIDs(hits6))
}

func TestSchemaV84FailsSafelyWhenRequiredVecTableMissing(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "missing-required-vec.sqlite")

	v83, err := openWithOptionsAtSchemaVersion(dbPath, OpenOptions{}, 83)
	require.NoError(t, err)
	t.Cleanup(func() { _ = v83.Close() })

	anchor := codeanchor.IntelAnchor{AnchorID: "a-miss", Lang: codeanchor.LangGo, Kind: "function", Path: "pkg/miss.go", Symbol: "Miss", FQN: "pkg.Miss", Fingerprint: "miss"}
	require.NoError(t, v83.ReplaceIntelCodeFile(ctx, anchor.Path, []codeanchor.IntelAnchor{anchor}, nil, nil))
	require.NoError(t, v83.ReplaceIntelChunks(ctx, []string{anchor.AnchorID}, []codeanchor.IntelChunk{
		{ChunkID: "chunk-miss", OwnerID: anchor.AnchorID, OwnerType: "anchor", Granularity: "symbol", ContentHash: "hm"},
	}))
	require.NoError(t, v83.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{"chunk-miss": {1, 0, 0, 0}}))
	_, err = v83.db.ExecContext(ctx, `DROP TABLE `+intelVecTableName(4))
	require.NoError(t, err)

	err = v83.ensureSchemaVersion(ctx, currentSchemaVersion)
	require.Error(t, err)
	require.Contains(t, err.Error(), "missing vector table "+intelVecTableName(4))

	var version int
	require.NoError(t, v83.db.QueryRowContext(ctx, `SELECT version FROM rzm_migration_state WHERE domain = 'intel'`).Scan(&version))
	require.Equal(t, 83, version, "failed migration must not advance schema version")
	var metaCount int
	require.NoError(t, v83.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_embeddings`).Scan(&metaCount))
	require.Equal(t, 1, metaCount, "failed migration must preserve existing metadata rows")

	tx, err := v83.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	valErr := validateIntelVecOwnerPartitionsTx(ctx, tx)
	var drift *migration.ErrSchemaDrift
	require.ErrorAs(t, valErr, &drift)
	require.Equal(t, migration.DomainIntel, drift.Domain)
}

func TestSchemaV84RollsBackPhysicalVecCopyFailureWithoutMetadata(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v84-rollback.sqlite")

	v83, err := openWithOptionsAtSchemaVersion(dbPath, OpenOptions{}, 83)
	require.NoError(t, err)

	table := intelVecTableName(8)
	_, err = v83.db.ExecContext(ctx, fmt.Sprintf(`CREATE VIRTUAL TABLE %s USING vec0(chunk_id integer primary key, embedding float[8] distance_metric=cosine)`, table))
	require.NoError(t, err)
	_, err = v83.db.ExecContext(ctx, `INSERT INTO `+table+`(chunk_id, embedding) VALUES (?, ?), (?, ?)`,
		int64(101), embedToBytes(embeddingstypes.Embedding{1, 0, 0, 0, 0, 0, 0, 0}),
		int64(202), embedToBytes(embeddingstypes.Embedding{0, 1, 0, 0, 0, 0, 0, 0}),
	)
	require.NoError(t, err)
	before := readVecLogicalRows(t, ctx, v83.db, table)

	v83.db.SetMaxOpenConns(1)
	conn, err := v83.db.Conn(ctx)
	require.NoError(t, err)
	denied := false
	require.NoError(t, conn.Raw(func(raw any) error {
		raw.(*sqlite3.SQLiteConn).RegisterAuthorizer(func(op int, name, _ string, database string) int {
			if op == sqlite3.SQLITE_INSERT && name == table && database == "main" {
				denied = true
				return sqlite3.SQLITE_DENY
			}
			return sqlite3.SQLITE_OK
		})
		return nil
	}))
	require.NoError(t, conn.Close())

	tx, err := v83.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	err = migrateIntelVecOwnerPartitions(ctx, tx)
	require.Error(t, err)
	require.True(t, denied)
	require.NoError(t, tx.Rollback())

	require.Equal(t, before, readVecLogicalRows(t, ctx, v83.db, table))
	hasOwnerType, err := v83.tableHasColumn(ctx, table, "owner_type")
	require.NoError(t, err)
	require.False(t, hasOwnerType)
	var stageCount int
	require.NoError(t, v83.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE name = ?`, table+"_owner_partition_v67_stage").Scan(&stageCount))
	require.Zero(t, stageCount)
	require.NoError(t, v83.Close())

	repaired, err := Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = repaired.Close() })
	ready, err := vecOwnerPartitionReadyQuery(ctx, repaired.db, table)
	require.NoError(t, err)
	require.True(t, ready)
	require.Equal(t, before, readVecLogicalRows(t, ctx, repaired.db, table))
}

func TestSchemaV84CurrentDriftDetectsEmptyLegacyVecTable(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v84-current-drift.sqlite")

	s, err := Open(dbPath)
	require.NoError(t, err)

	// Inject an empty legacy vec0 table on a current v84 database (with zero metadata rows).
	legacyTable := intelVecTableName(1024)
	_, err = s.db.ExecContext(ctx, fmt.Sprintf(
		`CREATE VIRTUAL TABLE %s USING vec0(chunk_id integer primary key, embedding float[1024] distance_metric=cosine)`,
		legacyTable,
	))
	require.NoError(t, err)

	err = s.ensureSchemaVersion(ctx, currentSchemaVersion)
	var drift *migration.ErrSchemaDrift
	require.ErrorAs(t, err, &drift)
	require.Equal(t, migration.DomainIntel, drift.Domain)
	require.True(t, IsSchemaIncompatibleError(err))
	require.NoError(t, s.Close())

	// Read-only open rejects the drifted schema via typed ErrSchemaDrift.
	ro, roErr := OpenReadOnlyExisting(dbPath, ctx, sqliteutil.Options{})
	if ro != nil {
		_ = ro.Close()
	}
	require.ErrorAs(t, roErr, &drift)
	require.Equal(t, migration.DomainIntel, drift.Domain)

	// Normal open with recovery detects drift and rebuilds cleanly.
	recovered, err := Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = recovered.Close() })

	anchor := codeanchor.IntelAnchor{AnchorID: "a-rec", Lang: codeanchor.LangGo, Kind: "function", Path: "pkg/rec.go", Symbol: "Rec", FQN: "pkg.Rec", Fingerprint: "rec"}
	require.NoError(t, recovered.ReplaceIntelCodeFile(ctx, anchor.Path, []codeanchor.IntelAnchor{anchor}, nil, nil))
	require.NoError(t, recovered.ReplaceIntelChunks(ctx, []string{anchor.AnchorID}, []codeanchor.IntelChunk{
		{ChunkID: "chunk-rec-1024", OwnerID: anchor.AnchorID, OwnerType: "anchor", Granularity: "symbol", ContentHash: "hr"},
	}))
	require.NoError(t, recovered.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{"chunk-rec-1024": makeUnitEmbedding(1024)}))
}

func TestUpsertEmbeddingsDetectsMissingOwnerPartitionViaSchemaDriftBeforeRawInsert(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "upsert-vec-drift.sqlite")

	s, err := Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	anchor := codeanchor.IntelAnchor{AnchorID: "a-drift", Lang: codeanchor.LangGo, Kind: "function", Path: "pkg/drift.go", Symbol: "Drift", FQN: "pkg.Drift", Fingerprint: "drift"}
	require.NoError(t, s.ReplaceIntelCodeFile(ctx, anchor.Path, []codeanchor.IntelAnchor{anchor}, nil, nil))
	require.NoError(t, s.ReplaceIntelChunks(ctx, []string{anchor.AnchorID}, []codeanchor.IntelChunk{
		{ChunkID: "chunk-drift-1024", OwnerID: anchor.AnchorID, OwnerType: "anchor", Granularity: "symbol", ContentHash: "hd"},
	}))

	legacyTable := intelVecTableName(1024)
	_, err = s.db.ExecContext(ctx, fmt.Sprintf(
		`CREATE VIRTUAL TABLE %s USING vec0(chunk_id integer primary key, embedding float[1024] distance_metric=cosine)`,
		legacyTable,
	))
	require.NoError(t, err)

	vec1024 := makeUnitEmbedding(1024)

	// Search must also reject the drifted table and must not poison vecReady.
	_, _, searchErr := s.SearchEmbeddings(ctx, vec1024, 5, EmbeddingSearchFilters{})
	var drift *migration.ErrSchemaDrift
	require.ErrorAs(t, searchErr, &drift)
	require.Equal(t, migration.DomainIntel, drift.Domain)

	// Verify UpsertEmbeddings fails with typed ErrSchemaDrift BEFORE any insert into
	// intel_embeddings or the raw vec0 table.
	s.db.SetMaxOpenConns(1)
	conn, err := s.db.Conn(ctx)
	require.NoError(t, err)
	var insertedMeta, insertedVec bool
	require.NoError(t, conn.Raw(func(raw any) error {
		raw.(*sqlite3.SQLiteConn).RegisterAuthorizer(func(op int, name, _ string, database string) int {
			if op == sqlite3.SQLITE_INSERT && database == "main" {
				if name == "intel_embeddings" {
					insertedMeta = true
				}
				if name == legacyTable {
					insertedVec = true
				}
			}
			return sqlite3.SQLITE_OK
		})
		return nil
	}))
	require.NoError(t, conn.Close())

	upsertErr := s.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{"chunk-drift-1024": vec1024})
	drift = nil
	require.ErrorAs(t, upsertErr, &drift)
	require.Equal(t, migration.DomainIntel, drift.Domain)
	require.True(t, IsSchemaIncompatibleError(upsertErr))
	require.False(t, insertedMeta, "drift detection must fail before upserting intel_embeddings")
	require.False(t, insertedVec, "drift detection must fail before raw insert into vec0 table")

	var metaCount int
	require.NoError(t, s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_embeddings`).Scan(&metaCount))
	require.Zero(t, metaCount)

	// Clear authorizer, repair the vec0 table, and verify subsequent UpsertEmbeddings on the same handle succeeds.
	conn, err = s.db.Conn(ctx)
	require.NoError(t, err)
	require.NoError(t, conn.Raw(func(raw any) error {
		raw.(*sqlite3.SQLiteConn).RegisterAuthorizer(nil)
		return nil
	}))
	require.NoError(t, conn.Close())

	_, err = s.db.ExecContext(ctx, `DROP TABLE `+legacyTable)
	require.NoError(t, err)
	require.NoError(t, createIntelVecTable(ctx, s.db, 1024))
	require.NoError(t, s.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{"chunk-drift-1024": vec1024}))

	got, err := s.EmbeddingsByChunkIDs(ctx, []string{"chunk-drift-1024"})
	require.NoError(t, err)
	require.Equal(t, vec1024, got["chunk-drift-1024"])
}
