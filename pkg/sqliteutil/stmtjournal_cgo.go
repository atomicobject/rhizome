//go:build cgo

package sqliteutil

/*
// Linked from the SQLite amalgamation that mattn/go-sqlite3 compiles.
extern int sqlite3_config(int, ...);

static int rzm_sqlite_stmt_journal_spill(int bytes) {
	return sqlite3_config(26, bytes); // SQLITE_CONFIG_STMTJRNL_SPILL
}
*/
import "C"

// Keep statement journals in memory however large they grow. By default, once
// one statement passes 64 KiB the journal is a file for the rest of the
// transaction, and later statements that need one write original pages to it.
// A large threshold is no safe middle ground: SQLite spills what it holds with
// one write, its unix layer cuts a write to less than 128 KiB, and the statement
// fails with "database or disk is full". One statement can therefore hold as much memory as the
// existing pages it rewrites, until it finishes. Like memory statistics, SQLite
// accepts this setting only before it initializes.
const stmtJournalNeverSpill = -1

var stmtJournalResult = int(C.rzm_sqlite_stmt_journal_spill(stmtJournalNeverSpill))
