package watchhub

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/stretchr/testify/require"
)

func TestFSNotifyWatchesUserIgnoredDirsForIncludeIgnoredSubscribers(t *testing.T) {
	if os.Getenv("RZM_SKIP_FILESYSTEM_WATCH_TESTS") == "1" {
		t.Skip("filesystem watcher tests explicitly disabled")
	}
	for _, subscribeFirst := range []bool{false, true} {
		name := "subscribe_after_add_root"
		if subscribeFirst {
			name = "subscribe_before_add_root"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeFile := func(rel, content string) string {
				t.Helper()
				abs := filepath.Join(root, filepath.FromSlash(rel))
				require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
				require.NoError(t, os.WriteFile(abs, []byte(content), 0o644))
				return abs
			}
			writeFile(".rhizome/ignore", "notes/archive/\n.golangci-cache/\n.obsidian/\nvendor/\nnode_modules/\n")
			archivedAbs := writeFile("notes/archive/ignored.md", "# Ignored\n")
			writeFile(".golangci-cache/build/entry", "cache\n")
			writeFile(".obsidian/plugins/foo/data.json", "{}\n")
			writeFile("vendor/lib/pkg.go", "package lib\n")
			writeFile("node_modules/pkg/index.js", "module.exports = 1\n")

			hub, err := NewHub(root, Options{ForceFSNotify: true, Debounce: 5 * time.Millisecond})
			require.NoError(t, err)
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			hub.Start(ctx)
			t.Cleanup(func() { require.NoError(t, hub.Close()) })

			ignoredEvents := make(chan WatchEvent, 64)
			ordinaryEvents := make(chan WatchEvent, 64)
			ordinaryStale := make(chan StaleEvent, 16)

			subscribe := func() {
				unsubIgnored := hub.Subscribe("validation", Filter{
					IncludeFiles:   true,
					IncludeDirs:    true,
					IncludeHidden:  true,
					IncludeIgnored: true,
				}, func(_ context.Context, batch []WatchEvent) {
					for _, ev := range batch {
						ignoredEvents <- ev
					}
				}, nil)
				t.Cleanup(unsubIgnored)
				unsubOrdinary := hub.Subscribe("ordinary", Filter{
					IncludeFiles:  true,
					IncludeDirs:   true,
					IncludeHidden: true,
				}, func(_ context.Context, batch []WatchEvent) {
					for _, ev := range batch {
						ordinaryEvents <- ev
					}
				}, func(_ context.Context, ev StaleEvent) {
					ordinaryStale <- ev
				})
				t.Cleanup(unsubOrdinary)
			}

			if subscribeFirst {
				subscribe()
			}
			require.NoError(t, hub.AddRoot(root, RootOptions{Kind: RootNotes, WatchForIgnore: true}))
			hub.AddWatchRoots()
			if !subscribeFirst {
				subscribe()
			}
			backend := waitForBackendReady(t, hub, 5*time.Second)
			require.NotNil(t, backend)

			// Verify user-ignored notes/archive is watched while hidden and built-in default excludes are NOT.
			watchedNorm := make([]string, 0, len(backend.WatchList()))
			for _, p := range backend.WatchList() {
				watchedNorm = append(watchedNorm, paths.NormalizeAbsPathForCompare(normalizePath(p)))
			}
			require.Contains(t, watchedNorm, paths.NormalizeAbsPathForCompare(normalizePath(filepath.Join(root, "notes", "archive"))))
			for _, skipped := range []string{".golangci-cache", ".obsidian", "vendor", "node_modules"} {
				target := paths.NormalizeAbsPathForCompare(normalizePath(filepath.Join(root, skipped)))
				require.False(t, slices.Contains(watchedNorm, target), "directory %s must remain unwatched", skipped)
			}

			// 1. Editing an existing file inside notes/archive/ delivers Ignored:true ONLY to IncludeIgnored subscriber.
			require.NoError(t, os.WriteFile(archivedAbs, []byte("# Ignored\n\n## Restored\n"), 0o644))
			waitForIgnoredEvent(t, ignoredEvents, "notes/archive/ignored.md", 5*time.Second)

			// 2. Creating a new subdir notes/archive/sub/ and editing a file inside it delivers Ignored:true ONLY to IncludeIgnored subscriber.
			subDir := filepath.Join(root, "notes", "archive", "sub")
			require.NoError(t, os.MkdirAll(subDir, 0o755))
			require.Eventually(t, func() bool {
				for _, p := range backend.WatchList() {
					if normalizePath(p) == normalizePath(subDir) {
						return true
					}
				}
				return false
			}, 5*time.Second, 10*time.Millisecond, "expected watch installed for newly created ignored subdir notes/archive/sub")

			deepAbs := filepath.Join(subDir, "deep.md")
			require.NoError(t, os.WriteFile(deepAbs, []byte("# Deep\n"), 0o644))
			waitForIgnoredEvent(t, ignoredEvents, "notes/archive/sub/deep.md", 5*time.Second)
			require.NoError(t, os.WriteFile(deepAbs, []byte("# Deep\n\n## Heading\n"), 0o644))
			waitForIgnoredEvent(t, ignoredEvents, "notes/archive/sub/deep.md", 5*time.Second)

			// Ordinary subscriber must have received ZERO file/dir events and ZERO stale events from notes/archive/.
			select {
			case ev := <-ordinaryEvents:
				t.Fatalf("ordinary subscriber must not receive ignored directory events: %+v", ev)
			case ev := <-ordinaryStale:
				t.Fatalf("ordinary subscriber must not receive stale event from ignored directory: %+v", ev)
			case <-time.After(100 * time.Millisecond):
			}
		})
	}
}

func waitForIgnoredEvent(t *testing.T, ch <-chan WatchEvent, wantRel string, timeout time.Duration) {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case ev := <-ch:
			if ev.RelPath == wantRel {
				require.True(t, ev.Ignored, "event for %s must have Ignored=true", wantRel)
				require.False(t, ev.IsDir, "event for %s must be a file event", wantRel)
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for ignored event %s", wantRel)
		}
	}
}

// TestFSNotifyDuplicateIgnoredDirRenameStaysIgnored simulates Linux inotify
// delivering both IN_MOVED_FROM and IN_MOVE_SELF for a watched user-ignored
// directory moved out of the vault. After the first event untracks the watch,
// the second event (with IsDirKnown=false and ENOENT from os.Stat) must still
// classify the path as an ignored directory so dispatch coalescing does not
// clear Ignored=true or leak it to ordinary subscribers.
func TestFSNotifyDuplicateIgnoredDirRenameStaysIgnored(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes", "archive"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ignore"), []byte("notes/archive/\n"), 0o644))

	hub, err := NewHub(root, Options{DisableFSNotify: true, Debounce: 5 * time.Millisecond})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, hub.Close()) })
	hub.Start(t.Context())
	require.NoError(t, hub.AddRoot(root, RootOptions{Kind: RootNotes, WatchForIgnore: true}))

	ordinaryEvents := make(chan WatchEvent, 16)
	t.Cleanup(hub.Subscribe("ordinary", Filter{IncludeFiles: true, IncludeDirs: true, IncludeHidden: true}, func(_ context.Context, batch []WatchEvent) {
		for _, ev := range batch {
			ordinaryEvents <- ev
		}
	}, nil))

	ignoredEvents := make(chan WatchEvent, 16)
	t.Cleanup(hub.Subscribe("ignored", Filter{IncludeFiles: true, IncludeDirs: true, IncludeHidden: true, IncludeIgnored: true}, func(_ context.Context, batch []WatchEvent) {
		for _, ev := range batch {
			ignoredEvents <- ev
		}
	}, nil))

	archiveAbs := filepath.Join(root, "notes", "archive")
	hub.roots.TrackWatch(archiveAbs)
	require.NoError(t, os.Rename(archiveAbs, filepath.Join(t.TempDir(), "archive-moved")))

	// First event untracks notes/archive; second event arrives immediately after
	// while notes/archive no longer exists on disk and is no longer in watchedDirs.
	hub.handleBackendEvent(BackendEvent{Path: archiveAbs, Op: OpRename, IsDirKnown: false})
	hub.handleBackendEvent(BackendEvent{Path: archiveAbs, Op: OpRename, IsDirKnown: false})

	select {
	case ev := <-ignoredEvents:
		require.Equal(t, "notes/archive", ev.RelPath)
		require.True(t, ev.IsDir, "moved ignored directory event must have IsDir=true")
		require.True(t, ev.Ignored, "duplicate rename event must preserve Ignored=true")
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for ignored directory rename event")
	}

	select {
	case ev := <-ordinaryEvents:
		t.Fatalf("ordinary subscriber must not receive moved ignored directory event: %+v", ev)
	case <-time.After(50 * time.Millisecond):
	}
}
