package embedindex

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/stretchr/testify/require"
)

// A cancelled submitter's queued texts are never sent, while a batch already
// at the provider still delivers its vectors to its cancelled submitter.
func TestSharedEmbeddingNodeDropsCancelledQueuedTextsAndDeliversInFlight(t *testing.T) {
	t.Parallel()

	collector := indexingperf.New()
	ctx := indexingperf.WithCollector(context.Background(), collector)
	release := make(chan struct{})
	var releaseOnce sync.Once
	prov := &defaultingProvider{batchSize: 1000, maxConcurrency: 1, started: make(chan int, 4), block: release}
	node := NewSharedEmbeddingNode(ctx, prov, 1, nil, EmbedPackerOptions{MinTexts: 1, MaxTexts: 8, MaxBytes: 1 << 20, MaxWait: time.Hour})
	defer func() {
		releaseOnce.Do(func() { close(release) })
		node.Close()
	}()

	type result struct {
		n   int
		err error
	}
	submit := func(ctx context.Context, texts ...string) <-chan result {
		out := make(chan result, 1)
		go func() {
			vecs, err := node.Submit(ctx, "embed_ontology_nodes", texts)
			out <- result{len(vecs), err}
		}()
		return out
	}

	inFlightCtx, cancelInFlight := context.WithCancel(ctx)
	defer cancelInFlight()
	inFlight := submit(inFlightCtx, "paid")
	require.Equal(t, 1, <-prov.started)

	queuedCtx, cancelQueued := context.WithCancel(ctx)
	defer cancelQueued()
	queued := submit(queuedCtx, "queued-1", "queued-2")
	require.Eventually(t, func() bool {
		return strings.Contains(collector.RenderSummary(), "ready_depth_peak=2")
	}, time.Second, time.Millisecond)

	cancelQueued()
	select {
	case got := <-queued:
		require.ErrorIs(t, got.err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("a cancelled queued request must return without waiting for a provider slot")
	}

	cancelInFlight()
	select {
	case got := <-inFlight:
		t.Fatalf("an in-flight request returned before its batch finished: %+v", got)
	case <-time.After(50 * time.Millisecond):
	}
	releaseOnce.Do(func() { close(release) })
	got := <-inFlight
	require.NoError(t, got.err)
	require.Equal(t, 1, got.n)

	node.Close()
	require.Equal(t, []int{1}, prov.BatchSizes(), "cancelled queued texts must not reach the provider")
}

// Another lane can hold the shared provider gate; a batch whose request was
// cancelled while it waited for the gate is not sent.
func TestSharedEmbeddingNodeDropsBatchCancelledWhileWaitingForGate(t *testing.T) {
	t.Parallel()

	collector := indexingperf.New()
	ctx := indexingperf.WithCollector(context.Background(), collector)
	gate := make(chan struct{}, 1)
	gate <- struct{}{} // another lane holds the gate
	prov := &defaultingProvider{batchSize: 1000, maxConcurrency: 1, started: make(chan int, 4)}
	node := NewSharedEmbeddingNode(ctx, prov, 1, gate, EmbedPackerOptions{MinTexts: 1, MaxTexts: 8, MaxBytes: 1 << 20, MaxWait: time.Millisecond})
	defer node.Close()

	reqCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		_, err := node.Submit(reqCtx, "embed_ontology_nodes", []string{"waiting"})
		done <- err
	}()
	require.Eventually(t, func() bool {
		for _, sample := range collector.Snapshot().Samples {
			if sample.Name == string(indexingperf.ProviderBatchTexts) && sample.Count == 1 {
				return true
			}
		}
		return false
	}, time.Second, time.Millisecond)
	cancel()
	<-gate // the other lane releases the gate
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled request did not return")
	}
	node.Close()
	require.Empty(t, prov.BatchSizes(), "a batch cancelled while waiting for the gate must not reach the provider")
}

// A cold ontology pass with many slices must not start a goroutine per slice
// while the shared node is busy.
// Kept serial because it measures process-wide runtime.NumGoroutine().
func TestOntologyComputeDerivedBoundsSliceGoroutines(t *testing.T) {
	release := make(chan struct{})
	prov := &defaultingProvider{batchSize: 1000, maxConcurrency: 1, started: make(chan int, 1024), block: release}
	node := NewSharedEmbeddingNode(context.Background(), prov, 1, nil, EmbedPackerOptions{MinTexts: 1, MaxTexts: 64, MaxBytes: 1 << 20, MaxWait: time.Millisecond})
	defer node.Close()

	const slices, textsPerSlice = 100, 256
	plan := OntologyDerivedPlan{textHashes: map[string]string{}}
	for i := range slices * textsPerSlice {
		id := fmt.Sprintf("chunk-%d", i)
		plan.ids = append(plan.ids, id)
		plan.texts = append(plan.texts, id)
	}
	before := runtime.NumGoroutine()
	done := make(chan error, 1)
	go func() {
		_, err := OntologyNodeSyncer{EmbeddingNode: node}.ComputeDerived(context.Background(), plan)
		done <- err
	}()
	<-prov.started
	time.Sleep(50 * time.Millisecond)
	grown := runtime.NumGoroutine() - before
	close(release)
	require.NoError(t, <-done)
	require.Less(t, grown, prov.maxConcurrency+16, "slice goroutines must stay bounded while the node is busy")
}

func TestSharedNodeBoundsReadyWorkAcrossSubmitters(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		permits := make(chan struct{})
		provider := &defaultingProvider{permit: permits}
		collector := indexingperf.New()
		ctx := indexingperf.WithCollector(t.Context(), collector)
		node := NewSharedEmbeddingNode(ctx, provider, 2, nil, EmbedPackerOptions{MaxTexts: 2, FlushOnSubmit: true})
		const submissions = 20
		done := make(chan error, submissions)
		for i := range submissions {
			go func() {
				_, err := node.Submit(ctx, "embed_code", numberedTexts(fmt.Sprint(i), 2))
				done <- err
			}()
		}
		synctest.Wait()
		snapshot := collector.Snapshot()
		batches := provider.BatchSizes()
		blocked, cancel := context.WithCancel(ctx)
		cancelled := make(chan error, 1)
		go func() {
			_, err := node.Submit(blocked, "embed_notes", []string{"cancelled"})
			cancelled <- err
		}()
		synctest.Wait()
		cancel()
		err := <-cancelled
		permits <- struct{}{}
		synctest.Wait()
		refilled := provider.BatchSizes()
		close(permits)
		for range submissions {
			require.NoError(t, <-done)
		}
		node.Close()
		require.ErrorIs(t, err, context.Canceled)
		require.Equal(t, []int{2, 2}, batches)
		require.Equal(t, []int{2, 2, 2}, refilled)
		require.Len(t, provider.BatchSizes(), submissions)
		for _, g := range snapshot.Gauges {
			if g.Name == string(indexingperf.EmbedReadyDepth) {
				require.EqualValues(t, 4, g.Peak)
				return
			}
		}
		t.Fatal("missing shared ready depth")
	})
}

func TestOntologyFeedsEveryConfiguredProviderSlot(t *testing.T) {
	t.Parallel()
	const slots = 12
	for _, tc := range []struct {
		name        string
		limit, want int
	}{
		{"shared provider", 0, slots},
		{"explicit lower limit", 3, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				release := make(chan struct{})
				provider := &defaultingProvider{block: release, batchSize: 2, maxConcurrency: slots}
				node := NewSharedEmbeddingNode(t.Context(), provider, slots, nil, EmbedPackerOptions{MaxTexts: 2})
				defer node.Close()
				syncer := OntologyNodeSyncer{Provider: provider, EmbeddingNode: node, MaxConcurrent: tc.limit}
				plan := OntologyDerivedPlan{texts: numberedTexts("chunk", slots*4)}
				done := make(chan error, 1)
				go func() {
					_, err := syncer.ComputeDerived(t.Context(), plan)
					done <- err
				}()
				synctest.Wait()
				started := len(provider.BatchSizes())
				close(release)
				require.NoError(t, <-done)
				require.Equal(t, tc.want, started)
				require.Len(t, provider.BatchSizes(), slots*2)
			})
		})
	}
}

func TestSharedNodeCloseReleasesBlockedSubmittersAndDrainsAcceptedWork(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		provider := &defaultingProvider{block: release}
		node := NewSharedEmbeddingNode(t.Context(), provider, 1, nil, EmbedPackerOptions{MaxTexts: 1})
		submit := func(text string) <-chan error {
			done := make(chan error, 1)
			go func() {
				_, err := node.Submit(t.Context(), "embed_code", []string{text})
				done <- err
			}()
			synctest.Wait()
			return done
		}
		active := submit("active")
		ready := submit("ready")
		blocked := submit("blocked")
		go node.Close()
		synctest.Wait()
		rejected := len(blocked)
		close(release)
		require.NoError(t, <-active)
		require.NoError(t, <-ready)
		require.Equal(t, 1, rejected)
		require.ErrorContains(t, <-blocked, "closed")
		node.Close()
		require.Equal(t, []int{1, 1}, provider.BatchSizes())
	})
}
