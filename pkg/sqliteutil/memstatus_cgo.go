//go:build cgo

package sqliteutil

/*
// Linked from the SQLite amalgamation that mattn/go-sqlite3 compiles.
extern int sqlite3_config(int, ...);

static int rzm_sqlite_disable_memstatus(void) {
	return sqlite3_config(9, 0); // SQLITE_CONFIG_MEMSTATUS
}
*/
import "C"

import "testing"

// testMemstatusResult holds the SQLite result code of disabling memory
// statistics in a test binary, or -1 outside tests.
var testMemstatusResult = -1

// Memory statistics guard every SQLite allocation with one process-wide mutex,
// so parallel tests serialize inside sqlite3Malloc. SQLite accepts this
// setting only before it initializes, which the first connection or
// sqlite-vec's auto-extension registration triggers; package init runs first.
// shortcut: test binaries only; production keeps SQLite's default until its
// effect on concurrent serving is measured.
func init() {
	if testing.Testing() {
		testMemstatusResult = int(C.rzm_sqlite_disable_memstatus())
	}
}
