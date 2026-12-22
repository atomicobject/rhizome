package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	anchorsqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/atomicobject/rhizome/pkg/vault/watchhub"
	"github.com/stretchr/testify/require"
)

func newResyncEventWatcherFixture(t *testing.T, root string) (*unifiedSemanticWatcher, chan publishedEvent) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)

	resolved, err := repoconfig.Load(root)
	require.NoError(t, err)
	vaultDef := obsidian.VaultDefinition{Path: root, Links: obsidian.LinkTypeBoth}
	if resolved.Local != nil {
		vaultDef = repoconfig.LocalConfigToDefinition(root, resolved.Local)
	}
	noteRT := testNoteRuntime(t)

	store, err := anchorsqlite.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	noteSvc, _ := codeintel.NewCodeAnchorService(codeintel.CodeAnchorServiceConfig{
		VaultPath:   root,
		CodeCfg:     resolved.Code,
		Store:       store,
		WriteAccess: true,
	})
	indexLane := lane.New(lane.Options{LockPath: repoconfig.IndexLockPath(root), PriorityPoll: 20 * time.Millisecond})
	t.Cleanup(indexLane.Close)

	published := make(chan publishedEvent, 64)
	w := StartUnifiedSemanticWatcher(ctx, root, WatcherDeps{
		VaultDef:            vaultDef,
		NoteRuntime:         noteRT,
		CodeConfig:          resolved.Code,
		NoteMetadataIndexer: testkit.NoteMetadataIndexer(t),
		NoteSvc:             noteSvc,
		IntelStore:          store,
		Lane:                indexLane,
		Health:              newLiveHealthTracker(root),
		Configuration:       &resolved,
		Options:             &UnifiedSemanticWatcherOptions{Tick: make(chan time.Time)},
		PublishEvent: func(kind string, data any) {
			published <- publishedEvent{Kind: kind, Data: data}
		},
	}, false)
	t.Cleanup(func() { cancel(); w.stopValidationTimer(); w.stopWatchHub(); w.closeDerived() })
	return w, published
}

func runWatcherBatch(t *testing.T, w *unifiedSemanticWatcher) {
	t.Helper()
	handle := w.processOwnershipBatch()
	require.NotNil(t, handle)
	watcherJobTerminal(t, handle)
	require.NoError(t, handle.Err())
}

func drainPublishedEvents(ch chan publishedEvent) []publishedEvent {
	var out []publishedEvent
	for {
		select {
		case ev := <-ch:
			out = append(out, ev)
		default:
			return out
		}
	}
}

func eventKinds(events []publishedEvent) []string {
	out := make([]string, 0, len(events))
	for _, ev := range events {
		out = append(out, ev.Kind)
	}
	return out
}

func TestTypedNoteEditDoesNotEmitSchemaOrCapabilitiesInvalidated(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeWatcherConfig(t, root, "both")
	writeWatcherSchema(t, root, `
type Project @node(paths: ["notes/*.md"]) {
  name: String!
}
`)
	notePath := filepath.Join(root, "notes", "project.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(notePath), 0o755))
	require.NoError(t, os.WriteFile(notePath, []byte("---\ntype: Project\nname: Initial\n---\n# Project\n"), 0o644))

	w, published := newResyncEventWatcherFixture(t, root)
	w.requestStartupReconcile()
	runWatcherBatch(t, w)
	drainPublishedEvents(published)

	// Edit a typed note: must emit node.changed + validation.invalidated, NOT schema/capabilities.
	require.NoError(t, os.WriteFile(notePath, []byte("---\ntype: Project\nname: Updated\n---\n# Project\n"), 0o644))
	w.retainInputs(map[string]watchDirtyKind{"notes/project.md": watchDirtyModified}, false, nil)
	runWatcherBatch(t, w)

	kinds := eventKinds(drainPublishedEvents(published))
	require.Contains(t, kinds, appruntime.GlobalEventNodeChanged)
	require.Contains(t, kinds, appruntime.GlobalEventValidationInvalidated)
	require.NotContains(t, kinds, appruntime.GlobalEventSchemaInvalidated, "editing a typed note must not invalidate schema")
	require.NotContains(t, kinds, appruntime.GlobalEventCapabilitiesInvalidated, "editing a typed note must not invalidate capabilities")
}

func TestStartupReconcileOfflineSchemaEditAndLastSchemaRemovalEmitInvalidations(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeWatcherConfig(t, root, "both")
	writeWatcherSchema(t, root, `
type Project @node(paths: ["notes/*.md"]) {
  name: String!
}
`)
	notePath := filepath.Join(root, "notes", "project.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(notePath), 0o755))
	require.NoError(t, os.WriteFile(notePath, []byte("---\ntype: Project\nname: Alpha\n---\n# Project\n"), 0o644))

	w, published := newResyncEventWatcherFixture(t, root)
	w.requestStartupReconcile()
	runWatcherBatch(t, w)
	drainPublishedEvents(published)

	// Unchanged startup reconcile must emit zero events.
	w.requestStartupReconcile()
	runWatcherBatch(t, w)
	require.Empty(t, drainPublishedEvents(published), "unchanged startup reconcile must emit no events")

	// Simulate an offline schema edit discovered by startup reconcile (no watch event).
	writeWatcherSchema(t, root, `
type Project @node(paths: ["notes/*.md"]) {
  name: String!
  owner: String
}
`)
	w.requestStartupReconcile()
	runWatcherBatch(t, w)
	editKinds := eventKinds(drainPublishedEvents(published))
	require.Contains(t, editKinds, appruntime.GlobalEventValidationInvalidated)
	require.Contains(t, editKinds, appruntime.GlobalEventSchemaInvalidated)
	require.Contains(t, editKinds, appruntime.GlobalEventCapabilitiesInvalidated)

	// Simulate offline removal of the last schema file discovered by startup reconcile.
	require.NoError(t, os.Remove(filepath.Join(root, ".rhizome", "ontology", "schema.graphql")))
	w.requestStartupReconcile()
	runWatcherBatch(t, w)
	removeKinds := eventKinds(drainPublishedEvents(published))
	require.Contains(t, removeKinds, appruntime.GlobalEventValidationInvalidated)
	require.Contains(t, removeKinds, appruntime.GlobalEventSchemaInvalidated)
	require.Contains(t, removeKinds, appruntime.GlobalEventCapabilitiesInvalidated)
}

func TestPathlessResyncDiscoversRecipeSchemaRemovalAndUntrackedValidationInputs(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeWatcherConfig(t, root, "both")
	writeWatcherSchema(t, root, `
type Project @node(paths: ["notes/*.md"]) {
  name: String!
}
`)
	recipePath := filepath.Join(root, ".rhizome", "query-recipes", "list.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(recipePath), 0o755))
	require.NoError(t, os.WriteFile(recipePath, []byte("name: list\n"), 0o644))
	notePath := filepath.Join(root, "notes", "project.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(notePath), 0o755))
	require.NoError(t, os.WriteFile(notePath, []byte("---\ntype: Project\nname: Alpha\n---\n# Project\n"), 0o644))

	w, published := newResyncEventWatcherFixture(t, root)
	w.requestStartupReconcile()
	runWatcherBatch(t, w)
	drainPublishedEvents(published)

	// 1. Pathless resync after missed query recipe edit.
	require.NoError(t, os.WriteFile(recipePath, []byte("name: list-v2\n"), 0o644))
	w.retainInputs(nil, true, map[string]int64{"stale_overflow": 1})
	runWatcherBatch(t, w)
	recipeKinds := eventKinds(drainPublishedEvents(published))
	require.Contains(t, recipeKinds, appruntime.GlobalEventValidationInvalidated)
	require.Contains(t, recipeKinds, appruntime.GlobalEventQueryRecipeInvalidated)
	require.Contains(t, recipeKinds, appruntime.GlobalEventCapabilitiesInvalidated)

	// 2. Pathless resync after removing the last schema file.
	require.NoError(t, os.Remove(filepath.Join(root, ".rhizome", "ontology", "schema.graphql")))
	w.retainInputs(nil, true, map[string]int64{"stale_overflow": 1})
	runWatcherBatch(t, w)
	schemaRemoveKinds := eventKinds(drainPublishedEvents(published))
	require.Contains(t, schemaRemoveKinds, appruntime.GlobalEventValidationInvalidated)
	require.Contains(t, schemaRemoveKinds, appruntime.GlobalEventSchemaInvalidated)
	require.Contains(t, schemaRemoveKinds, appruntime.GlobalEventCapabilitiesInvalidated)

	// 3. Pathless resync with no tracked note/code/schema/recipe diff (e.g. untracked view or link target changed during overflow).
	w.retainInputs(nil, true, map[string]int64{"stale_overflow": 1})
	runWatcherBatch(t, w)
	resyncEvents := drainPublishedEvents(published)
	require.Contains(t, eventKinds(resyncEvents), appruntime.GlobalEventValidationInvalidated, "pathless resync must emit validation.invalidated")
	require.NotContains(t, eventKinds(resyncEvents), appruntime.GlobalEventIndexInvalidated, "resync without index changes must not emit index.invalidated")
}

func TestLinkTargetFileAndModuleRecipeEventsEmitValidationInvalidated(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeWatcherConfig(t, root, "both")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "ref.md"), []byte("# Ref\nSee [[map.png]]\n"), 0o644))

	w, published := newResyncEventWatcherFixture(t, root)
	w.requestStartupReconcile()
	runWatcherBatch(t, w)
	drainPublishedEvents(published)

	// 1. Creating a non-note link target (map.png) emits validation.invalidated without node.changed.
	mapPath := filepath.Join(root, "map.png")
	require.NoError(t, os.WriteFile(mapPath, []byte("png"), 0o644))
	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{RelPath: "map.png", AbsPath: mapPath, Op: watchhub.OpCreate}})
	runWatcherBatch(t, w)
	createKinds := eventKinds(drainPublishedEvents(published))
	require.Contains(t, createKinds, appruntime.GlobalEventValidationInvalidated, "creating link target map.png must invalidate validation")
	require.NotContains(t, createKinds, appruntime.GlobalEventNodeChanged)

	// 2. Deleting a non-note link target (map.png) emits validation.invalidated.
	require.NoError(t, os.Remove(mapPath))
	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{RelPath: "map.png", AbsPath: mapPath, Op: watchhub.OpRemove}})
	runWatcherBatch(t, w)
	deleteKinds := eventKinds(drainPublishedEvents(published))
	require.Contains(t, deleteKinds, appruntime.GlobalEventValidationInvalidated, "deleting link target map.png must invalidate validation")

	// 3. Editing a module recipe delivered through a real FSNotify watchhub passes filter and invalidates validation + query recipes + capabilities.
	recipeRel := ".rhizome/modules/team/recipes/roster.yaml"
	recipeAbs := filepath.Join(root, filepath.FromSlash(recipeRel))
	require.NoError(t, os.MkdirAll(filepath.Dir(recipeAbs), 0o755))
	require.NoError(t, os.WriteFile(recipeAbs, []byte("name: roster\n"), 0o644))
	hub, err := watchhub.NewHub(root, watchhub.Options{ForceFSNotify: true, Debounce: 5 * time.Millisecond})
	require.NoError(t, err)
	t.Cleanup(func() { _ = hub.Close() })
	hub.Start(t.Context())
	require.NoError(t, hub.AddRoot(filepath.Join(root, ".rhizome"), watchhub.RootOptions{Kind: watchhub.RootNotes, IncludeHidden: true}))
	hub.AddWatchRoots()
	delivered := make(chan []watchhub.WatchEvent, 16)
	unsub := hub.Subscribe("semantic", watchhub.Filter{IncludeFiles: true, IncludeDirs: true, IncludeHidden: true}, func(_ context.Context, events []watchhub.WatchEvent) {
		delivered <- events
	}, nil)
	t.Cleanup(unsub)
	require.NoError(t, os.WriteFile(recipeAbs, []byte("name: roster-v2\n"), 0o644))
	var got []watchhub.WatchEvent
	deadline := time.After(5 * time.Second)
	for len(got) == 0 {
		select {
		case batch := <-delivered:
			for _, ev := range batch {
				if ev.RelPath == recipeRel {
					got = append(got, ev)
				}
			}
		case <-deadline:
			t.Fatal("watchhub dropped module recipe event")
		}
	}
	w.retainHubEvents(t.Context(), got)
	runWatcherBatch(t, w)
	recipeKinds := eventKinds(drainPublishedEvents(published))
	require.Contains(t, recipeKinds, appruntime.GlobalEventValidationInvalidated)
	require.Contains(t, recipeKinds, appruntime.GlobalEventQueryRecipeInvalidated)
	require.Contains(t, recipeKinds, appruntime.GlobalEventCapabilitiesInvalidated)
}

// An explicit index publishes a config edit whose event overflowed. The
// watcher's resync must still reconcile it and invalidate capabilities.
func TestApplyPendingSelectionLeavesMissedConfigForResync(t *testing.T) {
	root := t.TempDir()
	writeWatcherConfig(t, root, "both")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "a.md"), []byte("# A\n"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "extra"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "extra", "b.md"), []byte("# B\n"), 0o644))
	w, published := newResyncEventWatcherFixture(t, root)
	w.requestStartupReconcile()
	runWatcherBatch(t, w)
	drainPublishedEvents(published)

	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte("notes:\n  includes: [\"notes/*.md\", \"extra/*.md\"]\n  links: both\n"), 0o644))
	require.NoError(t, w.applyPendingSelection())
	require.Contains(t, w.vaultDef.Includes, "extra/*.md")

	w.retainInputs(nil, true, map[string]int64{"stale_overflow": 1})
	runWatcherBatch(t, w)
	require.Contains(t, eventKinds(drainPublishedEvents(published)), appruntime.GlobalEventCapabilitiesInvalidated)
	storedPaths, err := w.intelStore.CurrentNoteMetadataPaths(t.Context())
	require.NoError(t, err)
	require.Contains(t, storedPaths, "extra/b.md")
}

func TestInternalSnapshotAdvancesOnlyForAppliedInputs(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeWatcherConfig(t, root, "both")
	writeWatcherSchema(t, root, `
type Project @node(paths: ["notes/*.md"]) {
  name: String!
}
`)
	recipeRel := ".rhizome/query-recipes/list.yaml"
	recipeAbs := filepath.Join(root, filepath.FromSlash(recipeRel))
	require.NoError(t, os.MkdirAll(filepath.Dir(recipeAbs), 0o755))
	require.NoError(t, os.WriteFile(recipeAbs, []byte("name: list\n"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "a.md"), []byte("# A\n"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "extra"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "extra", "b.md"), []byte("# B\n"), 0o644))

	w, published := newResyncEventWatcherFixture(t, root)
	w.requestStartupReconcile()
	runWatcherBatch(t, w)
	drainPublishedEvents(published)

	storedPaths, err := w.intelStore.CurrentNoteMetadataPaths(t.Context())
	require.NoError(t, err)
	require.Contains(t, storedPaths, "notes/a.md")
	require.NotContains(t, storedPaths, "extra/b.md")

	// 1. Config change (adding extra/*.md to notes.includes) is lost to overflow
	// while a recipe change is processed in a normal batch.
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte("notes:\n  includes: [\"notes/*.md\", \"extra/*.md\"]\n  links: both\n"), 0o644))
	require.NoError(t, os.WriteFile(recipeAbs, []byte("name: list-v2\n"), 0o644))
	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{RelPath: recipeRel, AbsPath: recipeAbs, Op: watchhub.OpWrite}})
	runWatcherBatch(t, w)
	drainPublishedEvents(published)

	// The recipe batch must not have applied config, and must not have advanced
	// the config baseline hash.
	storedPaths, err = w.intelStore.CurrentNoteMetadataPaths(t.Context())
	require.NoError(t, err)
	require.NotContains(t, storedPaths, "extra/b.md")

	// When the overflow resync arrives, it diffs against the baseline and
	// discovers the missed config change, reloading selection to admit extra/b.md.
	w.retainInputs(nil, true, map[string]int64{"stale_overflow": 1})
	runWatcherBatch(t, w)
	resyncEvents := drainPublishedEvents(published)
	require.Contains(t, eventKinds(resyncEvents), appruntime.GlobalEventCapabilitiesInvalidated)

	storedPaths, err = w.intelStore.CurrentNoteMetadataPaths(t.Context())
	require.NoError(t, err)
	require.Contains(t, storedPaths, "extra/b.md", "resync must discover missed config.yml selection change after an unrelated recipe batch")

	// Settle the cache recrawl triggered by ReplaceSelectionPolicy before testing subcase 2.
	settle(t, w)
	drainPublishedEvents(published)

	// 2. An ignore change lost to overflow while a recipe edit is processed must
	// still be discovered on the subsequent resync, retiring extra/b.md.
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ignore"), []byte("extra/b.md\n"), 0o644))
	require.NoError(t, os.WriteFile(recipeAbs, []byte("name: list-v3\n"), 0o644))
	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{RelPath: recipeRel, AbsPath: recipeAbs, Op: watchhub.OpWrite}})
	runWatcherBatch(t, w)
	drainPublishedEvents(published)

	storedPaths, err = w.intelStore.CurrentNoteMetadataPaths(t.Context())
	require.NoError(t, err)
	require.Contains(t, storedPaths, "extra/b.md")

	w.retainInputs(nil, true, map[string]int64{"stale_overflow": 1})
	runWatcherBatch(t, w)
	drainPublishedEvents(published)

	storedPaths, err = w.intelStore.CurrentNoteMetadataPaths(t.Context())
	require.NoError(t, err)
	require.NotContains(t, storedPaths, "extra/b.md", "resync must discover missed .rhizome/ignore change after an unrelated recipe batch")

	settle(t, w)
	drainPublishedEvents(published)

	// 3. A config.yml change lost to overflow while a schema edit is processed
	// must still be discovered on the subsequent resync.
	require.NoError(t, os.MkdirAll(filepath.Join(root, "extra2"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "extra2", "c.md"), []byte("# C\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte("notes:\n  includes: [\"notes/*.md\", \"extra/*.md\", \"extra2/*.md\"]\n  links: both\n"), 0o644))
	writeWatcherSchema(t, root, `
type Project @node(paths: ["notes/*.md"]) {
  name: String!
  owner: String
}
`)
	schemaRel := ".rhizome/ontology/schema.graphql"
	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{RelPath: schemaRel, AbsPath: filepath.Join(root, filepath.FromSlash(schemaRel)), Op: watchhub.OpWrite}})
	runWatcherBatch(t, w)
	drainPublishedEvents(published)

	storedPaths, err = w.intelStore.CurrentNoteMetadataPaths(t.Context())
	require.NoError(t, err)
	require.NotContains(t, storedPaths, "extra2/c.md")

	w.retainInputs(nil, true, map[string]int64{"stale_overflow": 1})
	runWatcherBatch(t, w)
	drainPublishedEvents(published)

	storedPaths, err = w.intelStore.CurrentNoteMetadataPaths(t.Context())
	require.NoError(t, err)
	require.Contains(t, storedPaths, "extra2/c.md", "resync must discover missed config.yml change after an unrelated schema batch")
}

func countEventKind(events []publishedEvent, kind string) int {
	n := 0
	for _, ev := range events {
		if ev.Kind == kind {
			n++
		}
	}
	return n
}

func TestCoarseLiveValidationRule(t *testing.T) {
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
  includes: ["notes/*.md"]
  links: both
code:
  enabled: false
  scan: ["src/**/*.go"]
`)
	writeFile(".rhizome/ignore", "notes/ignored.md\n")
	writeFile("notes/main.md", "# Main\nSee [[notes/ignored#Restored]] and [[docs/outside]].\n")
	ignoredAbs := writeFile("notes/ignored.md", "# Ignored\n")
	templateAbs := writeFile("starters/demo/template.yaml", "id: demo\n")
	codeScanAbs := writeFile("src/app.go", "package app\nfunc F() {}\n")
	mdRecipeRel := ".rhizome/modules/team/recipes/guide.md"
	mdRecipeAbs := writeFile(mdRecipeRel, "```query-recipe\napiVersion: rhizome.query-recipe.v1\nid: guide\n```\n")
	scriptRel := ".rhizome/modules/team/scripts/run.mjs"
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "modules", "team", "scripts"), 0o755))
	scriptAbs := filepath.Join(root, filepath.FromSlash(scriptRel))
	outsideAbs := writeFile("docs/outside.md", "# Outside\n")
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "diagnostics", "reports"), 0o755))

	w, published := newResyncEventWatcherFixture(t, root)
	w.requestStartupReconcile()
	runWatcherBatch(t, w)
	drainPublishedEvents(published)

	hub, err := watchhub.NewHub(root, watchhub.Options{ForceFSNotify: true, Debounce: 5 * time.Millisecond})
	require.NoError(t, err)
	t.Cleanup(func() { _ = hub.Close() })
	hub.Start(t.Context())
	require.NoError(t, hub.AddRoot(root, watchhub.RootOptions{Kind: watchhub.RootNotes, WatchForIgnore: true}))
	require.NoError(t, hub.AddRoot(filepath.Join(root, ".rhizome"), watchhub.RootOptions{Kind: watchhub.RootNotes, IncludeHidden: true}))
	hub.AddWatchRoots()
	require.NoError(t, hub.WaitForReady(t.Context(), 5*time.Second))

	delivered := make(chan []watchhub.WatchEvent, 64)
	unsub := hub.Subscribe("semantic", watchhub.Filter{IncludeFiles: true, IncludeDirs: true, IncludeHidden: true, IncludeIgnored: true}, func(_ context.Context, events []watchhub.WatchEvent) {
		delivered <- events
	}, nil)
	t.Cleanup(unsub)
	cacheDelivered := make(chan []watchhub.WatchEvent, 64)
	unsubCache := hub.Subscribe("cache", watchhub.Filter{IncludeFiles: true, IncludeDirs: true, IncludeHidden: true}, func(_ context.Context, events []watchhub.WatchEvent) {
		cacheDelivered <- events
	}, nil)
	t.Cleanup(unsubCache)

	waitAndRunBatch := func(t *testing.T, wantRel string) []publishedEvent {
		t.Helper()
		var got []watchhub.WatchEvent
		deadline := time.After(5 * time.Second)
		for len(got) == 0 {
			select {
			case batch := <-delivered:
				for _, ev := range batch {
					if ev.RelPath == wantRel {
						got = append(got, ev)
					}
				}
			case <-deadline:
				t.Fatalf("watchhub did not deliver event for %s", wantRel)
			}
		}
		w.retainHubEvents(t.Context(), got)
		runWatcherBatch(t, w)
		return drainPublishedEvents(published)
	}

	t.Run("ignored_md_heading_edit", func(t *testing.T) {
		// Drain any prior cache events before testing ignored delivery.
		for len(cacheDelivered) > 0 {
			<-cacheDelivered
		}
		require.NoError(t, os.WriteFile(ignoredAbs, []byte("# Ignored\n\n## Restored\n"), 0o644))
		events := waitAndRunBatch(t, "notes/ignored.md")
		require.Equal(t, 1, countEventKind(events, appruntime.GlobalEventValidationInvalidated))
		require.Equal(t, 0, countEventKind(events, appruntime.GlobalEventNodeChanged))
		// Cache subscriber (IncludeIgnored: false) must not receive the ignored file event.
		select {
		case batch := <-cacheDelivered:
			for _, ev := range batch {
				require.NotEqual(t, "notes/ignored.md", ev.RelPath, "cache subscriber must not receive ignored file events")
			}
		default:
		}
	})

	t.Run("template_yaml_edit", func(t *testing.T) {
		require.NoError(t, os.WriteFile(templateAbs, []byte("id: demo-v2\n"), 0o644))
		events := waitAndRunBatch(t, "starters/demo/template.yaml")
		require.Equal(t, 1, countEventKind(events, appruntime.GlobalEventValidationInvalidated))
		require.Equal(t, 0, countEventKind(events, appruntime.GlobalEventNodeChanged))
	})

	t.Run("code_scan_edit_with_code_disabled", func(t *testing.T) {
		require.NoError(t, os.WriteFile(codeScanAbs, []byte("package app\n// [[notes/main]]\nfunc F() {}\n"), 0o644))
		events := waitAndRunBatch(t, "src/app.go")
		require.Equal(t, 1, countEventKind(events, appruntime.GlobalEventValidationInvalidated))
		require.Equal(t, 0, countEventKind(events, appruntime.GlobalEventNodeChanged))
	})

	t.Run("markdown_recipe_edit", func(t *testing.T) {
		require.NoError(t, os.WriteFile(mdRecipeAbs, []byte("```query-recipe\napiVersion: rhizome.query-recipe.v1\nid: guide-v2\n```\n"), 0o644))
		events := waitAndRunBatch(t, mdRecipeRel)
		require.Equal(t, 1, countEventKind(events, appruntime.GlobalEventValidationInvalidated))
		require.Equal(t, 1, countEventKind(events, appruntime.GlobalEventQueryRecipeInvalidated))
		require.Equal(t, 1, countEventKind(events, appruntime.GlobalEventCapabilitiesInvalidated))
		require.Equal(t, 0, countEventKind(events, appruntime.GlobalEventNodeChanged))
	})

	t.Run("script_target_restore", func(t *testing.T) {
		require.NoError(t, os.WriteFile(scriptAbs, []byte("console.log('restored')\n"), 0o755))
		events := waitAndRunBatch(t, scriptRel)
		require.Equal(t, 1, countEventKind(events, appruntime.GlobalEventValidationInvalidated))
		require.Equal(t, 0, countEventKind(events, appruntime.GlobalEventNodeChanged))
	})

	t.Run("md_outside_includes", func(t *testing.T) {
		require.NoError(t, os.WriteFile(outsideAbs, []byte("# Outside\n\nUpdated body.\n"), 0o644))
		events := waitAndRunBatch(t, "docs/outside.md")
		require.Equal(t, 1, countEventKind(events, appruntime.GlobalEventValidationInvalidated))
		require.Equal(t, 0, countEventKind(events, appruntime.GlobalEventNodeChanged))
	})

	t.Run("coalesces_multiple_non_index_edits", func(t *testing.T) {
		w.retainHubEvents(t.Context(), []watchhub.WatchEvent{
			{RelPath: "starters/demo/template.yaml", AbsPath: templateAbs, Op: watchhub.OpWrite},
			{RelPath: "src/app.go", AbsPath: codeScanAbs, Op: watchhub.OpWrite},
			{RelPath: "docs/outside.md", AbsPath: outsideAbs, Op: watchhub.OpWrite},
		})
		runWatcherBatch(t, w)
		events := drainPublishedEvents(published)
		require.Equal(t, 1, countEventKind(events, appruntime.GlobalEventValidationInvalidated))
		require.Equal(t, 0, countEventKind(events, appruntime.GlobalEventNodeChanged))
	})

	t.Run("diagnostics_write_emits_none", func(t *testing.T) {
		for len(delivered) > 0 {
			<-delivered
		}
		diagRel := ".rhizome/diagnostics/reports/run-1.json"
		diagAbs := filepath.Join(root, filepath.FromSlash(diagRel))
		require.NoError(t, os.WriteFile(diagAbs, []byte(`{"ok":true}`), 0o644))
		select {
		case batch := <-delivered:
			for _, ev := range batch {
				require.NotEqual(t, diagRel, ev.RelPath, "watchhub must drop .rhizome/diagnostics writes at ingress")
			}
		case <-time.After(150 * time.Millisecond):
		}

		// Even if passed directly, Rhizome-owned diagnostics outputs emit no invalidation.
		w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{RelPath: diagRel, AbsPath: diagAbs, Op: watchhub.OpCreate}})
		runWatcherBatch(t, w)
		events := drainPublishedEvents(published)
		require.Equal(t, 0, countEventKind(events, appruntime.GlobalEventValidationInvalidated))
	})
}

func TestSchemaEditEmitsSingleCapabilitiesAndCommentConfigEditSkipsSchemaInvalidated(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeWatcherConfig(t, root, "both")
	writeWatcherSchema(t, root, `
type Project @node(paths: ["notes/*.md"]) {
  name: String!
}
`)
	recipeRel := ".rhizome/query-recipes/list.yaml"
	recipeAbs := filepath.Join(root, filepath.FromSlash(recipeRel))
	require.NoError(t, os.MkdirAll(filepath.Dir(recipeAbs), 0o755))
	require.NoError(t, os.WriteFile(recipeAbs, []byte("name: list\n"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "project.md"), []byte("---\ntype: Project\nname: Alpha\n---\n# Alpha\n"), 0o644))

	w, published := newResyncEventWatcherFixture(t, root)
	w.requestStartupReconcile()
	runWatcherBatch(t, w)
	drainPublishedEvents(published)

	// 1. A schema edit emits schema.invalidated once and capabilities.invalidated once (not twice).
	schemaRel := ".rhizome/ontology/schema.graphql"
	schemaAbs := filepath.Join(root, filepath.FromSlash(schemaRel))
	writeWatcherSchema(t, root, `
type Project @node(paths: ["notes/*.md"]) {
  name: String!
  owner: String
}
`)
	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{RelPath: schemaRel, AbsPath: schemaAbs, Op: watchhub.OpWrite}})
	runWatcherBatch(t, w)
	schemaEvents := drainPublishedEvents(published)
	require.Equal(t, 1, countEventKind(schemaEvents, appruntime.GlobalEventSchemaInvalidated))
	require.Equal(t, 1, countEventKind(schemaEvents, appruntime.GlobalEventCapabilitiesInvalidated), "schema edit must emit capabilities.invalidated once, not twice")
	require.Equal(t, 1, countEventKind(schemaEvents, appruntime.GlobalEventValidationInvalidated))

	// A label-only edit keeps the stored index current, and open pages still reload it.
	writeWatcherSchema(t, root, `
type Project @node(paths: ["notes/*.md"]) @display(plural: "Initiatives") {
  name: String!
  owner: String
}
`)
	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{RelPath: schemaRel, AbsPath: schemaAbs, Op: watchhub.OpWrite}})
	runWatcherBatch(t, w)
	require.Equal(t, 1, countEventKind(drainPublishedEvents(published), appruntime.GlobalEventSchemaInvalidated), "a label-only edit must emit schema.invalidated")

	// 2. A comment-only config.yml edit must NOT emit schema.invalidated,
	// while still emitting capabilities.invalidated once and validation.invalidated once.
	configRel := ".rhizome/config.yml"
	configAbs := filepath.Join(root, filepath.FromSlash(configRel))
	rawConfig, err := os.ReadFile(configAbs)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(configAbs, append(rawConfig, []byte("# comment-only edit\n")...), 0o644))
	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{{RelPath: configRel, AbsPath: configAbs, Op: watchhub.OpWrite}})
	runWatcherBatch(t, w)
	configEvents := drainPublishedEvents(published)
	require.Equal(t, 0, countEventKind(configEvents, appruntime.GlobalEventSchemaInvalidated), "comment-only config.yml edit must not emit schema.invalidated")
	require.Equal(t, 1, countEventKind(configEvents, appruntime.GlobalEventCapabilitiesInvalidated))
	require.Equal(t, 1, countEventKind(configEvents, appruntime.GlobalEventValidationInvalidated))

	// 3. A combined schema + recipe batch emits one capabilities.invalidated carrying both paths.
	writeWatcherSchema(t, root, `
type Project @node(paths: ["notes/*.md"]) {
  name: String!
  owner: String
  phase: String
}
`)
	require.NoError(t, os.WriteFile(recipeAbs, []byte("name: list-v2\n"), 0o644))
	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{
		{RelPath: schemaRel, AbsPath: schemaAbs, Op: watchhub.OpWrite},
		{RelPath: recipeRel, AbsPath: recipeAbs, Op: watchhub.OpWrite},
	})
	runWatcherBatch(t, w)
	combinedEvents := drainPublishedEvents(published)
	require.Equal(t, 1, countEventKind(combinedEvents, appruntime.GlobalEventSchemaInvalidated))
	require.Equal(t, 1, countEventKind(combinedEvents, appruntime.GlobalEventCapabilitiesInvalidated))
	for _, ev := range combinedEvents {
		if ev.Kind == appruntime.GlobalEventCapabilitiesInvalidated {
			fields, ok := ev.Data.(map[string]any)
			require.True(t, ok)
			require.ElementsMatch(t, []string{schemaRel, recipeRel}, fields["paths"])
		}
	}
}
