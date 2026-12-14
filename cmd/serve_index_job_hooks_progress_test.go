package cmd

import (
	"context"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit/lanetest"
	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/stretchr/testify/require"
)

func TestLaneProgressBarCarriesPipelineSegmentLabels(t *testing.T) {
	fake := lanetest.NewFake()
	handle, _, err := fake.Submit(context.Background(), lane.Request{Kind: lane.KindExplicitIndex, Run: func(ctx context.Context, _ *indexlock.Lease, p lane.Reporter) error {
		bar := &laneProgressBar{progress: p}
		bar.SetLabel("Early stage") // Before any Update: stored, not emitted yet.
		bar.Println("Indexing code")
		bar.Update(1, 4)
		bar.SetLabel("Flushing note ingest") // Label change after progress: emits immediately with (1, 4).
		bar.SetLabel("Flushing note ingest") // Identical label: no duplicate emission.
		bar.Update(3, 4)
		bar.SetLabel("   ")
		bar.Update(4, 4)
		return nil
	}})
	require.NoError(t, err)
	<-handle.Done()

	events, cancel := handle.Subscribe()
	defer cancel()
	type progressSample struct {
		label string
		done  int64
		total int64
	}
	var got []progressSample
	for e := range events {
		if e.Type == lane.EventProgress {
			got = append(got, progressSample{label: e.Label, done: e.Done, total: e.Total})
		}
	}
	require.Equal(t, []progressSample{
		{label: "Indexing code", done: 1, total: 4},
		{label: "Flushing note ingest", done: 1, total: 4},
		{label: "Flushing note ingest", done: 3, total: 4},
		{label: "Flushing note ingest", done: 4, total: 4},
	}, got)
}

func TestLaneProgressBarSetLabelAndUpdateEmitsSingleCombinedSegment(t *testing.T) {
	fake := lanetest.NewFake()
	handle, _, err := fake.Submit(context.Background(), lane.Request{Kind: lane.KindExplicitIndex, Run: func(ctx context.Context, _ *indexlock.Lease, p lane.Reporter) error {
		bar := &laneProgressBar{progress: p}
		bar.SetLabelAndUpdate("Indexing code", 0, 1000)
		bar.SetLabelAndUpdate("Finalizing metadata", 989, 1000)
		bar.SetLabelAndUpdate("Index complete", 1000, 1000)
		return nil
	}})
	require.NoError(t, err)
	<-handle.Done()

	events, cancel := handle.Subscribe()
	defer cancel()
	type progressSample struct {
		label string
		done  int64
		total int64
	}
	var got []progressSample
	for e := range events {
		if e.Type == lane.EventProgress {
			got = append(got, progressSample{label: e.Label, done: e.Done, total: e.Total})
		}
	}
	require.Equal(t, []progressSample{
		{label: "Indexing code", done: 0, total: 1000},
		{label: "Finalizing metadata", done: 989, total: 1000},
		{label: "Index complete", done: 1000, total: 1000},
	}, got)
}
