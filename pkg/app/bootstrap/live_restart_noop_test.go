package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	"github.com/atomicobject/rhizome/pkg/app/indexing"
	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/noteformat/builtin"
	"github.com/atomicobject/rhizome/pkg/noteformat/html"
	"github.com/atomicobject/rhizome/pkg/noteformat/markdown"
	"github.com/atomicobject/rhizome/pkg/noteformat/structured"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/cache"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

type projectionRecorder struct {
	mu    sync.Mutex
	paths []string
}

func (r *projectionRecorder) record(path string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.paths = append(r.paths, path)
}

func (r *projectionRecorder) count() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return int64(len(r.paths))
}

func (r *projectionRecorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.paths...)
}

type countingProjector struct {
	inner    noteformat.Projector
	recorder *projectionRecorder
}

func (p countingProjector) Descriptor() noteformat.Descriptor {
	return p.inner.Descriptor()
}

func (p countingProjector) Project(source noteformat.AuthoredSource) (noteformat.Projection, error) {
	p.recorder.record(source.Path().String())
	return p.inner.Project(source)
}

func newCountingNoteRuntime(cacheRec, metaRec *projectionRecorder) (noteformat.Runtime, notemeta.Indexer, error) {
	build := func(rec *projectionRecorder) (noteformat.Runtime, error) {
		registry, err := builtin.NewRegistry()
		if err != nil {
			return noteformat.Runtime{}, err
		}
		return noteformat.NewRuntime(
			registry,
			countingProjector{inner: markdown.New(), recorder: rec},
			countingProjector{inner: html.New(), recorder: rec},
			countingProjector{inner: structured.NewYAML(), recorder: rec},
			countingProjector{inner: structured.NewJSON(), recorder: rec},
		)
	}
	cacheFormats, err := build(cacheRec)
	if err != nil {
		return noteformat.Runtime{}, notemeta.Indexer{}, err
	}
	metaFormats, err := build(metaRec)
	if err != nil {
		return noteformat.Runtime{}, notemeta.Indexer{}, err
	}
	indexer, err := notemeta.NewIndexer(metaFormats)
	if err != nil {
		return noteformat.Runtime{}, notemeta.Indexer{}, err
	}
	return cacheFormats, indexer, nil
}

func installCountingLiveNoteRuntime(t *testing.T) (cacheProjections *projectionRecorder, metaProjections *projectionRecorder) {
	t.Helper()
	cacheProjections = &projectionRecorder{}
	metaProjections = &projectionRecorder{}
	prev := newLiveNoteRuntime
	newLiveNoteRuntime = func() (noteformat.Runtime, notemeta.Indexer, error) {
		return newCountingNoteRuntime(cacheProjections, metaProjections)
	}
	t.Cleanup(func() { newLiveNoteRuntime = prev })
	return cacheProjections, metaProjections
}

func createIndexedRestartFixtureVault(t *testing.T) (root string, noteCount int) {
	t.Helper()
	root = t.TempDir()
	files := map[string]string{
		".rhizome/config.yml": `notes:
  includes:
    - "notes/**/*.md"
    - "docs/*.html"
  excludes:
    - "private/**"
code:
  enabled: true
  goRoots:
    - src
noteEmbeddings:
  enabled: false
codeEmbeddings:
  enabled: false
`,
		".rhizome/ontology/schema.graphql": `
type Project @node(paths: ["notes/projects/*.md"]) {
  name: String!
  status: String
  peer: Project @link
}
`,
		"notes/projects/alpha.md": `---
type: Project
name: Alpha
status: active
aliases: [Alpha Project]
tags: [Core]
peer: "[[beta]]"
---
# Alpha

See [[beta]] and [[untyped]].
`,
		"notes/projects/beta.md": `---
type: Project
name: Beta
status: planned
peer: "[[alpha]]"
---
# Beta

References [[Alpha Project]].
`,
		"notes/untyped.md": `---
tags: [Reference]
---
# Untyped Reference

Links to [[alpha]].
`,
		"notes/isolated.md": `---
tags: [Standalone]
---
# Isolated Note

No links to other notes.
`,
		"docs/report.html": `<!doctype html><title>Status Report</title><p>See <a href="../notes/untyped.md">untyped</a>.</p>`,
		"src/service.go":   "package service\n\n// Service links to [[alpha]].\nfunc Service() string { return \"ok\" }\n",
	}
	for rel, content := range files {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(content), 0o600))
	}
	runUnifiedIndexOnFixture(t, root)
	return root, 5
}

func runUnifiedIndexOnFixture(t *testing.T, root string) {
	t.Helper()
	cfg, err := repoconfig.Load(root)
	require.NoError(t, err)
	def := repoconfig.LocalConfigToDefinition(root, cfg.Local)
	indexLane := lane.New(lane.Options{LockPath: repoconfig.IndexLockPath(root)})
	defer indexLane.Close()
	handle, _, err := indexLane.Submit(t.Context(), lane.Request{
		Kind: lane.KindBootCatchUp,
		Run: func(ctx context.Context, lease *indexlock.Lease, _ lane.Reporter) error {
			return indexing.RunUnifiedCore(ctx, lease, indexing.UnifiedOptions{
				VaultPath:             root,
				VaultDef:              def,
				Config:                &cfg,
				NoteMetadata:          testkit.NoteMetadataIndexer(t),
				SkipConfigPersistence: true,
			})
		},
	})
	require.NoError(t, err)
	watcherJobTerminal(t, handle)
	require.NoError(t, handle.Err())
}

func derivedSequenceTotals(t *testing.T, dbPath string) (fullScope int64, total int64) {
	t.Helper()
	store, err := semdb.Open(dbPath)
	require.NoError(t, err)
	defer func() { _ = store.Close() }()
	return derivedSequenceTotalsFromStore(t, store)
}

func derivedSequenceTotalsFromStore(t *testing.T, store *semdb.Store) (fullScope int64, total int64) {
	t.Helper()
	require.NoError(t, store.DB().QueryRowContext(t.Context(), `SELECT COALESCE(SUM(generation), 0) FROM derived_work_sequence WHERE path = ''`).Scan(&fullScope))
	require.NoError(t, store.DB().QueryRowContext(t.Context(), `SELECT COALESCE(SUM(generation), 0) FROM derived_work_sequence`).Scan(&total))
	return fullScope, total
}

func waitForRestartRuntimeIdle(t *testing.T, rt *LiveRuntime, minBatches int64) *unifiedSemanticWatcher {
	t.Helper()
	require.NoError(t, rt.WaitForSearch(t.Context()))
	require.NoError(t, rt.WaitForCodeIndex(t.Context()))
	require.NoError(t, rt.Cache().EnsureReady(t.Context()))
	var w *unifiedSemanticWatcher
	require.Eventually(t, func() bool {
		w = rt.liveWatcher.Load()
		return w != nil
	}, 15*time.Second, 10*time.Millisecond, "live watcher must start")

	require.Eventually(t, func() bool {
		if w.batchesCompleted.Load() < minBatches {
			return false
		}
		if w.hasPendingWork() {
			return false
		}
		if l := rt.Lane(); l != nil {
			status := l.Status()
			if status.Busy || status.Queued > 0 || status.Held != "" {
				return false
			}
		}
		if w.derived != nil {
			w.derived.mu.Lock()
			running := w.derived.running
			w.derived.mu.Unlock()
			if running != "" {
				return false
			}
		}
		var remaining int
		if err := rt.IntelStore().DB().QueryRowContext(t.Context(), `SELECT count(*) FROM derived_work`).Scan(&remaining); err != nil || remaining > 0 {
			return false
		}
		return true
	}, 30*time.Second, 20*time.Millisecond, "restarted runtime did not reach idle")
	return w
}

func TestLiveRestartUnchangedVaultDoesZeroStartupRework(t *testing.T) {
	root, noteCount := createIndexedRestartFixtureVault(t)
	cfg, err := repoconfig.Load(root)
	require.NoError(t, err)
	fullSeqBefore, totalSeqBefore := derivedSequenceTotals(t, cfg.Code.IndexPath)

	cacheProjections, metaProjections := installCountingLiveNoteRuntime(t)

	var (
		eventsMu              sync.Mutex
		validationInvalidated int
		indexInvalidated      int
	)
	rt, err := NewLiveRuntime(t.Context(), LiveOptions{
		VaultName:           root,
		ForceFSNotify:       true,
		DisableSessionStore: true,
		GlobalEventSink: func(kind string, _ any) {
			eventsMu.Lock()
			defer eventsMu.Unlock()
			switch kind {
			case appruntime.GlobalEventValidationInvalidated:
				validationInvalidated++
			case appruntime.GlobalEventIndexInvalidated:
				indexInvalidated++
			}
		},
	})
	require.NoError(t, err)
	defer func() { require.NoError(t, rt.Close()) }()

	waitForRestartRuntimeIdle(t, rt, 1)

	metrics := rt.Cache().Metrics()
	fullSeqAfter, totalSeqAfter := derivedSequenceTotalsFromStore(t, rt.IntelStore())
	eventsMu.Lock()
	gotValidationInvalidated := validationInvalidated
	gotIndexInvalidated := indexInvalidated
	eventsMu.Unlock()

	t.Logf("restart counters: resyncs=%d stale=%d cacheProjections=%d (notes=%d) metaProjections=%d fullDerivedDelta=%d totalDerivedDelta=%d validationInvalidated=%d indexInvalidated=%d",
		metrics.ResyncCount, metrics.StaleCount, cacheProjections.count(), noteCount, metaProjections.count(),
		fullSeqAfter-fullSeqBefore, totalSeqAfter-totalSeqBefore, gotValidationInvalidated, gotIndexInvalidated)

	require.Zero(t, metrics.ResyncCount, "restart of unchanged vault must perform zero vault-cache recrawls")
	require.Zero(t, metrics.StaleCount, "restart of unchanged vault must not mark vault cache stale")
	require.Equal(t, int64(noteCount), cacheProjections.count(), "cache should project each note only once during initial warmup, with no recrawl")
	require.Zero(t, metaProjections.count(), "restart of unchanged vault must perform zero metadata note projections after boot discovery")
	require.Zero(t, fullSeqAfter-fullSeqBefore, "restart of unchanged vault must activate zero full-scope derived tickets")
	require.Zero(t, totalSeqAfter-totalSeqBefore, "restart of unchanged vault must activate zero derived tickets")
	require.Zero(t, gotValidationInvalidated, "restart of unchanged vault must emit zero ValidationInvalidated events")
	require.Zero(t, gotIndexInvalidated, "restart of unchanged vault must emit zero IndexInvalidated events")
}

func TestLiveRestartConvergesOfflineNoteAndCodeEdit(t *testing.T) {
	root, _ := createIndexedRestartFixtureVault(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes/projects/beta.md"), []byte(`---
type: Project
name: Beta
status: shipped
peer: "[[alpha]]"
---
# Beta

Updated offline while runtime was stopped.
`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "src/service.go"), []byte("package service\n\n// Updated offline.\nfunc Service() string { return \"v2\" }\nfunc OfflineAdded() int { return 2 }\n"), 0o600))

	_, metaProjections := installCountingLiveNoteRuntime(t)
	rt, err := NewLiveRuntime(t.Context(), LiveOptions{
		VaultName:           root,
		DisableWatchHub:     true,
		DisableSessionStore: true,
	})
	require.NoError(t, err)
	defer func() { require.NoError(t, rt.Close()) }()

	waitForRestartRuntimeIdle(t, rt, 1)

	require.Zero(t, rt.Cache().Metrics().ResyncCount, "startup reconcile must not trigger a cache recrawl")
	projected := metaProjections.snapshot()
	t.Logf("offline note+code edit projected paths: %v", projected)
	require.Contains(t, projected, "notes/projects/beta.md")
	require.NotContains(t, projected, "notes/isolated.md", "unrelated isolated note must not be projected")
	require.NotContains(t, projected, "docs/report.html", "unrelated HTML note must not be projected")

	var statusVal string
	require.NoError(t, rt.IntelStore().DB().QueryRowContext(t.Context(), `SELECT value_text FROM ontology_node_field_values WHERE note_path='notes/projects/beta.md' AND field_name='status'`).Scan(&statusVal))
	require.Equal(t, "shipped", statusVal)
	var addedSymbol int
	require.NoError(t, rt.IntelStore().DB().QueryRowContext(t.Context(), `SELECT count(*) FROM symbols WHERE file='src/service.go' AND name='OfflineAdded'`).Scan(&addedSymbol))
	require.Equal(t, 1, addedSymbol)
	entry, ok := rt.Cache().Entry("notes/projects/beta.md")
	require.True(t, ok)
	require.Contains(t, entry.Content, "Updated offline")
}

func TestLiveRestartConvergesSameSizePreservedMtimeRewrite(t *testing.T) {
	root, _ := createIndexedRestartFixtureVault(t)
	target := filepath.Join(root, "notes/isolated.md")
	original, err := os.ReadFile(target)
	require.NoError(t, err)
	info, err := os.Stat(target)
	require.NoError(t, err)
	rewritten := strings.Replace(string(original), "Standalone", "StandalonZ", 1)
	require.Equal(t, len(original), len(rewritten))
	require.NoError(t, os.WriteFile(target, []byte(rewritten), 0o600))
	require.NoError(t, os.Chtimes(target, info.ModTime(), info.ModTime()))

	_, metaProjections := installCountingLiveNoteRuntime(t)
	rt, err := NewLiveRuntime(t.Context(), LiveOptions{
		VaultName:           root,
		DisableWatchHub:     true,
		DisableSessionStore: true,
	})
	require.NoError(t, err)
	defer func() { require.NoError(t, rt.Close()) }()

	waitForRestartRuntimeIdle(t, rt, 1)

	require.Zero(t, rt.Cache().Metrics().ResyncCount)
	projected := metaProjections.snapshot()
	require.Equal(t, []string{"notes/isolated.md"}, projected, "B09 hash check must catch same-size preserved-mtime rewrite and project only that note")
	var tag string
	require.NoError(t, rt.IntelStore().DB().QueryRowContext(t.Context(), `SELECT t.tag_norm FROM note_tags t JOIN notes n ON n.id=t.note_id WHERE n.path='notes/isolated.md'`).Scan(&tag))
	require.Equal(t, "standalonz", tag)

	// Edit AFTER cache warmup with the exact same byte length and preserved mtime.
	infoAfter, err := os.Stat(target)
	require.NoError(t, err)
	secondRewrite := strings.Replace(rewritten, "StandalonZ", "StandalonQ", 1)
	require.Equal(t, len(rewritten), len(secondRewrite))
	require.NoError(t, os.WriteFile(target, []byte(secondRewrite), 0o600))
	require.NoError(t, os.Chtimes(target, infoAfter.ModTime(), infoAfter.ModTime()))
	w := rt.liveWatcher.Load()
	require.NotNil(t, w)
	w.retainWatchEvents(map[string]cache.DirtyKind{"notes/isolated.md": cache.DirtyModified}, false)
	require.Eventually(t, func() bool {
		var postTag string
		if err := rt.IntelStore().DB().QueryRowContext(t.Context(), `SELECT t.tag_norm FROM note_tags t JOIN notes n ON n.id=t.note_id WHERE n.path='notes/isolated.md'`).Scan(&postTag); err != nil {
			return false
		}
		entry, ok := rt.Cache().Entry("notes/isolated.md")
		return ok && postTag == "standalonq" && strings.Contains(entry.Content, "StandalonQ")
	}, 15*time.Second, 20*time.Millisecond, "post-warmup same-size preserved-mtime rewrite must update both SQLite and note cache")
}

func TestLiveRestartConvergesOfflineRename(t *testing.T) {
	root, _ := createIndexedRestartFixtureVault(t)
	require.NoError(t, os.Rename(
		filepath.Join(root, "notes/untyped.md"),
		filepath.Join(root, "notes/moved.md"),
	))

	rt, err := NewLiveRuntime(t.Context(), LiveOptions{
		VaultName:           root,
		DisableWatchHub:     true,
		DisableSessionStore: true,
	})
	require.NoError(t, err)
	defer func() { require.NoError(t, rt.Close()) }()

	waitForRestartRuntimeIdle(t, rt, 1)

	paths, err := rt.IntelStore().CurrentNoteMetadataPaths(t.Context())
	require.NoError(t, err)
	require.NotContains(t, paths, "notes/untyped.md")
	require.Contains(t, paths, "notes/moved.md")
	_, oldInCache := rt.Cache().Entry("notes/untyped.md")
	require.False(t, oldInCache)
	_, newInCache := rt.Cache().Entry("notes/moved.md")
	require.True(t, newInCache)
}

func TestLiveRestartConvergesSelectionConfigChange(t *testing.T) {
	root, _ := createIndexedRestartFixtureVault(t)
	// Add private/secret.md offline by dropping the private/** exclude.
	require.NoError(t, os.MkdirAll(filepath.Join(root, "private"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "private/secret.md"), []byte("# Secret\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome/config.yml"), []byte(`notes:
  includes:
    - "notes/**/*.md"
    - "docs/*.html"
    - "private/**/*.md"
code:
  enabled: true
  goRoots:
    - src
noteEmbeddings:
  enabled: false
codeEmbeddings:
  enabled: false
`), 0o600))

	rt, err := NewLiveRuntime(t.Context(), LiveOptions{
		VaultName:           root,
		DisableWatchHub:     true,
		DisableSessionStore: true,
	})
	require.NoError(t, err)
	defer func() { require.NoError(t, rt.Close()) }()

	w := waitForRestartRuntimeIdle(t, rt, 1)

	paths, err := rt.IntelStore().CurrentNoteMetadataPaths(t.Context())
	require.NoError(t, err)
	require.Contains(t, paths, "private/secret.md", "offline config change must admit newly included note")

	// Live .rhizome/ignore change must reload selection policy and retire ignored note.
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome/ignore"), []byte("private/secret.md\n"), 0o600))
	w.retainWatchEvents(map[string]cache.DirtyKind{".rhizome/ignore": cache.DirtyModified}, false)
	require.Eventually(t, func() bool {
		current, readErr := rt.IntelStore().CurrentNoteMetadataPaths(t.Context())
		if readErr != nil {
			return false
		}
		for _, p := range current {
			if p == "private/secret.md" {
				return false
			}
		}
		return !w.hasPendingWork()
	}, 15*time.Second, 20*time.Millisecond, "live ignore update must retire newly ignored note")
}

func TestLiveRestartConvergesPendingRecovery(t *testing.T) {
	root, _ := createIndexedRestartFixtureVault(t)
	cfg, err := repoconfig.Load(root)
	require.NoError(t, err)

	// Seed unready derived debt before restart to simulate a crashed publication.
	store, err := semdb.Open(cfg.Code.IndexPath)
	require.NoError(t, err)
	_, err = store.MarkDerivedDirty(t.Context(), []codeanchor.DerivedScope{{Kind: codeanchor.DerivedGraph}})
	require.NoError(t, err)
	require.NoError(t, store.ReplaceGraphDocScores(t.Context(), nil))
	require.NoError(t, store.Close())

	rt, err := NewLiveRuntime(t.Context(), LiveOptions{
		VaultName:           root,
		DisableWatchHub:     true,
		DisableSessionStore: true,
	})
	require.NoError(t, err)
	defer func() { require.NoError(t, rt.Close()) }()

	waitForRestartRuntimeIdle(t, rt, 1)

	unready, err := rt.IntelStore().HasUnreadyDerivedWork(t.Context())
	require.NoError(t, err)
	require.False(t, unready)
	scores, err := rt.IntelStore().GraphDocScores(t.Context())
	require.NoError(t, err)
	require.NotEmpty(t, scores, "pending unready recovery must run full scope and rebuild graph scores")
}

func TestLiveStartupReconcileCatchesChangeBetweenBootScanAndWatchSubscription(t *testing.T) {
	root, _ := createIndexedRestartFixtureVault(t)

	var editApplied atomic.Bool
	rt, err := NewLiveRuntime(t.Context(), LiveOptions{
		VaultName:           root,
		ForceFSNotify:       true,
		DisableSessionStore: true,
		watcherTickInterval: 50 * time.Millisecond,
		beforeWatcherSubscribe: func(rt *LiveRuntime) {
			require.NoError(t, rt.Cache().EnsureReady(t.Context()))
			require.NoError(t, os.WriteFile(filepath.Join(root, "notes/untyped.md"), []byte("---\ntags: [WindowEdit]\n---\n# Untyped Reference\n\nEdited in boot window.\n"), 0o600))
			editApplied.Store(true)
		},
	})
	require.NoError(t, err)
	defer func() { require.NoError(t, rt.Close()) }()

	waitForRestartRuntimeIdle(t, rt, 1)
	require.True(t, editApplied.Load())

	var tag string
	require.NoError(t, rt.IntelStore().DB().QueryRowContext(t.Context(), `SELECT t.tag_norm FROM note_tags t JOIN notes n ON n.id=t.note_id WHERE n.path='notes/untyped.md'`).Scan(&tag))
	require.Equal(t, "windowedit", tag, "startup reconcile must catch changes in the boot-scan to watch-subscription gap")
	entry, ok := rt.Cache().Entry("notes/untyped.md")
	require.True(t, ok)
	require.Contains(t, entry.Content, "Edited in boot window.", "note cache must also reflect the gap edit")
}
