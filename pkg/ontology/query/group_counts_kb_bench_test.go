package query

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	codeanchorsqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

const kbOntologyDir = "../../app/cli/init/templates/starters/kb/module/ontology"

var kbGroupCountQueries = map[string]string{
	"kind_confidence":     `{ groupCounts(type: "Assertion", by: [{field: "kind"}, {field: "confidence"}]) { total truncated groups { values count } } }`,
	"concepts_tags_set":   `{ groupCounts(type: "Assertion", by: [{field: "memberConcepts", mode: SET}, {field: "tags", mode: SET}], first: 10000) { total truncated groups { values count } } }`,
	"month_tags_filtered": `{ groupCounts(type: "Assertion", by: [{field: "createdAt", bucket: MONTH}, {field: "tags"}], filters: [{field: "kind", op: in, values: ["risk", "decision"]}]) { total truncated groups { values count } } }`,
}

// buildKBGroupCountsEnv indexes n Assertion notes, n/250 concepts, and the
// real kb starter ontology. Kinds, confidences, domain tags, and concept
// links roughly follow SalesBridge: about half the claims link no concept,
// and concepts also link some claims back.
func buildKBGroupCountsEnv(tb testing.TB, n int) *queryTestEnv {
	tb.Helper()
	root := tb.TempDir()
	ontologyDir := filepath.Join(root, ".rhizome", "ontology")
	require.NoError(tb, os.MkdirAll(ontologyDir, 0o755))
	require.NoError(tb, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte("notes:\n  includes: [\"**/*.md\"]\n"), 0o644))
	files, err := filepath.Glob(filepath.Join(kbOntologyDir, "*.graphql"))
	require.NoError(tb, err)
	require.NotEmpty(tb, files)
	for _, file := range files {
		data, err := os.ReadFile(file)
		require.NoError(tb, err)
		require.NoError(tb, os.WriteFile(filepath.Join(ontologyDir, filepath.Base(file)), data, 0o644))
	}
	write := func(rel, body string) {
		full := filepath.Join(root, rel)
		require.NoError(tb, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(tb, os.WriteFile(full, []byte(body), 0o644))
	}
	concepts := max(n/250, 4)
	for i := range concepts {
		var links strings.Builder
		for j := range 5 {
			fmt.Fprintf(&links, "- [[assertions/a-%06d]]\n", (i*37+j*11)%n)
		}
		write(fmt.Sprintf("concepts/c-%04d.md", i), fmt.Sprintf("---\nid: c-%04d\nname: Concept %d\n---\n# Concept %d\n\n%s", i, i, i, links.String()))
	}
	kinds := []string{"fact", "risk", "decision", "requirement", "question"}
	confidences := []string{"high", "medium", "low", "speculative"}
	start := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	for i := range n {
		var body strings.Builder
		switch i % 20 {
		case 0, 1:
			fmt.Fprintf(&body, "Touches [[concepts/c-%04d]] and [[concepts/c-%04d]].\n", i%concepts, (i+3)%concepts)
		case 2, 3, 4, 5, 6, 7, 8, 9, 10:
			fmt.Fprintf(&body, "About [[concepts/c-%04d]].\n", i%concepts)
		}
		created := start.Add(time.Duration(i) * 18 * 30 * 24 * time.Hour / time.Duration(n))
		write(fmt.Sprintf("assertions/a-%06d.md", i), fmt.Sprintf("---\nid: a-%06d\nheadline: Claim %d\nkind: %s\nconfidence: %s\ncreatedAt: %s\ntags: [domain/d%d, topic/t%d]\n---\n%s",
			i, i, kinds[i%len(kinds)], confidences[(i/5)%len(confidences)], created.Format(time.RFC3339), i%8, i%13, body.String()))
	}

	schema, err := ontoschema.LoadSchema(root)
	require.NoError(tb, err)
	execSchema, err := BuildExecutableSchema(schema)
	require.NoError(tb, err)
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(tb, err)
	tb.Cleanup(func() { _ = store.Close() })
	noteMetadata := testkit.NoteMetadataIndexer(tb)
	noteFormats, err := noteMetadata.FormatRuntime()
	require.NoError(tb, err)
	vaultDef := obsidian.VaultDefinition{Root: root, Includes: []string{"**/*.md"}}
	ctx := context.Background()
	_, err = noteMetadata.EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
	require.NoError(tb, err)
	result, err := ontology.BuildIndexWithStore(ctx, noteMetadata, vaultDef, &obsidian.Note{}, store, schema, "kb-group-counts")
	require.NoError(tb, err)
	require.NoError(tb, store.ReplaceOntologySnapshot(ctx, codeanchorsqlite.OntologySnapshot{
		Assessments: result.AssessmentRows,
		NoteTypes:   result.NoteTypes,
		Edges:       result.Edges,
		SchemaState: codeanchorsqlite.OntologySchemaState{SchemaHash: schema.Hash, NotesHash: result.NotesHash, LoadedAt: 1, Ready: true, MaterializationVersion: ontology.OntologyMaterializationVersion},
	}))
	require.NoError(tb, store.ReplaceOntologyNodeReadModel(ctx, readmodel.NodeReadModel{NotePaths: result.NodePaths, Nodes: result.Nodes, FieldValues: result.NodeFieldValues}))
	return &queryTestEnv{includes: vaultDef.Includes, root: root, schema: schema, execSchema: execSchema, store: store, noteMetadata: noteMetadata, noteFormats: noteFormats}
}

func TestGroupCountsKBAssertions(t *testing.T) {
	env := buildKBGroupCountsEnv(t, 40)
	requireGroupCounts(t, env, `{ groupCounts(type: "Assertion", by: [{field: "kind"}], filters: [{field: "confidence", value: "high"}]) { total groups { values count } } }`,
		`{"data":{"groupCounts":{"total":10,"groups":[{"values":[["decision"]],"count":2},{"values":[["fact"]],"count":2},{"values":[["question"]],"count":2},{"values":[["requirement"]],"count":2},{"values":[["risk"]],"count":2}]}}}`)

	// a-000001 links c-0000 and c-0001, and c-0001 links it back; c-0001
	// also links a-000037, which links nothing; a-000015 has no concept.
	requireGroupCounts(t, env, `{ groupCounts(type: "Assertion", by: [{field: "memberConcepts", mode: SET}, {field: "tags", mode: SET}], filters: [{field: "kbId", op: in, values: ["a-000001", "a-000003", "a-000037", "a-000015"]}]) { total groups { values count } } }`,
		`{"data":{"groupCounts":{"total":4,"groups":[
			{"values":[[],["domain/d7","topic/t2"]],"count":1},
			{"values":[["concepts/c-0000.md","concepts/c-0001.md"],["domain/d1","topic/t1"]],"count":1},
			{"values":[["concepts/c-0001.md"],["domain/d5","topic/t11"]],"count":1},
			{"values":[["concepts/c-0003.md"],["domain/d3","topic/t3"]],"count":1}]}}}`)

	got, errs := groupCountsJSON(t, env, kbGroupCountQueries["month_tags_filtered"])
	require.Empty(t, errs)
	require.Contains(t, got, `"total":16`)
	require.Contains(t, got, `{"values":[["2025-06-01"],["domain/d1"]],"count":1}`)

	// createdAt is String in the kb ontology; range operators on strings are
	// not indexed, so the count refuses rather than going partial.
	_, errs = groupCountsJSON(t, env, `{ groupCounts(type: "Assertion", by: [{field: "kind"}], filters: [{field: "createdAt", op: gt, value: "2026-11-01"}]) { total } }`)
	require.Len(t, errs, 1)
	require.Contains(t, errs[0].Message, "filters [createdAt gt] cannot be evaluated from the index")
}

var kbGroupCountsBench struct {
	once sync.Once
	env  *queryTestEnv
}

// BenchmarkGroupCountsKB measures warm groupCounts reads over the kb
// Assertion type, 50,000 notes by default (RZM_GROUP_COUNTS_BENCH_N
// overrides). Building the index takes minutes.
func BenchmarkGroupCountsKB(b *testing.B) {
	n := 50000
	if raw := os.Getenv("RZM_GROUP_COUNTS_BENCH_N"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		require.NoError(b, err)
		n = parsed
	}
	kbGroupCountsBench.once.Do(func() {
		started := time.Now()
		kbGroupCountsBench.env = buildKBGroupCountsEnv(b, n)
		b.Logf("indexed %d assertions in %s", n, time.Since(started).Round(time.Second))
	})
	env := kbGroupCountsBench.env
	for _, name := range []string{"kind_confidence", "concepts_tags_set", "month_tags_filtered"} {
		b.Run(name, func(b *testing.B) {
			prepared, errs := Prepare(env.execSchema, kbGroupCountQueries[name])
			require.Empty(b, errs)
			deps := env.deps(nil)
			result := Execute(context.Background(), deps, env.schema, prepared)
			require.Empty(b, result.Errors)
			counts := result.Data["groupCounts"].(map[string]any)
			b.Logf("%s: total %d, %d groups, truncated %v", name, counts["total"], len(counts["groups"].([]any)), counts["truncated"])
			b.ResetTimer()
			for b.Loop() {
				if result := Execute(context.Background(), deps, env.schema, prepared); len(result.Errors) > 0 {
					b.Fatal(result.Errors)
				}
			}
		})
	}
}
