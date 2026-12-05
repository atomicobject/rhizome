package store

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidationCodeIndexRevisionChangesOnCodeFactsAndIgnoresMtime(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "code-rev.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	emptyRev, err := store.ValidationCodeIndexRevision(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, emptyRev)

	_, err = store.DB().ExecContext(ctx, `
		INSERT INTO files(path, lang, hash, indexer_version, parse_status, mtime)
		VALUES ('src/a.go', 'go', 'hash-1', 'v1', 'ok', 100)
	`)
	require.NoError(t, err)
	rev1, err := store.ValidationCodeIndexRevision(ctx)
	require.NoError(t, err)
	require.NotEqual(t, emptyRev, rev1)

	// Changing only wall-clock mtime must not change the revision.
	_, err = store.DB().ExecContext(ctx, `UPDATE files SET mtime = 999 WHERE path = 'src/a.go'`)
	require.NoError(t, err)
	revMtimeOnly, err := store.ValidationCodeIndexRevision(ctx)
	require.NoError(t, err)
	require.Equal(t, rev1, revMtimeOnly)

	// Changing a file's content hash must change the revision.
	_, err = store.DB().ExecContext(ctx, `UPDATE files SET hash = 'hash-2' WHERE path = 'src/a.go'`)
	require.NoError(t, err)
	revHash, err := store.ValidationCodeIndexRevision(ctx)
	require.NoError(t, err)
	require.NotEqual(t, rev1, revHash)

	// Changing scope_config_hash in index_metadata must change the revision.
	_, err = store.DB().ExecContext(ctx, `INSERT OR REPLACE INTO index_metadata(key, value) VALUES (?, 'scope-1')`, MetaKeyScopeConfigHash)
	require.NoError(t, err)
	revScope, err := store.ValidationCodeIndexRevision(ctx)
	require.NoError(t, err)
	require.NotEqual(t, revHash, revScope)

	// Inserting a symbol must change the revision.
	_, err = store.DB().ExecContext(ctx, `
		INSERT INTO symbols(lang, kind, file, pkg, name, fqn, fqn_reversed)
		VALUES ('go', 'func', 'src/a.go', 'pkg', 'Foo', 'pkg.Foo', 'Foo.pkg')
	`)
	require.NoError(t, err)
	revSym, err := store.ValidationCodeIndexRevision(ctx)
	require.NoError(t, err)
	require.NotEqual(t, revScope, revSym)
}
