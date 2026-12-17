//go:build !unix

package publisher

import (
	"os"
	"testing"
)

func requirePOSIX(t *testing.T) {
	t.Helper()
	t.Skip("POSIX-only test")
}

func statInodeAndMtime(t *testing.T, p string) (uint64, int64) {
	t.Helper()
	info, err := os.Lstat(p)
	if err != nil {
		t.Fatalf("lstat %s: %v", p, err)
	}
	return 0, info.ModTime().UnixNano()
}

func holdOSFlock(t *testing.T, _ string) func() {
	t.Helper()
	t.Skip("POSIX flock-only test")
	return func() {}
}
