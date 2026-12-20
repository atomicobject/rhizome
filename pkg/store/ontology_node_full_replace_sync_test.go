//go:build fts5

package store_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/embedindex"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

type ontologyWriteCounter struct {
	*store.Store
	writes int
}

func (s *ontologyWriteCounter) UpsertEmbeddings(ctx context.Context, rows map[string]embeddings.Embedding) error {
	s.writes++
	return s.Store.UpsertEmbeddings(ctx, rows)
}

func TestOntologyFullRebuildReusesOnlyUnchangedEmbeddings(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	root := t.TempDir()
	dir := filepath.Join(root, ".rhizome", "ontology")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "schema.graphql"), []byte(`type Spec @node(paths: ["specs/*.md"]) { status: String @field }`), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "specs"), 0o755))
	spec, err := schema.LoadSchema(root)
	require.NoError(t, err)
	db, err := store.Open(filepath.Join(root, "index.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	counter := &ontologyWriteCounter{Store: db}
	info := embeddings.ProviderConfig{Provider: "test", Model: "deterministic", Dimensions: 8}
	syncer := embedindex.OntologyNodeSyncer{Store: counter, Schema: spec, ProviderInfo: info, Provider: embeddings.NewDeterministicProvider(info)}
	rebuild := func(body string) int {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(root, "specs/example.md"), []byte("# Example\n\n"+body+"\n"), 0o644))
		projection, err := ontology.ProjectNote(ctx, obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, spec, "specs/example.md")
		require.NoError(t, err)
		model, err := ontology.BuildIntelOntologyNodeReadModel(spec, projection, 1)
		require.NoError(t, err)
		model.FullReplace = true
		require.NoError(t, db.ApplyOntologyDelta(ctx, store.OntologyDelta{FullRebuild: true, ReadModels: []readmodel.NodeReadModel{model}}))
		counter.writes = 0
		require.NoError(t, syncer.SyncProjections(ctx, projection))
		return counter.writes
	}
	require.Positive(t, rebuild("Original body."))
	require.Zero(t, rebuild("Original body."))
	require.Positive(t, rebuild("New body."))
	require.Zero(t, rebuild("New body."))
}
