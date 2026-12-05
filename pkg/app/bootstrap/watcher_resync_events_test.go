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
	"github.com/atomicobject/rhizome/pkg/vault/cache"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/atomicobject/rhizome/pkg/vault/watchhub"
	"github.com/stretchr/testify/require"
)

func newResyncEventWatcherFixture(t *testing.T, root string) (*unifiedSemanticWatcher, *cache.Service, chan publishedEvent) {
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
	policy, err := liveCacheSelectionPolicy(vaultDef, noteRT, resolved.Code)
	require.NoError(t, err)
	cacheSvc, err := cache.NewService(root, cache.Options{
		DiscoverFiles:         policy.DiscoverFiles,
		AdmitNote:             policy.Admit,
		UserExcludes:          policy.UserExcludes,
		SelectionKey:          policy.Key,
		SelectionIgnoreDigest: policy.IgnoreDigest,
		NoteRuntime:           &noteRT,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = cacheSvc.Close() })
	require.NoError(t, cacheSvc.EnsureReady(ctx))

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
		CacheService:        cacheSvc,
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
	return w, cacheSvc, published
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

	w, cacheSvc, published := newResyncEventWatcherFixture(t, root)
	w.requestStartupReconcile()
	runWatcherBatch(t, w)
	drainPublishedEvents(published)

	// Edit a typed note: must emit node.changed + validation.invalidated, NOT schema/capabilities.
	require.NoError(t, os.WriteFile(notePath, []byte("---\ntype: Project\nname: Updated\n---\n# Project\n"), 0o644))
	cacheSvc.MarkDirty("notes/project.md", cache.DirtyModified)
	runWatcherBatch(t, w)

	kinds := eventKinds(drainPublishedEvents(published))
	require.Contains(t, kinds, appruntime.GlobalEventNodeChanged)
	require.Contains(t, kinds, appruntime.GlobalEventValidationInvalidated)
	require.NotContains(t, kinds, appruntime.GlobalEventSchemaInvalidated, "editing a typed note must not invalidate schema")
	require.NotContains(t, kinds, appruntime.GlobalEventCapabilitiesInvalidated, "editing a typed note must not invalidate capabilities")
}

func TestStartupReconcileOfflineSchemaEditAndLastSchemaRemovalEmitInvalidations(t *testing.T) {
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

	w, _, published := newResyncEventWatcherFixture(t, root)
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

	w, _, published := newResyncEventWatcherFixture(t, root)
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
	root := t.TempDir()
	writeWatcherConfig(t, root, "both")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "ref.md"), []byte("# Ref\nSee [[map.png]]\n"), 0o644))

	w, _, published := newResyncEventWatcherFixture(t, root)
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
