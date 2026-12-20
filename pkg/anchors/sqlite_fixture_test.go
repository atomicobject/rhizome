package codeanchor_test

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

var currentSchemaAnchorTestDB struct {
	sync.Once
	data []byte
	err  error
}

func currentSchemaAnchorTestDBPath(t *testing.T, path string) string {
	t.Helper()
	currentSchemaAnchorTestDB.Do(func() {
		dir := t.TempDir()
		source := filepath.Join(dir, "current-schema-source.db")
		store, err := semdb.Open(source)
		if err != nil {
			currentSchemaAnchorTestDB.err = err
			return
		}
		if err := store.Checkpoint(context.Background(), true); err != nil {
			_ = store.Close()
			currentSchemaAnchorTestDB.err = err
			return
		}
		if err := store.Close(); err != nil {
			currentSchemaAnchorTestDB.err = err
			return
		}
		currentSchemaAnchorTestDB.data, currentSchemaAnchorTestDB.err = os.ReadFile(source)
	})
	require.NoError(t, currentSchemaAnchorTestDB.err)
	require.NoError(t, os.WriteFile(path, currentSchemaAnchorTestDB.data, 0o600))
	return path
}
