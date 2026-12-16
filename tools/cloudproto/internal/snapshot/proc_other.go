//go:build !unix

package snapshot

import "os/exec"

func detachCommandTerminal(*exec.Cmd) {}
