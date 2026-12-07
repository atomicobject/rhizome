package query

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

// BenchmarkSimilarNodes measures warm similarNodes reads over stored
// 1024-dimension vectors, through Prepare and Execute (store reads included).
// SPEC-0146 budgets: under 100 ms for a 300-node complete matrix (44,850
// pairs) and under 150 ms for 1,000 seeds against 50 group centroids.
//
//	go test -tags fts5 ./pkg/ontology/query -run '^$' -bench BenchmarkSimilarNodes -benchtime 20x
func BenchmarkSimilarNodes(b *testing.B) {
	root := b.TempDir()
	dir := filepath.Join(root, ".rhizome", "ontology")
	require.NoError(b, os.MkdirAll(dir, 0o755))
	require.NoError(b, os.WriteFile(filepath.Join(dir, "schema.graphql"), []byte(`type Claim @node(paths: ["claims/*.md"]) { kind: String }`), 0o644))
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(b, err)
	execSchema, err := BuildExecutableSchema(schema)
	require.NoError(b, err)
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(b, err)
	b.Cleanup(func() { _ = store.Close() })

	const nodes, dims = 1000, 1024
	rng := rand.New(rand.NewPCG(1, 2))
	ids := make([]string, nodes)
	seedOntologyNodeVectors(b, store, "bench", "m", func(yield func(nodeID, notePath string, vec []float32)) {
		for i := range ids {
			ids[i] = fmt.Sprintf("node-%04d", i)
			vec := make([]float32, dims)
			for d := range vec {
				vec[d] = float32(rng.NormFloat64())
			}
			yield(ids[i], fmt.Sprintf("claims/%04d.md", i), vec)
		}
	})
	quote := func(ids []string) string { return `["` + strings.Join(ids, `", "`) + `"]` }
	var groups []string
	for g := range 50 {
		groups = append(groups, fmt.Sprintf(`{label: "g%02d", memberNodeIds: %s}`, g, quote(ids[g*20:g*20+20])))
	}
	cases := []struct{ name, query string }{
		{"matrix_300", `{ similarNodes(seedNodeIds: ` + quote(ids[:300]) + `, topK: 300, first: 50000) { truncated matches { seedNodeId targetNodeId score } } }`},
		{"seeds_1000_groups_50", `{ similarNodes(seedNodeIds: ` + quote(ids) + `, groups: [` + strings.Join(groups, ", ") + `], topK: 5, first: 5000) { truncated matches { seedNodeId groupLabel score margin } } }`},
	}
	deps := Deps{Store: store, NoteReader: &obsidian.Note{}}
	for _, tc := range cases {
		prepared, errs := Prepare(execSchema, tc.query)
		require.Empty(b, errs)
		b.Run(tc.name, func(b *testing.B) {
			for b.Loop() {
				result := Execute(context.Background(), deps, schema, prepared)
				if len(result.Errors) > 0 {
					b.Fatal(result.Errors)
				}
				if result.Data["similarNodes"].(map[string]any)["truncated"] != false {
					b.Fatal("truncated")
				}
			}
		})
	}
}
