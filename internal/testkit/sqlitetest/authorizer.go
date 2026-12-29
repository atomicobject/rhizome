// Package sqlitetest provides SQLite connection fixtures for tests.
package sqlitetest

import (
	"context"
	"database/sql"
	"testing"

	sqlite3 "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
)

// WithAuthorizer limits db to one connection and clears its authorizer at cleanup.
// Call the returned function to clear it earlier.
func WithAuthorizer(t *testing.T, db *sql.DB, fn func(op int, table, column, database string) int) func() {
	t.Helper()
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	conn, err := db.Conn(context.Background())
	require.NoError(t, err)
	require.NoError(t, conn.Raw(func(raw any) error {
		raw.(*sqlite3.SQLiteConn).RegisterAuthorizer(fn)
		return nil
	}))
	require.NoError(t, conn.Close())
	cleared := false
	clear := func() {
		if cleared {
			return
		}
		cleared = true
		c, err := db.Conn(context.Background())
		if err != nil {
			return
		}
		_ = c.Raw(func(raw any) error {
			raw.(*sqlite3.SQLiteConn).RegisterAuthorizer(nil)
			return nil
		})
		_ = c.Close()
	}
	t.Cleanup(clear)
	return clear
}
