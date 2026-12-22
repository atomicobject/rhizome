//go:build darwin

package sourcetxn

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// flushFile hands a file's writes to the drive. The drive may still hold them in
// its volatile cache and persist them in any order. Call orderWrites before a
// write that depends on them, and a full file.Sync before reporting them saved.
// One full sync empties the drive's whole cache, so it covers them all.
func flushFile(file *os.File) error {
	return retryInterrupted(func() error { return unix.Fsync(int(file.Fd())) })
}

// orderWrites keeps every write already handed to the drive holding path ahead
// of all later ones, without waiting for the drive to persist them.
func orderWrites(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	err = retryInterrupted(func() error {
		_, err := unix.FcntlInt(file.Fd(), unix.F_BARRIERFSYNC, 0)
		return err
	})
	if errors.Is(err, unix.ENOTSUP) {
		// Network mounts have no barriers. Sync is what each step used before.
		return file.Sync()
	}
	return err
}

func retryInterrupted(call func() error) error {
	for {
		if err := call(); !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}
