package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	embeddingstypes "github.com/atomicobject/rhizome/pkg/embeddings"
)

func BenchmarkUpsertEmbeddingsWarmTable(b *testing.B) {
	ctx := context.Background()
	s, err := Open(filepath.Join(b.TempDir(), "bench-upsert-emb.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = s.Close() })

	const totalChunks = 5000
	const dims = 128
	const batchSize = 50

	anchor := codeanchor.IntelAnchor{
		AnchorID: "bench-anchor", Lang: codeanchor.LangGo, Kind: "function",
		Path: "src/bench.go", Symbol: "Bench", Fingerprint: "fp",
	}
	if err := s.ReplaceIntelCodeFile(ctx, anchor.Path, []codeanchor.IntelAnchor{anchor}, nil, nil); err != nil {
		b.Fatal(err)
	}

	chunks := make([]codeanchor.IntelChunk, totalChunks)
	seedVecs := make(map[string]embeddingstypes.Embedding, totalChunks)
	baseVec := make(embeddingstypes.Embedding, dims)
	baseVec[0] = 1
	for i := range totalChunks {
		id := fmt.Sprintf("chunk-%05d", i)
		chunks[i] = codeanchor.IntelChunk{
			ChunkID: id, OwnerID: anchor.AnchorID, OwnerType: "anchor",
			Ord: i, Granularity: "symbol", ContentHash: id,
		}
		seedVecs[id] = baseVec
	}
	if err := s.ReplaceIntelChunks(ctx, []string{anchor.AnchorID}, chunks); err != nil {
		b.Fatal(err)
	}
	if err := s.UpsertEmbeddings(ctx, seedVecs); err != nil {
		b.Fatal(err)
	}

	batch := make(map[string]embeddingstypes.Embedding, batchSize)
	for i := range batchSize {
		batch[fmt.Sprintf("chunk-%05d", i)] = baseVec
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if err := s.UpsertEmbeddings(ctx, batch); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEmbeddingsByChunkIDsWarmTable(b *testing.B) {
	ctx := context.Background()
	s, err := Open(filepath.Join(b.TempDir(), "bench-read-emb.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = s.Close() })

	const totalChunks = 5000
	const dims = 128
	const batchSize = 50

	anchor := codeanchor.IntelAnchor{
		AnchorID: "bench-anchor", Lang: codeanchor.LangGo, Kind: "function",
		Path: "src/bench.go", Symbol: "Bench", Fingerprint: "fp",
	}
	if err := s.ReplaceIntelCodeFile(ctx, anchor.Path, []codeanchor.IntelAnchor{anchor}, nil, nil); err != nil {
		b.Fatal(err)
	}

	chunks := make([]codeanchor.IntelChunk, totalChunks)
	seedVecs := make(map[string]embeddingstypes.Embedding, totalChunks)
	baseVec := make(embeddingstypes.Embedding, dims)
	baseVec[0] = 1
	for i := range totalChunks {
		id := fmt.Sprintf("chunk-%05d", i)
		chunks[i] = codeanchor.IntelChunk{
			ChunkID: id, OwnerID: anchor.AnchorID, OwnerType: "anchor",
			Ord: i, Granularity: "symbol", ContentHash: id,
		}
		seedVecs[id] = baseVec
	}
	if err := s.ReplaceIntelChunks(ctx, []string{anchor.AnchorID}, chunks); err != nil {
		b.Fatal(err)
	}
	if err := s.UpsertEmbeddings(ctx, seedVecs); err != nil {
		b.Fatal(err)
	}

	ids := make([]string, batchSize)
	for i := range batchSize {
		ids[i] = fmt.Sprintf("chunk-%05d", i*100)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got, err := s.EmbeddingsByChunkIDs(ctx, ids)
		if err != nil {
			b.Fatal(err)
		}
		if len(got) != batchSize {
			b.Fatalf("expected %d embeddings, got %d", batchSize, len(got))
		}
	}
}

func BenchmarkReplaceIntelCodeFilesBatchWarmIndex(b *testing.B) {
	ctx := context.Background()
	s, err := Open(filepath.Join(b.TempDir(), "bench-replace-code.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = s.Close() })

	const totalFiles = 200
	const anchorsPerFile = 20
	const batchFiles = 32

	allReps := make([]codeanchor.IntelCodeFileReplace, totalFiles)
	for f := range totalFiles {
		path := fmt.Sprintf("src/pkg%02d/file%03d.go", f/10, f)
		anchors := make([]codeanchor.IntelAnchor, anchorsPerFile)
		edges := make([]codeanchor.IntelEdge, 0, anchorsPerFile-1)
		fts := make([]codeanchor.IntelFTSRow, anchorsPerFile)
		for a := range anchorsPerFile {
			id := fmt.Sprintf("a:%03d:%02d", f, a)
			sym := fmt.Sprintf("Fn%02d", a)
			anchors[a] = codeanchor.IntelAnchor{
				AnchorID: id, Lang: codeanchor.LangGo, Kind: "function",
				Path: path, Symbol: sym, FQN: fmt.Sprintf("pkg%02d.%s", f/10, sym),
				StartLine: int64(a * 10), EndLine: int64(a*10 + 8), StartByte: int64(a * 100), EndByte: int64(a*100 + 80),
				Fingerprint: fmt.Sprintf("fp-%03d-%02d", f, a),
			}
			fts[a] = codeanchor.IntelFTSRow{
				ItemType: "anchor", ItemID: id, Path: path, Title: sym, Body: sym + " body",
			}
			if a > 0 {
				edges = append(edges, codeanchor.IntelEdge{
					SrcID: anchors[a-1].AnchorID, DstID: id, Kind: "calls",
				})
			}
		}
		allReps[f] = codeanchor.IntelCodeFileReplace{
			Path: path, Anchors: anchors, Edges: edges, FTSRows: fts,
		}
	}
	if err := s.ReplaceIntelCodeFilesBatch(ctx, allReps); err != nil {
		b.Fatal(err)
	}

	// Attach chunks to all seeded anchors so we measure realistic warm-index cost.
	ownerIDs := make([]string, 0, totalFiles*anchorsPerFile)
	chunks := make([]codeanchor.IntelChunk, 0, totalFiles*anchorsPerFile)
	for _, rep := range allReps {
		for _, a := range rep.Anchors {
			ownerIDs = append(ownerIDs, a.AnchorID)
			chunks = append(chunks, codeanchor.IntelChunk{
				ChunkID: "c:" + a.AnchorID, OwnerID: a.AnchorID, OwnerType: "anchor",
				Granularity: "symbol", ContentHash: a.Fingerprint,
			})
		}
	}
	if err := s.ReplaceIntelChunks(ctx, ownerIDs, chunks); err != nil {
		b.Fatal(err)
	}

	batch := allReps[:batchFiles]
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if err := s.ReplaceIntelCodeFilesBatch(ctx, batch); err != nil {
			b.Fatal(err)
		}
	}
}
