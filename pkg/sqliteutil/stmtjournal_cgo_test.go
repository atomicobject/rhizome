//go:build cgo

package sqliteutil

import "testing"

// SQLite rejects the setting once anything has initialized it, and indexing
// would then quietly return to journal files.
func TestStatementJournalSettingIsAccepted(t *testing.T) {
	if stmtJournalResult != 0 {
		t.Fatalf("sqlite3_config(SQLITE_CONFIG_STMTJRNL_SPILL) = %d, want SQLITE_OK", stmtJournalResult)
	}
}

// Any threshold over 128 KiB fails here on macOS and Linux with "database or
// disk is full": SQLite writes the journal's first chunk, which is as large as
// the threshold, with one call that its unix layer cuts short.
func TestStatementThatRewritesManyPagesSucceeds(t *testing.T) {
	tx, err := openCancellationDB(t).Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, stmt := range []string{
		`CREATE TABLE pages (id INTEGER PRIMARY KEY, version INTEGER NOT NULL CHECK (version < 3), body BLOB NOT NULL)`,
		// 18,000 rows of almost one page each: more than 64 MiB to journal.
		`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 18000)
		 INSERT INTO pages SELECT i, 1, zeroblob(4000) FROM n`,
		`UPDATE pages SET version = version + 1`,
	} {
		if _, err := tx.Exec(stmt); err != nil {
			t.Fatalf("%.40s: %v", stmt, err)
		}
	}

	// The journal still undoes a statement that fails partway.
	if _, err := tx.Exec(`UPDATE pages SET version = CASE id WHEN 18000 THEN 3 ELSE 0 END`); err == nil {
		t.Fatal("UPDATE past the CHECK succeeded")
	}
	var changed int
	if err := tx.QueryRow(`SELECT count(*) FROM pages WHERE version <> 2`).Scan(&changed); err != nil {
		t.Fatal(err)
	}
	if changed != 0 {
		t.Fatalf("%d rows kept the failed statement's value", changed)
	}
}
