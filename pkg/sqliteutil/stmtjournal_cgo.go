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

const stmtJournalSpillBytes = 64 << 20

// SQLite empties a statement journal after each statement while it is in
// memory. Once one statement passes the threshold (64 KiB by default), the
// journal is a file for the rest of the transaction and every later row insert
// writes original pages to it. Like memory statistics, SQLite accepts this
// setting only before it initializes.
var stmtJournalResult = int(C.rzm_sqlite_stmt_journal_spill(stmtJournalSpillBytes))
