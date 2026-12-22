package bootstrap

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/watchhub"
	"github.com/stretchr/testify/require"
)

func queryGraphGeneration(t *testing.T, store *semdb.Store) int64 {
	t.Helper()
	var gen sql.NullInt64
	err := store.DB().QueryRowContext(t.Context(),
		`SELECT generation FROM derived_work_sequence WHERE kind = ? AND path = ''`,
		codeanchor.DerivedGraph,
	).Scan(&gen)
	if err == sql.ErrNoRows {
		return 0
	}
	require.NoError(t, err)
	return gen.Int64
}

func queryDerivedWorkCount(t *testing.T, store *semdb.Store) int {
	t.Helper()
	var count int
	require.NoError(t, store.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM derived_work`).Scan(&count))
	return count
}

func queryDerivedSequencePathCount(t *testing.T, store *semdb.Store, relPath string) int {
	t.Helper()
	var count int
	require.NoError(t, store.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM derived_work_sequence WHERE path = ?`, relPath).Scan(&count))
	return count
}

func waitForDerivedQueueDrain(t *testing.T, store *semdb.Store) {
	t.Helper()
	require.Eventually(t, func() bool {
		return queryDerivedWorkCount(t, store) == 0
	}, 5*time.Second, 10*time.Millisecond, "derived work queue did not drain")
}

// TestCustomVaultLocalIndexPathProducesZeroWatcherChurn verifies that a
// vault-local indexPath outside .rhizome/ (such as indexes/shared.sqlite or
// shared.sqlite) produces zero watcher events, zero validation invalidations,
// and zero derived-work jobs when SQLite writes to the DB and its sidecars.
func TestCustomVaultLocalIndexPathProducesZeroWatcherChurn(t *testing.T) {
	t.Parallel()
	if os.Getenv("RZM_SKIP_FILESYSTEM_WATCH_TESTS") == "1" {
		t.Skip("filesystem watcher tests explicitly disabled")
	}
	for _, indexRel := range []string{"indexes/shared.sqlite", "shared.sqlite"} {
		t.Run(indexRel, func(t *testing.T) {
			root := t.TempDir()
			require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
			require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
			require.NoError(t, os.MkdirAll(filepath.Join(root, "indexes"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte(
				"indexPath: "+indexRel+"\nnotes:\n  includes: [\"notes/**/*.md\"]\n  links: both\ncode:\n  enabled: false\nnoteEmbeddings:\n  enabled: false\ncodeEmbeddings:\n  enabled: false\n",
			), 0o644))
			require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "alpha.md"), []byte("# Alpha\n"), 0o644))

			var eventsMu sync.Mutex
			var globalEvents []publishedEvent
			rt, err := NewLiveRuntime(t.Context(), LiveOptions{
				VaultName:           root,
				ForceFSNotify:       true,
				DisableSessionStore: true,
				watcherTickInterval: 25 * time.Millisecond,
				GlobalEventSink: func(kind string, data any) {
					eventsMu.Lock()
					globalEvents = append(globalEvents, publishedEvent{Kind: kind, Data: data})
					eventsMu.Unlock()
				},
			})
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, rt.Close()) })

			require.NoError(t, rt.WaitForSearch(t.Context()))
			require.NoError(t, rt.WaitForCodeIndex(t.Context()))
			require.Eventually(t, func() bool {
				return rt.liveWatcher.Load() != nil
			}, 5*time.Second, 10*time.Millisecond)
			require.NoError(t, rt.Hub().WaitForReady(t.Context(), 5*time.Second))

			w := rt.liveWatcher.Load()
			// Complete initial startup reconcile and drain derived work.
			runWatcherBatch(t, w)
			waitForDerivedQueueDrain(t, rt.IntelStore())

			hubEvents := make(chan watchhub.WatchEvent, 64)
			unsub := rt.Hub().Subscribe("probe", watchhub.Filter{
				IncludeFiles:   true,
				IncludeDirs:    true,
				IncludeHidden:  true,
				IncludeIgnored: true,
			}, func(_ context.Context, batch []watchhub.WatchEvent) {
				for _, ev := range batch {
					hubEvents <- ev
				}
			}, nil)
			t.Cleanup(unsub)

			eventsMu.Lock()
			globalEvents = nil
			eventsMu.Unlock()
			beforeBatches := w.batchesCompleted.Load()
			beforeFull := w.fullDiscoveries.Load()
			beforeGraphGen := queryGraphGeneration(t, rt.IntelStore())

			// Perform real SQLite WAL writes + checkpoint (mutating <db>, -wal, -shm)
			// plus direct writes to non-active sidecars (-journal, .init.lock).
			require.NoError(t, rt.IntelStore().SetMetadata(t.Context(), "test.round4.probe", "v1"))
			_, err = rt.IntelStore().DB().ExecContext(t.Context(), `PRAGMA wal_checkpoint(TRUNCATE)`)
			require.NoError(t, err)
			require.NoError(t, rt.IntelStore().SetMetadata(t.Context(), "test.round4.probe", "v2"))
			dbAbs := filepath.Join(root, filepath.FromSlash(indexRel))
			for _, suffix := range []string{"-journal", ".init.lock"} {
				// SQLite rolls back a -journal whose first byte is not zero, which locks out every new connection.
				require.NoError(t, os.WriteFile(dbAbs+suffix, []byte("\x00sidecar-write"), 0o644))
			}

			// Wait several watcher tick intervals to confirm no feedback loop triggers.
			time.Sleep(250 * time.Millisecond)

			require.Empty(t, hubEvents, "writes to vault-local indexPath and its SQLite sidecars must emit zero watcher events")
			eventsMu.Lock()
			gotEvents := append([]publishedEvent(nil), globalEvents...)
			eventsMu.Unlock()
			require.Zero(t, countEventKind(gotEvents, appruntime.GlobalEventValidationInvalidated), "vault-local indexPath writes must emit zero validation invalidations")
			require.Zero(t, countEventKind(gotEvents, appruntime.GlobalEventNodeChanged), "vault-local indexPath writes must emit zero node changes")
			require.Equal(t, beforeBatches, w.batchesCompleted.Load(), "vault-local indexPath writes must not admit watcher batches")
			require.Equal(t, beforeFull, w.fullDiscoveries.Load(), "vault-local indexPath writes must not trigger full discovery")
			require.Equal(t, beforeGraphGen, queryGraphGeneration(t, rt.IntelStore()), "vault-local indexPath writes must not advance graph generation")
			require.Zero(t, queryDerivedWorkCount(t, rt.IntelStore()), "vault-local indexPath writes must create zero derived-work jobs")

			// Even if delivered directly to the watcher, the configured indexPath and sidecars are dropped.
			w.retainHubEvents(t.Context(), []watchhub.WatchEvent{
				{RelPath: indexRel, Op: watchhub.OpWrite},
				{RelPath: indexRel + "-wal", Op: watchhub.OpWrite},
				{RelPath: indexRel + "-shm", Op: watchhub.OpWrite},
				{RelPath: indexRel + "-journal", Op: watchhub.OpWrite},
				{RelPath: indexRel + ".init.lock", Op: watchhub.OpCreate | watchhub.OpRemove},
			})
			require.False(t, w.hasPendingWork(), "direct watcher events for vault-local indexPath must be dropped")
		})
	}
}

// TestIgnoredAndHiddenToolFilesProduceZeroChurnAndValidationOnlySkipsPublish
// verifies:
//   - Writes/renames under hidden tool paths (.golangci-cache, .obsidian, .gomodcache,
//     vim .foo.swp) produce zero full discovery, zero derived tickets, zero graph
//     generation advance, and zero ValidationInvalidated.
//   - Editing an individually ignored note (including rename), unselected attachment,
//     unselected markdown file, or allowed hidden validation path (.agents/skills/...)
//     emits ValidationInvalidated with zero graph generation advance and zero derived tickets.
//   - Owned notes, mixed batches, and explicitly-included hidden notes still index normally.
func TestIgnoredAndHiddenToolFilesProduceZeroChurnAndValidationOnlySkipsPublish(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile := func(rel, content string) string {
		t.Helper()
		abs := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(content), 0o644))
		return abs
	}
	writeFile(".rhizome/config.yml", `notes:
  includes:
    - "notes/*.md"
    - ".kb/curation/_conflicts.md"
  links: both
code:
  enabled: false
noteEmbeddings:
  enabled: false
codeEmbeddings:
  enabled: false
`)
	writeFile(".rhizome/ignore", "notes/ignored.md\n.golangci-cache/\n.gomodcache/\n")
	writeFile("notes/main.md", "# Main\nSee [[notes/ignored]] and [[map.png]].\n")
	ignoredAbs := writeFile("notes/ignored.md", "# Ignored\n")
	mapAbs := writeFile("map.png", "png-v1")
	outsideAbs := writeFile("docs/outside.md", "# Outside\n")
	skillRecipeAbs := writeFile(".agents/skills/demo/recipes.yaml", "apiVersion: rhizome.query-recipe.v1\nid: demo\n")
	kbConflictAbs := writeFile(".kb/curation/_conflicts.md", "# Conflicts\nInitial.\n")

	w, published := newResyncEventWatcherFixture(t, root)
	w.requestStartupReconcile()
	runWatcherBatch(t, w)
	waitForDerivedQueueDrain(t, w.intelStore)
	drainPublishedEvents(published)

	t.Run("hidden_tool_files_produce_zero_churn", func(t *testing.T) {
		beforeFull := w.fullDiscoveries.Load()
		beforeGraphGen := queryGraphGeneration(t, w.intelStore)

		// Feed both Ignored:true (gitignored caches) and Ignored:false (.obsidian / vim swap)
		// including OpRename and IsDir events.
		w.retainHubEvents(t.Context(), []watchhub.WatchEvent{
			{RelPath: ".golangci-cache/ab/cd", Op: watchhub.OpCreate | watchhub.OpWrite, Ignored: true},
			{RelPath: ".golangci-cache/ab/ef", Op: watchhub.OpRename, Ignored: true},
			{RelPath: ".golangci-cache/ab", Op: watchhub.OpRename, IsDir: true, Ignored: true},
			{RelPath: ".gomodcache/pkg/mod/foo.go", Op: watchhub.OpWrite, Ignored: true},
			{RelPath: ".obsidian/plugins/foo/data.json", Op: watchhub.OpWrite, Ignored: false},
			{RelPath: ".obsidian/plugins/foo/data.json", Op: watchhub.OpRename, Ignored: false},
			{RelPath: ".obsidian/plugins/foo", Op: watchhub.OpRename, IsDir: true, Ignored: false},
			{RelPath: "notes/.main.md.swp", Op: watchhub.OpCreate | watchhub.OpWrite, Ignored: false},
		})
		require.False(t, w.hasPendingWork(), "hidden tool file events must not enqueue pending watcher work")
		// A hidden swap rename inside a visible dir checks visible children non-recursively
		// for macOS kqueue atomic saves, but must produce zero churn when no visible child changed.
		w.retainHubEvents(t.Context(), []watchhub.WatchEvent{
			{RelPath: "notes/.main.md.swp", Op: watchhub.OpRename, Ignored: false},
		})
		runWatcherBatch(t, w)
		require.False(t, w.hasPendingWork())

		events := drainPublishedEvents(published)
		require.Empty(t, events, "hidden tool file events must emit zero freshness or validation events")
		require.Equal(t, beforeFull, w.fullDiscoveries.Load(), "hidden tool file events must trigger zero full discoveries")
		require.Equal(t, beforeGraphGen, queryGraphGeneration(t, w.intelStore), "hidden tool file events must not advance global graph generation")
		require.Zero(t, queryDerivedWorkCount(t, w.intelStore), "hidden tool file events must create zero derived tickets")
		for _, path := range []string{".golangci-cache/ab/cd", ".golangci-cache/ab/ef", ".obsidian/plugins/foo/data.json", "notes/.main.md.swp"} {
			require.Zero(t, queryDerivedSequencePathCount(t, w.intelStore, path), "hidden tool path %s must not create derived_work_sequence rows", path)
		}
	})

	t.Run("ignored_note_edit_and_rename_emit_validation_only_with_zero_graph_advance", func(t *testing.T) {
		beforeFull := w.fullDiscoveries.Load()
		beforeGraphGen := queryGraphGeneration(t, w.intelStore)

		require.NoError(t, os.WriteFile(ignoredAbs, []byte("# Ignored\n\n## Updated\n"), 0o644))
		w.retainHubEvents(t.Context(), []watchhub.WatchEvent{
			{RelPath: "notes/ignored.md", AbsPath: ignoredAbs, Op: watchhub.OpWrite | watchhub.OpRename, Ignored: true},
		})
		runWatcherBatch(t, w)

		events := drainPublishedEvents(published)
		require.Equal(t, 1, countEventKind(events, appruntime.GlobalEventValidationInvalidated))
		require.Equal(t, 0, countEventKind(events, appruntime.GlobalEventNodeChanged))
		require.Equal(t, beforeFull, w.fullDiscoveries.Load(), "ignored note rename must not trigger full discovery")
		require.Equal(t, beforeGraphGen, queryGraphGeneration(t, w.intelStore), "ignored note edit must not advance global graph generation")
		require.Zero(t, queryDerivedWorkCount(t, w.intelStore), "ignored note edit must create zero derived tickets")
		require.Zero(t, queryDerivedSequencePathCount(t, w.intelStore, "notes/ignored.md"))
	})

	t.Run("unselected_attachment_and_outside_md_emit_validation_only_with_zero_graph_advance", func(t *testing.T) {
		beforeFull := w.fullDiscoveries.Load()
		beforeGraphGen := queryGraphGeneration(t, w.intelStore)

		require.NoError(t, os.WriteFile(mapAbs, []byte("png-v2"), 0o644))
		require.NoError(t, os.WriteFile(outsideAbs, []byte("# Outside\nEdited.\n"), 0o644))
		w.retainHubEvents(t.Context(), []watchhub.WatchEvent{
			{RelPath: "map.png", AbsPath: mapAbs, Op: watchhub.OpWrite},
			{RelPath: "docs/outside.md", AbsPath: outsideAbs, Op: watchhub.OpWrite},
		})
		runWatcherBatch(t, w)

		events := drainPublishedEvents(published)
		require.Equal(t, 1, countEventKind(events, appruntime.GlobalEventValidationInvalidated))
		require.Equal(t, 0, countEventKind(events, appruntime.GlobalEventNodeChanged))
		require.Equal(t, beforeFull, w.fullDiscoveries.Load())
		require.Equal(t, beforeGraphGen, queryGraphGeneration(t, w.intelStore), "validation-only non-ignored batch must not advance global graph generation")
		require.Zero(t, queryDerivedWorkCount(t, w.intelStore), "validation-only non-ignored batch must create zero derived tickets")
		require.Zero(t, queryDerivedSequencePathCount(t, w.intelStore, "map.png"))
		require.Zero(t, queryDerivedSequencePathCount(t, w.intelStore, "docs/outside.md"))
	})

	t.Run("agents_skills_recipe_emits_validation_only_with_zero_graph_advance", func(t *testing.T) {
		beforeGraphGen := queryGraphGeneration(t, w.intelStore)
		require.NoError(t, os.WriteFile(skillRecipeAbs, []byte("apiVersion: rhizome.query-recipe.v1\nid: demo-v2\n"), 0o644))
		w.retainHubEvents(t.Context(), []watchhub.WatchEvent{
			{RelPath: ".agents/skills/demo/recipes.yaml", AbsPath: skillRecipeAbs, Op: watchhub.OpWrite},
		})
		runWatcherBatch(t, w)

		events := drainPublishedEvents(published)
		require.Equal(t, 1, countEventKind(events, appruntime.GlobalEventValidationInvalidated))
		require.Equal(t, 0, countEventKind(events, appruntime.GlobalEventNodeChanged))
		require.Equal(t, beforeGraphGen, queryGraphGeneration(t, w.intelStore))
		require.Zero(t, queryDerivedWorkCount(t, w.intelStore))
	})

	t.Run("mixed_owned_and_unowned_batch_indexes_owned_without_unowned_derived_sequence", func(t *testing.T) {
		mainAbs := filepath.Join(root, "notes", "main.md")
		require.NoError(t, os.WriteFile(mainAbs, []byte("# Main\nEdited content.\n"), 0o644))
		require.NoError(t, os.WriteFile(mapAbs, []byte("png-v3"), 0o644))
		w.retainHubEvents(t.Context(), []watchhub.WatchEvent{
			{RelPath: "notes/main.md", AbsPath: mainAbs, Op: watchhub.OpWrite},
			{RelPath: "map.png", AbsPath: mapAbs, Op: watchhub.OpWrite},
		})
		runWatcherBatch(t, w)
		waitForDerivedQueueDrain(t, w.intelStore)

		events := drainPublishedEvents(published)
		require.Equal(t, 1, countEventKind(events, appruntime.GlobalEventNodeChanged))
		require.Equal(t, 1, countEventKind(events, appruntime.GlobalEventValidationInvalidated))
		require.Zero(t, queryDerivedSequencePathCount(t, w.intelStore, "map.png"), "unowned attachment in a mixed batch must not create derived_work_sequence rows")
	})

	t.Run("explicitly_included_hidden_note_still_indexes", func(t *testing.T) {
		require.NoError(t, os.WriteFile(kbConflictAbs, []byte("# Conflicts\nUpdated entry.\n"), 0o644))
		w.retainHubEvents(t.Context(), []watchhub.WatchEvent{
			{RelPath: ".kb/curation/_conflicts.md", AbsPath: kbConflictAbs, Op: watchhub.OpWrite},
		})
		runWatcherBatch(t, w)
		waitForDerivedQueueDrain(t, w.intelStore)

		events := drainPublishedEvents(published)
		require.Equal(t, 1, countEventKind(events, appruntime.GlobalEventNodeChanged))
		require.Equal(t, 1, countEventKind(events, appruntime.GlobalEventValidationInvalidated))
	})
}

// TestFSNotifyUserIgnoredDirectoryValidationInvalidationWithoutGraphAdvance
// verifies end-to-end with ForceFSNotify:true and notes/archive/ in .rhizome/ignore
// that editing a file inside notes/archive/ and inside a newly created subdir
// notes/archive/sub/ delivers Ignored:true to IncludeIgnored subscribers, NO event
// to ordinary subscribers, and triggers ValidationInvalidated without advancing
// global graph generation or creating derived tickets.
func TestFSNotifyUserIgnoredDirectoryValidationInvalidationWithoutGraphAdvance(t *testing.T) {
	t.Parallel()
	if os.Getenv("RZM_SKIP_FILESYSTEM_WATCH_TESTS") == "1" {
		t.Skip("filesystem watcher tests explicitly disabled")
	}
	root := t.TempDir()
	writeFile := func(rel, content string) string {
		t.Helper()
		abs := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(content), 0o644))
		return abs
	}
	writeFile(".rhizome/config.yml", `notes:
  includes: ["notes/*.md"]
  links: both
code:
  enabled: false
noteEmbeddings:
  enabled: false
codeEmbeddings:
  enabled: false
`)
	writeFile(".rhizome/ignore", "notes/archive/\n")
	writeFile("notes/main.md", "# Main\nSee [[notes/archive/ignored#Restored]].\n")
	archivedAbs := writeFile("notes/archive/ignored.md", "# Ignored\n")

	w, published := newResyncEventWatcherFixture(t, root)
	w.requestStartupReconcile()
	runWatcherBatch(t, w)
	waitForDerivedQueueDrain(t, w.intelStore)
	drainPublishedEvents(published)

	hub, err := watchhub.NewHub(root, watchhub.Options{ForceFSNotify: true, Debounce: 5 * time.Millisecond})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, hub.Close()) })
	hub.Start(t.Context())
	require.NoError(t, hub.AddRoot(root, watchhub.RootOptions{Kind: watchhub.RootNotes, WatchForIgnore: true}))
	require.NoError(t, hub.AddRoot(filepath.Join(root, ".rhizome"), watchhub.RootOptions{Kind: watchhub.RootNotes, IncludeHidden: true}))
	hub.AddWatchRoots()

	ordinaryEvents := make(chan watchhub.WatchEvent, 64)
	unsubOrdinary := hub.Subscribe("ordinary", watchhub.Filter{IncludeFiles: true, IncludeDirs: true, IncludeHidden: true}, func(_ context.Context, batch []watchhub.WatchEvent) {
		for _, ev := range batch {
			ordinaryEvents <- ev
		}
	}, nil)
	t.Cleanup(unsubOrdinary)

	ignoredDelivered := make(chan watchhub.WatchEvent, 64)
	unsubProbe := hub.Subscribe("probe-ignored", watchhub.Filter{IncludeFiles: true, IncludeDirs: true, IncludeHidden: true, IncludeIgnored: true}, func(_ context.Context, batch []watchhub.WatchEvent) {
		for _, ev := range batch {
			ignoredDelivered <- ev
		}
	}, nil)
	t.Cleanup(unsubProbe)

	w.watchHub = hub
	w.subscribeWatchHub()
	t.Cleanup(w.stopWatchHub)
	require.NoError(t, hub.WaitForReady(t.Context(), 5*time.Second))

	waitForIgnoredAndVerify := func(t *testing.T, wantRel string, mutate func()) {
		t.Helper()
		beforeFull := w.fullDiscoveries.Load()
		beforeGraphGen := queryGraphGeneration(t, w.intelStore)
		mutate()

		deadline := time.After(5 * time.Second)
		for {
			select {
			case ev := <-ignoredDelivered:
				if ev.RelPath == wantRel {
					require.True(t, ev.Ignored, "event for %s must have Ignored=true", wantRel)
					goto delivered
				}
			case <-deadline:
				t.Fatalf("timed out waiting for watchhub Ignored event for %s", wantRel)
			}
		}
	delivered:
		var gotValidation bool
		require.Eventually(t, func() bool {
			for _, ev := range drainPublishedEvents(published) {
				require.NotEqual(t, appruntime.GlobalEventNodeChanged, ev.Kind, "ignored dir edit must not emit node.changed")
				if ev.Kind == appruntime.GlobalEventValidationInvalidated {
					gotValidation = true
				}
			}
			return gotValidation
		}, 5*time.Second, 15*time.Millisecond, "expected ValidationInvalidated for %s", wantRel)

		require.Equal(t, beforeFull, w.fullDiscoveries.Load(), "ignored dir edit must not trigger full discovery")
		require.Equal(t, beforeGraphGen, queryGraphGeneration(t, w.intelStore), "ignored dir edit must not advance global graph generation")
		require.Zero(t, queryDerivedWorkCount(t, w.intelStore), "ignored dir edit must create zero derived tickets")
		require.Zero(t, queryDerivedSequencePathCount(t, w.intelStore, wantRel))
	}

	// 1. Edit existing file inside notes/archive/.
	waitForIgnoredAndVerify(t, "notes/archive/ignored.md", func() {
		require.NoError(t, os.WriteFile(archivedAbs, []byte("# Ignored\n\n## Restored\n"), 0o644))
	})

	// 2. Create newly nested subdir notes/archive/sub/ and write then edit a file inside it.
	subDir := filepath.Join(root, "notes", "archive", "sub")
	require.NoError(t, os.MkdirAll(subDir, 0o755))
	require.NoError(t, hub.WaitForReady(t.Context(), 5*time.Second))
	deepAbs := filepath.Join(subDir, "deep.md")
	waitForIgnoredAndVerify(t, "notes/archive/sub/deep.md", func() {
		require.NoError(t, os.WriteFile(deepAbs, []byte("# Deep\n"), 0o644))
	})
	waitForIgnoredAndVerify(t, "notes/archive/sub/deep.md", func() {
		require.NoError(t, os.WriteFile(deepAbs, []byte("# Deep\n\n## Section\n"), 0o644))
	})

	// 3. On Unix, moving the watched user-ignored directory out of the vault emits
	// an Ignored directory event to IncludeIgnored subscribers and triggers
	// ValidationInvalidated. On Windows, ReadDirectoryChangesW holds open handles
	// on watched directories (so renaming them returns Access is denied); verify
	// removing ignored files inside the directory instead.
	if runtime.GOOS == "windows" {
		waitForIgnoredAndVerify(t, "notes/archive/sub/deep.md", func() {
			require.NoError(t, os.Remove(deepAbs))
		})
	} else {
		outsideDir := filepath.Join(t.TempDir(), "archive-moved")
		waitForIgnoredAndVerify(t, "notes/archive", func() {
			require.NoError(t, os.Rename(filepath.Join(root, "notes", "archive"), outsideDir))
		})
	}

	// Ordinary subscriber must have received zero events from notes/archive/.
	select {
	case ev := <-ordinaryEvents:
		t.Fatalf("ordinary subscriber must not receive events from notes/archive/: %+v", ev)
	case <-time.After(100 * time.Millisecond):
	}
}

// TestWatcherRound4HiddenSwapRenameDoesNotDirtyParentOrAdvanceGraph verifies that
// renaming a hidden swap file inside an indexed directory (which causes cache's
// watchhub subscriber to mark the parent directory dirty for atomic-save rescan)
// does not forward the parent directory into structural indexing or validation,
// while an actual atomic save into a tracked note still indexes normally.
func TestWatcherRound4HiddenSwapRenameDoesNotDirtyParentOrAdvanceGraph(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte("notes:\n  includes:\n    - \"notes/**\"\n"), 0o644))
	mainAbs := filepath.Join(root, "notes", "main.md")
	require.NoError(t, os.WriteFile(mainAbs, []byte("# Main\n\nOriginal.\n"), 0o644))

	w, published := newResyncEventWatcherFixture(t, root)
	w.requestStartupReconcile()
	runWatcherBatch(t, w)
	waitForDerivedQueueDrain(t, w.intelStore)
	drainPublishedEvents(published)

	hub, err := watchhub.NewHub(root, watchhub.Options{ForceFSNotify: true, Debounce: 5 * time.Millisecond})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, hub.Close()) })
	hub.Start(t.Context())
	require.NoError(t, hub.AddRoot(root, watchhub.RootOptions{Kind: watchhub.RootNotes, WatchForIgnore: true}))
	hub.AddWatchRoots()

	swpEvents := make(chan watchhub.WatchEvent, 32)
	unsubProbe := hub.Subscribe("probe-swp", watchhub.Filter{IncludeFiles: true, IncludeDirs: true, IncludeHidden: true, IncludeIgnored: true}, func(_ context.Context, batch []watchhub.WatchEvent) {
		for _, ev := range batch {
			swpEvents <- ev
		}
	}, nil)
	t.Cleanup(unsubProbe)

	w.watchHub = hub
	w.subscribeWatchHub()
	t.Cleanup(w.stopWatchHub)
	require.NoError(t, hub.WaitForReady(t.Context(), 5*time.Second))

	swpAbs := filepath.Join(root, "notes", ".main.md.swp")
	swoAbs := filepath.Join(root, "notes", ".main.md.swo")
	require.NoError(t, os.WriteFile(swpAbs, []byte("swap"), 0o644))
	require.Eventually(t, func() bool {
		for {
			select {
			case ev := <-swpEvents:
				if ev.RelPath == "notes/.main.md.swp" {
					return true
				}
			default:
				return false
			}
		}
	}, 5*time.Second, 10*time.Millisecond, "expected swap create event")
	runWatcherBatch(t, w)
	drainPublishedEvents(published)

	beforeFull := w.fullDiscoveries.Load()
	beforeGraphGen := queryGraphGeneration(t, w.intelStore)
	var beforeHash string
	require.NoError(t, w.intelStore.DB().QueryRowContext(t.Context(), `SELECT content_hash FROM notes WHERE path = 'notes/main.md'`).Scan(&beforeHash))

	require.NoError(t, os.Rename(swpAbs, swoAbs))
	require.Eventually(t, func() bool {
		for {
			select {
			case ev := <-swpEvents:
				if ev.RelPath == "notes/.main.md.swp" && ev.Op.Has(watchhub.OpRename) {
					return true
				}
			default:
				return false
			}
		}
	}, 5*time.Second, 10*time.Millisecond, "expected swap rename event")
	runWatcherBatch(t, w)

	require.Equal(t, beforeFull, w.fullDiscoveries.Load(), "hidden swap rename must not trigger full discovery")
	require.Equal(t, beforeGraphGen, queryGraphGeneration(t, w.intelStore), "hidden swap rename must not advance global graph generation")
	require.Zero(t, queryDerivedWorkCount(t, w.intelStore), "hidden swap rename must create zero derived tickets")
	for _, ev := range drainPublishedEvents(published) {
		require.NotEqual(t, appruntime.GlobalEventValidationInvalidated, ev.Kind, "hidden swap rename must not emit validation.invalidated: %+v", ev)
		require.NotEqual(t, appruntime.GlobalEventNodeChanged, ev.Kind, "hidden swap rename must not emit node.changed: %+v", ev)
	}

	// Control: an atomic save (hidden temp file renamed over notes/main.md) must
	// still rescan the parent directory and index notes/main.md.
	tmpAbs := filepath.Join(root, "notes", ".main.md.tmp")
	require.NoError(t, os.WriteFile(tmpAbs, []byte("# Main\n\nUpdated via atomic save.\n"), 0o644))
	require.NoError(t, os.Rename(tmpAbs, mainAbs))
	require.Eventually(t, func() bool {
		runWatcherBatch(t, w)
		var afterHash string
		err := w.intelStore.DB().QueryRowContext(t.Context(), `SELECT content_hash FROM notes WHERE path = 'notes/main.md'`).Scan(&afterHash)
		return err == nil && afterHash != "" && afterHash != beforeHash
	}, 5*time.Second, 20*time.Millisecond, "atomic save must still refresh and index notes/main.md")
}

// TestWatcherRound4InvalidRhizomeModuleDirEmitsValidationOnly verifies that
// creating an invalid module directory under .rhizome/modules/ (with IsDir:true
// on recursive backends like FSEvents) emits ValidationInvalidated without resync.
func TestWatcherRound4InvalidRhizomeModuleDirEmitsValidationOnly(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "a.md"), []byte("# A\n"), 0o644))

	w, published := newResyncEventWatcherFixture(t, root)
	w.requestStartupReconcile()
	runWatcherBatch(t, w)
	waitForDerivedQueueDrain(t, w.intelStore)
	drainPublishedEvents(published)

	beforeFull := w.fullDiscoveries.Load()
	beforeGraphGen := queryGraphGeneration(t, w.intelStore)

	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{
		RelPath: ".rhizome/modules/Bad_Name",
		Op:      watchhub.OpCreate,
		IsDir:   true,
	}})
	runWatcherBatch(t, w)

	var gotValidation bool
	for _, ev := range drainPublishedEvents(published) {
		if ev.Kind == appruntime.GlobalEventValidationInvalidated {
			gotValidation = true
		}
	}
	require.True(t, gotValidation, "creating .rhizome/modules/Bad_Name must emit ValidationInvalidated")
	require.Equal(t, beforeFull, w.fullDiscoveries.Load(), "invalid module dir must not trigger full discovery")
	require.Equal(t, beforeGraphGen, queryGraphGeneration(t, w.intelStore), "invalid module dir must not advance global graph generation")
}
