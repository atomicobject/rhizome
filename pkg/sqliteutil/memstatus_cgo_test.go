//go:build cgo

package sqliteutil

import "testing"

func TestTestBinariesDisableSQLiteMemoryStatistics(t *testing.T) {
	if testMemstatusResult != 0 {
		t.Fatalf("sqlite3_config(SQLITE_CONFIG_MEMSTATUS, 0) = %d, want SQLITE_OK", testMemstatusResult)
	}
}
