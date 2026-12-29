package indexing

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	graphindex "github.com/atomicobject/rhizome/pkg/graph/index"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/search"
	"github.com/atomicobject/rhizome/pkg/search/knowledge"
	"github.com/atomicobject/rhizome/pkg/search/retrieval"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func setupPlainNoteGraphVault(t *testing.T, noteCount int) (string, UnifiedOptions) {
	t.Helper()
	root := t.TempDir()
	writeTouchParityNote(t, root, ".rhizome/config.yml", "notes:\n  includes: [\"notes/*.md\"]\ncode:\n  enabled: false\nnoteEmbeddings:\n  enabled: false\ncodeEmbeddings:\n  enabled: false\n")
	for i := 0; i < noteCount; i++ {
		writeTouchParityNote(t, root, fmt.Sprintf("notes/n%03d.md", i),
			fmt.Sprintf("# Note %03d\n\nLinks: [[n%03d]] and [[n%03d]].\n\nInitial prose.\n", i, (i+1)%noteCount, (i+2)%noteCount))
	}
	def, err := repoconfig.LoadDefinitionFromPath(root)
	require.NoError(t, err)
	return root, UnifiedOptions{VaultPath: root, VaultDef: def, NoteMetadata: testkit.NoteMetadataIndexer(t), SkipConfigPersistence: true}
}

func runUnifiedAndCountComputeGraph(t *testing.T, ctx context.Context, opts UnifiedOptions) int64 {
	t.Helper()
	collector := indexingperf.New()
	require.NoError(t, runUnifiedCoreForTest(t, indexingperf.WithCollector(ctx, collector), opts))
	var spans int64
	for _, s := range collector.Snapshot().Spans {
		if s.Name == "compute_graph" {
			spans += s.Count
		}
	}
	return spans
}

func requireScoresMatchComputed(t *testing.T, ctx context.Context, root string, store *semdb.Store) []semdb.GraphDocScore {
	t.Helper()
	want, err := graphindex.ComputeDerivedScores(ctx, store, graphindex.DocScoresOptions{VaultRoot: root})
	require.NoError(t, err)
	got, err := store.GraphDocScores(ctx)
	require.NoError(t, err)
	require.Len(t, got, len(want.Documents))
	for i, w := range want.Documents {
		require.Equal(t, w.DocPath, got[i].DocPath)
		require.Equal(t, w.DocType, got[i].DocType)
		require.Equal(t, w.Community, got[i].Community)
		require.Equal(t, w.Inbound, got[i].Inbound)
		require.Equal(t, w.Outbound, got[i].Outbound)
		require.InDelta(t, w.Hub, got[i].Hub, 1e-12)
		require.InDelta(t, w.Authority, got[i].Authority, 1e-12)
	}
	summary, err := store.AnchorScoresSummary(ctx)
	require.NoError(t, err)
	require.Equal(t, len(want.Anchors), summary.Count)
	return got
}

func TestRunUnifiedCore_RepeatedProseEditsReuseGraphScoresWithExactParity(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const n = 10
	root, opts := setupPlainNoteGraphVault(t, n)

	require.Equal(t, int64(1), runUnifiedAndCountComputeGraph(t, ctx, opts))
	store := openTouchParityStore(t, root)
	initial, err := store.GraphDocScores(ctx)
	require.NoError(t, err)
	require.Len(t, initial, n)

	for _, stmt := range []string{
		`CREATE TABLE test_audit (op TEXT NOT NULL)`,
		`CREATE TRIGGER test_doc_ins AFTER INSERT ON graph_doc_scores BEGIN INSERT INTO test_audit VALUES ('doc:ins'); END`,
		`CREATE TRIGGER test_doc_del AFTER DELETE ON graph_doc_scores BEGIN INSERT INTO test_audit VALUES ('doc:del'); END`,
		`CREATE TRIGGER test_doc_upd AFTER UPDATE ON graph_doc_scores BEGIN INSERT INTO test_audit VALUES ('doc:upd'); END`,
		`CREATE TRIGGER test_anc_ins AFTER INSERT ON graph_anchor_scores BEGIN INSERT INTO test_audit VALUES ('anc:ins'); END`,
	} {
		_, err := store.DB().ExecContext(ctx, stmt)
		require.NoError(t, err)
	}

	for pass, edited := range [][]int{{0, 1}, {4, 5}} {
		_, err := store.DB().ExecContext(ctx, `DELETE FROM test_audit`)
		require.NoError(t, err)
		for _, idx := range edited {
			writeTouchParityNote(t, root, fmt.Sprintf("notes/n%03d.md", idx),
				fmt.Sprintf("# Note %03d\n\nLinks: [[n%03d]] and [[n%03d]].\n\nPass %d.\n", idx, (idx+1)%n, (idx+2)%n, pass))
		}
		require.Zero(t, runUnifiedAndCountComputeGraph(t, ctx, opts))
		counts := map[string]int{}
		rows, err := store.DB().QueryContext(ctx, `SELECT op, COUNT(*) FROM test_audit GROUP BY op`)
		require.NoError(t, err)
		for rows.Next() {
			var op string
			var cnt int
			require.NoError(t, rows.Scan(&op, &cnt))
			counts[op] = cnt
		}
		require.NoError(t, rows.Err())
		require.NoError(t, rows.Close())
		require.Equal(t, map[string]int{"doc:del": len(edited), "doc:ins": len(edited)}, counts)

		after, err := store.GraphDocScores(ctx)
		require.NoError(t, err)
		require.Equal(t, initial, after)
		requireScoresMatchComputed(t, ctx, root, store)
		pending, err := store.HasDerivedWork(ctx, anchors.DerivedGraph)
		require.NoError(t, err)
		require.False(t, pending)
	}
}

func TestRunUnifiedCore_GraphReuseFailsClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	edit := func(t *testing.T, root, s string) {
		writeTouchParityNote(t, root, "notes/n000.md", "# Note 000\n\nLinks: [[n001]] and [[n002]].\n\n"+s+"\n")
	}
	cases := []struct {
		name           string
		setup          func(t *testing.T, root string, st *semdb.Store, o *UnifiedOptions) context.Context
		expectReusedOk bool
		expectCleared  bool
	}{
		{"unready_metadata_state_recovery", func(t *testing.T, root string, st *semdb.Store, _ *UnifiedOptions) context.Context {
			_, err := st.DB().ExecContext(ctx, `UPDATE note_metadata_state SET ready = 0`)
			require.NoError(t, err)
			edit(t, root, "unready recovery")
			return ctx
		}, true, false},
		{"same_count_edge_rewire", func(t *testing.T, root string, _ *semdb.Store, _ *UnifiedOptions) context.Context {
			writeTouchParityNote(t, root, "notes/n000.md", "# Note 000\n\nLinks: [[n003]] and [[n004]].\n\nRewired.\n")
			return ctx
		}, true, false},
		{"external_score_mutation", func(t *testing.T, root string, st *semdb.Store, _ *UnifiedOptions) context.Context {
			_, err := st.DB().ExecContext(ctx, `UPDATE graph_doc_scores SET authority=999 WHERE doc_path='notes/n005.md'`)
			require.NoError(t, err)
			edit(t, root, "score edit")
			return ctx
		}, false, false},
		{"missing_cache", func(t *testing.T, root string, st *semdb.Store, _ *UnifiedOptions) context.Context {
			require.NoError(t, st.ClearGraphScoreReuseState(ctx))
			edit(t, root, "cache clear")
			return ctx
		}, false, false},
		{"preexisting_graph_debt", func(t *testing.T, root string, st *semdb.Store, _ *UnifiedOptions) context.Context {
			work, err := st.MarkDerivedDirty(ctx, []anchors.DerivedScope{{Kind: anchors.DerivedGraph}})
			require.NoError(t, err)
			require.NoError(t, st.ActivateDerivedWork(ctx, work))
			require.NoError(t, st.RetryDerivedWork(ctx, work[0], time.Now().Add(time.Hour), true))
			edit(t, root, "debt")
			return ctx
		}, false, false},
		{"empty_note_sections", func(t *testing.T, root string, _ *semdb.Store, _ *UnifiedOptions) context.Context {
			writeTouchParityNote(t, root, "notes/n000.md", "")
			return ctx
		}, false, false},
		{"code_domain", func(t *testing.T, root string, _ *semdb.Store, o *UnifiedOptions) context.Context {
			writeTouchParityNote(t, root, "src/app.go", "package app\nfunc Run() int { return helper() }\nfunc helper() int { return 1 }\n")
			require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte("notes:\n  includes: [\"notes/*.md\"]\ncode:\n  enabled: true\n  goRoots: [src]\nnoteEmbeddings:\n  enabled: false\ncodeEmbeddings:\n  enabled: false\n"), 0o600))
			def, err := repoconfig.LoadDefinitionFromPath(root)
			require.NoError(t, err)
			o.VaultDef = def
			return ctx
		}, false, true},
		{"ontology_domain", func(t *testing.T, root string, _ *semdb.Store, _ *UnifiedOptions) context.Context {
			writeTouchParityNote(t, root, ".rhizome/ontology/schema.graphql", "type NoteDoc @node(paths: [\"notes/*.md\"]) { title: String }\n")
			return ctx
		}, false, true},
		{"boot_catchup", func(t *testing.T, root string, _ *semdb.Store, o *UnifiedOptions) context.Context {
			o.AutomaticBootCatchUp = true
			edit(t, root, "boot")
			return ctx
		}, false, false},
		{"force_reindex", func(t *testing.T, root string, _ *semdb.Store, _ *UnifiedOptions) context.Context {
			edit(t, root, "force")
			return anchors.WithForceReindex(ctx)
		}, false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, opts := setupPlainNoteGraphVault(t, 8)
			require.Equal(t, int64(1), runUnifiedAndCountComputeGraph(t, ctx, opts))
			store := openTouchParityStore(t, root)

			runCtx := tc.setup(t, root, store, &opts)
			require.Equal(t, int64(1), runUnifiedAndCountComputeGraph(t, runCtx, opts))
			requireScoresMatchComputed(t, ctx, root, store)
			pending, err := store.HasDerivedWork(ctx, anchors.DerivedGraph)
			require.NoError(t, err)
			require.False(t, pending)

			if tc.expectCleared {
				_, ok, err := store.GetGraphScoreReuseState(ctx)
				require.NoError(t, err)
				require.False(t, ok)
			}
			if tc.expectReusedOk {
				writeTouchParityNote(t, root, "notes/n001.md", "# Note 001\n\nLinks: [[n002]] and [[n003]].\n\nFollow-up.\n")
				require.Zero(t, runUnifiedAndCountComputeGraph(t, ctx, opts))
				requireScoresMatchComputed(t, ctx, root, store)
			}
		})
	}
}

func TestGraphReuseRestoreFailureLeavesGraphDebt(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root, opts := setupPlainNoteGraphVault(t, 8)
	runUnifiedAndCountComputeGraph(t, ctx, opts)
	st := openTouchParityStore(t, root)
	_, err := st.DB().ExecContext(ctx, `CREATE TRIGGER fail_restore BEFORE INSERT ON graph_doc_scores
        WHEN EXISTS (SELECT 1 FROM graph_doc_scores WHERE doc_path='notes/n007.md')
        BEGIN SELECT RAISE(ABORT, 'failed graph restore'); END`)
	require.NoError(t, err)
	writeTouchParityNote(t, root, "notes/n000.md", "# Note 000\n\nLinks: [[n001]] and [[n002]].\n\nNew prose.\n")
	require.ErrorContains(t, runUnifiedCoreForTest(t, ctx, opts), "failed graph restore")
	pending, err := st.HasDerivedWork(ctx, anchors.DerivedGraph)
	require.NoError(t, err)
	require.True(t, pending)

	_, err = st.DB().ExecContext(ctx, "DROP TRIGGER fail_restore")
	require.NoError(t, err)
	require.Equal(t, int64(1), runUnifiedAndCountComputeGraph(t, ctx, opts))
	requireScoresMatchComputed(t, ctx, root, st)
	pending, err = st.HasDerivedWork(ctx, anchors.DerivedGraph)
	require.NoError(t, err)
	require.False(t, pending)
}

func TestGraphReuseKeepsSeededSearchOnPublishedScores(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root, opts := setupPlainNoteGraphVault(t, 8)
	runUnifiedAndCountComputeGraph(t, ctx, opts)
	st := openTouchParityStore(t, root)
	// Force the next publication beyond the old score timestamps without sleeping.
	_, err := st.DB().ExecContext(ctx, `UPDATE note_metadata_state SET loaded_at =
        (SELECT MAX(updated_at) + 10 FROM graph_doc_scores) * 1000000000`)
	require.NoError(t, err)
	writeTouchParityNote(t, root, "notes/n000.md", "# Note 000\n\nLinks: [[n001]] and [[n002]].\n\nNew prose.\n")
	require.Zero(t, runUnifiedAndCountComputeGraph(t, ctx, opts))
	r := &retrieval.GraphRetriever{Store: st, VaultDef: opts.VaultDef, SourcePolicy: retrieval.GraphSourceIndexedOnly}
	usedScores := func() bool {
		timings := &search.Timings{}
		got, err := r.Retrieve(search.WithTimings(ctx, timings), search.QuerySpec{
			Seeds:  []knowledge.Handle{knowledge.NoteHandle("notes/n000.md")},
			Intent: search.IntentRelatedToSeed,
		})
		require.NoError(t, err)
		require.NotEmpty(t, got)
		for _, event := range timings.Snapshot() {
			if event.Name == "graph.store.seed_scores" {
				return true
			}
		}
		return false
	}
	require.True(t, usedScores())
	_, err = st.DB().ExecContext(ctx, `UPDATE note_metadata_state SET loaded_at=loaded_at+1`)
	require.NoError(t, err)
	require.False(t, usedScores())
	_, err = st.DB().ExecContext(ctx, `UPDATE note_metadata_state SET loaded_at=loaded_at-1`)
	require.NoError(t, err)
	require.True(t, usedScores())
	_, err = st.DB().ExecContext(ctx, `DELETE FROM graph_doc_scores WHERE doc_path='notes/n007.md'`)
	require.NoError(t, err)
	require.False(t, usedScores())
}
