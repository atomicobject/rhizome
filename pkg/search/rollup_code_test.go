package search

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/search/knowledge"
	"github.com/stretchr/testify/require"
)

type stubModuleLookup struct {
	idByPath map[string]string
}

func (s stubModuleLookup) ModuleAnchorIDByPath(_ context.Context, path string) (string, bool, error) {
	id, ok := s.idByPath[path]
	return id, ok, nil
}

func (s stubModuleLookup) ModuleAnchorIDsByPaths(_ context.Context, paths []string) (map[string]string, error) {
	out := make(map[string]string, len(paths))
	for _, p := range paths {
		if id, ok := s.idByPath[p]; ok {
			out[p] = id
		}
	}
	return out, nil
}

func TestCodeRollupper_ChoosesModuleWhenSpread(t *testing.T) {
	r := &CodeRollupper{
		Intel:          stubModuleLookup{idByPath: map[string]string{"pkg/foo.go": "m1"}},
		SpreadRatio:    0.85,
		SpreadCount:    3,
		SmallFileBytes: 0,
	}

	results := []RankedResult{
		{Candidate: Candidate{SourceRef: SourceRef{Path: "pkg/foo.go", AnchorID: "a1", Symbol: "BuildSearch", FQN: "example/pkg.BuildSearch"}, Type: "code", Handle: knowledge.CodeChunkHandle("a1", "symbol", 0)}, FinalScore: 0.90},
		{Candidate: Candidate{SourceRef: SourceRef{Path: "pkg/foo.go", AnchorID: "a2", Symbol: "RankSearch"}, Type: "code", Handle: knowledge.CodeChunkHandle("a2", "symbol", 0)}, FinalScore: 0.88},
		{Candidate: Candidate{SourceRef: SourceRef{Path: "pkg/foo.go", AnchorID: "a3", Symbol: "PackSearch"}, Type: "code", Handle: knowledge.CodeChunkHandle("a3", "symbol", 0)}, FinalScore: 0.87},
	}

	out, err := r.Rollup(context.Background(), QuerySpec{Limits: Limits{Total: 25}}, results)
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Equal(t, "m1", out[0].AnchorID)
	require.Equal(t, "module", out[0].Kind)
	require.Equal(t, "module", out[0].Granularity)
	require.Equal(t, 0, out[0].ChunkIndex)
	require.Equal(t, "BuildSearch", out[0].Symbol)
	require.Equal(t, "example/pkg.BuildSearch", out[0].FQN)
	require.Equal(t, knowledge.CodeChunkHandle("m1", "module", 0).String(), out[0].Handle.String())
}

func TestCodeRollupper_ChoosesSymbolWhenDominant(t *testing.T) {
	r := &CodeRollupper{
		Intel:       stubModuleLookup{idByPath: map[string]string{"pkg/foo.go": "m1"}},
		SpreadRatio: 0.85,
		SpreadCount: 3,
	}

	results := []RankedResult{
		{Candidate: Candidate{SourceRef: SourceRef{Path: "pkg/foo.go", AnchorID: "a1"}, Type: "code", Handle: knowledge.CodeChunkHandle("a1", "symbol", 0)}, FinalScore: 0.90},
		{Candidate: Candidate{SourceRef: SourceRef{Path: "pkg/foo.go", AnchorID: "a2"}, Type: "code", Handle: knowledge.CodeChunkHandle("a2", "symbol", 0)}, FinalScore: 0.50},
	}

	out, err := r.Rollup(context.Background(), QuerySpec{Limits: Limits{Total: 25}}, results)
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Equal(t, "a1", out[0].AnchorID)
}

func TestCodeRollupper_KeepsExactSymbolHitInSmallFile(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "pkg"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "pkg/foo.go"), []byte("package pkg\n\nfunc Needle() {}\n"), 0o644))
	r := &CodeRollupper{Intel: stubModuleLookup{idByPath: map[string]string{"pkg/foo.go": "m1"}}, Root: root}

	for _, evidenceType := range []string{"symbol_exact", "symbol_match", "definition_anchor"} {
		t.Run(evidenceType, func(t *testing.T) {
			results := []RankedResult{
				{Candidate: Candidate{SourceRef: SourceRef{Path: "pkg/foo.go", AnchorID: "a1", Symbol: "Needle"}, Type: "code", Handle: knowledge.CodeChunkHandle("a1", "symbol", 0), Evidence: []Evidence{{Type: evidenceType, RawScore: 0.9}}}, FinalScore: 0.90},
			}

			out, err := r.Rollup(context.Background(), QuerySpec{Limits: Limits{Total: 25}}, results)
			require.NoError(t, err)
			require.Equal(t, results, out)
		})
	}
}

func TestCodeRollupper_DoesNotBorrowSecondaryFQNWhenTopHitIsModule(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "scripts"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "scripts/worker.py"), []byte("\"\"\"Worker anchor coverage.\"\"\"\ndef run_sync():\n    pass\n"), 0o644))
	r := &CodeRollupper{Intel: stubModuleLookup{idByPath: map[string]string{"scripts/worker.py": "mod-worker"}}, Root: root}

	results := []RankedResult{
		{
			Candidate: Candidate{
				SourceRef: SourceRef{Path: "scripts/worker.py", AnchorID: "mod-worker", Symbol: "worker.py", Kind: "module", Granularity: "module", ChunkIndex: 0},
				Type:      "code",
				Handle:    knowledge.CodeChunkHandle("mod-worker", "module", 0),
				Owner:     knowledge.AnchorHandle("mod-worker"),
				Evidence:  []Evidence{{Type: "code_vector_similarity", RawScore: 0.47}},
			},
			FinalScore: 0.47,
		},
		{
			Candidate: Candidate{
				SourceRef: SourceRef{Path: "scripts/worker.py", AnchorID: "fn-run-sync", Title: "run_sync", Symbol: "run_sync", FQN: "worker.run_sync", Kind: "function", Granularity: "signature_body", ChunkIndex: 0},
				Type:      "code",
				Handle:    knowledge.CodeChunkHandle("fn-run-sync", "signature_body", 0),
				Owner:     knowledge.AnchorHandle("fn-run-sync"),
				Evidence:  []Evidence{{Type: "code_vector_similarity", RawScore: 0.41}},
			},
			FinalScore: 0.41,
		},
	}

	out, err := r.Rollup(context.Background(), QuerySpec{Limits: Limits{Total: 25}}, results)
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Equal(t, "mod-worker", out[0].AnchorID)
	require.Equal(t, "module", out[0].Kind)
	require.Equal(t, "worker.py", out[0].Symbol)
	require.Empty(t, out[0].FQN, "already-module top hit must not borrow a secondary symbol FQN")
	require.Empty(t, out[0].Title, "already-module top hit must not borrow a secondary symbol Title")
}

func TestCodeRollupper_MergesSameModuleAnchorWithPassthroughAndKeepsDistinctAnchorsAndFiles(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "scripts"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "scripts/worker.py"), []byte("\"\"\"Worker anchor coverage.\"\"\"\ndef run_sync():\n    pass\n"), 0o644))
	r := &CodeRollupper{Intel: stubModuleLookup{idByPath: map[string]string{"scripts/worker.py": "mod-worker"}}, Root: root}

	results := []RankedResult{
		{
			Candidate: Candidate{
				SourceRef: SourceRef{Path: "scripts/worker.py", AnchorID: "mod-worker", Title: "worker.py", Symbol: "worker.py", Kind: "module", ChunkIndex: -1},
				Type:      "anchor",
				Handle:    knowledge.AnchorHandle("mod-worker"),
				Owner:     knowledge.AnchorHandle("mod-worker"),
				Evidence:  []Evidence{{Type: "intel_fts_match", RawScore: 0.92, Source: "pkg/store"}},
			},
			FinalScore: 0.76,
		},
		{
			Candidate: Candidate{
				SourceRef: SourceRef{Path: "scripts/worker.py", AnchorID: "fn-run-sync", Symbol: "run_sync", FQN: "worker.run_sync", Kind: "function", ChunkIndex: -1},
				Type:      "anchor",
				Handle:    knowledge.AnchorHandle("fn-run-sync"),
				Owner:     knowledge.AnchorHandle("fn-run-sync"),
				Evidence:  []Evidence{{Type: "anchor_graph_edge", RawScore: 0.8, Source: "anchor_graph"}},
			},
			FinalScore: 0.32,
		},
		{
			Candidate: Candidate{
				SourceRef: SourceRef{Path: "scripts/worker.py", Title: "scripts/worker.py"},
				Type:      "file",
				Handle:    knowledge.FileHandle("scripts/worker.py"),
				Owner:     knowledge.FileHandle("scripts/worker.py"),
				Evidence:  []Evidence{{Type: "code_ref", RawScore: 0.5, Source: "doc_links"}},
			},
			FinalScore: 0.25,
		},
		{
			Candidate: Candidate{
				SourceRef: SourceRef{Path: "scripts/worker.py", AnchorID: "mod-worker", Symbol: "worker.py", Kind: "module", Granularity: "module", ChunkIndex: 0},
				Type:      "code",
				Handle:    knowledge.CodeChunkHandle("mod-worker", "module", 0),
				Owner:     knowledge.AnchorHandle("mod-worker"),
				Evidence:  []Evidence{{Type: "code_vector_similarity", RawScore: 0.47, Source: "pkg/semantic"}},
			},
			FinalScore: 0.47,
		},
		{
			Candidate: Candidate{
				SourceRef: SourceRef{Path: "scripts/worker.py", AnchorID: "fn-run-sync", Symbol: "run_sync", FQN: "worker.run_sync", Kind: "function", Granularity: "signature_body", ChunkIndex: 0},
				Type:      "code",
				Handle:    knowledge.CodeChunkHandle("fn-run-sync", "signature_body", 0),
				Owner:     knowledge.AnchorHandle("fn-run-sync"),
				Evidence:  []Evidence{{Type: "code_vector_similarity", RawScore: 0.40, Source: "pkg/semantic"}},
			},
			FinalScore: 0.40,
		},
	}

	out, err := r.Rollup(context.Background(), QuerySpec{Limits: Limits{Total: 25}}, results)
	require.NoError(t, err)
	require.Len(t, out, 3, "expected one module anchor, one distinct function anchor, and one doc-only file citation")

	require.Equal(t, "mod-worker", out[0].AnchorID)
	require.Equal(t, 0.76, out[0].FinalScore)
	require.Empty(t, out[0].FQN)
	require.True(t, HasEvidence(out[0].Evidence, "intel_fts_match"))
	require.True(t, HasEvidence(out[0].Evidence, "code_vector_similarity"))

	require.Equal(t, "fn-run-sync", out[1].AnchorID)
	require.Equal(t, "file", out[2].Type)
	require.Empty(t, out[2].AnchorID)
}

func TestCodeRollupper_RealModuleKeepsEmptyFQNWhenFoldingRolledUpSymbolHit(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "scripts"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "scripts/worker.py"), []byte("\"\"\"Worker anchor coverage.\"\"\"\ndef run_sync():\n    pass\n"), 0o644))
	r := &CodeRollupper{Intel: stubModuleLookup{idByPath: map[string]string{"scripts/worker.py": "mod-worker"}}, Root: root}

	for _, tc := range []struct {
		name         string
		lexicalScore float64
		vectorScore  float64
		wantScore    float64
	}{
		{name: "lexical module scores higher", lexicalScore: 0.76, vectorScore: 0.47, wantScore: 0.76},
		{name: "rolled-up vector scores higher", lexicalScore: 0.40, vectorScore: 0.72, wantScore: 0.72},
	} {
		t.Run(tc.name, func(t *testing.T) {
			results := []RankedResult{
				{
					Candidate: Candidate{
						SourceRef: SourceRef{Path: "scripts/worker.py", AnchorID: "mod-worker", Title: "worker.py", Symbol: "worker.py", Kind: "module", ChunkIndex: -1},
						Type:      "anchor",
						Handle:    knowledge.AnchorHandle("mod-worker"),
						Owner:     knowledge.AnchorHandle("mod-worker"),
						Evidence:  []Evidence{{Type: "intel_fts_match", RawScore: tc.lexicalScore, Source: "pkg/store"}},
					},
					FinalScore: tc.lexicalScore,
				},
				{
					Candidate: Candidate{
						SourceRef: SourceRef{Path: "scripts/worker.py", AnchorID: "fn-run-sync", Title: "run_sync", Symbol: "run_sync", FQN: "worker.run_sync", Kind: "function", Granularity: "signature_body", ChunkIndex: 0},
						Type:      "code",
						Handle:    knowledge.CodeChunkHandle("fn-run-sync", "signature_body", 0),
						Owner:     knowledge.AnchorHandle("fn-run-sync"),
						Evidence:  []Evidence{{Type: "code_vector_similarity", RawScore: tc.vectorScore, Source: "pkg/semantic"}},
					},
					FinalScore: tc.vectorScore,
				},
			}
			out, err := r.Rollup(context.Background(), QuerySpec{Limits: Limits{Total: 25}}, results)
			require.NoError(t, err)
			require.Len(t, out, 1)
			require.Equal(t, "mod-worker", out[0].AnchorID)
			require.Equal(t, "module", out[0].Kind)
			require.Equal(t, "worker.py", out[0].Symbol)
			require.Equal(t, "worker.py", out[0].Title)
			require.Empty(t, out[0].FQN, "folding a rolled-up symbol hit into a real module must keep empty FQN")
			require.Equal(t, tc.wantScore, out[0].FinalScore)
			require.True(t, HasEvidence(out[0].Evidence, "intel_fts_match"))
			require.True(t, HasEvidence(out[0].Evidence, "code_vector_similarity"))
		})
	}
}

func TestCodeRollupper_WeakPassthroughDoesNotCancelSpreadRollup(t *testing.T) {
	r := &CodeRollupper{
		Intel:          stubModuleLookup{idByPath: map[string]string{"scripts/worker.py": "mod-worker"}},
		SpreadRatio:    0.85,
		SpreadCount:    3,
		SmallFileBytes: 0,
	}
	for _, tc := range []struct {
		name             string
		passthroughScore float64
	}{
		{name: "passthrough below top vector hit", passthroughScore: 0.10},
		{name: "passthrough between top vector hit and spread rollup score", passthroughScore: 0.48},
	} {
		t.Run(tc.name, func(t *testing.T) {
			results := []RankedResult{
				{
					Candidate: Candidate{
						SourceRef: SourceRef{Path: "scripts/worker.py", AnchorID: "fn-run-sync", Symbol: "run_sync", FQN: "worker.run_sync", Kind: "function"},
						Type:      "anchor",
						Handle:    knowledge.AnchorHandle("fn-run-sync"),
						Owner:     knowledge.AnchorHandle("fn-run-sync"),
						Evidence:  []Evidence{{Type: "intel_fts_match", RawScore: tc.passthroughScore, Source: "pkg/store"}},
					},
					FinalScore: tc.passthroughScore,
				},
				{
					Candidate: Candidate{
						SourceRef: SourceRef{Path: "scripts/other.py", AnchorID: "fn-other", Symbol: "other", FQN: "other.run", Kind: "function"},
						Type:      "anchor",
						Handle:    knowledge.AnchorHandle("fn-other"),
						Owner:     knowledge.AnchorHandle("fn-other"),
						Evidence:  []Evidence{{Type: "intel_fts_match", RawScore: 0.55, Source: "pkg/store"}},
					},
					FinalScore: 0.55,
				},
				{Candidate: Candidate{SourceRef: SourceRef{Path: "scripts/worker.py", AnchorID: "fn-run-sync", Symbol: "run_sync", FQN: "worker.run_sync", Kind: "function"}, Type: "code", Handle: knowledge.CodeChunkHandle("fn-run-sync", "symbol", 0)}, FinalScore: 0.47},
				{Candidate: Candidate{SourceRef: SourceRef{Path: "scripts/worker.py", AnchorID: "fn-helper-1", Symbol: "helper_1", FQN: "worker.helper_1", Kind: "function"}, Type: "code", Handle: knowledge.CodeChunkHandle("fn-helper-1", "symbol", 0)}, FinalScore: 0.46},
				{Candidate: Candidate{SourceRef: SourceRef{Path: "scripts/worker.py", AnchorID: "fn-helper-2", Symbol: "helper_2", FQN: "worker.helper_2", Kind: "function"}, Type: "code", Handle: knowledge.CodeChunkHandle("fn-helper-2", "symbol", 0)}, FinalScore: 0.45},
			}

			out, err := r.Rollup(context.Background(), QuerySpec{Limits: Limits{Total: 25}}, results)
			require.NoError(t, err)
			require.Equal(t, "mod-worker", out[0].AnchorID)
			require.Equal(t, "module", out[0].Kind)
			require.InDelta(t, 0.69, out[0].FinalScore, 1e-9)
		})
	}
}

func TestCodeRollupper_MergesExistingPassthroughSymbolInsteadOfSynthesizingDuplicateModule(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "calculator.go"), []byte("package calculator\n\nfunc CalculateTotal(values []int) int { return 0 }\n"), 0o644))
	r := &CodeRollupper{Intel: stubModuleLookup{idByPath: map[string]string{"calculator.go": "mod-calc"}}, Root: root}

	results := []RankedResult{
		{
			Candidate: Candidate{
				SourceRef: SourceRef{Path: "calculator.go", AnchorID: "fn-calc", Title: "CalculateTotal", Symbol: "CalculateTotal", FQN: "go:..CalculateTotal", Kind: "function", ChunkIndex: -1},
				Type:      "anchor",
				Handle:    knowledge.AnchorHandle("fn-calc"),
				Owner:     knowledge.AnchorHandle("fn-calc"),
				Evidence:  []Evidence{{Type: "intel_fts_match", RawScore: 0.9, Source: "pkg/store"}},
			},
			FinalScore: 0.85,
		},
		{
			Candidate: Candidate{
				SourceRef: SourceRef{Path: "calculator.go", AnchorID: "fn-calc", Symbol: "CalculateTotal", FQN: "go:..CalculateTotal", Kind: "function", Granularity: "signature_body", ChunkIndex: 0},
				Type:      "code",
				Handle:    knowledge.CodeChunkHandle("fn-calc", "signature_body", 0),
				Owner:     knowledge.AnchorHandle("fn-calc"),
				Evidence:  []Evidence{{Type: "code_vector_similarity", RawScore: 0.55, Source: "pkg/semantic"}},
			},
			FinalScore: 0.55,
		},
	}

	out, err := r.Rollup(context.Background(), QuerySpec{Limits: Limits{Total: 25}}, results)
	require.NoError(t, err)
	require.Len(t, out, 1, "already-present passthrough symbol must merge vector evidence instead of emitting a duplicate module hit")
	require.Equal(t, "fn-calc", out[0].AnchorID)
	require.Equal(t, "function", out[0].Kind)
	require.True(t, HasEvidence(out[0].Evidence, "intel_fts_match"))
	require.True(t, HasEvidence(out[0].Evidence, "code_vector_similarity"))
}
