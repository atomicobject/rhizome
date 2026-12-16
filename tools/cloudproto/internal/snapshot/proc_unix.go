//go:build unix

package snapshot

import (
	"os/exec"
	"syscall"
)

func detachCommandTerminal(cmd *exec.Cmd) {
	// Detach from the caller's controlling terminal so rzm-cli cannot open
	// /dev/tty to render progress bars or read terminal state.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
