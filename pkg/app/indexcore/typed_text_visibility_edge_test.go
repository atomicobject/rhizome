package indexcore_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/atomicobject/rhizome/pkg/ontology/query"
	"github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func typedTextDeps(t *testing.T, f *fixture) query.Deps {
	t.Helper()
	formats, err := f.request.NoteMetadata.FormatRuntime()
	require.NoError(t, err)
	return query.Deps{
		VaultDef:    f.request.VaultDefinition,
		NoteReader:  &obsidian.Note{},
		Store:       f.store,
		NoteFormats: formats,
		ExactNoteMetadataRows: func(ctx context.Context, notePaths []string) (map[string]store.NoteMetadataRow, error) {
			return f.request.NoteMetadata.UsableNoteMetadataRowsByPaths(ctx, f.store, notePaths)
		},
		ExactNotePropertyValues: f.store.DurableNotePropertyValuesByPaths,
		ExactNoteTags:           f.store.DurableNoteTagsByPaths,
	}
}

func TestTypedTextWarnsAfterInterruptedPublishRevertedToOriginalContent(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newFixture(t)
	const path = "notes/target.md"
	writeFixtureNote(t, f, ".rhizome/ontology/schema.graphql", `type Task @node(matches: ["tag:task"]) { owner: String @field }`)
	save := func(owner string) {
		t.Helper()
		writeFixtureNote(t, f, path+".tmp", "---\ntags: [task]\nowner: "+owner+"\n---\n# Target\n\nObservation qz000001.\n")
		require.NoError(t, os.Rename(filepath.Join(f.root, path+".tmp"), filepath.Join(f.root, path)))
	}
	save("old")
	f.publish(t, f.request)

	sc, err := schema.LoadSchema(f.root)
	require.NoError(t, err)
	exec, err := query.BuildExecutableSchema(sc)
	require.NoError(t, err)
	prepared, errs := query.Prepare(exec, `{ matches: task(text: "qz000001", first: 5) { path owner } }`)
	require.Empty(t, errs)
	deps := typedTextDeps(t, f)

	// Interrupt an edit before ontology publication commits.
	save("new")
	interruptedErr := errors.New("interrupted before ontology")
	disc1, err := indexcore.Discover(ctx, f.request, f.store)
	require.NoError(t, err)
	_, err = indexcore.Publish(ctx, f.lease, f.request, disc1, f.service, f.store, publishHookWriter{
		Writer: f.writer,
		beforeOntology: func(context.Context) error {
			return interruptedErr
		},
	}, indexcore.PublishOptions{})
	require.ErrorIs(t, err, interruptedErr)

	// Revert content back to "old" (restoring the previous NotesHash) and
	// republish; before ontology commits, typed text must still warn.
	save("old")
	disc2, err := indexcore.Discover(ctx, f.request, f.store)
	require.NoError(t, err)
	var beforeOntology query.Result
	var sawBeforeOntology bool
	_, err = indexcore.Publish(ctx, f.lease, f.request, disc2, f.service, f.store, publishHookWriter{
		Writer: f.writer,
		beforeOntology: func(ctx context.Context) error {
			if !sawBeforeOntology {
				sawBeforeOntology = true
				beforeOntology = query.Execute(ctx, deps, sc, prepared)
			}
			return nil
		},
	}, indexcore.PublishOptions{})
	require.NoError(t, err)
	require.True(t, sawBeforeOntology)
	require.Empty(t, beforeOntology.Errors)
	require.Equal(t, []any{}, beforeOntology.Data["matches"])
	warnings, _ := beforeOntology.Extensions["warnings"].([]query.Warning)
	require.Len(t, warnings, 1)
	require.Equal(t, "source_unavailable", warnings[0].Code)
	require.Equal(t, []string{"matches"}, warnings[0].Path)
	requireUnknownCoverage(t, beforeOntology, "matches", 0)

	after := query.Execute(ctx, deps, sc, prepared)
	require.Empty(t, after.Errors)
	require.Empty(t, after.Extensions["warnings"])
	require.Equal(t, []any{map[string]any{"path": path, "owner": "old"}}, after.Data["matches"])
	requireCompleteCoverage(t, after, "matches", 1)
}

func TestTypedTextWarnsDuringInPlaceTagAdditionBeforeOntologyCommits(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newFixture(t)
	const path = "notes/target.md"
	writeFixtureNote(t, f, ".rhizome/ontology/schema.graphql", `type Task @node(matches: ["tag:task"]) { owner: String @field }`)
	writeFixtureNote(t, f, path, "---\nowner: alice\n---\n# Target\n\nObservation qz000001.\n")
	f.publish(t, f.request)

	sc, err := schema.LoadSchema(f.root)
	require.NoError(t, err)
	exec, err := query.BuildExecutableSchema(sc)
	require.NoError(t, err)
	prepared, errs := query.Prepare(exec, `{ matches: task(text: "qz000001", first: 5) { path owner } }`)
	require.Empty(t, errs)
	deps := typedTextDeps(t, f)

	// Tag-only edit on an untyped note stays on the scoped in-place refresh path.
	writeFixtureNote(t, f, path, "---\ntags: [task]\nowner: alice\n---\n# Target\n\nObservation qz000001.\n")
	scoped := f.request
	scoped.Paths = []paths.RelPath{path}
	discovery, err := indexcore.Discover(ctx, scoped, f.store)
	require.NoError(t, err)
	require.False(t, discovery.FullDiscovery)

	var atTransition, beforeOntology query.Result
	var sawTransition, sawBeforeOntology bool
	_, err = indexcore.Publish(ctx, f.lease, scoped, discovery, f.service, f.store, publishHookWriter{
		Writer: f.writer,
		beforeOntology: func(ctx context.Context) error {
			if !sawBeforeOntology {
				sawBeforeOntology = true
				beforeOntology = query.Execute(ctx, deps, sc, prepared)
			}
			return nil
		},
	}, indexcore.PublishOptions{AfterPreparedOwnershipCommit: func(ctx context.Context) error {
		sawTransition = true
		atTransition = query.Execute(ctx, deps, sc, prepared)
		return nil
	}})
	require.NoError(t, err)
	require.True(t, sawTransition)
	require.True(t, sawBeforeOntology)
	for name, result := range map[string]query.Result{
		"after prepared ownership commit": atTransition,
		"before ontology publication":     beforeOntology,
	} {
		require.Empty(t, result.Errors, name)
		require.Equal(t, []any{}, result.Data["matches"], name)
		warnings, _ := result.Extensions["warnings"].([]query.Warning)
		require.Len(t, warnings, 1, name)
		require.Equal(t, "source_unavailable", warnings[0].Code, name)
		require.Equal(t, []string{"matches"}, warnings[0].Path, name)
		require.Contains(t, warnings[0].Message, path, name)
		requireUnknownCoverage(t, result, "matches", 0, name)
	}

	after := query.Execute(ctx, deps, sc, prepared)
	require.Empty(t, after.Errors)
	require.Empty(t, after.Extensions["warnings"])
	require.Equal(t, []any{map[string]any{"path": path, "owner": "alice"}}, after.Data["matches"])
	requireCompleteCoverage(t, after, "matches", 1)
}

func TestTypedTextEdgeCasesDuringFullDiscoveryPublication(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	t.Run("interface root warns and overlay suppresses warning for touched path", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		const path = "notes/target.md"
		writeFixtureNote(t, f, ".rhizome/ontology/schema.graphql", `
interface Work { owner: String }
type Task implements Work @node(matches: ["tag:task"]) { owner: String @field }
`)
		writeFixtureNote(t, f, path, "---\ntags: [task]\nowner: old\n---\n# Target\n\nObservation qz000001.\n")
		f.publish(t, f.request)

		sc, err := schema.LoadSchema(f.root)
		require.NoError(t, err)
		exec, err := query.BuildExecutableSchema(sc)
		require.NoError(t, err)
		prepared, errs := query.Prepare(exec, `{ matches: work(text: "qz000001", first: 5) { ... on NoteNode { path } } }`)
		require.Empty(t, errs)
		deps := typedTextDeps(t, f)
		overlayDeps := deps
		overlayDeps.ReadOverlay = &query.ReadOverlay{
			SourceFormat: "markdown",
			Notes:        map[string]noderead.ReadOverlayNote{path: {Deleted: true}},
		}

		writeFixtureNote(t, f, path, "---\ntags: [task]\nowner: new\n---\n# Target\n\nObservation qz000001.\n")
		discovery, err := indexcore.Discover(ctx, f.request, f.store)
		require.NoError(t, err)

		var plain, overlaid query.Result
		_, err = indexcore.Publish(ctx, f.lease, f.request, discovery, f.service, f.store, f.writer,
			indexcore.PublishOptions{AfterPreparedOwnershipCommit: func(ctx context.Context) error {
				plain = query.Execute(ctx, deps, sc, prepared)
				overlaid = query.Execute(ctx, overlayDeps, sc, prepared)
				return nil
			}})
		require.NoError(t, err)

		warnings, _ := plain.Extensions["warnings"].([]query.Warning)
		require.Len(t, warnings, 1)
		require.Equal(t, "source_unavailable", warnings[0].Code)
		require.Contains(t, warnings[0].Message, path)
		requireUnknownCoverage(t, plain, "matches", 0)

		require.Empty(t, overlaid.Errors)
		require.Empty(t, overlaid.Extensions["warnings"])
		requireCompleteCoverage(t, overlaid, "matches", 0)
	})

	t.Run("deleted note does not trigger source_unavailable", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		const path = "notes/target.md"
		writeFixtureNote(t, f, ".rhizome/ontology/schema.graphql", `type Task @node(matches: ["tag:task"]) { owner: String @field }`)
		writeFixtureNote(t, f, path, "---\ntags: [task]\nowner: old\n---\n# Target\n\nObservation qz000001.\n")
		f.publish(t, f.request)

		sc, err := schema.LoadSchema(f.root)
		require.NoError(t, err)
		exec, err := query.BuildExecutableSchema(sc)
		require.NoError(t, err)
		prepared, errs := query.Prepare(exec, `{ matches: task(text: "qz000001", first: 5) { path } }`)
		require.Empty(t, errs)
		deps := typedTextDeps(t, f)

		require.NoError(t, os.Remove(filepath.Join(f.root, path)))
		discovery, err := indexcore.Discover(ctx, f.request, f.store)
		require.NoError(t, err)

		var atTransition, beforeOntology query.Result
		var sawTransition, sawBeforeOntology bool
		_, err = indexcore.Publish(ctx, f.lease, f.request, discovery, f.service, f.store, publishHookWriter{
			Writer: f.writer,
			beforeOntology: func(ctx context.Context) error {
				if !sawBeforeOntology {
					sawBeforeOntology = true
					beforeOntology = query.Execute(ctx, deps, sc, prepared)
				}
				return nil
			},
		}, indexcore.PublishOptions{AfterPreparedOwnershipCommit: func(ctx context.Context) error {
			sawTransition = true
			atTransition = query.Execute(ctx, deps, sc, prepared)
			return nil
		}})
		require.NoError(t, err)
		require.True(t, sawTransition)
		require.True(t, sawBeforeOntology)
		require.Empty(t, atTransition.Extensions["warnings"])
		require.Empty(t, beforeOntology.Extensions["warnings"])
		requireCompleteCoverage(t, atTransition, "matches", 0)
		requireCompleteCoverage(t, beforeOntology, "matches", 0)
	})

	t.Run("fatal unreadable note does not emit source_unavailable after fatal projection", func(t *testing.T) {
		t.Parallel()
		f := recordFixture(t)
		const path = "model/services.yaml"
		writeFixtureNote(t, f, ".rhizome/ontology/schema.graphql", `
type Service @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/*.yaml"], select: "services", key: {field: "id"}, title: ["name"], space: "test", logicalKind: "service") {
  id: String @field(path: "id")
  name: String @field(path: "name")
  summary: String @field(path: "summary")
}
`)
		writeFixtureNote(t, f, path, "services:\n  - id: svc-1\n    name: Checkout\n    summary: Observation qz000001\n")
		f.publish(t, f.request)

		sc, err := schema.LoadSchema(f.root)
		require.NoError(t, err)
		exec, err := query.BuildExecutableSchema(sc)
		require.NoError(t, err)
		prepared, errs := query.Prepare(exec, `{ matches: service(text: "qz000001", first: 5) { notePath } }`)
		require.Empty(t, errs)
		deps := typedTextDeps(t, f)

		// Malformed YAML makes the structured source fatal during preparation.
		writeFixtureNote(t, f, path, "services: [\n")
		discovery, err := indexcore.Discover(ctx, f.request, f.store)
		require.NoError(t, err)

		var atTransition query.Result
		var sawTransition bool
		_, err = indexcore.Publish(ctx, f.lease, f.request, discovery, f.service, f.store, f.writer,
			indexcore.PublishOptions{AfterPreparedOwnershipCommit: func(ctx context.Context) error {
				sawTransition = true
				atTransition = query.Execute(ctx, deps, sc, prepared)
				return nil
			}})
		require.NoError(t, err)
		require.True(t, sawTransition)
		warnings, _ := atTransition.Extensions["warnings"].([]query.Warning)
		for _, w := range warnings {
			require.NotEqual(t, "source_unavailable", w.Code)
		}
		requireCompleteCoverage(t, atTransition, "matches", 0)
	})

	t.Run("unbounded pending publication marks coverage unknown_candidate_bound", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		writeFixtureNote(t, f, ".rhizome/ontology/schema.graphql", `type Task @node(matches: ["tag:task"]) { owner: String @field }`)
		writeFixtureNote(t, f, "notes/t1.md", "---\ntags: [task]\nowner: old\n---\n# T1\n\nObservation qz000001.\n")
		f.publish(t, f.request)

		sc, err := schema.LoadSchema(f.root)
		require.NoError(t, err)
		exec, err := query.BuildExecutableSchema(sc)
		require.NoError(t, err)
		prepared, errs := query.Prepare(exec, `{ matches: task(text: "qz000001", first: 5) { path } }`)
		require.Empty(t, errs)
		deps := typedTextDeps(t, f)

		// Open an ownership transition without a scoped checkpoint to trigger
		// pending.Unbounded = true while the note's lexical rows are gone.
		_, err = f.store.ApplyOwnershipTransitions(ctx, []store.OwnershipTransition{{
			Path:   "notes/t1.md",
			Target: store.OwnershipTargetNote,
			Note: &store.NoteSourceState{
				Title:             "T1",
				FormatID:          "markdown",
				ContentHash:       "unbounded-h1",
				ProviderVersion:   "v1",
				ProjectionVersion: "p1",
				Status:            store.NoteProjectionStatusStale,
				ObservedAt:        999,
			},
		}})
		require.NoError(t, err)

		res := query.Execute(ctx, deps, sc, prepared)
		require.Empty(t, res.Errors)
		require.Equal(t, []any{}, res.Data["matches"])
		warnings, _ := res.Extensions["warnings"].([]query.Warning)
		require.Len(t, warnings, 1)
		require.Equal(t, "source_unavailable", warnings[0].Code)
		require.Equal(t, []string{"matches"}, warnings[0].Path)
		requireUnknownCoverage(t, res, "matches", 0)
	})
}
