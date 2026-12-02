//go:build !windows

package hook

import (
	"context"
	"os/exec"
	"syscall"
)

// Handlers run in their own process group so a timeout kills everything
// they started, as agent code execution does.
func runProcessTree(_ context.Context, cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	return cmd.Run()
}
