package embedindex

import (
	"context"

	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"

	"testing"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	codeidx "github.com/atomicobject/rhizome/pkg/embeddings/codeindex"
	sqlite "github.com/atomicobject/rhizome/pkg/embeddings/sqlite"
	semdb "github.com/atomicobject/rhizome/pkg/store"

	"github.com/stretchr/testify/require"
)

func TestSyncerSyncPathsPrunesOnlyTargetPath(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(tempDir, "pkg"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(tempDir, "pkg", "foo.go"), []byte("package foo\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(tempDir, "pkg", "bar.go"), []byte("package bar\n"), 0o644))

	intel := &stubIntelSource{anchors: []codeanchor.IntelAnchor{
		{AnchorID: "a1", Lang: codeanchor.Lang("go"), Kind: "func", Path: "pkg/foo.go", Symbol: "Foo", FQN: "pkg.Foo", Fingerprint: "fp-a1", UpdatedAt: time.Now().Unix()},
		{AnchorID: "b1", Lang: codeanchor.Lang("go"), Kind: "func", Path: "pkg/bar.go", Symbol: "Bar", FQN: "pkg.Bar", Fingerprint: "fp-b1", UpdatedAt: time.Now().Unix()},
	}}
	prov := &countingProvider{
		inner: embeddings.NewDeterministicProvider(embeddings.ProviderConfig{Provider: "test", Dimensions: 8}),
	}
	store, err := sqlite.OpenCode(context.Background(), sqlite.File(filepath.Join(tempDir, "code.db")), sqlite.Options{Access: sqlite.WriteIndex, Dimensions: prov.Dimensions()})
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	syncer := Syncer{
		Index:        store,
		Provider:     prov,
		ProviderInfo: embeddings.ProviderConfig{Provider: "test", Model: "deterministic"},
		Intel:        intel,
		Root:         tempDir,
		Policy:       singleChunkPolicy{},
	}
	require.NoError(t, syncer.Sync(context.Background()))

	intel.anchors = []codeanchor.IntelAnchor{
		{AnchorID: "b1", Lang: codeanchor.Lang("go"), Kind: "func", Path: "pkg/bar.go", Symbol: "Bar", FQN: "pkg.Bar", Fingerprint: "fp-b1", UpdatedAt: time.Now().Unix()},
	}
	require.NoError(t, syncer.SyncPaths(context.Background(), []string{"pkg/foo.go"}))

	items, err := store.ListItems(context.Background())
	require.NoError(t, err)
	var have []string
	for _, item := range items {
		have = append(have, string(item.AnchorID))
	}
	require.Equal(t, []string{"b1"}, have)
}

func TestSyncerSyncPathsBatchesAcrossPaths(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(tempDir, "pkg"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(tempDir, "pkg", "foo.go"), []byte("package foo\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(tempDir, "pkg", "bar.go"), []byte("package bar\n"), 0o644))

	var anchorsList []codeanchor.IntelAnchor
	for i := 0; i < 3; i++ {
		anchorsList = append(anchorsList,
			codeanchor.IntelAnchor{
				AnchorID:    fmt.Sprintf("fa%d", i),
				Lang:        codeanchor.Lang("go"),
				Kind:        "func",
				Path:        "pkg/foo.go",
				Symbol:      fmt.Sprintf("Foo%d", i),
				FQN:         fmt.Sprintf("pkg.Foo%d", i),
				Fingerprint: fmt.Sprintf("fp-f-%d", i),
				UpdatedAt:   time.Now().Unix(),
			},
			codeanchor.IntelAnchor{
				AnchorID:    fmt.Sprintf("ba%d", i),
				Lang:        codeanchor.Lang("go"),
				Kind:        "func",
				Path:        "pkg/bar.go",
				Symbol:      fmt.Sprintf("Bar%d", i),
				FQN:         fmt.Sprintf("pkg.Bar%d", i),
				Fingerprint: fmt.Sprintf("fp-b-%d", i),
				UpdatedAt:   time.Now().Unix(),
			},
		)
	}

	prov := &batchRecordingProvider{
		inner: embeddings.NewDeterministicProvider(embeddings.ProviderConfig{Provider: "test", Dimensions: 8}),
	}
	store, err := sqlite.OpenCode(context.Background(), sqlite.File(filepath.Join(tempDir, "code.db")), sqlite.Options{Access: sqlite.WriteIndex, Dimensions: prov.Dimensions()})
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	syncer := Syncer{
		Index:        store,
		Provider:     prov,
		ProviderInfo: embeddings.ProviderConfig{Provider: "test", Model: "deterministic"},
		Intel:        &stubIntelSource{anchors: anchorsList},
		Root:         tempDir,
		Policy:       singleChunkPolicy{},
		CodeEmbedPacker: &EmbedPackerOptions{
			MaxTexts: 6,
			MaxBytes: 1 << 20,
			MinTexts: 4,
			MaxWait:  200 * time.Millisecond,
		},
	}

	require.NoError(t, syncer.SyncPaths(context.Background(), []string{"pkg/foo.go", "pkg/bar.go"}))
	require.Equal(t, int64(1), prov.calls.Load())
	require.Equal(t, []int{6}, prov.BatchSizes())
}

func TestSyncerPlanPrefetchesReuseCacheAndPrepUsesMemory(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(tempDir, "pkg"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(tempDir, "pkg", "foo.go"), []byte("package foo\n"), 0o644))

	intel := &stubIntelSource{anchors: []codeanchor.IntelAnchor{{
		AnchorID:    "fa",
		Lang:        codeanchor.Lang("go"),
		Kind:        "func",
		Path:        "pkg/foo.go",
		Symbol:      "Foo",
		FQN:         "pkg.Foo",
		Fingerprint: "fp-fa",
		UpdatedAt:   time.Now().Unix(),
	}}}
	prov := &countingProvider{
		inner: embeddings.NewDeterministicProvider(embeddings.ProviderConfig{Provider: "test", Dimensions: 8}),
	}
	store, err := sqlite.OpenCode(context.Background(), sqlite.File(filepath.Join(tempDir, "code.db")), sqlite.Options{Access: sqlite.WriteIndex, Dimensions: prov.Dimensions()})
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	seedVec, err := prov.inner.EmbedTexts(context.Background(), []string{"shared-text"})
	require.NoError(t, err)
	require.NoError(t, store.CacheEmbedding(context.Background(), "shared-hash", seedVec[0]))

	tracked := &countingEmbeddingLookupIndex{Index: store}
	syncer := Syncer{
		Index:        tracked,
		Provider:     prov,
		ProviderInfo: embeddings.ProviderConfig{Provider: "test", Model: "deterministic"},
		Intel:        intel,
		Root:         tempDir,
		Policy:       sharedHashChunkPolicy{hash: "shared-hash", text: "shared-text"},
	}

	prepared, err := syncer.PreparePathsEarly(context.Background(), []string{"pkg/foo.go"})
	require.NoError(t, err)
	plan, err := syncer.PlanPreparedPaths(context.Background(), prepared)
	require.NoError(t, err)
	require.Positive(t, tracked.batchCalls.Load())
	require.Zero(t, tracked.pointCalls.Load())
	require.NoError(t, syncer.EmbedWithoutSyncMark(context.Background(), plan))
	require.Zero(t, tracked.pointCalls.Load())
	require.Zero(t, prov.calls.Load())
	chunks, err := store.ItemChunks(context.Background(), "fa")
	require.NoError(t, err)
	require.Len(t, chunks, 1)
	require.Equal(t, seedVec[0], chunks[0].Embedding)
	t.Run("multiple owners use one batch lookup", func(t *testing.T) {
		ctx := context.Background()
		root := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(root, "pkg"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, "pkg", "foo.go"), []byte("package foo\n"), 0o644))
		prov := &countingProvider{inner: embeddings.NewDeterministicProvider(embeddings.ProviderConfig{Provider: "test", Dimensions: 8})}
		store, err := sqlite.OpenCode(context.Background(), sqlite.File(filepath.Join(root, "code.db")), sqlite.Options{Access: sqlite.WriteIndex, Dimensions: prov.Dimensions()})
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })
		var anchors []codeanchor.IntelAnchor
		want := map[codeidx.AnchorID]embeddings.Embedding{}
		for i := 0; i < 4; i++ {
			id := codeidx.AnchorID("a" + strconv.Itoa(i))
			anchors = append(anchors, codeanchor.IntelAnchor{AnchorID: string(id), Lang: codeanchor.LangGo, Kind: "func", Path: "pkg/foo.go", Symbol: "Fn" + strconv.Itoa(i), FQN: "pkg.Fn" + strconv.Itoa(i), Fingerprint: "fp-" + strconv.Itoa(i), UpdatedAt: time.Now().Unix()})
			vecs, err := prov.inner.EmbedTexts(ctx, []string{"anchor:" + string(id)})
			require.NoError(t, err)
			want[id] = vecs[0]
			require.NoError(t, store.CacheEmbedding(ctx, "h-"+string(id), vecs[0]))
		}
		tracked := &countingEmbeddingLookupIndex{Index: store}
		syncer := Syncer{Index: tracked, Provider: prov, ProviderInfo: embeddings.ProviderConfig{Provider: "test", Model: "deterministic"}, Intel: &stubIntelSource{anchors: anchors}, Root: root, Policy: singleChunkPolicy{}}
		plan, err := syncer.Plan(ctx)
		require.NoError(t, err)
		require.Positive(t, tracked.batchCalls.Load())
		require.GreaterOrEqual(t, tracked.batchHashes.Load(), int64(4))
		require.NoError(t, syncer.EmbedWithoutSyncMark(ctx, plan))
		require.Zero(t, tracked.pointCalls.Load())
		require.Zero(t, prov.calls.Load())
		for id, vector := range want {
			chunks, err := store.ItemChunks(ctx, id)
			require.NoError(t, err)
			require.Len(t, chunks, 1)
			require.Equal(t, vector, chunks[0].Embedding)
		}
	})

	t.Run("completed owner warms later owner", func(t *testing.T) {
		tempDir := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(tempDir, "pkg"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(tempDir, "pkg", "foo.go"), []byte("package foo\n"), 0o644))

		intel := &stubIntelSource{anchors: []codeanchor.IntelAnchor{
			{AnchorID: "a1", Lang: codeanchor.Lang("go"), Kind: "func", Path: "pkg/foo.go", Symbol: "Foo", FQN: "pkg.Foo", Fingerprint: "fp-a1", UpdatedAt: time.Now().Unix()},
			{AnchorID: "a2", Lang: codeanchor.Lang("go"), Kind: "func", Path: "pkg/foo.go", Symbol: "Bar", FQN: "pkg.Bar", Fingerprint: "fp-a2", UpdatedAt: time.Now().Unix()},
		}}
		prov := &countingProvider{
			inner: embeddings.NewDeterministicProvider(embeddings.ProviderConfig{Provider: "test", Dimensions: 8}),
		}
		store, err := sqlite.OpenCode(context.Background(), sqlite.File(filepath.Join(tempDir, "code.db")), sqlite.Options{Access: sqlite.WriteIndex, Dimensions: prov.Dimensions()})
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		tracked := &countingEmbeddingLookupIndex{Index: store}
		syncer := Syncer{
			Index:        tracked,
			Provider:     prov,
			ProviderInfo: embeddings.ProviderConfig{Provider: "test", Model: "deterministic"},
			Intel:        intel,
			Root:         tempDir,
			Policy:       sharedHashChunkPolicy{hash: "shared-hash", text: "shared-text"},
		}

		syncer.MaxConcurrent = 1
		ctx := context.Background()
		plan, err := syncer.Plan(ctx)
		require.NoError(t, err)
		require.Len(t, plan.tasks, 2)
		first, second := plan, plan
		first.tasks = plan.tasks[:1]
		second.tasks = plan.tasks[1:]
		require.NoError(t, syncer.EmbedWithoutSyncMark(ctx, first))
		require.EqualValues(t, 1, prov.calls.Load(), "first owner must complete its provider request")
		require.NoError(t, syncer.EmbedWithoutSyncMark(ctx, second))
		require.EqualValues(t, 1, prov.calls.Load(), "second owner should reuse first completed embedding")
		require.Zero(t, tracked.pointCalls.Load())
		want, err := prov.inner.EmbedTexts(ctx, []string{"shared-text"})
		require.NoError(t, err)
		for _, id := range []codeidx.AnchorID{"a1", "a2"} {
			chunks, err := store.ItemChunks(ctx, id)
			require.NoError(t, err)
			require.Len(t, chunks, 1)
			require.Equal(t, want[0], chunks[0].Embedding)
		}
	})
}

type batchCountingIntelSource struct {
	stubIntelSource
	batchCalls  atomic.Int64
	singleCalls atomic.Int64
}

func (s *batchCountingIntelSource) IntelAnchorsByPath(_ context.Context, path string) ([]codeanchor.IntelAnchor, error) {
	s.singleCalls.Add(1)
	var out []codeanchor.IntelAnchor
	for _, a := range s.anchors {
		if a.Path == path {
			out = append(out, a)
		}
	}
	return out, nil
}

func (s *batchCountingIntelSource) IntelAnchorsByPaths(_ context.Context, paths []string) (map[string][]codeanchor.IntelAnchor, error) {
	s.batchCalls.Add(1)
	want := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		want[p] = struct{}{}
	}
	out := make(map[string][]codeanchor.IntelAnchor, len(paths))
	for _, a := range s.anchors {
		if _, ok := want[a.Path]; ok {
			out[a.Path] = append(out[a.Path], a)
		}
	}
	return out, nil
}

type callSensitiveCountingPolicy struct {
	singleChunkPolicy
}

func (callSensitiveCountingPolicy) ModuleChunkUsesCalls(string, codeanchor.Lang, []codeanchor.IntelAnchor, []byte) bool {
	return true
}

func (callSensitiveCountingPolicy) AnchorChunkUsesCalls(codeanchor.IntelAnchor, []byte, []string) bool {
	return true
}

func TestPlanPathsUsesBatchAnchorLookupAndSinglePassCallPrefetch(t *testing.T) {
	t.Parallel()

	tempDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(tempDir, "pkg"), 0o755))
	pathsList := make([]string, 0, 12)
	var anchorsList []codeanchor.IntelAnchor
	for i := 0; i < 12; i++ {
		rel := fmt.Sprintf("pkg/f%02d.go", i)
		pathsList = append(pathsList, rel)
		require.NoError(t, os.WriteFile(filepath.Join(tempDir, rel), []byte(fmt.Sprintf("package pkg\nfunc Fn%d() {}\n", i)), 0o644))
		anchorsList = append(anchorsList, codeanchor.IntelAnchor{
			AnchorID:    fmt.Sprintf("a%02d", i),
			Lang:        codeanchor.LangGo,
			Kind:        "func",
			Path:        rel,
			Symbol:      fmt.Sprintf("Fn%d", i),
			FQN:         fmt.Sprintf("pkg.Fn%d", i),
			Fingerprint: fmt.Sprintf("fp-%02d", i),
			UpdatedAt:   time.Now().Unix(),
		})
	}

	intel := &batchCountingIntelSource{stubIntelSource: stubIntelSource{anchors: anchorsList}}
	calls := &countingBatchCallLookup{}
	prov := &countingProvider{
		inner: embeddings.NewDeterministicProvider(embeddings.ProviderConfig{Provider: "test", Dimensions: 8}),
	}
	store, err := sqlite.OpenCode(context.Background(), sqlite.File(filepath.Join(tempDir, "code.db")), sqlite.Options{Access: sqlite.WriteIndex, Dimensions: prov.Dimensions()})
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	syncer := Syncer{
		Index:          store,
		Provider:       prov,
		ProviderInfo:   embeddings.ProviderConfig{Provider: "test", Model: "deterministic"},
		Intel:          intel,
		Calls:          calls,
		Root:           tempDir,
		PlanConcurrent: 4,
		Policy:         callSensitiveCountingPolicy{},
	}

	plan, err := syncer.PlanPaths(context.Background(), pathsList)
	require.NoError(t, err)
	require.Len(t, plan.tasks, 12)
	require.Equal(t, int64(1), intel.batchCalls.Load(), "loadAnchorsByPath must prefer batch IntelAnchorsByPaths")
	require.Zero(t, intel.singleCalls.Load(), "loadAnchorsByPath must not fall back to per-path queries when batch is available")
	require.Equal(t, int64(1), calls.fileBatchCalls.Load(), "PlanPaths must prefetch file callees once, not twice")
	require.Equal(t, int64(1), calls.ownerBatchCalls.Load(), "PlanPaths must prefetch owner callees once, not twice")
}

func TestPreloadCodePathContentsParallelizesLargeSets(t *testing.T) {
	t.Parallel()

	pathsList := make([]string, 16)
	for i := range pathsList {
		pathsList[i] = fmt.Sprintf("pkg/file%02d.go", i)
	}
	var active, maxActive atomic.Int64
	entered := make(chan struct{}, 16)
	release := make(chan struct{})
	loader := func(rel string) ([]byte, error) {
		cur := active.Add(1)
		for {
			prev := maxActive.Load()
			if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
				break
			}
		}
		entered <- struct{}{}
		<-release
		active.Add(-1)
		return []byte("content:" + rel), nil
	}

	done := make(chan map[string][]byte, 1)
	go func() {
		done <- preloadCodePathContentsWithWorkers(context.Background(), pathsList, loader, 4)
	}()

	for range 2 {
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for concurrent file preloaders")
		}
	}
	close(release)

	got := <-done
	require.Len(t, got, len(pathsList))
	require.GreaterOrEqual(t, maxActive.Load(), int64(2))
	for _, p := range pathsList {
		require.Equal(t, []byte("content:"+p), got[p])
	}
}

func TestPlanPathsCanonicalizesNonCanonicalSpellingsAgainstStore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tempDir := t.TempDir()
	srcDir := filepath.Join(tempDir, "src")
	require.NoError(t, os.MkdirAll(srcDir, 0o755))
	content := []byte("package sample\n\nfunc Hello() string { return \"hi\" }\n")
	require.NoError(t, os.WriteFile(filepath.Join(srcDir, "a.go"), content, 0o644))

	dbPath := filepath.Join(tempDir, "db.sqlite")
	intelStore, err := semdb.Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = intelStore.Close() })

	require.NoError(t, intelStore.ReplaceIntelCodeFile(ctx, "src/a.go", []codeanchor.IntelAnchor{{
		AnchorID:    "a-hello",
		Lang:        codeanchor.LangGo,
		Kind:        "function",
		Path:        "src/a.go",
		Symbol:      "Hello",
		FQN:         "sample.Hello",
		Signature:   "func Hello() string",
		StartByte:   16,
		EndByte:     int64(len(content)),
		StartLine:   3,
		EndLine:     3,
		Fingerprint: "fp-hello",
	}}, nil, nil))

	codeStore, err := sqlite.OpenCode(ctx, sqlite.File(filepath.Join(tempDir, "code.db")), sqlite.Options{Access: sqlite.WriteIndex, Dimensions: 8})
	require.NoError(t, err)
	t.Cleanup(func() { _ = codeStore.Close() })

	prov := &countingProvider{
		inner: embeddings.NewDeterministicProvider(embeddings.ProviderConfig{Provider: "test", Dimensions: 8}),
	}
	syncer := Syncer{
		Index:           codeStore,
		Provider:        prov,
		ProviderInfo:    embeddings.ProviderConfig{Provider: "test", Model: "deterministic"},
		Intel:           intelStore,
		ChunkWriter:     intelStore,
		EmbeddingWriter: intelStore,
		Root:            tempDir,
	}

	plan, err := syncer.PlanPaths(ctx, []string{"./src/a.go"})
	require.NoError(t, err)
	require.Len(t, plan.tasks, 1, "non-canonical ./src/a.go spelling must resolve stored src/a.go anchors")
	require.NoError(t, syncer.SyncPaths(ctx, []string{"./src/a.go"}))
	require.Equal(t, int64(1), prov.calls.Load())

	// Offset-only edit (insert blank lines above unchanged function): chunk spans must update with zero provider calls.
	shifted := append([]byte("\n\n\n"), content...)
	require.NoError(t, os.WriteFile(filepath.Join(srcDir, "a.go"), shifted, 0o644))
	require.NoError(t, intelStore.ReplaceIntelCodeFile(ctx, "src/a.go", []codeanchor.IntelAnchor{{
		AnchorID:    "a-hello",
		Lang:        codeanchor.LangGo,
		Kind:        "function",
		Path:        "src/a.go",
		Symbol:      "Hello",
		FQN:         "sample.Hello",
		Signature:   "func Hello() string",
		StartByte:   19,
		EndByte:     int64(len(shifted)),
		StartLine:   6,
		EndLine:     6,
		Fingerprint: "fp-hello",
	}}, nil, nil))

	require.NoError(t, syncer.SyncPaths(ctx, []string{"src/a.go"}))
	require.Equal(t, int64(1), prov.calls.Load(), "offset-only edit must not trigger additional embedding provider calls")

	chunks, err := intelStore.IntelChunksByOwners(ctx, []string{"a-hello"})
	require.NoError(t, err)
	require.Len(t, chunks, 1)
	require.Equal(t, int64(19), chunks[0].StartByte)
	require.Equal(t, int64(len(shifted)), chunks[0].EndByte)

	// Whitespace-padded path spelling must also resolve canonical anchors and never prune existing code items.
	planPadded, err := syncer.PlanPaths(ctx, []string{" src/a.go "})
	require.NoError(t, err)
	require.Empty(t, planPadded.tasks, "already-embedded anchor should be reused under padded path spelling")
	require.NoError(t, syncer.SyncPaths(ctx, []string{" src/a.go "}))
	items, err := codeStore.ListItems(ctx)
	require.NoError(t, err)
	require.Len(t, items, 1, "whitespace-padded path input must not prune valid code items")
	require.Equal(t, codeidx.AnchorID("a-hello"), items[0].AnchorID)
}
