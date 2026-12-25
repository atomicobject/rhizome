package indexlock

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTakingOverADeadVaultWriterRecordsAnUncleanStop(t *testing.T) {
	root := t.TempDir()
	lockPath := filepath.Join(root, ".rhizome", "index.lock")
	acquire := func() *Lease {
		t.Helper()
		lease, acquired, err := TryAcquireLease(root, AcquireOptions{})
		require.NoError(t, err)
		require.True(t, acquired)
		return lease
	}
	lease := acquire()
	require.False(t, lease.UncleanStop())
	require.NoError(t, lease.Release())

	runtimeID, err := runtimeIdentity()
	require.NoError(t, err)
	dead, err := json.Marshal(LockData{PID: 999999, Host: getHostname(), Runtime: runtimeID, Token: "dead"})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(lockPath, dead, 0o600))
	require.NoError(t, acquire().Release())
	lease = acquire()
	require.True(t, lease.UncleanStop(), "the evidence outlives the writer that took over")
	require.NoError(t, lease.ClearUncleanStop())
	require.NoError(t, lease.ClearUncleanStop())
	require.False(t, lease.UncleanStop())
	require.NoError(t, lease.Release())

	other := filepath.Join(root, ".rhizome", "runtime.lock")
	require.NoError(t, os.WriteFile(other, dead, 0o600))
	release, acquired, err := TryAcquire(other)
	require.NoError(t, err)
	require.True(t, acquired)
	require.NoError(t, release())
	require.NoFileExists(t, uncleanStopPath(other), "only a vault writer can leave a database behind")
}
