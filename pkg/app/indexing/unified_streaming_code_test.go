package indexing

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/app/indexwriter"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	codeindex "github.com/atomicobject/rhizome/pkg/embeddings/codeindex"
	codeemb "github.com/atomicobject/rhizome/pkg/embeddings/sqlite"
	"github.com/atomicobject/rhizome/pkg/embedindex"
	"github.com/stretchr/testify/require"
)

type stubStreamingIntelSource struct{}

func (stubStreamingIntelSource) IntelAnchors(context.Context) ([]codeanchor.IntelAnchor, error) {
	return nil, nil
}

func (stubStreamingIntelSource) IntelDocSections(context.Context) ([]codeanchor.IntelDocSection, error) {
	return nil, nil
}

func (stubStreamingIntelSource) IntelEdges(context.Context) ([]codeanchor.IntelEdge, error) {
	return nil, nil
}

func newTestCodeSyncer(t *testing.T, maxConcurrent, batchSize int) *embedindex.Syncer {
	t.Helper()

	store, err := codeemb.OpenCode(
		context.Background(),
		codeemb.File(filepath.Join(t.TempDir(), "code.db")),
		codeemb.Options{Access: codeemb.WriteIndex, Dimensions: 4},
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	return &embedindex.Syncer{
		Index:        store,
		Provider:     embeddings.NewDeterministicProvider(embeddings.ProviderConfig{Provider: "test", Dimensions: 4}),
		ProviderInfo: embeddings.ProviderConfig{Provider: "test", Model: "stub", Dimensions: 4},
		Intel:        stubStreamingIntelSource{},
		Loader: func(relPath string) ([]byte, error) {
			return []byte(fmt.Sprintf("package p\nfunc fn_%s() int { return 1 }\n", relPath)), nil
		},
		BatchSize:     batchSize,
		MaxConcurrent: maxConcurrent,
	}
}

func makeCodeWorkWithAnchors(path string, count int) codeanchor.CodeIndexWork {
	anchors := make([]codeanchor.IntelAnchor, 0, count)
	for i := range count {
		anchors = append(anchors, codeanchor.IntelAnchor{
			AnchorID:  fmt.Sprintf("%s#%d", path, i),
			Lang:      "go",
			Kind:      "func",
			Path:      path,
			Symbol:    fmt.Sprintf("Fn%d", i),
			FQN:       fmt.Sprintf("%s.Fn%d", path, i),
			Signature: fmt.Sprintf("func Fn%d() int", i),
			StartByte: 10,
			EndByte:   36,
		})
	}
	return codeanchor.CodeIndexWork{
		Path:         path,
		ReplaceIndex: true,
		IntelAnchors: anchors,
	}
}

func TestRunCodeBackpressure(t *testing.T) {
	for _, tc := range []struct {
		name          string
		tasks, active int
		fail          bool
	}{
		{"two waves", 8, 2, false},
		{"small plans", 1, 4, false},
		{"oversized plan", 24, 1, false},
		{"provider failure", 8, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			syncer := newTestCodeSyncer(t, 2, 4)
			batch := []codeanchor.CodeIndexWork{makeCodeWorkWithAnchors("pkg/input.go", 8)}
			prepared, err := syncer.PrepareCodeIndexWorksEarly(t.Context(), batch)
			require.NoError(t, err)
			source, err := syncer.PrepareCodeIndexWorksEarly(t.Context(), []codeanchor.CodeIndexWork{makeCodeWorkWithAnchors("pkg/plan.go", tc.tasks)})
			require.NoError(t, err)
			plan, err := syncer.PlanPreparedPathsEarly(t.Context(), source)
			require.NoError(t, err)
			require.Equal(t, tc.tasks, plan.TaskCount())

			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				c := newUnifiedStreamingCoordinator(ctx, cancel, syncer, nil)
				c.prepareCodeWorks = func(context.Context, []codeanchor.CodeIndexWork) (embedindex.PreparedCodePaths, error) {
					return prepared, nil
				}
				c.planEarlyCode = func(context.Context, embedindex.PreparedCodePaths) (embedindex.SyncPlan, error) { return plan, nil }
				c.planDeferredCode = nil
				c.planPreparedCode = nil
				var marked bool
				c.markCodeLastSync = func(context.Context) error { marked = true; return nil }
				var started, finished atomic.Int32
				release := make(chan error)
				c.embedCodePlan = func(ctx context.Context, _ embedindex.SyncPlan) error {
					started.Add(1)
					defer finished.Add(1)
					select {
					case <-ctx.Done():
						return ctx.Err()
					case err := <-release:
						return err
					}
				}
				c.Start()
				const batches = 12
				submitted := 0
				done := make(chan error, 1)
				go func() {
					for range batches {
						if err := c.SubmitPreparedCodeBatch(ctx, batch); err != nil {
							done <- err
							return
						}
						submitted++
					}
					done <- nil
				}()
				synctest.Wait()
				require.EqualValues(t, tc.active, started.Load())
				// One plan waits for admission and two batches wait in the input channel.
				require.Equal(t, tc.active+3, submitted)
				if tc.fail {
					failure := errors.New("provider failed")
					release <- failure
					require.Error(t, <-done)
					require.ErrorIs(t, c.CloseAndWait(), failure)
					require.False(t, marked)
				} else {
					release <- nil
					synctest.Wait()
					require.EqualValues(t, tc.active+1, started.Load())
					close(release)
					require.NoError(t, <-done)
					require.NoError(t, c.CloseAndWait())
					require.EqualValues(t, batches, started.Load())
					require.True(t, marked)
				}
				require.Equal(t, started.Load(), finished.Load())
			})
		})
	}
}

func TestRunCodeBackpressureAvoidsSharedWriterDeadlock(t *testing.T) {
	t.Parallel()

	syncer := newTestCodeSyncer(t, 2, 4) // wave=8, maxWork=16, maxPlans=4
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var (
		mu             sync.Mutex
		writtenFiles   int
		writtenAnchors int
	)
	writeQueue := indexwriter.New(ctx, indexwriter.Handlers{
		ApplyCodeIndexBatch: func(_ context.Context, batch []codeanchor.CodeIndexWork) error {
			mu.Lock()
			writtenFiles += len(batch)
			mu.Unlock()
			return nil
		},
		ApplyCodeItemEmbeddingBatch: func(_ context.Context, batch []codeindex.ItemEmbeddingUpsert) error {
			mu.Lock()
			writtenAnchors += len(batch)
			mu.Unlock()
			return nil
		},
	})
	defer func() { _ = writeQueue.Close() }()

	c := newUnifiedStreamingCoordinator(ctx, cancel, syncer, nil)
	submitter := codeintel.NewAsyncCodeSemanticSubmitter(ctx, c, c.fail)
	c.embedCodePlan = func(embedCtx context.Context, plan embedindex.SyncPlan) error {
		items := make([]codeindex.ItemEmbeddingUpsert, plan.TaskCount())
		for i := range items {
			items[i] = codeindex.ItemEmbeddingUpsert{
				AnchorID:  codeindex.AnchorID(fmt.Sprintf("a-%d", i)),
				Hash:      "h",
				Embedding: embeddings.Embedding{1, 0, 0, 0},
			}
		}
		if err := writeQueue.SubmitCodeItemEmbeddingBatch(embedCtx, items); err != nil {
			return err
		}
		return writeQueue.FlushAndWait(embedCtx)
	}
	c.Start()

	// Mirror codeintel ingest workers: submit each work item to the async
	// semantic submitter and to the shared writer lane while backpressure
	// throttles the semantic side.
	const totalFiles = 24
	for i := range totalFiles {
		work := makeCodeWorkWithAnchors(fmt.Sprintf("pkg/w%02d.go", i), 8)
		require.NoError(t, submitter.SubmitCodeIndexWork(ctx, work))
		require.NoError(t, writeQueue.SubmitCodeIndexWork(ctx, work))
	}
	require.NoError(t, submitter.Close())
	require.NoError(t, writeQueue.FlushAndWait(ctx))
	require.NoError(t, c.CloseAndWait())
	require.NoError(t, writeQueue.FlushAndWait(ctx))

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, totalFiles, writtenFiles)
	require.Equal(t, totalFiles*8, writtenAnchors)
}
