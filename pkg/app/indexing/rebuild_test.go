package indexing

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/embeddings"
	embsqlite "github.com/atomicobject/rhizome/pkg/embeddings/sqlite"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

func TestPrepareRebuild_ReplacesIncompatibleSchemaDB(t *testing.T) {
	vault := t.TempDir()
	dbPath := filepath.Join(vault, ".rhizome", "db.sqlite")
	require.NoError(t, os.MkdirAll(filepath.Dir(dbPath), 0o755))

	db, err := sql.Open("sqlite3", dbPath)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE schema_version (version INTEGER NOT NULL)`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO schema_version(version) VALUES (999)`)
	require.NoError(t, err)
	require.NoError(t, db.Close())
	err = PrepareFreshRebuild(t.Context(), vault, false)
	require.NoError(t, err)

	_, err = os.Stat(dbPath)
	require.ErrorIs(t, err, os.ErrNotExist, "incompatible DB must be clobbered for an explicit rebuild")
}

func TestPrepareFreshRebuild_RemovesDatabaseAndSidecars(t *testing.T) {
	vault := t.TempDir()
	dbPath := filepath.Join(vault, ".rhizome", "db.sqlite")
	require.NoError(t, os.MkdirAll(filepath.Dir(dbPath), 0o755))
	for _, path := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		require.NoError(t, os.WriteFile(path, []byte("stale"), 0o644))
	}

	require.NoError(t, PrepareFreshRebuild(t.Context(), vault, false))

	for _, path := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		_, err := os.Stat(path)
		require.ErrorIs(t, err, os.ErrNotExist, "explicit rebuild must clobber %s", path)
	}
}

// Only a former size of the provider's own makes the kept code vectors useless.
// Starting over drops them, so no other failure may cause it.
func TestRunFreshRebuildStartsOverOnlyWhenTheProvidersSizeChanged(t *testing.T) {
	changed := fmt.Errorf("flush: %w", &embsqlite.DimensionMismatchError{Have: 8, Want: 4})
	for name, test := range map[string]struct {
		dimensions int
		discard    bool
		first      error
		runs       int
	}{
		"size changed":              {first: changed, runs: 2},
		"size configured":           {dimensions: 4, first: changed, runs: 1},
		"nothing was kept":          {discard: true, first: changed, runs: 1},
		"failed for another reason": {first: errors.New("provider is down"), runs: 1},
		"succeeded":                 {runs: 1},
	} {
		t.Run(name, func(t *testing.T) {
			vault := t.TempDir()
			require.NoError(t, os.MkdirAll(filepath.Join(vault, ".rhizome"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(vault, ".rhizome", "config.yml"), fmt.Appendf(nil, "codeEmbeddings: {enabled: true, provider: openai, model: test, dimensions: %d}\n", test.dimensions), 0o600))
			runs := 0
			err := RunFreshRebuild(t.Context(), vault, test.discard, func() error {
				if runs++; runs == 1 {
					return test.first
				}
				return nil
			})
			require.Equal(t, test.runs, runs)
			if test.runs == 2 {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, test.first)
			}
		})
	}
}

// The provider can fail while the rebuild starts over, and the retry must not pay
// for the notes again.
func TestRunFreshRebuildKeepsNoteVectorsWhenStartingOverFails(t *testing.T) {
	vault := t.TempDir()
	dbPath := filepath.Join(vault, ".rhizome", "db.sqlite")
	require.NoError(t, os.MkdirAll(filepath.Dir(dbPath), 0o755))
	hash, vector := embeddings.HashText("note"), embeddings.Embedding{1, 2, 3, 4}
	store, err := semdb.Open(dbPath)
	require.NoError(t, err)
	require.NoError(t, store.UpsertEmbeddingCache(t.Context(), []semdb.EmbeddingCacheEntry{{Provider: "openai", Model: "test", TextHash: hash, Vector: vector}}))
	require.NoError(t, store.Close())

	down := errors.New("provider is down")
	failures := []error{&embsqlite.DimensionMismatchError{Have: 8, Want: 4}, down}
	err = RunFreshRebuild(t.Context(), vault, false, func() error {
		failure := failures[0]
		failures = failures[1:]
		return failure
	})
	require.ErrorIs(t, err, down)
	require.Empty(t, failures)

	store, err = semdb.Open(dbPath)
	require.NoError(t, err)
	defer func() { require.NoError(t, store.Close()) }()
	kept, err := store.EmbeddingCacheVectors(t.Context(), "openai", "test", 4, []string{hash})
	require.NoError(t, err)
	require.Equal(t, map[string]embeddings.Embedding{hash: vector}, kept)
}
