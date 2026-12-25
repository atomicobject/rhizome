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
	stop := func() string {
		t.Helper()
		lease := acquire()
		id, err := lease.UncleanStop()
		require.NoError(t, err)
		require.NoError(t, lease.Release())
		return id
	}
	require.Empty(t, stop())

	runtimeID, err := runtimeIdentity()
	require.NoError(t, err)
	dead, err := json.Marshal(LockData{PID: 999999, Host: getHostname(), Runtime: runtimeID, Token: "dead"})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(lockPath, dead, 0o600))
	first := stop()
	require.NotEmpty(t, first)
	require.Equal(t, first, stop(), "the evidence outlives the writer that took over")

	// A second stop replaces the file, whatever it is by now.
	marker := uncleanStopPath(lockPath)
	require.NoError(t, os.Chmod(marker, 0o400))
	require.NoError(t, os.WriteFile(lockPath, dead, 0o600))
	require.NotEqual(t, first, stop())
	unrelated := filepath.Join(root, "unrelated")
	require.NoError(t, os.WriteFile(unrelated, []byte("keep"), 0o600))
	require.NoError(t, os.Remove(marker))
	if os.Symlink(unrelated, marker) == nil {
		require.NoError(t, os.WriteFile(lockPath, dead, 0o600))
		require.NotEqual(t, "keep", stop())
		content, err := os.ReadFile(unrelated)
		require.NoError(t, err)
		require.Equal(t, "keep", string(content))
	}

	other := filepath.Join(root, ".rhizome", "runtime.lock")
	require.NoError(t, os.WriteFile(other, dead, 0o600))
	release, acquired, err := TryAcquire(other)
	require.NoError(t, err)
	require.True(t, acquired)
	require.NoError(t, release())
	require.NoFileExists(t, uncleanStopPath(other), "only a vault writer can leave a database behind")
}
