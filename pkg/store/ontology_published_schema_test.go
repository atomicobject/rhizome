package store

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
)

func publishedSchemaDelta(hash, source string) OntologyDelta {
	return OntologyDelta{
		FullRebuild: true,
		SchemaState: &OntologySchemaState{SchemaHash: hash, NotesHash: "notes", MaterializationVersion: 1, LoadedAt: 10, Ready: true},
		PublishedSchema: &PublishedOntologySchema{
			OntologySchemaIdentity: OntologySchemaIdentity{SchemaHash: hash, SourceHash: source, MaterializationVersion: 1},
			Files:                  []OntologySchemaFile{{Path: ".rhizome/ontology/" + source + ".graphql", SDL: []byte("# \xff " + source)}},
		},
		ReadModels: []readmodel.NodeReadModel{{FullReplace: true, NotePaths: []string{"note.md"}, Nodes: []readmodel.NodeRow{
			{NodeID: "node", NotePath: "note.md", NodeRefJSON: "{}", NodeKind: "NOTE", TypeName: "Spec", SchemaHash: hash, UpdatedAt: 10},
		}}},
	}
}

func TestPublishedOntologySchemaFollowsItsRows(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	open := func(t *testing.T) *Store {
		store, err := Open(filepath.Join(t.TempDir(), "db.sqlite"))
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, store.Close()) })
		return store
	}
	saved := func(t *testing.T, store *Store) OntologyPublication {
		t.Helper()
		publication, err := store.GetOntologyPublication(ctx)
		require.NoError(t, err)
		return publication
	}
	invalid := OntologyDelta{SchemaState: &OntologySchemaState{NotesHash: "notes", MaterializationVersion: 1, LoadedAt: 11, ErrorJSON: "[1]"}}

	t.Run("round trip", func(t *testing.T) {
		store := open(t)
		require.Equal(t, OntologyPublication{}, saved(t, store))
		delta := publishedSchemaDelta("h1", "s1")
		require.NoError(t, store.ApplyOntologyDelta(ctx, delta))
		publication := saved(t, store)
		require.Equal(t, delta.PublishedSchema.OntologySchemaIdentity, publication.Saved)
		require.Equal(t, *delta.SchemaState, publication.State)
		files, err := store.PublishedOntologySchemaFiles(ctx, publication.Saved)
		require.NoError(t, err)
		require.Equal(t, delta.PublishedSchema.Files, files, "authored bytes survive, valid UTF-8 or not")
		files, err = store.PublishedOntologySchemaFiles(ctx, OntologySchemaIdentity{SchemaHash: "h1", SourceHash: "other", MaterializationVersion: 1})
		require.NoError(t, err)
		require.Nil(t, files)
	})
	t.Run("a failed publication keeps rows and schema together", func(t *testing.T) {
		store := open(t)
		require.NoError(t, store.ApplyOntologyDelta(ctx, publishedSchemaDelta("h1", "s1")))
		next := publishedSchemaDelta("h2", "s2")
		next.Readiness = &OntologyReadinessPublication{}
		require.Error(t, store.ApplyOntologyDelta(ctx, next))
		require.Equal(t, "h1", saved(t, store).RowsSchemaHash())
		require.Equal(t, "s1", saved(t, store).Saved.SourceHash)
	})
	t.Run("an invalid schema keeps the saved one", func(t *testing.T) {
		store := open(t)
		require.NoError(t, store.ApplyOntologyDelta(ctx, publishedSchemaDelta("h1", "s1")))
		require.NoError(t, store.ApplyOntologyDelta(ctx, invalid))
		require.False(t, saved(t, store).State.Ready)
		require.Equal(t, "h1", saved(t, store).RowsSchemaHash())
	})
	t.Run("a merged invalid schema keeps the rebuild's schema", func(t *testing.T) {
		store := open(t)
		merged := publishedSchemaDelta("h1", "s1")
		MergeOntologyDelta(&merged, invalid)
		require.NoError(t, store.ApplyOntologyDelta(ctx, merged))
		require.False(t, saved(t, store).State.Ready)
		require.Equal(t, "h1", saved(t, store).RowsSchemaHash())
	})
	t.Run("a stale schema merged behind a rebuild keeps the rebuild's schema", func(t *testing.T) {
		store := open(t)
		merged := publishedSchemaDelta("h2", "s2")
		MergeOntologyDelta(&merged, OntologyDelta{PublishedSchema: publishedSchemaDelta("h1", "s1").PublishedSchema})
		require.NoError(t, store.ApplyOntologyDelta(ctx, merged))
		require.Equal(t, "s2", saved(t, store).Saved.SourceHash)
		MergeOntologyDelta(&merged, OntologyDelta{PublishedSchema: publishedSchemaDelta("h2", "s2b").PublishedSchema})
		require.NoError(t, store.ApplyOntologyDelta(ctx, merged))
		require.Equal(t, "s2b", saved(t, store).Saved.SourceHash)
	})
	t.Run("a publication without a schema drops the old one", func(t *testing.T) {
		store := open(t)
		require.NoError(t, store.ApplyOntologyDelta(ctx, publishedSchemaDelta("h1", "s1")))
		require.NoError(t, store.UpsertOntologySchemaState(ctx, OntologySchemaState{SchemaHash: "h2", NotesHash: "notes", MaterializationVersion: 1, LoadedAt: 11, Ready: true}))
		require.Empty(t, saved(t, store).Saved)
		require.Equal(t, "h2", saved(t, store).RowsSchemaHash())
		require.NoError(t, store.ApplyOntologyDelta(ctx, publishedSchemaDelta("h3", "s3")))
		require.NoError(t, store.ApplyOntologyDelta(ctx, OntologyDelta{FullRebuild: true}))
		require.Empty(t, saved(t, store))
	})
	t.Run("a schema alone is saved only for the published rows", func(t *testing.T) {
		store := open(t)
		require.NoError(t, store.ApplyOntologyDelta(ctx, publishedSchemaDelta("h1", "s1")))
		require.NoError(t, store.ApplyOntologyDelta(ctx, OntologyDelta{PublishedSchema: publishedSchemaDelta("h1", "s1b").PublishedSchema}))
		require.Equal(t, "s1b", saved(t, store).Saved.SourceHash)
		require.NoError(t, store.ApplyOntologyDelta(ctx, OntologyDelta{PublishedSchema: publishedSchemaDelta("h0", "s0").PublishedSchema}))
		require.Equal(t, "s1b", saved(t, store).Saved.SourceHash)
	})
	t.Run("each rewrite has its own name", func(t *testing.T) {
		store := open(t)
		names := map[string]bool{}
		for _, hash := range []string{"h1", "h2", "h1"} {
			require.NoError(t, store.ApplyOntologyDelta(ctx, publishedSchemaDelta(hash, "s1")))
			names[saved(t, store).Rewrite] = true
		}
		require.Len(t, names, 3)
		last := saved(t, store).Rewrite
		require.NotEmpty(t, last)
		require.NoError(t, store.ApplyOntologyDelta(ctx, OntologyDelta{PublishedSchema: publishedSchemaDelta("h1", "s1b").PublishedSchema}))
		require.Equal(t, "s1b", saved(t, store).Saved.SourceHash)
		require.Equal(t, last, saved(t, store).Rewrite, "saving new documentation rewrites no row")
	})
	t.Run("a domain reset drops it with the rows", func(t *testing.T) {
		store := open(t)
		require.NoError(t, store.ApplyOntologyDelta(ctx, publishedSchemaDelta("h1", "s1")))
		require.NoError(t, store.ResetDomain(ctx))
		require.NoError(t, store.ensureSchemaWithRecovery(ctx, currentSchemaVersion))
		require.Empty(t, saved(t, store))
	})
}

func TestSchemaSaveKeepsAMergedReadinessProof(t *testing.T) {
	merged := OntologyDelta{Readiness: &OntologyReadinessPublication{ProviderHash: "p"}}
	MergeOntologyDelta(&merged, OntologyDelta{PublishedSchema: publishedSchemaDelta("h1", "s1").PublishedSchema})
	require.NotNil(t, merged.Readiness)
	require.Equal(t, "s1", merged.PublishedSchema.SourceHash)
}

func TestPublishedOntologySchemaMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "v85.sqlite")
	v85, err := openWithOptionsAtSchemaVersion(path, OpenOptions{}, 85)
	require.NoError(t, err)
	exists, err := v85.tableExists(ctx, "ontology_published_schema")
	require.NoError(t, err)
	require.False(t, exists)
	_, err = v85.db.ExecContext(ctx, `INSERT INTO ontology_schema_state (schema_hash, notes_hash, materialization_version, loaded_at, ready) VALUES ('h1', 'notes', 1, 10, 1)`)
	require.NoError(t, err)
	require.NoError(t, v85.Close())

	for range 2 { // The second open replays nothing.
		store, err := Open(path)
		require.NoError(t, err)
		publication, err := store.GetOntologyPublication(ctx)
		require.NoError(t, err)
		require.Empty(t, publication.Saved, "an upgrade has no authored schema to save")
		require.Equal(t, "h1", publication.RowsSchemaHash())
		tx, err := store.db.BeginTx(ctx, nil)
		require.NoError(t, err)
		require.NoError(t, createOntologyPublishedSchemaTable(ctx, tx), "the step can run again")
		require.NoError(t, tx.Commit())
		require.NoError(t, store.Close())
	}
}
