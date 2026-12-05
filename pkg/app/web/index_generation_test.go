package web

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	"github.com/atomicobject/rhizome/pkg/app/runtimeview"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

// SPEC-0136 R4: the generation is `epoch.writes.schema.views.config`
// and each component changes when its source does.
func TestIndexGenerationChangesWithEachComponent(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	ctx := context.Background()

	initial := srv.IndexGeneration(ctx)
	require.Len(t, strings.Split(initial, "."), 5, initial)
	require.Equal(t, initial, srv.IndexGeneration(ctx), "nothing changed")

	component := func(generation string, index int) string {
		return strings.Split(generation, ".")[index]
	}
	changes := []struct {
		name  string
		index int
		apply func()
	}{
		{"content store write", 1, func() {
			require.NoError(t, fixture.intelStore.ReplaceGraphDocScores(ctx, nil))
		}},
		{"schema reload", 2, func() {
			path := filepath.Join(fixture.root, ".rhizome", "ontology", "schema.graphql")
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(path, append(data, []byte("\ntype Extra @node(paths: [\"extra/*.md\"]) {\n  name: String\n}\n")...), 0o644))
		}},
		{"view definition change", 3, func() {
			dir := filepath.Join(fixture.root, ".rhizome", "views")
			require.NoError(t, os.MkdirAll(dir, 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "specs.yaml"), []byte("apiVersion: rhizome.view.v1\nid: specs\nname: Specs\nsource: {kind: ontology_type, type: Spec}\n"), 0o644))
		}},
		{"configuration publication", 4, func() {
			srv.runtime.Live = &webRuntimeView{snapshot: runtimeview.Snapshot{IntelStore: srv.runtime.Intel(), ConfigGeneration: "published-2"}}
		}},
	}
	for _, change := range changes {
		before := srv.IndexGeneration(ctx)
		change.apply()
		after := srv.IndexGeneration(ctx)
		require.NotEqual(t, component(before, change.index), component(after, change.index), change.name)
	}

	restarted := newFixtureServer(t, fixture, nil)
	require.NotEqual(t, component(srv.IndexGeneration(ctx), 0), component(restarted.IndexGeneration(ctx), 0), "a server restart changes the epoch")
}

// SPEC-0136 R4: validation writes move ValidationGeneration without moving
// IndexGeneration, and derived-work/chunk/session bookkeeping moves neither.
func TestIndexGenerationDecoupledFromValidationAndDerivedWrites(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	ctx := context.Background()

	indexBefore := srv.IndexGeneration(ctx)
	valBefore := srv.ValidationGeneration(ctx)

	gen, err := fixture.intelStore.SetValidationRunning(ctx)
	require.NoError(t, err)
	require.Equal(t, indexBefore, srv.IndexGeneration(ctx), "SetValidationRunning must not change IndexGeneration")
	valAfterStart := srv.ValidationGeneration(ctx)
	require.NotEqual(t, valBefore, valAfterStart, "SetValidationRunning must change ValidationGeneration")

	published, err := fixture.intelStore.PublishValidationSnapshot(ctx, semdb.ValidationSnapshot{
		VaultIdentity:  "test-vault",
		Generation:     gen,
		Scope:          "vault",
		SelectedChecks: []string{"ontology"},
		Completion:     semdb.ValidationCompletionComplete,
		Checks:         []semdb.ValidationCheckSnapshot{{Check: "ontology", Outcome: semdb.ValidationCheckOutcomeCompleted}},
	})
	require.NoError(t, err)
	require.True(t, published)
	require.Equal(t, indexBefore, srv.IndexGeneration(ctx), "PublishValidationSnapshot must not change IndexGeneration")
	valAfterPublish := srv.ValidationGeneration(ctx)
	require.NotEqual(t, valAfterStart, valAfterPublish, "PublishValidationSnapshot must change ValidationGeneration")

	_, err = fixture.intelStore.MarkPublishedValidationStale(ctx, "note changed")
	require.NoError(t, err)
	require.Equal(t, indexBefore, srv.IndexGeneration(ctx), "MarkPublishedValidationStale must not change IndexGeneration")
	valAfterStale := srv.ValidationGeneration(ctx)
	require.NotEqual(t, valAfterPublish, valAfterStale, "MarkPublishedValidationStale must change ValidationGeneration")

	// Derived-work ticket writes and ReplaceIntelChunks must not change either generation.
	work, err := fixture.intelStore.MarkDerivedDirty(ctx, []codeanchor.DerivedScope{{Kind: codeanchor.DerivedNotes, Path: "specs/100-demo/plan.md"}})
	require.NoError(t, err)
	require.NoError(t, fixture.intelStore.ActivateDerivedWork(ctx, work))
	require.NoError(t, fixture.intelStore.RetryDerivedWorkBatch(ctx, work, time.Now().Add(time.Minute), false))
	matched, err := fixture.intelStore.AckDerivedWorkMatched(ctx, work)
	require.NoError(t, err)
	require.Len(t, matched, 1)
	require.NoError(t, fixture.intelStore.ReplaceIntelChunks(ctx, []string{"owner-1"}, []codeanchor.IntelChunk{
		{ChunkID: "chunk-1", OwnerID: "owner-1", OwnerType: "doc_section", Granularity: "section", ContentHash: "h1", UpdatedAt: 1},
	}))
	require.False(t, semdb.WritesOpen(semdb.WriteSequence()))
	require.Equal(t, indexBefore, srv.IndexGeneration(ctx), "derived/chunk writes must not change IndexGeneration")
	require.Equal(t, valAfterStale, srv.ValidationGeneration(ctx), "derived/chunk writes must not change ValidationGeneration")
}

// Events and the status API carry the generation, and an event published after
// a write carries a generation that includes it (SPEC-0136 R4).
func TestEventsAndStatusCarryTheIndexGeneration(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	ctx := context.Background()
	events, unsubscribe := srv.globalEvents.Subscribe()
	defer unsubscribe()

	before := srv.IndexGeneration(ctx)
	valBefore := srv.ValidationGeneration(ctx)
	require.Equal(t, before, srv.status(ctx).Generation)

	require.NoError(t, fixture.intelStore.ReplaceGraphDocScores(ctx, nil))
	srv.NotifyGlobalEvent("index.changed", nil)
	event := <-events
	require.NotEqual(t, before, event.Generation)
	require.Equal(t, srv.IndexGeneration(ctx), event.Generation)
	require.Equal(t, valBefore, event.ValidationGeneration)
	require.Equal(t, event.Generation, srv.status(ctx).Generation)

	capabilities, err := srv.publicCapabilities(ctx)
	require.NoError(t, err)
	require.Equal(t, event.Generation, capabilities.Index.Generation)

	// Validation events keep the content generation unchanged and carry the
	// updated validationGeneration.
	contentAfter := event.Generation
	_, err = fixture.intelStore.SetValidationRunning(ctx)
	require.NoError(t, err)
	srv.NotifyGlobalEvent(appruntime.GlobalEventValidateChanged, nil)
	valEvent := <-events
	require.Equal(t, contentAfter, valEvent.Generation, "validate.changed keeps content generation unchanged")
	require.NotEqual(t, valBefore, valEvent.ValidationGeneration, "validate.changed carries new validationGeneration")
	require.Equal(t, srv.ValidationGeneration(ctx), valEvent.ValidationGeneration)
}

// While the views poller runs, the views component is the poller's latest
// stamp instead of a walk of every views folder, and a views.changed event
// carries a generation that includes the change it announces.
func TestViewsGenerationUsesThePollerStamp(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	walked := srv.viewsGeneration()
	stamp := "views=fixed\n"
	srv.viewWatch.stamp.Store(&stamp)
	require.NotEqual(t, walked, srv.viewsGeneration(), "the stamp is used, not a walk")
	srv.viewWatch.stamp.Store(nil)
	require.Equal(t, walked, srv.viewsGeneration())

	events, unsubscribe := srv.globalEvents.Subscribe()
	defer unsubscribe()
	ctx, cancel := context.WithCancel(t.Context())
	done := srv.pollViewFolders(ctx, 10*time.Millisecond)
	defer func() {
		cancel()
		<-done
	}()
	require.Equal(t, walked, srv.viewsGeneration(), "the poller's stamp matches a walk")
	dir := filepath.Join(fixture.root, ".rhizome", "views", "site")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "page.yaml"), []byte(customView("site.page", "{kind: standalone}", "page.tsx")), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "page.tsx"), []byte("export default function Page() { return null }\n"), 0o644))
	timeout := time.After(10 * time.Second)
	for {
		select {
		case event := <-events:
			if event.Kind != "views.changed" {
				continue
			}
			views := strings.Split(event.Generation, ".")[3]
			require.NotEqual(t, walked, views, "the event's generation includes the change")
			require.Equal(t, views, srv.viewsGeneration())
			return
		case <-timeout:
			t.Fatal("no views.changed event")
		}
	}
}

// Once the last event-stream listener releases, the views component walks
// the folders again, so a definition edit with no stream connected still
// moves the generation.
func TestViewsGenerationMovesAfterTheLastWatchReleases(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	release := srv.watchViewFolders()
	before := srv.viewsGeneration()
	release()

	dir := filepath.Join(fixture.root, ".rhizome", "views")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "specs.yaml"), []byte("apiVersion: rhizome.view.v1\nid: specs\nname: Specs\nsource: {kind: ontology_type, type: Spec}\n"), 0o644))
	require.NotEqual(t, before, srv.viewsGeneration())
}
