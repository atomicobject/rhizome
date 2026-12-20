package store

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	embeddingstypes "github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/stretchr/testify/require"
)

func explainQueryPlanDetails(t *testing.T, ctx context.Context, s *Store, query string, args ...any) []string {
	t.Helper()
	rows, err := s.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+query, args...)
	require.NoError(t, err)
	defer rows.Close()
	var details []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		require.NoError(t, rows.Scan(&id, &parent, &notused, &detail))
		details = append(details, detail)
	}
	require.NoError(t, rows.Err())
	return details
}

func TestV83StorageIndexesQueryPlansUseSearch(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	s, err := Open(currentSchemaTestDBPath(t, "v83-plans.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	// Seed a vec0 table so we can verify scalar point lookup plans too.
	require.NoError(t, s.ReplaceIntelCodeFile(ctx, "src/a.go", []codeanchor.IntelAnchor{{
		AnchorID: "a1", Lang: codeanchor.LangGo, Kind: "function", Path: "src/a.go", Symbol: "A1", Fingerprint: "fp1",
	}}, nil, nil))
	require.NoError(t, s.ReplaceIntelChunks(ctx, []string{"a1"}, []codeanchor.IntelChunk{{
		ChunkID: "c1", OwnerID: "a1", OwnerType: "anchor", Granularity: "symbol", ContentHash: "h1",
	}}))
	require.NoError(t, s.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{"c1": {1, 0, 0, 0}}))

	cases := []struct {
		name         string
		query        string
		args         []any
		wantSubstr   string
		forbidSubstr string
	}{
		{
			name:         "delete intel_chunks by owner_type and owner_row_id",
			query:        `DELETE FROM intel_chunks WHERE owner_type = ? AND owner_row_id IN (?, ?)`,
			args:         []any{"anchor", int64(1), int64(2)},
			wantSubstr:   "idx_intel_chunks_owner_row",
			forbidSubstr: "SCAN intel_chunks",
		},
		{
			name:         "delete outgoing intel_edges by src_type and src_row_id",
			query:        `DELETE FROM intel_edges WHERE src_type = ? AND src_row_id IN (?, ?)`,
			args:         []any{"anchor", int64(1), int64(2)},
			wantSubstr:   "SEARCH intel_edges USING",
			forbidSubstr: "SCAN intel_edges",
		},
		{
			name:         "delete incoming intel_edges by dst_type and dst_row_id",
			query:        `DELETE FROM intel_edges WHERE dst_type = ? AND dst_row_id IN (?, ?)`,
			args:         []any{"anchor", int64(1), int64(2)},
			wantSubstr:   "SEARCH intel_edges USING INDEX idx_intel_edges_dst_row",
			forbidSubstr: "SCAN intel_edges",
		},
		{
			name:         "scalar vec0 point select",
			query:        `SELECT embedding FROM ` + intelVecTableName(4) + ` WHERE chunk_id = ?`,
			args:         []any{int64(1)},
			wantSubstr:   "VIRTUAL TABLE INDEX",
			forbidSubstr: "USE TEMP B-TREE",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			details := explainQueryPlanDetails(t, ctx, s, tc.query, tc.args...)
			joined := strings.Join(details, " | ")
			require.Contains(t, joined, tc.wantSubstr, "plan=%s", joined)
			if tc.forbidSubstr != "" {
				require.NotContains(t, joined, tc.forbidSubstr, "plan=%s", joined)
			}
		})
	}
}

func TestSynchronousVec0CleanupAcrossRetirementPaths(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	s, err := Open(currentSchemaTestDBPath(t, "vec-retirement.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	// 1. DeleteIntelByPath cleans anchor + doc_section vec0 rows.
	require.NoError(t, s.ReplaceIntelCodeFile(ctx, "src/del.go", []codeanchor.IntelAnchor{{
		AnchorID: "anchor-del", Lang: codeanchor.LangGo, Kind: "function", Path: "src/del.go", Symbol: "Del", Fingerprint: "fp",
	}}, nil, nil))
	require.NoError(t, s.ReplaceIntelDocSections(ctx, "notes/del.md", []codeanchor.IntelDocSection{{
		SectionID: "sec-del", Path: "notes/del.md", Title: "Del", Level: 1, Content: "body", Fingerprint: "fp",
	}}, nil, nil))
	require.NoError(t, s.ReplaceIntelChunks(ctx, []string{"anchor-del", "sec-del"}, []codeanchor.IntelChunk{
		{ChunkID: "chunk-anchor-del", OwnerID: "anchor-del", OwnerType: "anchor", Granularity: "symbol", ContentHash: "h1"},
		{ChunkID: "chunk-sec-del", OwnerID: "sec-del", OwnerType: "doc_section", Granularity: "section", ContentHash: "h2"},
	}))
	require.NoError(t, s.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{
		"chunk-anchor-del": {1, 0, 0, 0},
		"chunk-sec-del":    {0, 1, 0, 0},
	}))

	countVec := func(dims int) int {
		t.Helper()
		var n int
		require.NoError(t, s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+intelVecTableName(dims)).Scan(&n))
		return n
	}
	require.Equal(t, 2, countVec(4))

	require.NoError(t, s.DeleteIntelByPath(ctx, "src/del.go"))
	require.Equal(t, 1, countVec(4))
	require.NoError(t, s.DeleteIntelByPath(ctx, "notes/del.md"))
	require.Equal(t, 0, countVec(4))

	// 2. ReplaceOntologyNodes (stale node removal) and ReplaceOntologySnapshot clean ontology vec0 rows.
	require.NoError(t, s.ReplaceOntologyNodes(ctx, []string{"notes/spec.md"}, []readmodel.NodeRow{
		{NodeID: "node-1", NotePath: "notes/spec.md", NodeRefJSON: `{"notePath":"notes/spec.md","kind":"NOTE"}`, NodeKind: "NOTE", TypeName: "Spec", SourceLocator: "notes/spec.md", DisplayLabel: "One"},
		{NodeID: "node-2", NotePath: "notes/spec.md", NodeRefJSON: `{"notePath":"notes/spec.md","kind":"EMBEDDED"}`, NodeKind: "EMBEDDED", TypeName: "Spec", SourceLocator: "notes/spec.md#two", DisplayLabel: "Two"},
	}))
	require.NoError(t, s.ReplaceIntelChunks(ctx, []string{"node-1", "node-2"}, []codeanchor.IntelChunk{
		{ChunkID: "chunk-node-1", OwnerID: "node-1", OwnerType: "ontology_node", Granularity: "node_body", ContentHash: "n1"},
		{ChunkID: "chunk-node-2", OwnerID: "node-2", OwnerType: "ontology_node", Granularity: "node_body", ContentHash: "n2"},
	}))
	require.NoError(t, s.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{
		"chunk-node-1": {1, 0, 0, 0},
		"chunk-node-2": {0, 1, 0, 0},
	}))
	require.Equal(t, 2, countVec(4))

	// Removing node-2 cleans its vec0 row synchronously while retaining node-1.
	require.NoError(t, s.ReplaceOntologyNodes(ctx, []string{"notes/spec.md"}, []readmodel.NodeRow{
		{NodeID: "node-1", NotePath: "notes/spec.md", NodeRefJSON: `{"notePath":"notes/spec.md","kind":"NOTE"}`, NodeKind: "NOTE", TypeName: "Spec", SourceLocator: "notes/spec.md", DisplayLabel: "One"},
	}))
	require.Equal(t, 1, countVec(4))

	// Full snapshot clear removes remaining ontology vec0 row synchronously.
	require.NoError(t, s.ReplaceOntologySnapshot(ctx, OntologySnapshot{}))
	require.Equal(t, 0, countVec(4))

	// 3. PurgeIntelCodeNotInPaths removes stale code anchor chunks and vec0 rows.
	require.NoError(t, s.ReplaceIntelCodeFile(ctx, "src/stale.go", []codeanchor.IntelAnchor{{
		AnchorID: "anchor-stale", Lang: codeanchor.LangGo, Kind: "function", Path: "src/stale.go", Symbol: "Stale", Fingerprint: "fp",
	}}, nil, nil))
	require.NoError(t, s.ReplaceIntelChunks(ctx, []string{"anchor-stale"}, []codeanchor.IntelChunk{
		{ChunkID: "chunk-stale", OwnerID: "anchor-stale", OwnerType: "anchor", Granularity: "symbol", ContentHash: "hs"},
	}))
	require.NoError(t, s.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{"chunk-stale": {0, 0, 1, 0}}))
	require.Equal(t, 1, countVec(4))
	require.NoError(t, s.PurgeIntelCodeNotInPaths(ctx, nil, true))
	require.Equal(t, 0, countVec(4))
}

func TestCompactIntelVecTablesReclaimsOrphansAndChunkBloat(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := currentSchemaTestDBPath(t, "vec-compact.db")
	s, err := Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	require.NoError(t, s.ReplaceIntelCodeFile(ctx, "src/live.go", []codeanchor.IntelAnchor{{
		AnchorID: "a-live", Lang: codeanchor.LangGo, Kind: "function", Path: "src/live.go", Symbol: "Live", Fingerprint: "fp",
	}}, nil, nil))
	liveChunks := make([]codeanchor.IntelChunk, 10)
	liveVecs := make(map[string]embeddingstypes.Embedding, 10)
	for i := range liveChunks {
		id := fmt.Sprintf("live-%02d", i)
		liveChunks[i] = codeanchor.IntelChunk{ChunkID: id, OwnerID: "a-live", OwnerType: "anchor", Ord: i, Granularity: "symbol", ContentHash: id}
		liveVecs[id] = embeddingstypes.Embedding{1, float32(i + 1)}
	}
	require.NoError(t, s.ReplaceIntelChunks(ctx, []string{"a-live"}, liveChunks))
	require.NoError(t, s.UpsertEmbeddings(ctx, liveVecs))

	// Healthy table does not need compaction.
	needs, err := s.NeedsIntelVecCompaction(ctx)
	require.NoError(t, err)
	require.False(t, needs)

	noopStats, err := s.CompactIntelVecTables(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, noopStats.TablesChecked)
	require.Equal(t, 0, noopStats.TablesCompacted)
	require.Equal(t, 0, noopStats.TablesDropped)

	// Inject 1,200 dead orphan rows directly into intel_embeddings_vec_d2.
	tx, err := s.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	ins, err := tx.PrepareContext(ctx, `INSERT INTO `+intelVecTableName(2)+`(chunk_id, owner_type, embedding) VALUES (?, 'anchor', ?)`)
	require.NoError(t, err)
	orphanBlob := embedToBytes(embeddingstypes.Embedding{0, 1})
	for i := int64(10000); i < 11200; i++ {
		_, err := ins.ExecContext(ctx, i, orphanBlob)
		require.NoError(t, err)
	}
	require.NoError(t, ins.Close())
	require.NoError(t, tx.Commit())

	needs, err = s.NeedsIntelVecCompaction(ctx)
	require.NoError(t, err)
	require.True(t, needs)

	fpBefore, _, err := s.SearchEmbeddingFingerprint(ctx)
	require.NoError(t, err)

	stats, err := s.CompactIntelVecTables(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, stats.TablesCompacted)
	require.Equal(t, int64(10), stats.LiveRowsRetained)
	require.Equal(t, int64(1200), stats.DeadRowsRemoved)
	require.Greater(t, stats.ChunksBefore, stats.ChunksAfter)

	needs, err = s.NeedsIntelVecCompaction(ctx)
	require.NoError(t, err)
	require.False(t, needs)

	fpAfter, _, err := s.SearchEmbeddingFingerprint(ctx)
	require.NoError(t, err)
	require.NotEqual(t, fpBefore, fpAfter, "compaction advances search embedding generation")

	// All live vectors remain readable and searchable.
	ids := make([]string, len(liveChunks))
	for i, c := range liveChunks {
		ids[i] = c.ChunkID
	}
	got, err := s.EmbeddingsByChunkIDs(ctx, ids)
	require.NoError(t, err)
	require.Equal(t, liveVecs, got)

	hits, skipped, err := s.SearchEmbeddings(ctx, embeddingstypes.Embedding{1, 1}, 10, EmbeddingSearchFilters{})
	require.NoError(t, err)
	require.Zero(t, skipped)
	require.Len(t, hits, 10)

	// Managed read-only open stays valid after compaction refreshed the warm proof.
	ro, err := OpenReadOnlyExisting(dbPath, ctx, sqliteutil.Options{MaxOpenConns: 1, MaxIdleConns: 1})
	require.NoError(t, err)
	require.NoError(t, ro.Close())
}

func TestCompactIntelVecTablesReclaimsExcessAllocatedChunksAfterDeleteChurn(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	s, err := Open(currentSchemaTestDBPath(t, "vec-chunk-bloat.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	require.NoError(t, s.ReplaceIntelCodeFile(ctx, "src/churn.go", []codeanchor.IntelAnchor{{
		AnchorID: "a-churn", Lang: codeanchor.LangGo, Kind: "function", Path: "src/churn.go", Symbol: "Churn", Fingerprint: "fp",
	}}, nil, nil))

	// Insert 6,000 chunks (> 5 sqlite-vec chunks of 1024 slots), then replace with only 5 live chunks.
	// Synchronous scalar delete removes the 5,995 rows from _rowids, leaving 0 dead rows
	// but 6 allocated chunks (6,144 slots) for 5 live rows (excessChunks = 5 >= 4).
	const total = 6000
	chunks := make([]codeanchor.IntelChunk, total)
	vecs := make(map[string]embeddingstypes.Embedding, total)
	for i := range total {
		id := fmt.Sprintf("churn-%05d", i)
		chunks[i] = codeanchor.IntelChunk{ChunkID: id, OwnerID: "a-churn", OwnerType: "anchor", Ord: i, Granularity: "symbol", ContentHash: id}
		vecs[id] = embeddingstypes.Embedding{1, float32(i + 1)}
	}
	require.NoError(t, s.ReplaceIntelChunks(ctx, []string{"a-churn"}, chunks))
	require.NoError(t, s.UpsertEmbeddings(ctx, vecs))

	// Replace with just 5 chunks; synchronous deletion removes 5,995 rows from vec0.
	require.NoError(t, s.ReplaceIntelChunks(ctx, []string{"a-churn"}, chunks[:5]))

	var physicalRows int64
	require.NoError(t, s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+intelVecTableName(2)+`_rowids`).Scan(&physicalRows))
	require.Equal(t, int64(5), physicalRows, "synchronous delete removed retired rows from _rowids")

	needs, err := s.NeedsIntelVecCompaction(ctx)
	require.NoError(t, err)
	require.True(t, needs, "excess allocated chunks must trigger compaction even with zero dead rows")

	stats, err := s.CompactIntelVecTables(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, stats.TablesCompacted)
	require.Equal(t, int64(5), stats.LiveRowsRetained)
	require.GreaterOrEqual(t, stats.ChunksBefore, int64(6))
	require.Equal(t, int64(1), stats.ChunksAfter)

	needs, err = s.NeedsIntelVecCompaction(ctx)
	require.NoError(t, err)
	require.False(t, needs)
}

func TestCompactIntelVecTablesDropsZeroLiveRowTables(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	s, err := Open(currentSchemaTestDBPath(t, "vec-drop-empty.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	require.NoError(t, s.ReplaceIntelCodeFile(ctx, "src/temp.go", []codeanchor.IntelAnchor{{
		AnchorID: "a-temp", Lang: codeanchor.LangGo, Kind: "function", Path: "src/temp.go", Symbol: "Temp", Fingerprint: "fp",
	}}, nil, nil))
	require.NoError(t, s.ReplaceIntelChunks(ctx, []string{"a-temp"}, []codeanchor.IntelChunk{
		{ChunkID: "c-temp", OwnerID: "a-temp", OwnerType: "anchor", Granularity: "symbol", ContentHash: "ht"},
	}))
	require.NoError(t, s.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{"c-temp": {1, 0, 0, 0}}))
	require.NoError(t, s.DeleteIntelByPath(ctx, "src/temp.go"))

	// Synchronous delete removed the row, leaving 0 live rows with 1 allocated chunk.
	needs, err := s.NeedsIntelVecCompaction(ctx)
	require.NoError(t, err)
	require.True(t, needs)

	stats, err := s.CompactIntelVecTables(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, stats.TablesDropped)

	exists, err := s.tableExists(ctx, intelVecTableName(4))
	require.NoError(t, err)
	require.False(t, exists)

	needs, err = s.NeedsIntelVecCompaction(ctx)
	require.NoError(t, err)
	require.False(t, needs)
}

func TestCompactIntelVecTablesAbortsWithoutDroppingWhenLiveVectorMissing(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	s, err := Open(currentSchemaTestDBPath(t, "vec-abort.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	require.NoError(t, s.ReplaceIntelCodeFile(ctx, "src/a.go", []codeanchor.IntelAnchor{{
		AnchorID: "a1", Lang: codeanchor.LangGo, Kind: "function", Path: "src/a.go", Symbol: "A1", Fingerprint: "fp",
	}}, nil, nil))
	require.NoError(t, s.ReplaceIntelChunks(ctx, []string{"a1"}, []codeanchor.IntelChunk{
		{ChunkID: "c1", OwnerID: "a1", OwnerType: "anchor", Ord: 0, Granularity: "symbol", ContentHash: "h1"},
		{ChunkID: "c2", OwnerID: "a1", OwnerType: "anchor", Ord: 1, Granularity: "symbol", ContentHash: "h2"},
	}))
	require.NoError(t, s.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{
		"c1": {1, 0},
		"c2": {0, 1},
	}))

	// Delete c2 directly from vec0 (leaving intel_embeddings pointing to a missing vector)
	// and add 1,100 orphan rows so compaction triggers.
	var c2RowID int64
	require.NoError(t, s.db.QueryRowContext(ctx, `SELECT id FROM intel_chunks WHERE chunk_id = 'c2'`).Scan(&c2RowID))
	_, err = s.db.ExecContext(ctx, `DELETE FROM `+intelVecTableName(2)+` WHERE chunk_id = ?`, c2RowID)
	require.NoError(t, err)
	tx, err := s.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	ins, err := tx.PrepareContext(ctx, `INSERT INTO `+intelVecTableName(2)+`(chunk_id, owner_type, embedding) VALUES (?, 'anchor', ?)`)
	require.NoError(t, err)
	blob := embedToBytes(embeddingstypes.Embedding{1, 1})
	for i := int64(20000); i < 21100; i++ {
		_, err := ins.ExecContext(ctx, i, blob)
		require.NoError(t, err)
	}
	require.NoError(t, ins.Close())
	require.NoError(t, tx.Commit())

	_, err = s.CompactIntelVecTables(ctx)
	require.ErrorContains(t, err, "aborting without drop")

	// Table and existing live vector c1 must remain intact.
	got, err := s.EmbeddingsByChunkIDs(ctx, []string{"c1"})
	require.NoError(t, err)
	require.Equal(t, embeddingstypes.Embedding{1, 0}, got["c1"])
}

func TestSchemaV82ToV83UpgradeAddsIndexesDropsDuplicateAndCompactsVec0(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "upgrade-v82-v83.sqlite")

	v82, err := openWithOptionsAtSchemaVersion(dbPath, OpenOptions{}, 82)
	require.NoError(t, err)

	// Simulate pre-v83 state: drop the 3 v83 indexes (added to baseline too), add duplicate codeemb index,
	// seed live embeddings + 1,100 dead orphan vec0 rows.
	for _, stmt := range []string{
		`DROP INDEX IF EXISTS idx_intel_chunks_owner_row`,
		`DROP INDEX IF EXISTS idx_intel_edges_src_row`,
		`DROP INDEX IF EXISTS idx_intel_edges_dst_row`,
		`CREATE INDEX IF NOT EXISTS idx_codeemb_intel_code_anchors_path ON intel_code_anchors(path)`,
	} {
		_, err = v82.db.ExecContext(ctx, stmt)
		require.NoError(t, err)
	}
	require.NoError(t, v82.ReplaceIntelCodeFile(ctx, "src/keep.go", []codeanchor.IntelAnchor{{
		AnchorID: "a-keep", Lang: codeanchor.LangGo, Kind: "function", Path: "src/keep.go", Symbol: "Keep", Fingerprint: "fp",
	}}, nil, nil))
	require.NoError(t, v82.ReplaceIntelChunks(ctx, []string{"a-keep"}, []codeanchor.IntelChunk{
		{ChunkID: "c-keep", OwnerID: "a-keep", OwnerType: "anchor", Granularity: "symbol", ContentHash: "hk"},
	}))
	require.NoError(t, v82.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{"c-keep": {1, 0}}))

	tx, err := v82.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	ins, err := tx.PrepareContext(ctx, `INSERT INTO `+intelVecTableName(2)+`(chunk_id, owner_type, embedding) VALUES (?, 'anchor', ?)`)
	require.NoError(t, err)
	blob := embedToBytes(embeddingstypes.Embedding{0, 1})
	for i := int64(5000); i < 6100; i++ {
		_, err := ins.ExecContext(ctx, i, blob)
		require.NoError(t, err)
	}
	require.NoError(t, ins.Close())
	require.NoError(t, tx.Commit())
	require.NoError(t, v82.Close())

	// Upgrade to v83.
	v83, err := Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = v83.Close() })

	var version int
	require.NoError(t, v83.db.QueryRowContext(ctx, `SELECT version FROM rzm_migration_state WHERE domain = 'intel'`).Scan(&version))
	require.Equal(t, currentSchemaVersion, version)

	for _, idx := range []string{"idx_intel_chunks_owner_row", "idx_intel_edges_src_row", "idx_intel_edges_dst_row"} {
		exists, err := indexExistsQuery(ctx, v83.db, idx)
		require.NoError(t, err)
		require.True(t, exists, "missing v83 index %s", idx)
	}
	dupExists, err := indexExistsQuery(ctx, v83.db, "idx_codeemb_intel_code_anchors_path")
	require.NoError(t, err)
	require.False(t, dupExists, "duplicate codeemb path index must be dropped in v83")

	var physicalRows int
	require.NoError(t, v83.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+intelVecTableName(2)).Scan(&physicalRows))
	require.Equal(t, 1, physicalRows, "v83 migration must compact bloated vec0 tables")

	got, err := v83.EmbeddingsByChunkIDs(ctx, []string{"c-keep"})
	require.NoError(t, err)
	require.Equal(t, embeddingstypes.Embedding{1, 0}, got["c-keep"])

	needs, err := v83.NeedsIntelVecCompaction(ctx)
	require.NoError(t, err)
	require.False(t, needs)
}

func TestCompactIntelVecTablesCrossHandleVecReadyInvalidation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := currentSchemaTestDBPath(t, "cross-handle-vec-ready.db")

	liveReadHandle, err := Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = liveReadHandle.Close() })

	liveWriteHandle, err := Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = liveWriteHandle.Close() })

	indexHandle, err := Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = indexHandle.Close() })

	// Warm both live handles' vecReady caches for dim=4 via write and search paths.
	require.NoError(t, liveWriteHandle.ReplaceIntelCodeFile(ctx, "src/live.go", []codeanchor.IntelAnchor{{
		AnchorID: "a-live", Lang: codeanchor.LangGo, Kind: "function", Path: "src/live.go", Symbol: "Live", Fingerprint: "fp1",
	}}, nil, nil))
	require.NoError(t, liveWriteHandle.ReplaceIntelChunks(ctx, []string{"a-live"}, []codeanchor.IntelChunk{{
		ChunkID: "c-live", OwnerID: "a-live", OwnerType: "anchor", Granularity: "symbol", ContentHash: "h1",
	}}))
	require.NoError(t, liveWriteHandle.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{"c-live": {1, 0, 0, 0}}))
	hits, _, err := liveReadHandle.SearchEmbeddings(ctx, embeddingstypes.Embedding{1, 0, 0, 0}, 5, EmbeddingSearchFilters{})
	require.NoError(t, err)
	require.Len(t, hits, 1)

	// Separate handle retires the last dim=4 vector and compacts, dropping intel_embeddings_vec_d4.
	require.NoError(t, indexHandle.DeleteIntelByPath(ctx, "src/live.go"))
	stats, err := indexHandle.CompactIntelVecTables(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, stats.TablesDropped)

	exists, err := indexHandle.tableExists(ctx, intelVecTableName(4))
	require.NoError(t, err)
	require.False(t, exists, "expected compaction on indexHandle to drop empty dim=4 vec0 table")

	// liveWriteHandle must detect schema_version change and recreate vec0 on UpsertEmbeddings.
	require.NoError(t, liveWriteHandle.ReplaceIntelCodeFile(ctx, "src/next.go", []codeanchor.IntelAnchor{{
		AnchorID: "a-next", Lang: codeanchor.LangGo, Kind: "function", Path: "src/next.go", Symbol: "Next", Fingerprint: "fp2",
	}}, nil, nil))
	require.NoError(t, liveWriteHandle.ReplaceIntelChunks(ctx, []string{"a-next"}, []codeanchor.IntelChunk{{
		ChunkID: "c-next", OwnerID: "a-next", OwnerType: "anchor", Granularity: "symbol", ContentHash: "h2",
	}}))
	require.NoError(t, liveWriteHandle.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{"c-next": {0, 1, 0, 0}}))

	// Retire and drop again from indexHandle so liveReadHandle also sees a missing table on SearchEmbeddings.
	require.NoError(t, indexHandle.DeleteIntelByPath(ctx, "src/next.go"))
	stats, err = indexHandle.CompactIntelVecTables(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, stats.TablesDropped)

	hits, _, err = liveReadHandle.SearchEmbeddings(ctx, embeddingstypes.Embedding{0, 1, 0, 0}, 5, EmbeddingSearchFilters{})
	require.NoError(t, err)
	require.Empty(t, hits)

	// Verify genuine OpenReadOnlyExisting handle also invalidates across cross-handle drops.
	require.NoError(t, liveWriteHandle.ReplaceIntelCodeFile(ctx, "src/ro.go", []codeanchor.IntelAnchor{{
		AnchorID: "a-ro", Lang: codeanchor.LangGo, Kind: "function", Path: "src/ro.go", Symbol: "RO", Fingerprint: "fp3",
	}}, nil, nil))
	require.NoError(t, liveWriteHandle.ReplaceIntelChunks(ctx, []string{"a-ro"}, []codeanchor.IntelChunk{{
		ChunkID: "c-ro", OwnerID: "a-ro", OwnerType: "anchor", Granularity: "symbol", ContentHash: "h3",
	}}))
	require.NoError(t, liveWriteHandle.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{"c-ro": {0, 0, 1, 0}}))
	// Refresh warm schema proof after vec table creation so OpenReadOnlyExisting accepts the DB.
	validated, err := Open(dbPath)
	require.NoError(t, err)
	require.NoError(t, validated.Close())

	readOnlyHandle, err := OpenReadOnlyExisting(dbPath, ctx, sqliteutil.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = readOnlyHandle.Close() })

	hits, _, err = readOnlyHandle.SearchEmbeddings(ctx, embeddingstypes.Embedding{0, 0, 1, 0}, 5, EmbeddingSearchFilters{})
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.Equal(t, "c-ro", hits[0].ChunkID)

	require.NoError(t, indexHandle.DeleteIntelByPath(ctx, "src/ro.go"))
	stats, err = indexHandle.CompactIntelVecTables(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, stats.TablesDropped)

	_, _, err = readOnlyHandle.SearchEmbeddings(ctx, embeddingstypes.Embedding{0, 0, 1, 0}, 5, EmbeddingSearchFilters{})
	require.ErrorContains(t, err, "run `rzm index`", "read-only handle must invalidate stale vecReady after another handle drops the table")

	// Recreate and repopulate via liveWriteHandle; readOnlyHandle must recover cleanly.
	require.NoError(t, liveWriteHandle.ReplaceIntelCodeFile(ctx, "src/ro2.go", []codeanchor.IntelAnchor{{
		AnchorID: "a-ro2", Lang: codeanchor.LangGo, Kind: "function", Path: "src/ro2.go", Symbol: "RO2", Fingerprint: "fp4",
	}}, nil, nil))
	require.NoError(t, liveWriteHandle.ReplaceIntelChunks(ctx, []string{"a-ro2"}, []codeanchor.IntelChunk{{
		ChunkID: "c-ro2", OwnerID: "a-ro2", OwnerType: "anchor", Granularity: "symbol", ContentHash: "h4",
	}}))
	require.NoError(t, liveWriteHandle.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{"c-ro2": {0, 0, 0, 1}}))

	hits, _, err = readOnlyHandle.SearchEmbeddings(ctx, embeddingstypes.Embedding{0, 0, 0, 1}, 5, EmbeddingSearchFilters{})
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.Equal(t, "c-ro2", hits[0].ChunkID)

	// Retire src/ro2.go so the concurrent compaction loop actually hits 0 live
	// rows and drops intel_embeddings_vec_d4 mid-flight alongside upserts/searches.
	require.NoError(t, indexHandle.DeleteIntelByPath(ctx, "src/ro2.go"))

	// Concurrent compaction + upsert + search across handles sharing one write mutex must never fail with no such table.
	var sharedMu sync.Mutex
	liveWriteHandle.SetWriteMu(&sharedMu)
	liveReadHandle.SetWriteMu(&sharedMu)
	indexHandle.SetWriteMu(&sharedMu)
	var wg sync.WaitGroup
	errCh := make(chan error, 3)
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := range 8 {
			id := fmt.Sprintf("a-conc-%d", i)
			cid := fmt.Sprintf("c-conc-%d", i)
			p := fmt.Sprintf("src/conc%d.go", i)
			if err := liveWriteHandle.ReplaceIntelCodeFile(ctx, p, []codeanchor.IntelAnchor{{
				AnchorID: id, Lang: codeanchor.LangGo, Kind: "function", Path: p, Symbol: "Conc", Fingerprint: "fp",
			}}, nil, nil); err != nil {
				errCh <- err
				return
			}
			if err := liveWriteHandle.ReplaceIntelChunks(ctx, []string{id}, []codeanchor.IntelChunk{{
				ChunkID: cid, OwnerID: id, OwnerType: "anchor", Granularity: "symbol", ContentHash: "h",
			}}); err != nil {
				errCh <- err
				return
			}
			if err := liveWriteHandle.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{cid: {1, 0, 0, 0}}); err != nil {
				errCh <- err
				return
			}
			if err := liveWriteHandle.DeleteIntelByPath(ctx, p); err != nil {
				errCh <- err
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for range 8 {
			if _, err := indexHandle.CompactIntelVecTables(ctx); err != nil {
				errCh <- err
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for range 12 {
			if _, _, err := liveReadHandle.SearchEmbeddings(ctx, embeddingstypes.Embedding{1, 0, 0, 0}, 5, EmbeddingSearchFilters{}); err != nil {
				errCh <- err
				return
			}
		}
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		require.NoError(t, err)
	}
}

func TestSearchEmbeddingsRecoversFromTableDropBetweenReadinessAndQuery(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := currentSchemaTestDBPath(t, "drop-between-readiness-and-query.db")

	writer, err := Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = writer.Close() })

	compactor, err := Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = compactor.Close() })

	seedAndRetire := func(tag string) {
		t.Helper()
		p := "src/" + tag + ".go"
		aid := "a-" + tag
		cid := "c-" + tag
		require.NoError(t, writer.ReplaceIntelCodeFile(ctx, p, []codeanchor.IntelAnchor{{
			AnchorID: aid, Lang: codeanchor.LangGo, Kind: "function", Path: p, Symbol: "Fn", Fingerprint: "fp",
		}}, nil, nil))
		require.NoError(t, writer.ReplaceIntelChunks(ctx, []string{aid}, []codeanchor.IntelChunk{{
			ChunkID: cid, OwnerID: aid, OwnerType: "anchor", Granularity: "symbol", ContentHash: "h",
		}}))
		require.NoError(t, writer.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{cid: {1, 0, 0, 0}}))
		// Retire live row while leaving vec0 table present with 1 empty chunk ready to be dropped by compaction.
		require.NoError(t, writer.DeleteIntelByPath(ctx, p))
	}

	// 1) Read-write handle KNN path: drop empty table right after ensureIntelVecMirror returns.
	seedAndRetire("knn")
	dropped := false
	writer.afterEnsureVecMirror = func() {
		if dropped {
			return
		}
		dropped = true
		stats, compErr := compactor.CompactIntelVecTables(ctx)
		require.NoError(t, compErr)
		require.Equal(t, 1, stats.TablesDropped)
	}
	hits, _, err := writer.SearchEmbeddings(ctx, embeddingstypes.Embedding{1, 0, 0, 0}, 5, EmbeddingSearchFilters{})
	require.NoError(t, err, "read-write KNN search must recover if empty vec0 table is dropped after readiness check")
	require.Empty(t, hits)
	require.True(t, dropped)

	// 2) Read-write handle scalar path: call searchEmbeddingsScalar directly so the
	// drop occurs strictly after scalar readiness check and before query+scan execution.
	writer.afterEnsureVecMirror = nil
	seedAndRetire("scalar")
	dropped = false
	writer.afterEnsureVecMirror = func() {
		if dropped {
			return
		}
		dropped = true
		stats, compErr := compactor.CompactIntelVecTables(ctx)
		require.NoError(t, compErr)
		require.Equal(t, 1, stats.TablesDropped)
	}
	hits, _, err = writer.searchEmbeddingsScalar(ctx, embeddingstypes.Embedding{1, 0, 0, 0}, sqliteVecMaxK, EmbeddingSearchFilters{})
	require.NoError(t, err, "read-write scalar search must recover if empty vec0 table is dropped after readiness check")
	require.Empty(t, hits)
	require.True(t, dropped)
	writer.afterEnsureVecMirror = nil

	// 3) Read-only handle (both KNN and scalar paths): drop empty table right after
	// readiness check -> returns canonical missing-table error, not raw no such table.
	seedAndRetire("ro")
	validated, err := Open(dbPath)
	require.NoError(t, err)
	require.NoError(t, validated.Close())

	ro, err := OpenReadOnlyExisting(dbPath, ctx, sqliteutil.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = ro.Close() })
	dropped = false
	ro.afterEnsureVecMirror = func() {
		if dropped {
			return
		}
		dropped = true
		stats, compErr := compactor.CompactIntelVecTables(ctx)
		require.NoError(t, compErr)
		require.Equal(t, 1, stats.TablesDropped)
	}
	_, _, err = ro.SearchEmbeddings(ctx, embeddingstypes.Embedding{1, 0, 0, 0}, 5, EmbeddingSearchFilters{})
	require.ErrorContains(t, err, "run `rzm index`")
	require.NotContains(t, err.Error(), "no such table")
	require.True(t, dropped)

	// Re-seed and verify scalar read-only path also surfaces canonical error on mid-query drop.
	ro.afterEnsureVecMirror = nil
	seedAndRetire("ro-scalar")
	validated2, err := Open(dbPath)
	require.NoError(t, err)
	require.NoError(t, validated2.Close())

	roScalar, err := OpenReadOnlyExisting(dbPath, ctx, sqliteutil.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = roScalar.Close() })
	dropped = false
	roScalar.afterEnsureVecMirror = func() {
		if dropped {
			return
		}
		dropped = true
		stats, compErr := compactor.CompactIntelVecTables(ctx)
		require.NoError(t, compErr)
		require.Equal(t, 1, stats.TablesDropped)
	}
	_, _, err = roScalar.searchEmbeddingsScalar(ctx, embeddingstypes.Embedding{1, 0, 0, 0}, sqliteVecMaxK, EmbeddingSearchFilters{})
	require.ErrorContains(t, err, "run `rzm index`")
	require.NotContains(t, err.Error(), "no such table")
	require.True(t, dropped)
}
