package store

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/stretchr/testify/require"
)

var currentSchemaTestDB struct {
	sync.Once
	data []byte
	err  error
}

// currentSchemaTestDBPath returns a private copy of a freshly migrated,
// validated current-schema database. Tests that exercise creation, migration,
// or upgrade must open their own path instead.
func currentSchemaTestDBPath(t testing.TB, name string) string {
	t.Helper()
	currentSchemaTestDB.Do(func() {
		currentSchemaTestDB.data, currentSchemaTestDB.err = buildCurrentSchemaTestDB()
	})
	require.NoError(t, currentSchemaTestDB.err)

	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, currentSchemaTestDB.data, 0o600))
	return path
}

// buildCurrentSchemaTestDB copies the main file after the last connection
// closes, which checkpoints the WAL into it. VACUUM INTO would rewrite the
// schema cookie and void the validation proof, forcing every copy to
// revalidate on open.
func buildCurrentSchemaTestDB() ([]byte, error) {
	dir, err := os.MkdirTemp("", "rzm-store-schema-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	source := filepath.Join(dir, "current-schema.db")
	store, err := Open(source)
	if err != nil {
		return nil, err
	}
	if err := store.Checkpoint(context.Background(), true); err != nil {
		_ = store.Close()
		return nil, err
	}
	if err := store.Close(); err != nil {
		return nil, err
	}
	if info, err := os.Stat(source + "-wal"); err == nil && info.Size() > 0 {
		return nil, os.ErrExist
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return nil, err
	}
	// The copy must open as already validated, without schema work.
	check := filepath.Join(dir, "check.db")
	if err := os.WriteFile(check, data, 0o600); err != nil {
		return nil, err
	}
	reader, err := OpenReadOnlyExisting(check, context.Background(), sqliteutil.Options{})
	if err != nil {
		return nil, err
	}
	return data, reader.Close()
}
