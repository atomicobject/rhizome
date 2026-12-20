package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	"github.com/atomicobject/rhizome/pkg/app/indexing"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestLiveRestartWithPendingReadyTicketsAndUnavailableProviderProjectsZeroNotes(t *testing.T) {
	// Calls installCountingLiveNoteRuntime, which swaps package-global newLiveNoteRuntime.
	for _, tc := range []struct {
		name                   string
		explicitCodeEmbeddings bool
	}{
		{name: "explicit_code_embeddings", explicitCodeEmbeddings: true},
		{name: "inherited_code_embeddings", explicitCodeEmbeddings: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testLiveRestartWithPendingReadyTicketsAndUnavailableProvider(t, tc.explicitCodeEmbeddings)
		})
	}
}

func testLiveRestartWithPendingReadyTicketsAndUnavailableProvider(t *testing.T, explicitCodeEmbeddings bool) {
	isolatedEnv := vaultconfig.Env{
		HomeDir:   t.TempDir(),
		ConfigDir: t.TempDir(),
		LookupEnv: func(string) (string, bool) { return "", false },
	}
	baseCtx := vaultconfig.WithEnv(t.Context(), isolatedEnv)

	root := t.TempDir()
	configYAML := `notes:
  includes:
    - "notes/**/*.md"
  links: both
code:
  enabled: true
  goRoots:
    - src
noteEmbeddings:
  enabled: true
  provider: openai
  model: text-embedding-3-small
  dimensions: 8
`
	if explicitCodeEmbeddings {
		configYAML += `codeEmbeddings:
  enabled: true
  provider: openai
  model: text-embedding-3-small
  dimensions: 8
`
	}
	files := map[string]string{
		".rhizome/config.yml": configYAML,
		".rhizome/ontology/schema.graphql": `type Project @node(paths: ["notes/*.md"]) {
  name: String!
}
`,
		"notes/alpha.md": "---\ntype: Project\nname: Alpha\n---\n# Alpha\nBody for alpha.\n",
		"notes/beta.md":  "---\ntype: Project\nname: Beta\n---\n# Beta\nBody for beta.\n",
		"src/app.go":     "package app\n\n// Run starts the service.\nfunc Run() int { return 1 }\n",
	}
	for rel, content := range files {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(content), 0o600))
	}

	startServeRuntime := func(t *testing.T, collector *indexingperf.Collector) (*LiveRuntime, chan error) {
		t.Helper()
		bootDone := make(chan error, 1)
		var rtPtr atomic.Pointer[LiveRuntime]
		rt, err := NewLiveRuntime(baseCtx, LiveOptions{
			VaultName:           root,
			DisableWatchHub:     true,
			DisableSessionStore: true,
			watcherTickInterval: 40 * time.Millisecond,
			BackgroundIndexer: func(ctx context.Context, noteMeta notemeta.Indexer, vaultPath string, vaultDef obsidian.VaultDefinition, _ bool) error {
				var runtime *LiveRuntime
				for runtime == nil {
					runtime = rtPtr.Load()
					if runtime == nil {
						time.Sleep(5 * time.Millisecond)
					}
				}
				cfg := runtime.Configuration()
				h, _, submitErr := runtime.Lane().Submit(ctx, lane.Request{
					Kind: lane.KindBootCatchUp,
					Run: func(jobCtx context.Context, lease *indexlock.Lease, _ lane.Reporter) error {
						runCtx := vaultconfig.WithEnv(jobCtx, isolatedEnv)
						if collector != nil {
							runCtx = indexingperf.WithCollector(runCtx, collector)
						}
						return indexing.RunUnifiedCore(runCtx, lease, indexing.UnifiedOptions{
							VaultPath:             vaultPath,
							VaultDef:              vaultDef,
							Config:                &cfg,
							NoteMetadata:          noteMeta,
							SkipConfigPersistence: true,
							AutomaticBootCatchUp:  true,
						})
					},
				})
				if submitErr != nil {
					bootDone <- submitErr
					return submitErr
				}
				<-h.Done()
				bootDone <- h.Err()
				return h.Err()
			},
		})
		require.NoError(t, err)
		rtPtr.Store(rt)
		return rt, bootDone
	}

	// Start 1: indexes structure with unavailable provider and leaves ready=1
	// notes, ontology, and code derived tickets parked (not acknowledged).
	rt1, bootDone1 := startServeRuntime(t, nil)
	select {
	case err := <-bootDone1:
		require.NoError(t, err)
	case <-time.After(20 * time.Second):
		t.Fatal("initial boot catch-up did not finish")
	}
	// Let the derived scheduler run its startup and job-done sweeps.
	time.Sleep(250 * time.Millisecond)
	for _, kind := range []codeanchor.DerivedKind{codeanchor.DerivedNotes, codeanchor.DerivedOntology, codeanchor.DerivedCode} {
		var ready, attempt int
		var retryAt int64
		require.NoError(t, rt1.IntelStore().DB().QueryRowContext(baseCtx,
			`SELECT ready, attempt, retry_at FROM derived_work WHERE kind = ? LIMIT 1`, kind,
		).Scan(&ready, &attempt, &retryAt), "expected %s ticket to stay pending while provider is unavailable", kind)
		require.Equal(t, 1, ready, "%s ticket must remain ready=1", kind)
		require.Zero(t, attempt, "%s ticket must remain parked with attempt=0", kind)
		require.Zero(t, retryAt, "%s ticket must remain parked with retry_at=0", kind)
	}
	require.NoError(t, rt1.Close())

	// Also test path-scoped ready=1 ontology/notes tickets alongside global tickets.
	store, err := semdb.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	pathTickets, err := store.MarkDerivedDirty(baseCtx, []codeanchor.DerivedScope{
		{Kind: codeanchor.DerivedNotes, Path: "notes/alpha.md"},
		{Kind: codeanchor.DerivedOntology, Path: "notes/alpha.md"},
	})
	require.NoError(t, err)
	require.NoError(t, store.ActivateDerivedWork(baseCtx, pathTickets))
	require.NoError(t, store.Close())

	// Start 2 (unchanged restart): boot catch-up must project zero notes, run zero
	// ontology syncs, and keep pending ready=1 derived tickets parked.
	totalProjections := installCountingLiveNoteRuntime(t)
	restartCollector := indexingperf.New()
	rt2, bootDone2 := startServeRuntime(t, restartCollector)
	defer func() { require.NoError(t, rt2.Close()) }()

	select {
	case err := <-bootDone2:
		require.NoError(t, err)
	case <-time.After(20 * time.Second):
		t.Fatal("restart boot catch-up did not finish")
	}
	time.Sleep(250 * time.Millisecond)

	require.Zero(t, totalProjections.count(), "unchanged restart with pending ready=1 tickets and unavailable provider must project zero notes")

	snap := restartCollector.Snapshot()
	for _, span := range snap.Spans {
		require.NotEqual(t, "sync_ontology", span.Name, "unchanged restart must not run structural ontology sync")
		require.NotEqual(t, "load_ontology_inputs", span.Name, "unchanged restart must not load ontology inputs")
		require.NotEqual(t, "analyze_optimize_checkpoint", span.Name, "unchanged restart must skip SQLite maintenance")
	}
	for _, counter := range snap.Counters {
		require.NotEqual(t, "ontology.notes_considered", counter.Name, "unchanged restart must consider zero notes for ontology sync")
		require.NotEqual(t, "metadata.publication.complete", counter.Name, "unchanged restart must not run complete metadata publication")
	}

	for _, kind := range []codeanchor.DerivedKind{codeanchor.DerivedNotes, codeanchor.DerivedOntology, codeanchor.DerivedCode} {
		has, err := rt2.IntelStore().HasDerivedWork(baseCtx, kind)
		require.NoError(t, err)
		require.True(t, has, "%s ready=1 ticket must remain pending while provider is unavailable", kind)
	}
	unready, err := rt2.IntelStore().HasUnreadyDerivedWork(baseCtx)
	require.NoError(t, err)
	require.False(t, unready, "unchanged restart must not leave unready derived tickets")
}
