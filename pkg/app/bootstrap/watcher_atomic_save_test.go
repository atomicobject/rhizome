package bootstrap

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	"github.com/atomicobject/rhizome/pkg/vault/watchhub"
	"github.com/stretchr/testify/require"
)

func queryDocLinkTargets(t *testing.T, w *unifiedSemanticWatcher, srcPath string) []string {
	t.Helper()
	rows, err := w.intelStore.DB().QueryContext(t.Context(),
		`SELECT dst_path FROM doc_links WHERE src_type = 'code' AND dst_kind = 'note' AND src_path = ? ORDER BY dst_path`,
		srcPath,
	)
	require.NoError(t, err)
	defer rows.Close()
	var targets []string
	for rows.Next() {
		var dst string
		require.NoError(t, rows.Scan(&dst))
		targets = append(targets, dst)
	}
	require.NoError(t, rows.Err())
	return targets
}

// TestWatcherAtomicSaveUpdatesAndCreatesNotesAndCodeFiles verifies macOS kqueue
// atomic-save recovery (hidden temp file renamed over a visible target) across
// existing notes (including same-size, same-second rewrites), newly created
// notes in subdirectories and vault root, anchor code files, and non-anchor
// code_ref_files — all without escalating to full discovery.
func TestWatcherAtomicSaveUpdatesAndCreatesNotesAndCodeFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "pkg"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "scripts"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte(
		"notes:\n  includes:\n    - \"notes/**\"\n    - \"*.md\"\ncode:\n  enabled: true\n  roots:\n    - \".\"\n",
	), 0o644))

	mainAbs := filepath.Join(root, "notes", "main.md")
	otherAbs := filepath.Join(root, "notes", "other.md")
	goAbs := filepath.Join(root, "pkg", "app.go")
	shAbs := filepath.Join(root, "scripts", "deploy.sh")

	require.NoError(t, os.WriteFile(mainAbs, []byte("# Main\n\nBody AAAA.\n"), 0o644))
	require.NoError(t, os.WriteFile(otherAbs, []byte("# Other\n"), 0o644))
	require.NoError(t, os.WriteFile(goAbs, []byte("package pkg\n\n// See [[notes/main]]\nfunc Alpha() {}\n"), 0o644))
	require.NoError(t, os.WriteFile(shAbs, []byte("#!/bin/sh\n# See [[notes/main]]\necho ok\n"), 0o644))

	w, _ := newResyncEventWatcherFixture(t, root)
	w.requestStartupReconcile()
	runWatcherBatch(t, w)
	waitForDerivedQueueDrain(t, w.intelStore)

	beforeFull := w.fullDiscoveries.Load()

	// 1. Existing note atomic save with IDENTICAL byte length AND IDENTICAL whole-second mtime.
	var beforeHash string
	var beforeMtime int64
	require.NoError(t, w.intelStore.DB().QueryRowContext(t.Context(),
		`SELECT content_hash, mtime FROM notes WHERE path = 'notes/main.md'`,
	).Scan(&beforeHash, &beforeMtime))

	sameLenBody := []byte("# Main\n\nBody BBBB.\n")
	require.Len(t, sameLenBody, len("# Main\n\nBody AAAA.\n"))
	tmpMain := filepath.Join(root, "notes", ".main.md.tmp")
	require.NoError(t, os.WriteFile(tmpMain, sameLenBody, 0o644))
	sameSec := time.Unix(beforeMtime, 0)
	require.NoError(t, os.Chtimes(tmpMain, sameSec, sameSec))
	require.NoError(t, os.Rename(tmpMain, mainAbs))
	require.NoError(t, os.Chtimes(mainAbs, sameSec, sameSec))

	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{RelPath: "notes/.main.md.tmp", Op: watchhub.OpRename}})
	runWatcherBatch(t, w)

	var afterHash string
	require.NoError(t, w.intelStore.DB().QueryRowContext(t.Context(),
		`SELECT content_hash FROM notes WHERE path = 'notes/main.md'`,
	).Scan(&afterHash))
	require.NotEqual(t, beforeHash, afterHash, "same-size same-second atomic save must reindex notes/main.md")
	require.Equal(t, beforeFull, w.fullDiscoveries.Load(), "atomic save must stay scoped without full discovery")

	// 2. Newly created note via atomic save in subdir and at vault root.
	addedAbs := filepath.Join(root, "notes", "added.md")
	tmpAdded := filepath.Join(root, "notes", ".added.md.tmp")
	require.NoError(t, os.WriteFile(tmpAdded, []byte("# Added\n"), 0o644))
	require.NoError(t, os.Rename(tmpAdded, addedAbs))

	rootNoteAbs := filepath.Join(root, "root.md")
	tmpRootNote := filepath.Join(root, ".root.md.tmp")
	require.NoError(t, os.WriteFile(tmpRootNote, []byte("# Root\n"), 0o644))
	require.NoError(t, os.Rename(tmpRootNote, rootNoteAbs))

	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{
		{RelPath: "notes/.added.md.tmp", Op: watchhub.OpRename},
		{RelPath: ".root.md.tmp", Op: watchhub.OpRename},
	})
	runWatcherBatch(t, w)

	rows, err := w.intelStore.CurrentNoteMetadataRowsByPaths(t.Context(), []string{"notes/added.md", "root.md"})
	require.NoError(t, err)
	require.Contains(t, rows, "notes/added.md", "newly created subdir note via atomic save must be indexed")
	require.Contains(t, rows, "root.md", "newly created root note via atomic save must be indexed")
	require.Equal(t, beforeFull, w.fullDiscoveries.Load(), "new-file atomic saves must stay scoped")

	// 3. Anchor code file atomic save updates files.hash and doc_links.
	var beforeGoHash string
	require.NoError(t, w.intelStore.DB().QueryRowContext(t.Context(),
		`SELECT COALESCE(hash, '') FROM files WHERE path = 'pkg/app.go'`,
	).Scan(&beforeGoHash))
	tmpGo := filepath.Join(root, "pkg", ".app.go.tmp")
	require.NoError(t, os.WriteFile(tmpGo, []byte("package pkg\n\n// See [[notes/other]]\nfunc Beta() {}\n"), 0o644))
	require.NoError(t, os.Rename(tmpGo, goAbs))

	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{RelPath: "pkg/.app.go.tmp", Op: watchhub.OpRename}})
	runWatcherBatch(t, w)

	var afterGoHash string
	require.NoError(t, w.intelStore.DB().QueryRowContext(t.Context(),
		`SELECT COALESCE(hash, '') FROM files WHERE path = 'pkg/app.go'`,
	).Scan(&afterGoHash))
	require.NotEqual(t, beforeGoHash, afterGoHash, "anchor code file atomic save must reindex pkg/app.go")
	require.Equal(t, []string{"notes/other.md"}, queryDocLinkTargets(t, w, "pkg/app.go"))
	require.Equal(t, beforeFull, w.fullDiscoveries.Load())

	// 4. Non-anchor code_ref_files atomic save with IDENTICAL byte length AND
	// IDENTICAL nanosecond mtime updates code_ref_files and doc_links.
	shInfoBefore, err := os.Stat(shAbs)
	require.NoError(t, err)
	sameLenSh := []byte("#!/bin/sh\n# See [[notes/other]]\necho o\n")
	require.Len(t, sameLenSh, len("#!/bin/sh\n# See [[notes/main]]\necho ok\n"))
	tmpSh := filepath.Join(root, "scripts", ".deploy.sh.tmp")
	require.NoError(t, os.WriteFile(tmpSh, sameLenSh, 0o644))
	require.NoError(t, os.Chtimes(tmpSh, shInfoBefore.ModTime(), shInfoBefore.ModTime()))
	require.NoError(t, os.Rename(tmpSh, shAbs))
	require.NoError(t, os.Chtimes(shAbs, shInfoBefore.ModTime(), shInfoBefore.ModTime()))

	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{RelPath: "scripts/.deploy.sh.tmp", Op: watchhub.OpRename}})
	runWatcherBatch(t, w)

	require.Equal(t, []string{"notes/other.md"}, queryDocLinkTargets(t, w, "scripts/deploy.sh"))
	require.Equal(t, beforeFull, w.fullDiscoveries.Load())
}

// TestWatcherAtomicSaveHiddenSwapRenameWithUnselectedAttachmentDoesZeroChurn
// verifies that a hidden swap rename (notes/.main.md.swp -> notes/.main.md.swo)
// in a directory containing an unselected attachment (notes/map.png) produces
// zero full discoveries, zero graph revision advances, zero derived tickets,
// and zero node.changed / validation.invalidated events.
func TestWatcherAtomicSaveHiddenSwapRenameWithUnselectedAttachmentDoesZeroChurn(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte(
		"notes:\n  includes:\n    - \"notes/**\"\ncode:\n  enabled: true\n  roots:\n    - \".\"\n",
	), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "main.md"), []byte("# Main\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "map.png"), []byte("png-bytes"), 0o644))

	w, published := newResyncEventWatcherFixture(t, root)
	w.requestStartupReconcile()
	runWatcherBatch(t, w)
	waitForDerivedQueueDrain(t, w.intelStore)
	drainPublishedEvents(published)

	beforeFull := w.fullDiscoveries.Load()
	beforeGraphGen := queryGraphGeneration(t, w.intelStore)

	swpAbs := filepath.Join(root, "notes", ".main.md.swp")
	swoAbs := filepath.Join(root, "notes", ".main.md.swo")
	require.NoError(t, os.WriteFile(swpAbs, []byte("swap"), 0o644))
	require.NoError(t, os.Rename(swpAbs, swoAbs))

	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{RelPath: "notes/.main.md.swp", Op: watchhub.OpRename}})
	runWatcherBatch(t, w)

	require.Equal(t, beforeFull, w.fullDiscoveries.Load(), "hidden swap rename must not trigger full discovery")
	require.Equal(t, beforeGraphGen, queryGraphGeneration(t, w.intelStore), "hidden swap rename must not advance graph generation")
	require.Zero(t, queryDerivedWorkCount(t, w.intelStore), "hidden swap rename must create zero derived tickets")
	for _, ev := range drainPublishedEvents(published) {
		require.NotEqual(t, appruntime.GlobalEventValidationInvalidated, ev.Kind, "unselected attachment in sibling dir must not trigger validation.invalidated on swap rename: %+v", ev)
		require.NotEqual(t, appruntime.GlobalEventNodeChanged, ev.Kind, "hidden swap rename must not emit node.changed: %+v", ev)
	}
}

// TestWatcherScopedAdmissionHandlesNonAnchorCodeRefFilesCreateEditDelete verifies
// that creating, editing, and deleting a non-anchor code_ref_files source file
// flows through scoped indexcore.Publish batches without full discovery, while
// an unselected attachment in the same code-enabled vault still skips publish.
func TestWatcherScopedAdmissionHandlesNonAnchorCodeRefFilesCreateEditDelete(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "scripts"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte(
		"notes:\n  includes:\n    - \"notes/**\"\ncode:\n  enabled: true\n  roots:\n    - \".\"\n",
	), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "main.md"), []byte("# Main\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "other.md"), []byte("# Other\n"), 0o644))

	w, published := newResyncEventWatcherFixture(t, root)
	w.requestStartupReconcile()
	runWatcherBatch(t, w)
	waitForDerivedQueueDrain(t, w.intelStore)
	drainPublishedEvents(published)

	beforeFull := w.fullDiscoveries.Load()
	shRel := "scripts/deploy.sh"
	shAbs := filepath.Join(root, filepath.FromSlash(shRel))

	// 1. Create non-anchor code_ref_files file.
	require.NoError(t, os.WriteFile(shAbs, []byte("#!/bin/sh\n# See [[notes/main]]\n"), 0o644))
	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{RelPath: shRel, Op: watchhub.OpCreate}})
	runWatcherBatch(t, w)
	waitForDerivedQueueDrain(t, w.intelStore)

	codeRefRows, err := w.intelStore.LoadCodeRefFiles(t.Context())
	require.NoError(t, err)
	require.Contains(t, codeRefRows, shRel, "created non-anchor code_ref_files path must be indexed")
	require.Equal(t, []string{"notes/main.md"}, queryDocLinkTargets(t, w, shRel))
	require.Equal(t, beforeFull, w.fullDiscoveries.Load(), "create must stay scoped")

	// 2. Edit non-anchor code_ref_files file to link to another note.
	require.NoError(t, os.WriteFile(shAbs, []byte("#!/bin/sh\n# See [[notes/other]]\n"), 0o644))
	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{RelPath: shRel, Op: watchhub.OpWrite}})
	runWatcherBatch(t, w)
	waitForDerivedQueueDrain(t, w.intelStore)

	require.Equal(t, []string{"notes/other.md"}, queryDocLinkTargets(t, w, shRel))
	require.Equal(t, beforeFull, w.fullDiscoveries.Load(), "edit must stay scoped")

	// 3. Delete non-anchor code_ref_files file and confirm both code_ref_files and doc_links are retired.
	require.NoError(t, os.Remove(shAbs))
	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{RelPath: shRel, Op: watchhub.OpRemove}})
	runWatcherBatch(t, w)
	waitForDerivedQueueDrain(t, w.intelStore)

	codeRefRows, err = w.intelStore.LoadCodeRefFiles(t.Context())
	require.NoError(t, err)
	require.NotContains(t, codeRefRows, shRel, "deleted non-anchor code_ref_files path must be retired")
	require.Empty(t, queryDocLinkTargets(t, w, shRel), "deleted non-anchor file must clean up doc_links")
	require.Equal(t, beforeFull, w.fullDiscoveries.Load(), "delete must stay scoped")

	// 4. Control: unselected attachment in the same code.enabled vault must skip structural publish.
	drainPublishedEvents(published)
	beforeGraphGen := queryGraphGeneration(t, w.intelStore)
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "map.png"), []byte("png-updated"), 0o644))
	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{RelPath: "notes/map.png", Op: watchhub.OpWrite}})
	runWatcherBatch(t, w)

	require.Equal(t, beforeFull, w.fullDiscoveries.Load(), "unselected attachment must not trigger full discovery")
	require.Equal(t, beforeGraphGen, queryGraphGeneration(t, w.intelStore), "unselected attachment must not advance graph generation")
	require.Zero(t, queryDerivedWorkCount(t, w.intelStore), "unselected attachment must create zero derived tickets")
	var sawValidation bool
	for _, ev := range drainPublishedEvents(published) {
		require.NotEqual(t, appruntime.GlobalEventNodeChanged, ev.Kind)
		if ev.Kind == appruntime.GlobalEventValidationInvalidated {
			sawValidation = true
		}
	}
	require.True(t, sawValidation, "unselected attachment edit must still emit validation.invalidated")
}
