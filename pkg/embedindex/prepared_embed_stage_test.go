package embedindex

import (
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/stretchr/testify/require"
)

func TestPreparationStopsOneWaveAheadAndRefillsEverySlot(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		texts, bytes int
	}{
		{"text limit", 4, 1024}, {"byte limit", 64, 16},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const slots, count = 3, 120
				permits := make(chan struct{})
				provider := &defaultingProvider{permit: permits}
				opts := EmbedPackerOptions{MaxTexts: tc.texts, MaxBytes: tc.bytes, FlushOnSubmit: true}
				stage := newNoteEmbeddingPipelineWithNode(t.Context(), provider, nil, slots, nil, opts)
				var sent, completed atomic.Int32
				done := make(chan error, 1)
				go func() {
					done <- stage.run(func(owner *notePipelineOwner) error {
						completed.Add(1)
						return nil
					})
				}()
				go func() {
					defer close(stage.preparedCh)
					for i := range count {
						stage.preparedCh <- &notePreparedTask{task: noteTask{id: embeddings.NoteID(fmt.Sprint(i)), payload: noteTaskPayload{
							embedTexts: []string{"text"}, embedChunks: make([]embeddings.ChunkInput, 1),
						}}}
						sent.Add(1)
					}
				}()
				synctest.Wait()
				first := sent.Load()
				batches := provider.BatchSizes()
				permits <- struct{}{}
				synctest.Wait()
				next := sent.Load()
				refilled := provider.BatchSizes()
				close(permits)
				require.NoError(t, <-done)
				require.Equal(t, []int{4, 4, 4}, batches)
				require.Equal(t, []int{4, 4, 4, 4}, refilled)
				require.EqualValues(t, 24, first)
				require.EqualValues(t, 28, next)
				require.EqualValues(t, count, completed.Load())
			})
		})
	}
}
