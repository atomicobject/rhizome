package snapshot

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/mattn/go-sqlite3"
)

func buildFileSQLiteDSN(dbPath string, mode string, queryOnly bool, journalMode string, busyTimeoutMs int) string {
	slashPath := filepath.ToSlash(dbPath)
	if runtime.GOOS == "windows" {
		if !strings.HasPrefix(slashPath, "/") && !strings.HasPrefix(slashPath, "//") {
			slashPath = "/" + slashPath
		}
	} else if !strings.HasPrefix(slashPath, "/") {
		slashPath = "/" + slashPath
	}

	u := &url.URL{Scheme: "file", Path: slashPath}
	q := url.Values{}
	if mode != "" {
		q.Set("mode", mode)
	}
	if queryOnly {
		q.Set("_query_only", "on")
	}
	if journalMode != "" {
		q.Set("_journal_mode", journalMode)
	}
	if busyTimeoutMs > 0 {
		q.Set("_busy_timeout", strconv.Itoa(busyTimeoutMs))
	}
	q.Set("_foreign_keys", "on")
	u.RawQuery = q.Encode()
	return u.String()
}

func openSourceSQLiteForBackup(ctx context.Context, srcDBPath string) (*sql.DB, *sql.Conn, int, error) {
	if err := sqliteutil.EnsureSQLiteVec(); err != nil {
		return nil, nil, 0, fmt.Errorf("snapshot: init sqlite-vec: %w", err)
	}

	modes := []string{"rw", "ro"}
	var lastErr error
	for _, mode := range modes {
		dsn := buildFileSQLiteDSN(srcDBPath, mode, true, "", 10000)
		db, err := sql.Open("sqlite3", dsn)
		if err != nil {
			lastErr = err
			continue
		}
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)

		conn, err := db.Conn(ctx)
		if err != nil {
			_ = db.Close()
			lastErr = err
			if mode == "rw" && isSQLiteReadOnlyOrPermError(err) {
				continue
			}
			return nil, nil, 0, fmt.Errorf("snapshot: open source database connection: %w", err)
		}

		schemaVersion, err := pinSourceSnapshotAndReadSchemaVersion(ctx, conn)
		if err != nil {
			_ = conn.Close()
			_ = db.Close()
			lastErr = err
			if mode == "rw" && isSQLiteReadOnlyOrPermError(err) {
				continue
			}
			return nil, nil, 0, err
		}
		return db, conn, schemaVersion, nil
	}
	return nil, nil, 0, fmt.Errorf("snapshot: open source database for backup: %w", lastErr)
}

func isSQLiteReadOnlyOrPermError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrPermission) {
		return true
	}
	var sqliteErr sqlite3.Error
	if errors.As(err, &sqliteErr) {
		return sqliteErr.Code == sqlite3.ErrReadonly || sqliteErr.Code == sqlite3.ErrPerm || sqliteErr.Code == sqlite3.ErrCantOpen
	}
	return false
}

func pinSourceSnapshotAndReadSchemaVersion(ctx context.Context, conn *sql.Conn) (int, error) {
	if _, err := conn.ExecContext(ctx, `BEGIN DEFERRED`); err != nil {
		return 0, fmt.Errorf("snapshot: begin source read transaction: %w", err)
	}
	rollback := true
	defer func() {
		if rollback {
			_, _ = conn.ExecContext(context.WithoutCancel(ctx), `ROLLBACK`)
		}
	}()

	var masterCount int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master`).Scan(&masterCount); err != nil {
		return 0, fmt.Errorf("%w: read source sqlite_master: %w", ErrDatabaseMismatch, err)
	}
	var schemaVersion int
	if err := conn.QueryRowContext(ctx, `PRAGMA schema_version`).Scan(&schemaVersion); err != nil {
		return 0, fmt.Errorf("%w: read source schema_version: %w", ErrDatabaseMismatch, err)
	}
	rollback = false
	return schemaVersion, nil
}

// backupLiveSQLiteDB performs a real SQLite3 online backup from a live (possibly
// WAL-active) database into a new private detached file, switches the detached
// copy into standalone DELETE journal mode, and restores its exact pinned
// schema_version cookie (which sqlite3_backup_step resets to iDestSchema+1)
// without modifying the source database or regenerating any schema proof.
func backupLiveSQLiteDB(ctx context.Context, srcDBPath, destDBPath string) error {
	srcDB, srcSQLConn, srcSchemaVersion, err := openSourceSQLiteForBackup(ctx, srcDBPath)
	if err != nil {
		return err
	}

	var srcCloseErr error
	closeSource := func() error {
		if srcSQLConn == nil && srcDB == nil {
			return nil
		}
		var rbErr, connErr, dbErr error
		if srcSQLConn != nil {
			_, rbErr = srcSQLConn.ExecContext(context.WithoutCancel(ctx), `ROLLBACK`)
			connErr = srcSQLConn.Close()
			srcSQLConn = nil
		}
		if srcDB != nil {
			dbErr = srcDB.Close()
			srcDB = nil
		}
		return errors.Join(rbErr, connErr, dbErr)
	}
	defer func() {
		_ = closeSource()
	}()

	f, err := os.OpenFile(destDBPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("snapshot: create backup file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("snapshot: close initial backup file: %w", err)
	}

	destDSN := buildFileSQLiteDSN(destDBPath, "rw", false, "DELETE", 5000)
	destDB, err := sql.Open("sqlite3", destDSN)
	if err != nil {
		return fmt.Errorf("snapshot: open backup destination: %w", err)
	}
	destDB.SetMaxOpenConns(1)
	destDB.SetMaxIdleConns(1)

	destSQLConn, err := destDB.Conn(ctx)
	if err != nil {
		_ = destDB.Close()
		return fmt.Errorf("snapshot: acquire backup destination connection: %w", err)
	}

	backupErr := destSQLConn.Raw(func(destDriver any) error {
		destConn, ok := destDriver.(*sqlite3.SQLiteConn)
		if !ok {
			return fmt.Errorf("snapshot: unexpected destination sqlite driver %T", destDriver)
		}
		return srcSQLConn.Raw(func(srcDriver any) error {
			srcConn, ok := srcDriver.(*sqlite3.SQLiteConn)
			if !ok {
				return fmt.Errorf("snapshot: unexpected source sqlite driver %T", srcDriver)
			}
			backup, err := destConn.Backup("main", srcConn, "main")
			if err != nil {
				return fmt.Errorf("snapshot: init sqlite online backup: %w", err)
			}
			defer func() {
				if backup != nil {
					_ = backup.Finish()
				}
			}()

			const pagesPerStep = 256
			const maxStalledSteps = 200
			prevRemaining := -1
			stalled := 0
			for {
				if err := ctx.Err(); err != nil {
					return err
				}
				done, err := backup.Step(pagesPerStep)
				if err != nil {
					return fmt.Errorf("snapshot: step sqlite online backup: %w", err)
				}
				if done {
					break
				}
				rem := backup.Remaining()
				if prevRemaining >= 0 && rem >= prevRemaining {
					stalled++
					if stalled > maxStalledSteps {
						return fmt.Errorf("%w: online backup stalled on busy source database", ErrDatabaseMismatch)
					}
					timer := time.NewTimer(5 * time.Millisecond)
					select {
					case <-ctx.Done():
						timer.Stop()
						return ctx.Err()
					case <-timer.C:
					}
				} else {
					stalled = 0
				}
				prevRemaining = rem
			}

			finishErr := backup.Finish()
			backup = nil
			if finishErr != nil {
				return fmt.Errorf("snapshot: finish sqlite online backup: %w", finishErr)
			}
			return nil
		})
	})

	destConnCloseErr := destSQLConn.Close()
	destDBCloseErr := destDB.Close()
	srcCloseErr = closeSource()
	if err := errors.Join(backupErr, destConnCloseErr, destDBCloseErr, srcCloseErr); err != nil {
		return err
	}

	return finalizeDetachedBackup(ctx, destDBPath, srcSchemaVersion)
}

func finalizeDetachedBackup(ctx context.Context, dbPath string, expectedSchemaVersion int) error {
	dsn := buildFileSQLiteDSN(dbPath, "rw", false, "", 5000)
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return fmt.Errorf("snapshot: open detached backup for finalization: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	finalizeErr := func() error {
		conn, err := db.Conn(ctx)
		if err != nil {
			return fmt.Errorf("snapshot: acquire detached backup connection: %w", err)
		}
		defer func() { _ = conn.Close() }()

		var mode string
		if err := conn.QueryRowContext(ctx, `PRAGMA journal_mode=DELETE`).Scan(&mode); err != nil {
			return fmt.Errorf("snapshot: switch detached backup journal mode: %w", err)
		}
		if !strings.EqualFold(strings.TrimSpace(mode), "delete") {
			return fmt.Errorf("%w: detached backup expected DELETE journal mode, got %q", ErrDatabaseMismatch, mode)
		}

		// sqlite3_backup_step sets destination schema_version to iDestSchema+1 (1 on
		// a brand-new file), overwriting page 1's schema cookie copied from the
		// source snapshot. Restore the exact schema_version observed inside the
		// pinned source read transaction so an authentic schema proof remains valid
		// while a missing or mismatched source proof still fails verification.
		var currentSchemaVersion int
		if err := conn.QueryRowContext(ctx, `PRAGMA schema_version`).Scan(&currentSchemaVersion); err != nil {
			return fmt.Errorf("snapshot: read detached backup schema_version: %w", err)
		}
		if currentSchemaVersion != expectedSchemaVersion {
			if _, err := conn.ExecContext(ctx, fmt.Sprintf("PRAGMA schema_version = %d", expectedSchemaVersion)); err != nil {
				return fmt.Errorf("snapshot: restore detached backup schema_version: %w", err)
			}
			var restoredSchemaVersion int
			if err := conn.QueryRowContext(ctx, `PRAGMA schema_version`).Scan(&restoredSchemaVersion); err != nil {
				return fmt.Errorf("snapshot: verify detached backup schema_version: %w", err)
			}
			if restoredSchemaVersion != expectedSchemaVersion {
				return fmt.Errorf("%w: detached backup schema_version mismatch after restore", ErrDatabaseMismatch)
			}
		}
		return nil
	}()

	closeErr := db.Close()
	if err := errors.Join(finalizeErr, closeErr); err != nil {
		return err
	}

	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Stat(dbPath + suffix); err == nil {
			return fmt.Errorf("%w: detached backup left sidecar file %s", ErrDatabaseMismatch, suffix)
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("snapshot: stat detached backup sidecar %s: %w", suffix, err)
		}
	}
	return nil
}
