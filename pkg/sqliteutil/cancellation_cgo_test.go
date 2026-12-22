//go:build cgo

package sqliteutil

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"runtime/metrics"
	"testing"
	"time"
)

const countTo = `WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c WHERE x < ?) `

func openCancellationDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open(sqliteDriverName(), filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	return db
}

func TestCancellationInterruptsRunningStepAndSparesNextQuery(t *testing.T) {
	db := openCancellationDB(t)
	for range 20 {
		ctx, cancel := context.WithCancel(context.Background())
		timer := time.AfterFunc(5*time.Millisecond, cancel)
		var n int64
		// One step that would run for hours.
		err := db.QueryRowContext(ctx, countTo+`SELECT count(*) FROM c`, int64(1)<<40).Scan(&n)
		timer.Stop()
		cancel()
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled query: %v, want context.Canceled", err)
		}
		// The pool holds one connection, so a late interrupt would land here.
		if err := db.QueryRowContext(t.Context(), countTo+`SELECT count(*) FROM c`, 1000).Scan(&n); err != nil || n != 1000 {
			t.Fatalf("query after cancellation: n=%d err=%v", n, err)
		}
	}
}

func TestCancellableRowsDoNotStartGoroutines(t *testing.T) {
	db := openCancellationDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	created := []metrics.Sample{{Name: "/sched/goroutines-created:goroutines"}}
	metrics.Read(created)
	before := created[0].Value.Uint64()
	rows, err := db.QueryContext(ctx, countTo+`SELECT x FROM c`, 5000)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		n++
	}
	if err := rows.Err(); err != nil || n != 5000 {
		t.Fatalf("read %d rows, err %v", n, err)
	}
	metrics.Read(created)
	if got := created[0].Value.Uint64() - before; got > 100 {
		t.Fatalf("reading %d rows started %d goroutines", n, got)
	}
}
