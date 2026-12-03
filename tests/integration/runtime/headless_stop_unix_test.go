//go:build integration && !windows

package integration

import (
	"syscall"
	"testing"
	"time"

	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	"github.com/stretchr/testify/require"
)

func TestHeadlessStopTerminatesUnresponsiveRuntime(t *testing.T) {
	vault := newRuntimeVault(t, "")
	process := vault.start(t, "serve", "--headless")
	live := vault.requireLiveRuntime(t)
	require.Equal(t, process.pid, live.PID)
	require.NoError(t, syscall.Kill(process.pid, syscall.SIGSTOP))

	stopped, err := appruntime.StopVaultHeadless(t.Context(), vault.root, live.RunID, 250*time.Millisecond)

	require.NoError(t, err)
	require.True(t, stopped)
	requirePIDExits(t, process.pid, time.Second)
}
