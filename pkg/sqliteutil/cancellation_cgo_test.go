//go:build cgo

package sqliteutil

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"runtime/metrics"
	"testing"

	"github.com/mattn/go-sqlite3"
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
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	const last = 50_000_000
	var cancel context.CancelFunc
	finished := false
	if err := conn.Raw(func(raw any) error {
		return raw.(*sqlite3.SQLiteConn).RegisterFunc("mark", func(x int64) int64 {
			if x == 1 {
				cancel()
			}
			finished = finished || x == last
			return x
		}, false)
	}); err != nil {
		t.Fatal(err)
	}
	for range 20 {
		var ctx context.Context
		ctx, cancel = context.WithCancel(t.Context())
		// One long step that cancels its own context when it starts.
		var n int64
		err := conn.QueryRowContext(ctx, countTo+`SELECT count(CASE WHEN x IN (1, ?) THEN mark(x) END) FROM c`, last, last).Scan(&n)
		cancel()
		if !errors.Is(err, context.Canceled) || finished {
			t.Fatalf("cancelled query: err=%v finished=%v, want an interrupted step", err, finished)
		}
		// A late interrupt would land on this next query of the same connection.
		if err := conn.QueryRowContext(t.Context(), countTo+`SELECT count(*) FROM c`, 1000).Scan(&n); err != nil || n != 1000 {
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
