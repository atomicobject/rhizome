//go:build unix

package publisher

import (
	"os"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func requirePOSIX(t *testing.T) {
	t.Helper()
}

func statInodeAndMtime(t *testing.T, p string) (uint64, int64) {
	t.Helper()
	info, err := os.Lstat(p)
	if err != nil {
		t.Fatalf("lstat %s: %v", p, err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("missing Stat_t for %s", p)
	}
	return uint64(st.Ino), info.ModTime().UnixNano()
}

func holdOSFlock(t *testing.T, lockPath string) func() {
	t.Helper()
	fd, err := syscall.Open(lockPath, syscall.O_RDWR|syscall.O_CREAT, 0o600)
	if err != nil {
		t.Fatalf("open lock file: %v", err)
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = syscall.Close(fd)
		t.Fatalf("flock %s: %v", lockPath, err)
	}
	return func() {
		_ = unix.Flock(fd, unix.LOCK_UN)
		_ = syscall.Close(fd)
	}
}
