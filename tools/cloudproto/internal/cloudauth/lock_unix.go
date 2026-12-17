//go:build unix

package cloudauth

import (
	"os"

	"golang.org/x/sys/unix"
)

func lock(dir *os.File) error {
	return unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}
