package indexcore_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/ontology/query"
	"github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

type typedRootCoverageJSON struct {
	RequestedFirst int    `json:"requestedFirst"`
	ReturnedCount  int    `json:"returnedCount"`
	Offset         int    `json:"offset"`
	HasMore        *bool  `json:"hasMore"`
	NextOffset     *int   `json:"nextOffset"`
	Status         string `json:"status"`
}

func typedRootCoverageForAlias(t *testing.T, result query.Result, alias string) typedRootCoverageJSON {
	t.Helper()
	raw, ok := result.Extensions["typedRoots"]
	require.True(t, ok, "missing extensions.typedRoots")
	encoded, err := json.Marshal(raw)
	require.NoError(t, err)
	var byAlias map[string]typedRootCoverageJSON
	require.NoError(t, json.Unmarshal(encoded, &byAlias))
	cov, ok := byAlias[alias]
	require.True(t, ok, "missing typedRoots coverage for alias %q", alias)
	return cov
}

func requireUnknownCoverage(t *testing.T, result query.Result, alias string, returned int, msgAndArgs ...any) {
	t.Helper()
	cov := typedRootCoverageForAlias(t, result, alias)
	require.Equal(t, "unknown_candidate_bound", cov.Status, msgAndArgs...)
	require.Equal(t, returned, cov.ReturnedCount, msgAndArgs...)
	require.Nil(t, cov.HasMore, msgAndArgs...)
	require.Nil(t, cov.NextOffset, msgAndArgs...)
}

func requireCompleteCoverage(t *testing.T, result query.Result, alias string, returned int, msgAndArgs ...any) {
	t.Helper()
	cov := typedRootCoverageForAlias(t, result, alias)
	require.Equal(t, "complete", cov.Status, msgAndArgs...)
	require.Equal(t, returned, cov.ReturnedCount, msgAndArgs...)
	require.NotNil(t, cov.HasMore, msgAndArgs...)
	require.False(t, *cov.HasMore, msgAndArgs...)
	require.Nil(t, cov.NextOffset, msgAndArgs...)
}

func TestTypedTextWarnsDuringAtomicOwnerChange(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newFixture(t)
	const path = "notes/target.md"
	writeFixtureNote(t, f, ".rhizome/ontology/schema.graphql", `type Task @node(matches: ["tag:task"]) { owner: String @field }`)
	save := func(owner string) {
		t.Helper()
		writeFixtureNote(t, f, path+".tmp", "---\ntags: [task]\nowner: "+owner+"\n---\n# Target\n\nSee [[source]].\n\n## Plan\n\nWe recorded observation qz000001 on this document.\n")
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
	formats, err := f.request.NoteMetadata.FormatRuntime()
	require.NoError(t, err)
	deps := query.Deps{
		VaultDef: f.request.VaultDefinition, NoteReader: &obsidian.Note{}, Store: f.store, NoteFormats: formats,
		ExactNoteMetadataRows: func(ctx context.Context, paths []string) (map[string]store.NoteMetadataRow, error) {
			return f.request.NoteMetadata.UsableNoteMetadataRowsByPaths(ctx, f.store, paths)
		},
	}
	checkPublished := func(owner string) {
		t.Helper()
		result := query.Execute(ctx, deps, sc, prepared)
		require.Empty(t, result.Errors)
		require.Empty(t, result.Extensions["warnings"])
		require.Equal(t, []any{map[string]any{"path": path, "owner": owner}}, result.Data["matches"])
		requireCompleteCoverage(t, result, "matches", 1)
	}
	checkPublished("old")
	save("new-owner")
	request := f.request
	request.Paths = []paths.RelPath{path}
	discovery, err := indexcore.Discover(ctx, request, f.store)
	require.NoError(t, err)
	var during query.Result
	_, err = indexcore.Publish(ctx, f.lease, request, discovery, f.service, f.store, f.writer,
		indexcore.PublishOptions{AfterPreparedOwnershipCommit: func(ctx context.Context) error {
			during = query.Execute(ctx, deps, sc, prepared)
			return nil
		}})
	require.NoError(t, err)
	require.Empty(t, during.Errors)
	require.Equal(t, []any{}, during.Data["matches"])
	require.Len(t, during.Extensions["warnings"], 1)
	warning := during.Extensions["warnings"].([]query.Warning)[0]
	require.Equal(t, "source_unavailable", warning.Code)
	require.Equal(t, []string{"matches"}, warning.Path)
	require.Contains(t, warning.Message, path)
	requireUnknownCoverage(t, during, "matches", 0)
	checkPublished("new-owner")
}

type publishHookWriter struct {
	indexcore.Writer
	beforeOntology func(context.Context) error
	beforeAck      func(context.Context) error
}

func (w publishHookWriter) SubmitOntologyDelta(ctx context.Context, delta store.OntologyDelta) error {
	if w.beforeOntology != nil {
		if err := w.beforeOntology(ctx); err != nil {
			return err
		}
	}
	return w.Writer.SubmitOntologyDelta(ctx, delta)
}

func (w publishHookWriter) AcknowledgeOwnershipReconciliation(ctx context.Context, generation int64) error {
	if w.beforeAck != nil {
		if err := w.beforeAck(ctx); err != nil {
			return err
		}
	}
	return w.Writer.AcknowledgeOwnershipReconciliation(ctx, generation)
}

func TestTypedTextWarnsDuringFullDiscoveryAtomicOwnerChange(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newFixture(t)
	const path = "notes/target.md"
	const neighbor = "notes/source.md"
	writeFixtureNote(t, f, ".rhizome/ontology/schema.graphql", `type Task @node(matches: ["tag:task"]) { owner: String @field }`)
	writeFixtureNote(t, f, neighbor, "---\ntags: [task]\nowner: peer\n---\n# Source\n\nSee [[target]].\n")
	save := func(owner string) {
		t.Helper()
		writeFixtureNote(t, f, path+".tmp", "---\ntags: [task]\nowner: "+owner+"\n---\n# Target\n\nSee [[source]].\n\n## Plan\n\nWe recorded observation qz000001 on this document.\n")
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
	formats, err := f.request.NoteMetadata.FormatRuntime()
	require.NoError(t, err)
	deps := query.Deps{
		VaultDef: f.request.VaultDefinition, NoteReader: &obsidian.Note{}, Store: f.store, NoteFormats: formats,
		ExactNoteMetadataRows: func(ctx context.Context, paths []string) (map[string]store.NoteMetadataRow, error) {
			return f.request.NoteMetadata.UsableNoteMetadataRowsByPaths(ctx, f.store, paths)
		},
	}
	checkPublished := func(result query.Result, owner string) {
		t.Helper()
		require.Empty(t, result.Errors)
		require.Empty(t, result.Extensions["warnings"])
		require.Equal(t, []any{map[string]any{"path": path, "owner": owner}}, result.Data["matches"])
		requireCompleteCoverage(t, result, "matches", 1)
	}
	checkPublished(query.Execute(ctx, deps, sc, prepared), "old")

	save("new-owner")
	discovery, err := indexcore.Discover(ctx, f.request, f.store)
	require.NoError(t, err)
	require.True(t, discovery.FullDiscovery)

	var atTransition, beforeOntology, afterOntology query.Result
	var sawTransition, sawBeforeOntology, sawAfterOntology bool
	writer := publishHookWriter{
		Writer: f.writer,
		beforeOntology: func(ctx context.Context) error {
			if !sawBeforeOntology {
				sawBeforeOntology = true
				beforeOntology = query.Execute(ctx, deps, sc, prepared)
			}
			return nil
		},
		beforeAck: func(ctx context.Context) error {
			sawAfterOntology = true
			afterOntology = query.Execute(ctx, deps, sc, prepared)
			return nil
		},
	}
	_, err = indexcore.Publish(ctx, f.lease, f.request, discovery, f.service, f.store, writer,
		indexcore.PublishOptions{AfterPreparedOwnershipCommit: func(ctx context.Context) error {
			sawTransition = true
			atTransition = query.Execute(ctx, deps, sc, prepared)
			return nil
		}})
	require.NoError(t, err)
	require.True(t, sawTransition)
	require.True(t, sawBeforeOntology)
	require.True(t, sawAfterOntology)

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
		require.NotContains(t, warnings[0].Message, neighbor, name)
		requireUnknownCoverage(t, result, "matches", 0, name)
	}
	checkPublished(afterOntology, "new-owner")
	checkPublished(query.Execute(ctx, deps, sc, prepared), "new-owner")
}

func TestTypedTextWarnsDuringAliasMetadataRebuild(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newFixture(t)
	const path = "notes/target.md"
	writeFixtureNote(t, f, ".rhizome/ontology/schema.graphql", `type Task @node(matches: ["tag:task"]) { owner: String @field }`)
	save := func(alias, owner string) {
		t.Helper()
		writeFixtureNote(t, f, path+".tmp", "---\ntags: [task]\naliases: ["+alias+"]\nowner: "+owner+"\n---\n# Target\n\n## Plan\n\nWe recorded observation qz000001 on this document.\n")
		require.NoError(t, os.Rename(filepath.Join(f.root, path+".tmp"), filepath.Join(f.root, path)))
	}
	save("old-alias", "old")
	f.publish(t, f.request)

	sc, err := schema.LoadSchema(f.root)
	require.NoError(t, err)
	exec, err := query.BuildExecutableSchema(sc)
	require.NoError(t, err)
	prepared, errs := query.Prepare(exec, `{ matches: task(text: "qz000001", first: 5) { path owner } }`)
	require.Empty(t, errs)
	formats, err := f.request.NoteMetadata.FormatRuntime()
	require.NoError(t, err)
	deps := query.Deps{
		VaultDef: f.request.VaultDefinition, NoteReader: &obsidian.Note{}, Store: f.store, NoteFormats: formats,
		ExactNoteMetadataRows: func(ctx context.Context, paths []string) (map[string]store.NoteMetadataRow, error) {
			return f.request.NoteMetadata.UsableNoteMetadataRowsByPaths(ctx, f.store, paths)
		},
	}

	save("new-alias", "new-owner")
	discovery, err := indexcore.Discover(ctx, f.request, f.store)
	require.NoError(t, err)

	var beforeOntology query.Result
	var sawBeforeOntology bool
	writer := publishHookWriter{
		Writer: f.writer,
		beforeOntology: func(ctx context.Context) error {
			if !sawBeforeOntology {
				sawBeforeOntology = true
				beforeOntology = query.Execute(ctx, deps, sc, prepared)
			}
			return nil
		},
	}
	_, err = indexcore.Publish(ctx, f.lease, f.request, discovery, f.service, f.store, writer, indexcore.PublishOptions{})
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
	require.Equal(t, []any{map[string]any{"path": path, "owner": "new-owner"}}, after.Data["matches"])
	requireCompleteCoverage(t, after, "matches", 1)
}

func TestTypedTextIgnoresUnrelatedPathRestrictedPendingNote(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newFixture(t)
	f.request.VaultDefinition.Includes = []string{"tasks/*.md", "memos/*.md"}
	writeFixtureNote(t, f, ".rhizome/ontology/schema.graphql", `
type Task @node(paths: ["tasks/*.md"]) { owner: String @field }
type Memo @node(paths: ["memos/*.md"]) { owner: String @field }
`)
	require.NoError(t, os.MkdirAll(filepath.Join(f.root, "tasks"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(f.root, "memos"), 0o755))
	writeFixtureNote(t, f, "tasks/t1.md", "---\nowner: alice\n---\n# Task 1\n\nObservation qz000001.\n")
	writeFixtureNote(t, f, "memos/m1.md", "---\nowner: bob\n---\n# Memo 1\n\nInitial text.\n")
	f.publish(t, f.request)

	sc, err := schema.LoadSchema(f.root)
	require.NoError(t, err)
	exec, err := query.BuildExecutableSchema(sc)
	require.NoError(t, err)
	prepared, errs := query.Prepare(exec, `{ matches: task(text: "qz000001", first: 5) { path owner } }`)
	require.Empty(t, errs)
	formats, err := f.request.NoteMetadata.FormatRuntime()
	require.NoError(t, err)
	deps := query.Deps{
		VaultDef: f.request.VaultDefinition, NoteReader: &obsidian.Note{}, Store: f.store, NoteFormats: formats,
		ExactNoteMetadataRows: func(ctx context.Context, paths []string) (map[string]store.NoteMetadataRow, error) {
			return f.request.NoteMetadata.UsableNoteMetadataRowsByPaths(ctx, f.store, paths)
		},
		ExactNotePropertyValues: f.store.DurableNotePropertyValuesByPaths,
		ExactNoteTags:           f.store.DurableNoteTagsByPaths,
	}

	writeFixtureNote(t, f, "memos/m1.md", "---\nowner: carol\n---\n# Memo 1\n\nUpdated text.\n")
	discovery, err := indexcore.Discover(ctx, f.request, f.store)
	require.NoError(t, err)

	var atTransition, beforeOntology query.Result
	var sawTransition, sawBeforeOntology bool
	writer := publishHookWriter{
		Writer: f.writer,
		beforeOntology: func(ctx context.Context) error {
			if !sawBeforeOntology {
				sawBeforeOntology = true
				beforeOntology = query.Execute(ctx, deps, sc, prepared)
			}
			return nil
		},
	}
	_, err = indexcore.Publish(ctx, f.lease, f.request, discovery, f.service, f.store, writer,
		indexcore.PublishOptions{AfterPreparedOwnershipCommit: func(ctx context.Context) error {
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
		require.Empty(t, result.Extensions["warnings"], name)
		require.Equal(t, []any{map[string]any{"path": "tasks/t1.md", "owner": "alice"}}, result.Data["matches"], name)
		requireCompleteCoverage(t, result, "matches", 1, name)
	}
}

func TestEmbeddedRecordTextWarnsDuringAtomicSave(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := recordFixture(t)
	const path = "model/services.yaml"
	writeFixtureNote(t, f, ".rhizome/ontology/schema.graphql", `
type Service @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/*.yaml"], select: "services", key: {field: "id"}, title: ["name"], space: "test", logicalKind: "service") {
  id: String @field(path: "id")
  name: String @field(path: "name")
  owner: String @field(path: "owner")
  summary: String @field(path: "summary")
}
`)
	save := func(owner string) {
		t.Helper()
		writeFixtureNote(t, f, path+".tmp", "services:\n  - id: svc-1\n    name: Checkout\n    owner: "+owner+"\n    summary: Observation qz000001 ledger settlement\n")
		require.NoError(t, os.Rename(filepath.Join(f.root, path+".tmp"), filepath.Join(f.root, path)))
	}
	save("old")
	f.publish(t, f.request)

	sc, err := schema.LoadSchema(f.root)
	require.NoError(t, err)
	exec, err := query.BuildExecutableSchema(sc)
	require.NoError(t, err)
	prepared, errs := query.Prepare(exec, `{ matches: service(text: "qz000001", first: 5) { notePath owner } }`)
	require.Empty(t, errs)
	formats, err := f.request.NoteMetadata.FormatRuntime()
	require.NoError(t, err)
	deps := query.Deps{
		VaultDef: f.request.VaultDefinition, NoteReader: &obsidian.Note{}, Store: f.store, NoteFormats: formats,
		ExactNoteMetadataRows: func(ctx context.Context, paths []string) (map[string]store.NoteMetadataRow, error) {
			return f.request.NoteMetadata.UsableNoteMetadataRowsByPaths(ctx, f.store, paths)
		},
		ExactNotePropertyValues: f.store.DurableNotePropertyValuesByPaths,
		ExactNoteTags:           f.store.DurableNoteTagsByPaths,
	}

	before := query.Execute(ctx, deps, sc, prepared)
	require.Empty(t, before.Errors)
	require.Empty(t, before.Extensions["warnings"])
	require.Equal(t, []any{map[string]any{"notePath": path, "owner": "old"}}, before.Data["matches"])

	save("new-owner")
	scoped := f.request
	scoped.Paths = []paths.RelPath{path}
	discovery, err := indexcore.Discover(ctx, scoped, f.store)
	require.NoError(t, err)

	var atTransition, beforeOntology query.Result
	var sawTransition, sawBeforeOntology bool
	writer := publishHookWriter{
		Writer: f.writer,
		beforeOntology: func(ctx context.Context) error {
			if !sawBeforeOntology {
				sawBeforeOntology = true
				beforeOntology = query.Execute(ctx, deps, sc, prepared)
			}
			return nil
		},
	}
	_, err = indexcore.Publish(ctx, f.lease, scoped, discovery, f.service, f.store, writer,
		indexcore.PublishOptions{AfterPreparedOwnershipCommit: func(ctx context.Context) error {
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
	require.Equal(t, []any{map[string]any{"notePath": path, "owner": "new-owner"}}, after.Data["matches"])
	requireCompleteCoverage(t, after, "matches", 1)
}

func TestTypedTextCoverageAliasesAndCappedIndependenceDuringSave(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newFixture(t)
	f.request.VaultDefinition.Includes = []string{"tasks/*.md", "memos/*.md"}
	writeFixtureNote(t, f, ".rhizome/ontology/schema.graphql", `
type Task @node(paths: ["tasks/*.md"]) { owner: String @field }
type Memo @node(paths: ["memos/*.md"]) { owner: String @field }
`)
	require.NoError(t, os.MkdirAll(filepath.Join(f.root, "tasks"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(f.root, "memos"), 0o755))
	saveTask1 := func(owner string) {
		t.Helper()
		writeFixtureNote(t, f, "tasks/t1.md.tmp", "---\nowner: "+owner+"\n---\n# Task 1\n\nObservation qz000001 sharedword.\n")
		require.NoError(t, os.Rename(filepath.Join(f.root, "tasks/t1.md.tmp"), filepath.Join(f.root, "tasks/t1.md")))
	}
	saveTask1("old")
	writeFixtureNote(t, f, "tasks/t2.md", "---\nowner: bob\n---\n# Task 2\n\nStill has sharedword.\n")
	writeFixtureNote(t, f, "tasks/t3.md", "---\nowner: carol\n---\n# Task 3\n\nAlso has sharedword.\n")
	writeFixtureNote(t, f, "memos/m1.md", "---\nowner: dana\n---\n# Memo 1\n\nObservation qz000001.\n")
	f.publish(t, f.request)

	sc, err := schema.LoadSchema(f.root)
	require.NoError(t, err)
	exec, err := query.BuildExecutableSchema(sc)
	require.NoError(t, err)
	prepared, errs := query.Prepare(exec, `{
	  missed: task(text: "qz000001", first: 5) { path }
	  capped: task(text: "sharedword", first: 1) { path }
	  unaffected: memo(text: "qz000001", first: 5) { path }
	}`)
	require.Empty(t, errs)
	deps := typedTextDeps(t, f)

	saveTask1("new-owner")
	discovery, err := indexcore.Discover(ctx, f.request, f.store)
	require.NoError(t, err)
	require.True(t, discovery.FullDiscovery)

	var atTransition, beforeOntology query.Result
	var sawTransition, sawBeforeOntology bool
	writer := publishHookWriter{
		Writer: f.writer,
		beforeOntology: func(ctx context.Context) error {
			if !sawBeforeOntology {
				sawBeforeOntology = true
				beforeOntology = query.Execute(ctx, deps, sc, prepared)
			}
			return nil
		},
	}
	_, err = indexcore.Publish(ctx, f.lease, f.request, discovery, f.service, f.store, writer,
		indexcore.PublishOptions{AfterPreparedOwnershipCommit: func(ctx context.Context) error {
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
		require.Equal(t, []any{}, result.Data["missed"], name)
		require.Len(t, result.Data["capped"].([]any), 1, name)
		require.Equal(t, []any{map[string]any{"path": "memos/m1.md"}}, result.Data["unaffected"], name)

		warnings, _ := result.Extensions["warnings"].([]query.Warning)
		require.Len(t, warnings, 2, name)
		for i, alias := range []string{"missed", "capped"} {
			require.Equal(t, "source_unavailable", warnings[i].Code, name)
			require.Equal(t, []string{alias}, warnings[i].Path, name)
			require.Contains(t, warnings[i].Message, "tasks/t1.md", name)
		}

		requireUnknownCoverage(t, result, "missed", 0, name)
		cappedCov := typedRootCoverageForAlias(t, result, "capped")
		require.Equal(t, "capped", cappedCov.Status, name)
		require.Equal(t, 1, cappedCov.ReturnedCount, name)
		require.NotNil(t, cappedCov.HasMore, name)
		require.True(t, *cappedCov.HasMore, name)
		require.NotNil(t, cappedCov.NextOffset, name)
		require.Equal(t, 1, *cappedCov.NextOffset, name)
		requireCompleteCoverage(t, result, "unaffected", 1, name)
	}

	after := query.Execute(ctx, deps, sc, prepared)
	require.Empty(t, after.Errors)
	require.Empty(t, after.Extensions["warnings"])
	requireCompleteCoverage(t, after, "missed", 1)
	cappedAfter := typedRootCoverageForAlias(t, after, "capped")
	require.Equal(t, "capped", cappedAfter.Status)
	require.NotNil(t, cappedAfter.HasMore)
	require.True(t, *cappedAfter.HasMore)
	require.NotNil(t, cappedAfter.NextOffset)
	require.Equal(t, 1, *cappedAfter.NextOffset)
	requireCompleteCoverage(t, after, "unaffected", 1)
}
