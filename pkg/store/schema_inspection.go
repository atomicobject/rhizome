package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/atomicobject/rhizome/pkg/sqliteutil/migration"
	"github.com/mattn/go-sqlite3"
)

type schemaExecutor interface {
	execer
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func dropSchemaObjectsByPrefix(ctx context.Context, db schemaExecutor, kind, prefix string) error {
	rows, err := db.QueryContext(ctx, `
		SELECT name
		FROM sqlite_master
		WHERE type = ? AND name LIKE ?
	`, kind, prefix+"%")
	if err != nil {
		return err
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, name := range names {
		if _, err := db.ExecContext(ctx, `DROP `+kind+` IF EXISTS `+name); err != nil {
			return err
		}
	}
	return nil
}

func isSchemaError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "no such column"):
		return true
	case strings.Contains(msg, "no such table"):
		return true
	case strings.Contains(msg, "malformed database schema"):
		return true
	case strings.Contains(msg, "views may not be indexed"):
		return true
	case strings.Contains(msg, "cannot add a column"):
		return true
	case strings.Contains(msg, "cannot alter table"):
		return true
	case strings.Contains(msg, "is a view"):
		return true
	default:
		return false
	}
}

// isStoredDataError reports an error caused by the rows or tables a database
// holds, which a retry cannot fix and a domain reset can.
func isStoredDataError(err error) bool {
	var sqliteErr sqlite3.Error
	return sqliteutil.IsUnreadable(err) || (errors.As(err, &sqliteErr) && sqliteErr.Code == sqlite3.ErrConstraint)
}

// IsSchemaIncompatibleError reports schema-version mismatches that require
// rebuild/replacement rather than forward migration.
func IsSchemaIncompatibleError(err error) bool {
	if err == nil {
		return false
	}
	var future *migration.ErrFutureSchema
	if errors.As(err, &future) {
		return true
	}
	var missing *migration.ErrMissingStep
	if errors.As(err, &missing) {
		return true
	}
	var drift *migration.ErrSchemaDrift
	if errors.As(err, &drift) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "schema version downgrade") ||
		strings.Contains(msg, "missing migration for version")
}

func dropViewIfExists(ctx context.Context, db *sql.DB, name string) error {
	if strings.TrimSpace(name) == "" {
		return nil
	}
	_, err := db.ExecContext(ctx, `DROP VIEW IF EXISTS `+name)
	if err == nil {
		return nil
	}
	// SQLite returns "use DROP TABLE to delete table X" if X is a table; treat that as a no-op.
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "use drop table") {
		return nil
	}
	return err
}

type queryRower interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func tableExistsQuery(ctx context.Context, q queryRower, table string) (bool, error) {
	return schemaObjectExistsQuery(ctx, q, "table", table)
}

func schemaObjectExistsQuery(ctx context.Context, q queryRower, kind, name string) (bool, error) {
	var found string
	err := q.QueryRowContext(ctx, `
		SELECT name
		FROM sqlite_master
		WHERE type=? AND name=?
		LIMIT 1
	`, kind, name).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return found == name, nil
}

func tableHasColumnQuery(ctx context.Context, q queryRower, table, column string) (bool, error) {
	var found int
	err := q.QueryRowContext(ctx, `
		SELECT 1
		FROM pragma_table_info(?)
		WHERE name = ?
		LIMIT 1
	`, table, column).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return found == 1, nil
}

func indexExistsQuery(ctx context.Context, q queryRower, name string) (bool, error) {
	return schemaObjectExistsQuery(ctx, q, "index", name)
}

func (s *Store) tableExists(ctx context.Context, table string) (bool, error) {
	return tableExistsQuery(ctx, s.db, table)
}

func (s *Store) tableHasColumn(ctx context.Context, table, column string) (bool, error) {
	return tableHasColumnQuery(ctx, s.db, table, column)
}
