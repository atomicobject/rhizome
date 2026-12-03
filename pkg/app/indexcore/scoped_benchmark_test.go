package indexcore_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/stretchr/testify/require"
)

func BenchmarkScopedPublicationWithBacklinks(b *testing.B) {
	f := newFixture(b)
	write := func(path, body string) {
		b.Helper()
		require.NoError(b, os.WriteFile(filepath.Join(f.root, path), []byte(body), 0600))
	}
	write("notes/source.md", "# Source\n")
	for i := range 120 {
		write(fmt.Sprintf("notes/parent-%d.md", i), fmt.Sprintf("# Parent %d\nSee [[target]].\n", i))
		for j := range 4 {
			write(fmt.Sprintf("notes/leaf-%d-%d.md", i, j), fmt.Sprintf("# Leaf\nSee [[parent-%d]].\n", i))
		}
	}
	ctx := context.Background()
	discovery, err := indexcore.Discover(ctx, f.request, f.store)
	require.NoError(b, err)
	_, err = indexcore.Publish(ctx, f.lease, f.request, discovery, f.service, f.store, f.writer, indexcore.PublishOptions{})
	require.NoError(b, err)

	scoped := f.request
	scoped.Paths = []paths.RelPath{"notes/target.md"}
	var candidates, considered, assessed int64
	b.ResetTimer()
	for i := range b.N {
		b.StopTimer()
		write("notes/target.md", fmt.Sprintf("# Target\nEdit %d. See [[source]].\n", i))
		collector := indexingperf.New()
		traced := indexingperf.WithCollector(ctx, collector)
		b.StartTimer()
		discovery, err := indexcore.Discover(traced, scoped, f.store)
		require.NoError(b, err)
		result, err := indexcore.Publish(traced, f.lease, scoped, discovery, f.service, f.store, f.writer, indexcore.PublishOptions{})
		require.NoError(b, err)
		b.StopTimer()
		require.False(b, result.FullDiscovery)
		require.Contains(b, result.Notes.ChangedPaths, "notes/target.md")
		require.Positive(b, result.Ontology.Assessed)
		for _, counter := range collector.Snapshot().Counters {
			if counter.Name == string(indexingperf.StructuralNoteCandidates) {
				candidates += counter.Total
			}
		}
		considered += int64(result.Ontology.Considered)
		assessed += int64(result.Ontology.Assessed)
	}
	b.ReportMetric(float64(candidates)/float64(b.N), "note-candidates/op")
	b.ReportMetric(float64(considered)/float64(b.N), "ontology-considered/op")
	b.ReportMetric(float64(assessed)/float64(b.N), "ontology-assessed/op")
}
