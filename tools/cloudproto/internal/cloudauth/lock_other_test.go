//go:build !unix

package cloudauth

import (
	"os"
	"testing"
)

func TestAuthStoreRejectsUnsupportedLocking(t *testing.T) {
	dir, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if lock(dir) == nil {
		t.Fatal("accepted a store without POSIX locking")
	}
}
