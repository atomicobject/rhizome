//go:build cgo

package sqliteutil

import "testing"

// SQLite rejects the setting once anything has initialized it, and indexing
// would then quietly return to journal files.
func TestStatementJournalThresholdIsAccepted(t *testing.T) {
	if stmtJournalResult != 0 {
		t.Fatalf("sqlite3_config(SQLITE_CONFIG_STMTJRNL_SPILL) = %d, want SQLITE_OK", stmtJournalResult)
	}
}
