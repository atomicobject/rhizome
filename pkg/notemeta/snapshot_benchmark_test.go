package notemeta

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

func BenchmarkEnsureIndexedCapture(b *testing.B) {
	for _, count := range []int{100, 1000, 10000} {
		for _, rebuild := range []bool{false, true} {
			mode := "noop"
			if rebuild {
				mode = "full"
			}
			b.Run(fmt.Sprintf("%d/direct/%s", count, mode), func(b *testing.B) {
				ctx := context.Background()
				root := b.TempDir()
				store, err := sqlitefixture.Open(filepath.Join(root, "intel.sqlite"))
				if err != nil {
					b.Fatal(err)
				}
				b.Cleanup(func() { _ = store.Close() })
				content := "# Note\n" + strings.Repeat("A paragraph of authored content.\n", 64)
				reader := &countingNoteReader{fakeNoteReader: fakeNoteReader{notes: make(map[string]string, count)}}
				for n := range count {
					path := fmt.Sprintf("n%05d.md", n)
					reader.notes[path] = content
				}
				vault := obsidian.VaultDefinition{Path: root}
				indexer := testIndexer(b)
				if _, err := indexer.EnsureIndexed(ctx, vault, reader, store); err != nil {
					b.Fatal(err)
				}
				reader.reset()
				b.ReportAllocs()
				iteration := 0
				for b.Loop() {
					if rebuild {
						changed := content + fmt.Sprintf("iteration %d\n", iteration)
						reader.notes["n00000.md"] = changed
						iteration++
					}
					result, err := indexer.EnsureIndexed(ctx, vault, reader, store)
					if err != nil {
						b.Fatal(err)
					}
					if result.Dirty != rebuild {
						b.Fatalf("dirty = %v, want %v", result.Dirty, rebuild)
					}
				}
				b.ReportMetric(float64(reader.reads.Load())/float64(b.N), "source-reads/op")
				b.ReportMetric(float64(reader.stats.Load())/float64(b.N), "stats/op")
				b.ReportMetric(float64(reader.lists.Load())/float64(b.N), "lists/op")
			})
		}
	}
}
