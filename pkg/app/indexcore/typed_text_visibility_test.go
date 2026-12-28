package indexcore_test

import (
	"context"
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
	checkPublished("new-owner")
}
