package indexing

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"path/filepath"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/app/indexwriter"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/stretchr/testify/require"
)

func encodeTestVec(v []float32) []byte {
	out := make([]byte, len(v)*4)
	for i, f := range v {
		binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(f))
	}
	return out
}

func TestRunUnifiedPostIndexCompactsBloatedVecTables(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	dbPath := filepath.Join(root, "db.sqlite")
	store, err := semdb.Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	// Seed one live chunk+embedding, plus >1,000 orphaned vec0 rows to trigger compaction.
	require.NoError(t, store.ReplaceIntelCodeFile(ctx, "src/live.go", []codeanchor.IntelAnchor{{
		AnchorID: "a-live", Lang: codeanchor.LangGo, Kind: "function", Path: "src/live.go", Symbol: "Live", Fingerprint: "fp-live",
	}}, nil, nil))
	require.NoError(t, store.ReplaceIntelChunks(ctx, []string{"a-live"}, []codeanchor.IntelChunk{{
		ChunkID: "chunk:live", OwnerID: "a-live", OwnerType: "anchor", Granularity: "symbol", ContentHash: "h-live",
	}}))
	require.NoError(t, store.UpsertEmbeddings(ctx, map[string]embeddings.Embedding{
		"chunk:live": {1, 0, 0, 0},
	}))

	vecBlob := encodeTestVec([]float32{0, 1, 0, 0})
	tx, err := store.DB().BeginTx(ctx, nil)
	require.NoError(t, err)
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO intel_embeddings_vec_d4(chunk_id, owner_type, embedding) VALUES (?, 'anchor', ?)`)
	require.NoError(t, err)
	for i := int64(10000); i < 11200; i++ {
		_, err := stmt.ExecContext(ctx, i, vecBlob)
		require.NoError(t, err)
	}
	require.NoError(t, stmt.Close())
	require.NoError(t, tx.Commit())

	needsBefore, err := store.NeedsIntelVecCompaction(ctx)
	require.NoError(t, err)
	require.True(t, needsBefore)

	collector := indexingperf.New()
	perfCtx := indexingperf.WithCollector(ctx, collector)
	writer := indexwriter.New(perfCtx, indexwriter.Handlers{})
	defer func() { _ = writer.Close() }()
	progress := newIntegratedProgress(nil, false)

	lease, acquired, err := indexlock.TryAcquireLease(root, indexlock.AcquireOptions{})
	require.NoError(t, err)
	require.True(t, acquired)
	defer func() { _ = lease.Release() }()
	err = runUnifiedPostIndex(
		perfCtx,
		unifiedPostIndexOptions{
			Lease:                 lease,
			VaultPath:             root,
			SkipConfigPersistence: true,
		},
		progress,
		store,
		writer,
		nil,
		codeanchor.Config{IndexPath: dbPath},
		embeddings.Config{},
		embeddings.Config{},
		codeintel.IndexResult{},
		codeintel.NoteIngestResult{},
	)
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	needsAfter, err := store.NeedsIntelVecCompaction(ctx)
	require.NoError(t, err)
	require.False(t, needsAfter, "post-index maintenance must compact bloated vec0 tables")

	var vecCount int64
	require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_embeddings_vec_d4_rowids`).Scan(&vecCount))
	require.Equal(t, int64(1), vecCount, fmt.Sprintf("expected only live vector row to remain, got %d", vecCount))

	snap := collector.Snapshot()
	spans := make(map[string]bool, len(snap.Spans))
	for _, sp := range snap.Spans {
		spans[sp.Name] = true
	}
	require.True(t, spans["compact_vec_tables"], "compact_vec_tables span should be recorded")
	require.True(t, spans["sqlite_analyze"], "vec compaction should trigger sqlite_analyze")
}
