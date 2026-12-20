package store

import (
	"context"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	embeddingstypes "github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/stretchr/testify/require"
)

func TestReplaceIntelCodeFilePreservesSurvivingAnchorIdentityAndArtifacts(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	s, err := Open(currentSchemaTestDBPath(t, "anchor-stability.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	// Seed dependency and caller files.
	require.NoError(t, s.ReplaceIntelCodeFile(ctx, "src/dep.go", []codeanchor.IntelAnchor{
		{AnchorID: "dep1", Lang: codeanchor.LangGo, Kind: "function", Path: "src/dep.go", Symbol: "Dep1", Fingerprint: "d1"},
		{AnchorID: "dep2", Lang: codeanchor.LangGo, Kind: "function", Path: "src/dep.go", Symbol: "Dep2", Fingerprint: "d2"},
	}, nil, nil))

	a1 := codeanchor.IntelAnchor{
		AnchorID: "a1", Lang: codeanchor.LangGo, Kind: "function", Path: "src/a.go",
		Symbol: "KeepMe", FQN: "pkg.KeepMe", Signature: "func KeepMe()", Fingerprint: "fp-a1",
		StartLine: 1, EndLine: 5, StartByte: 0, EndByte: 40,
	}
	a2 := codeanchor.IntelAnchor{
		AnchorID: "a2", Lang: codeanchor.LangGo, Kind: "function", Path: "src/a.go",
		Symbol: "DropMe", FQN: "pkg.DropMe", Signature: "func DropMe()", Fingerprint: "fp-a2",
		StartLine: 7, EndLine: 10, StartByte: 42, EndByte: 80,
	}
	require.NoError(t, s.ReplaceIntelCodeFile(ctx, "src/a.go",
		[]codeanchor.IntelAnchor{a1, a2},
		[]codeanchor.IntelEdge{{SrcID: "a1", DstID: "dep1", Kind: "calls"}},
		[]codeanchor.IntelFTSRow{
			{ItemType: "anchor", ItemID: "a1", Path: "src/a.go", Title: "KeepMe", Body: "keep body"},
			{ItemType: "anchor", ItemID: "a2", Path: "src/a.go", Title: "DropMe", Body: "drop body"},
		},
	))

	// Add incoming edge from another file b1 -> a1 and b1 -> a2.
	require.NoError(t, s.ReplaceIntelCodeFile(ctx, "src/b.go",
		[]codeanchor.IntelAnchor{{AnchorID: "b1", Lang: codeanchor.LangGo, Kind: "function", Path: "src/b.go", Symbol: "Caller", Fingerprint: "fp-b1"}},
		[]codeanchor.IntelEdge{
			{SrcID: "b1", DstID: "a1", Kind: "calls"},
			{SrcID: "b1", DstID: "a2", Kind: "calls"},
		},
		nil,
	))

	// Attach chunks and embeddings to both a1 and a2.
	require.NoError(t, s.ReplaceIntelChunks(ctx, []string{"a1", "a2"}, []codeanchor.IntelChunk{
		{ChunkID: "chunk-a1", OwnerID: "a1", OwnerType: "anchor", Granularity: "symbol", ContentHash: "h-a1"},
		{ChunkID: "chunk-a2", OwnerID: "a2", OwnerType: "anchor", Granularity: "symbol", ContentHash: "h-a2"},
	}))
	require.NoError(t, s.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{
		"chunk-a1": {1, 0, 0, 0},
		"chunk-a2": {0, 1, 0, 0},
	}))

	var a1RowIDBefore, a2RowIDBefore int64
	require.NoError(t, s.db.QueryRowContext(ctx, `SELECT id FROM intel_code_anchors WHERE anchor_id = 'a1'`).Scan(&a1RowIDBefore))
	require.NoError(t, s.db.QueryRowContext(ctx, `SELECT id FROM intel_code_anchors WHERE anchor_id = 'a2'`).Scan(&a2RowIDBefore))

	// Re-indexing unchanged file with no non-defines edge churn must not fire anchor UPDATE trigger.
	require.NoError(t, s.ReplaceIntelCodeFile(ctx, "src/noop.go",
		[]codeanchor.IntelAnchor{{AnchorID: "noop1", Lang: codeanchor.LangGo, Kind: "function", Path: "src/noop.go", Symbol: "Noop", Fingerprint: "fp-noop"}},
		nil, nil,
	))
	var noopRowIDBefore int64
	require.NoError(t, s.db.QueryRowContext(ctx, `SELECT id FROM intel_code_anchors WHERE anchor_id = 'noop1'`).Scan(&noopRowIDBefore))
	fpBeforeNoop, err := s.GraphWebFingerprint(ctx)
	require.NoError(t, err)

	require.NoError(t, s.ReplaceIntelCodeFile(ctx, "src/noop.go",
		[]codeanchor.IntelAnchor{{AnchorID: "noop1", Lang: codeanchor.LangGo, Kind: "function", Path: "src/noop.go", Symbol: "Noop", Fingerprint: "fp-noop", UpdatedAt: 99999}},
		nil, nil,
	))
	var noopRowIDAfter int64
	require.NoError(t, s.db.QueryRowContext(ctx, `SELECT id FROM intel_code_anchors WHERE anchor_id = 'noop1'`).Scan(&noopRowIDAfter))
	require.Equal(t, noopRowIDBefore, noopRowIDAfter)
	fpAfterNoop, err := s.GraphWebFingerprint(ctx)
	require.NoError(t, err)
	require.Equal(t, fpBeforeNoop, fpAfterNoop, "unchanged anchor re-index must not fire graph_web_revision trigger")

	// Now re-index src/a.go: keep a1 with unchanged fingerprint (updated line only),
	// drop a2, add a3, change outgoing edge a1->dep2.
	a1UnchangedFP := a1
	a1UnchangedFP.EndLine = 6
	a3 := codeanchor.IntelAnchor{
		AnchorID: "a3", Lang: codeanchor.LangGo, Kind: "function", Path: "src/a.go",
		Symbol: "Added", FQN: "pkg.Added", Fingerprint: "fp-a3",
	}
	require.NoError(t, s.ReplaceIntelCodeFile(ctx, "src/a.go",
		[]codeanchor.IntelAnchor{a1UnchangedFP, a3},
		[]codeanchor.IntelEdge{{SrcID: "a1", DstID: "dep2", Kind: "calls"}},
		[]codeanchor.IntelFTSRow{
			{ItemType: "anchor", ItemID: "a1", Path: "src/a.go", Title: "KeepMe", Body: "keep body"},
			{ItemType: "anchor", ItemID: "a3", Path: "src/a.go", Title: "Added", Body: "added body"},
		},
	))

	// Surviving unchanged-fingerprint a1 preserves its integer id, chunk, embedding, and incoming edge b1 -> a1.
	var a1RowIDAfter int64
	require.NoError(t, s.db.QueryRowContext(ctx, `SELECT id FROM intel_code_anchors WHERE anchor_id = 'a1'`).Scan(&a1RowIDAfter))
	require.Equal(t, a1RowIDBefore, a1RowIDAfter, "surviving anchor must keep its stable integer id")

	embs, err := s.EmbeddingsByChunkIDs(ctx, []string{"chunk-a1", "chunk-a2"})
	require.NoError(t, err)
	require.Equal(t, map[string]embeddingstypes.Embedding{"chunk-a1": {1, 0, 0, 0}}, embs)

	// Physical vec0 row for removed a2 was cleaned up synchronously.
	var vecCount int
	require.NoError(t, s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+intelVecTableName(4)).Scan(&vecCount))
	require.Equal(t, 1, vecCount)

	// Incoming edge b1 -> a1 survived; incoming edge b1 -> a2 was removed.
	require.Equal(t, 1, countIntelEdgesByNodes(t, ctx, s, "anchor", "b1", "anchor", "a1", "calls"))
	var danglingToA2 int
	require.NoError(t, s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_edges WHERE dst_type = 'anchor' AND dst_row_id = ?`, a2RowIDBefore).Scan(&danglingToA2))
	require.Zero(t, danglingToA2)

	// Outgoing edge from a1 switched from dep1 to dep2.
	require.Equal(t, 0, countIntelEdgesByNodes(t, ctx, s, "anchor", "a1", "anchor", "dep1", "calls"))
	require.Equal(t, 1, countIntelEdgesByNodes(t, ctx, s, "anchor", "a1", "anchor", "dep2", "calls"))

	// FTS reflects removal of a2 and addition of a3.
	var ftsCount int
	require.NoError(t, s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_fts_rowid WHERE item_type = 'anchor' AND item_id = 'a2'`).Scan(&ftsCount))
	require.Zero(t, ftsCount)
	require.NoError(t, s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_fts_rowid WHERE item_type = 'anchor' AND item_id = 'a3'`).Scan(&ftsCount))
	require.Equal(t, 1, ftsCount)

	// Now edit a1's body (fingerprint changes): anchor id and incoming edge still survive,
	// but stale embedding metadata and physical vec0 row are withdrawn immediately so search
	// cannot serve an outdated vector while the embedding provider is offline.
	a1ChangedFP := a1UnchangedFP
	a1ChangedFP.Fingerprint = "fp-a1-v2"
	require.NoError(t, s.ReplaceIntelCodeFile(ctx, "src/a.go",
		[]codeanchor.IntelAnchor{a1ChangedFP, a3},
		[]codeanchor.IntelEdge{{SrcID: "a1", DstID: "dep2", Kind: "calls"}},
		[]codeanchor.IntelFTSRow{
			{ItemType: "anchor", ItemID: "a1", Path: "src/a.go", Title: "KeepMe", Body: "keep body v2"},
			{ItemType: "anchor", ItemID: "a3", Path: "src/a.go", Title: "Added", Body: "added body"},
		},
	))
	var a1RowIDAfterChange int64
	require.NoError(t, s.db.QueryRowContext(ctx, `SELECT id FROM intel_code_anchors WHERE anchor_id = 'a1'`).Scan(&a1RowIDAfterChange))
	require.Equal(t, a1RowIDBefore, a1RowIDAfterChange, "changed-fingerprint anchor still preserves integer id")
	require.Equal(t, 1, countIntelEdgesByNodes(t, ctx, s, "anchor", "b1", "anchor", "a1", "calls"), "changed-fingerprint anchor still preserves incoming edges")

	embsAfterChange, err := s.EmbeddingsByChunkIDs(ctx, []string{"chunk-a1"})
	require.NoError(t, err)
	require.Empty(t, embsAfterChange, "changed-fingerprint anchor must withdraw stale embedding metadata")
	require.NoError(t, s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+intelVecTableName(4)).Scan(&vecCount))
	require.Zero(t, vecCount, "changed-fingerprint anchor must remove stale physical vec0 row")
	hits, _, err := s.SearchEmbeddings(ctx, embeddingstypes.Embedding{1, 0, 0, 0}, 5, EmbeddingSearchFilters{})
	require.NoError(t, err)
	require.Empty(t, hits, "search must not return stale vectors for changed symbols before re-embedding")
}

func TestSurvivingAnchorOffsetShiftUpdatesChunkSpans(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	s, err := Open(currentSchemaTestDBPath(t, "anchor-offset-shift.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	anchor := codeanchor.IntelAnchor{
		AnchorID: "a-shift", Lang: codeanchor.LangGo, Kind: "function", Path: "src/shift.go",
		Symbol: "ShiftMe", FQN: "pkg.ShiftMe", Fingerprint: "fp-shift",
		StartByte: 100, EndByte: 220, StartLine: 10, EndLine: 18,
	}
	require.NoError(t, s.ReplaceIntelCodeFile(ctx, "src/shift.go", []codeanchor.IntelAnchor{anchor}, nil, nil))
	require.NoError(t, s.ReplaceIntelChunks(ctx, []string{"a-shift"}, []codeanchor.IntelChunk{{
		ChunkID: "chunk-shift", OwnerID: "a-shift", OwnerType: "anchor", Granularity: "symbol",
		ContentHash: "hash-unchanged", StartByte: 100, EndByte: 220,
	}}))
	require.NoError(t, s.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{
		"chunk-shift": {1, 0, 0, 0},
	}))

	// Insert blank lines above the function: offsets shift by +32 bytes while content/fingerprint stay identical.
	moved := anchor
	moved.StartByte = 132
	moved.EndByte = 252
	moved.StartLine = 14
	moved.EndLine = 22
	require.NoError(t, s.ReplaceIntelCodeFile(ctx, "src/shift.go", []codeanchor.IntelAnchor{moved}, nil, nil))

	chunks, err := s.IntelChunksByOwners(ctx, []string{"a-shift"})
	require.NoError(t, err)
	require.Len(t, chunks, 1)
	require.Equal(t, int64(132), chunks[0].StartByte)
	require.Equal(t, int64(252), chunks[0].EndByte)
	require.Equal(t, "hash-unchanged", chunks[0].ContentHash)

	embs, err := s.EmbeddingsByChunkIDs(ctx, []string{"chunk-shift"})
	require.NoError(t, err)
	require.Equal(t, embeddingstypes.Embedding{1, 0, 0, 0}, embs["chunk-shift"])
}

func TestSurvivingDuplicateAnchorIDOffsetShiftMovesChunkOnce(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	s, err := Open(currentSchemaTestDBPath(t, "duplicate-anchor-offset-shift.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	// Two legal Go init() declarations in one file share the same anchor_id.
	// The final declaration wins on upsert, so persisted anchor & chunk sit at [30, 44).
	initFirst := codeanchor.IntelAnchor{
		AnchorID: "go:function:src/init.go:pkg.init", Lang: codeanchor.LangGo, Kind: "function", Path: "src/init.go",
		Symbol: "init", FQN: "pkg.init", Fingerprint: "fp-init",
		StartByte: 14, EndByte: 28, StartLine: 3, EndLine: 3,
	}
	initSecond := initFirst
	initSecond.StartByte = 30
	initSecond.EndByte = 44
	initSecond.StartLine = 5
	initSecond.EndLine = 5

	require.NoError(t, s.ReplaceIntelCodeFile(ctx, "src/init.go", []codeanchor.IntelAnchor{initFirst, initSecond}, nil, nil))
	require.NoError(t, s.ReplaceIntelChunks(ctx, []string{initFirst.AnchorID}, []codeanchor.IntelChunk{{
		ChunkID: "chunk-init", OwnerID: initFirst.AnchorID, OwnerType: "anchor", Granularity: "symbol",
		ContentHash: "hash-init", StartByte: 30, EndByte: 44,
	}}))

	// Insert 1 byte above both init() declarations: spans become [15, 29) and [31, 45).
	// The chunk must shift once to the final anchor span [31, 45), NOT [16, 30).
	initFirstMoved := initFirst
	initFirstMoved.StartByte = 15
	initFirstMoved.EndByte = 29
	initSecondMoved := initSecond
	initSecondMoved.StartByte = 31
	initSecondMoved.EndByte = 45
	require.NoError(t, s.ReplaceIntelCodeFile(ctx, "src/init.go", []codeanchor.IntelAnchor{initFirstMoved, initSecondMoved}, nil, nil))

	chunks, err := s.IntelChunksByOwners(ctx, []string{initFirst.AnchorID})
	require.NoError(t, err)
	require.Len(t, chunks, 1)
	require.Equal(t, int64(31), chunks[0].StartByte)
	require.Equal(t, int64(45), chunks[0].EndByte)
}
