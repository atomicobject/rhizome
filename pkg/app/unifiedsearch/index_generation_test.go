package unifiedsearch

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/search"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestIndexGenerationChangesWhenPublishedNoteStateChanges(t *testing.T) {
	ctx := context.Background()
	store, err := semdb.Open(filepath.Join(t.TempDir(), "intel.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	require.NoError(t, store.SetScopeConfigHash(ctx, "scope"))
	require.NoError(t, store.SetIndexerVersion(ctx, "indexer"))
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, semdb.NoteMetadataSnapshot{State: semdb.NoteMetadataState{NotesHash: "notes-1", RawNotesHash: "raw-1", LoadedAt: 1, Ready: true}}))
	first, err := IndexGeneration(ctx, store, nil, nil)
	require.NoError(t, err)
	request := EffectiveRequest{Queries: []QueryInput{{Text: "search", Mode: "search"}}, Profile: ProfileInteractive, Policy: EffectivePolicy{Profile: ProfileInteractive, CandidateWindow: 100, MaxPerOwner: 2}}
	identity, err := RequestIdentity(request, "vault")
	require.NoError(t, err)
	token, err := EncodeContinuation(ContinuationCursor{RequestIdentity: identity, IndexGeneration: first, WindowDigest: "window", CandidateWindow: 100, Offset: 10})
	require.NoError(t, err)
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, semdb.NoteMetadataSnapshot{State: semdb.NoteMetadataState{NotesHash: "notes-2", RawNotesHash: "raw-2", LoadedAt: 2, Ready: true}}))
	second, err := IndexGeneration(ctx, store, nil, nil)
	require.NoError(t, err)
	require.NotEqual(t, first, second)
	decoded, err := DecodeContinuation(token)
	require.NoError(t, err)
	require.ErrorIs(t, ValidateContinuation(decoded, identity, second, "window", 100), ErrCursorStale)
}

func TestIndexGenerationChangesWhenCodeCorpusChangesWithoutEmbeddings(t *testing.T) {
	ctx := context.Background()
	store, err := semdb.Open(filepath.Join(t.TempDir(), "intel.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	require.NoError(t, store.UpsertFileMeta(ctx, codeanchor.FileMeta{Path: "pkg/search.go", Lang: codeanchor.LangGo, Hash: "hash-1", ParseStatus: codeanchor.ParseOK}))
	first, err := IndexGeneration(ctx, store, nil, nil)
	require.NoError(t, err)
	require.NoError(t, store.UpsertFileMeta(ctx, codeanchor.FileMeta{Path: "pkg/search.go", Lang: codeanchor.LangGo, Hash: "hash-2", ParseStatus: codeanchor.ParseOK}))
	second, err := IndexGeneration(ctx, store, nil, nil)
	require.NoError(t, err)
	require.NotEqual(t, first, second)
}

func TestIndexGenerationRejectsEmptyIndexState(t *testing.T) {
	ctx := context.Background()
	store, err := semdb.Open(filepath.Join(t.TempDir(), "intel.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	_, err = IndexGeneration(ctx, store, nil, nil)
	require.ErrorIs(t, err, ErrIndexGenerationUnavailable)
}

func TestIndexGenerationChangesWhenUnifiedEmbeddingChangesWithoutSourceChange(t *testing.T) {
	ctx := context.Background()
	store, err := semdb.Open(filepath.Join(t.TempDir(), "intel.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	require.NoError(t, store.ReplaceIntelChunks(ctx, []string{"section"}, []codeanchor.IntelChunk{{
		ChunkID: "chunk", OwnerID: "section", OwnerType: "doc_section", Granularity: "section", ContentHash: "same-source",
	}}))
	require.NoError(t, store.UpsertEmbeddings(ctx, map[string]embeddings.Embedding{"chunk": {1, 0, 0, 0}}))
	first, err := IndexGeneration(ctx, store, nil, nil)
	require.NoError(t, err)

	require.NoError(t, store.UpsertEmbeddings(ctx, map[string]embeddings.Embedding{"chunk": {0, 1, 0, 0}}))
	second, err := IndexGeneration(ctx, store, nil, nil)
	require.NoError(t, err)
	require.NotEqual(t, first, second)
}

func TestIndexGenerationTracksUnifiedEmbeddingDeletionRebuildAndProviderConfig(t *testing.T) {
	ctx := context.Background()
	store, err := semdb.Open(filepath.Join(t.TempDir(), "intel.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	require.NoError(t, store.UpsertFileMeta(ctx, codeanchor.FileMeta{Path: "pkg/search.go", Lang: codeanchor.LangGo, Hash: "same-source", ParseStatus: codeanchor.ParseOK}))
	chunk := codeanchor.IntelChunk{ChunkID: "chunk", OwnerID: "section", OwnerType: "doc_section", Granularity: "section", ContentHash: "same-source"}
	require.NoError(t, store.ReplaceIntelChunks(ctx, []string{"section"}, []codeanchor.IntelChunk{chunk}))
	require.NoError(t, store.UpsertEmbeddings(ctx, map[string]embeddings.Embedding{"chunk": {1, 0, 0, 0}}))
	initial, err := IndexGeneration(ctx, store, nil, nil)
	require.NoError(t, err)

	require.NoError(t, store.ReplaceIntelChunks(ctx, []string{"section"}, nil))
	afterDelete, err := IndexGeneration(ctx, store, nil, nil)
	require.NoError(t, err)
	require.NotEqual(t, initial, afterDelete)

	require.NoError(t, store.ReplaceIntelChunks(ctx, []string{"section"}, []codeanchor.IntelChunk{chunk}))
	require.NoError(t, store.UpsertEmbeddings(ctx, map[string]embeddings.Embedding{"chunk": {1, 0, 0, 0}}))
	afterRebuild, err := IndexGeneration(ctx, store, nil, nil)
	require.NoError(t, err)
	require.NotEqual(t, afterDelete, afterRebuild)

	require.NoError(t, store.SetPackMetadata(ctx, codeanchor.PackMetadata{ConfigHash: "provider-region-b", ModelHash: "model-b"}))
	afterProviderChange, err := IndexGeneration(ctx, store, nil, nil)
	require.NoError(t, err)
	require.NotEqual(t, afterRebuild, afterProviderChange)
}

type generationMutatingProvider struct {
	base      embeddings.Provider
	store     *semdb.Store
	calls     atomic.Int32
	mutated   atomic.Bool
	mutateErr error
}

func (p *generationMutatingProvider) Dimensions() int { return p.base.Dimensions() }

func (p *generationMutatingProvider) EmbedTexts(ctx context.Context, texts []string) ([]embeddings.Embedding, error) {
	p.calls.Add(1)
	if p.mutated.CompareAndSwap(false, true) {
		p.mutateErr = p.store.UpsertFileMeta(ctx, codeanchor.FileMeta{
			Path:        "pkg/changed.go",
			Lang:        codeanchor.LangGo,
			Hash:        "changed-mid-search",
			ParseStatus: codeanchor.ParseOK,
		})
	}
	return p.base.EmbedTexts(ctx, texts)
}

func TestRunRejectsFirstPageMidSearchGenerationChangeWithErrIndexChanged(t *testing.T) {
	ctx := context.Background()
	vault := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(vault, ".rhizome"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(vault, "pkg"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(vault, ".rhizome", "config.yml"), []byte("code:\n  enabled: true\n  go:\n    roots: [pkg]\ncodeEmbeddings:\n  enabled: true\n  provider: test\n  dimensions: 8\n"), 0o644))
	store, err := semdb.Open(filepath.Join(vault, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	base := embeddings.NewDeterministicProvider(embeddings.ProviderConfig{Provider: "test", Dimensions: 8})
	vectors, err := base.EmbedTexts(ctx, []string{"search"})
	require.NoError(t, err)
	for _, name := range []string{"Alpha", "Beta"} {
		path := filepath.ToSlash(filepath.Join("pkg", name+".go"))
		require.NoError(t, os.WriteFile(filepath.Join(vault, filepath.FromSlash(path)), []byte("package pkg\n\nfunc "+name+"() {}\n"), 0o644))
		require.NoError(t, store.UpsertFileMeta(ctx, codeanchor.FileMeta{Path: path, Lang: codeanchor.LangGo, Hash: "hash-" + name, ParseStatus: codeanchor.ParseOK}))
		anchorID, chunkID := "anchor-"+name, "chunk-"+name
		require.NoError(t, store.ReplaceIntelCodeFile(ctx, path, []codeanchor.IntelAnchor{{AnchorID: anchorID, Lang: codeanchor.LangGo, Kind: "function", Path: path, Symbol: name, FQN: "pkg." + name, Signature: "func " + name + "()", StartLine: 3, EndLine: 3, Fingerprint: "fp-" + name}}, nil, nil))
		require.NoError(t, store.ReplaceIntelChunks(ctx, []string{anchorID}, []codeanchor.IntelChunk{{ChunkID: chunkID, OwnerID: anchorID, OwnerType: "anchor", Ord: 0, Granularity: "symbol", ContentHash: "ch-" + name}}))
		require.NoError(t, store.UpsertEmbeddings(ctx, map[string]embeddings.Embedding{chunkID: vectors[0]}))
	}

	provider := &generationMutatingProvider{base: base, store: store}
	runtime := Options{
		NoteFormats:        testNoteFormats(t),
		Query:              "search",
		IntentInput:        string(search.IntentSearch),
		UseVector:          true,
		UseIntel:           true,
		VaultPath:          vault,
		VaultDef:           obsidian.VaultDefinition{Path: vault},
		IntelStore:         store,
		CodeProvider:       provider,
		CodeProviderConfig: embeddings.ProviderConfig{Provider: "test", Dimensions: 8},
	}

	res, err := Execute(ctx, ApplicationOptions{Profile: ProfileInteractive, VisibleLimit: 1, Runtime: runtime})
	require.NoError(t, provider.mutateErr)
	require.ErrorIs(t, err, ErrIndexChanged)
	require.NotErrorIs(t, err, ErrCursorStale)
	require.Empty(t, res.Sources)
	require.Equal(t, int32(1), provider.calls.Load())

	settled, err := Execute(ctx, ApplicationOptions{Profile: ProfileInteractive, VisibleLimit: 1, Runtime: runtime})
	require.NoError(t, err)
	require.Len(t, settled.Sources, 1)
	require.NotEmpty(t, settled.Continuation)
	require.Equal(t, int32(2), provider.calls.Load())

	require.NoError(t, store.UpsertFileMeta(ctx, codeanchor.FileMeta{
		Path:        "pkg/changed.go",
		Lang:        codeanchor.LangGo,
		Hash:        "changed-after-first-page",
		ParseStatus: codeanchor.ParseOK,
	}))
	_, err = Execute(ctx, ApplicationOptions{Profile: ProfileInteractive, VisibleLimit: 1, Continuation: settled.Continuation, Runtime: runtime})
	require.ErrorIs(t, err, ErrCursorStale)
}
