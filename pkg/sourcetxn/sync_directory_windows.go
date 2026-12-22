//go:build windows

package sourcetxn

import "os"

// syncDirectory is intentionally a no-op on Windows. Windows does not support
// flushing directory handles opened by os.Open; regular repair files are
// flushed before publication, and replaceFile uses MOVEFILE_WRITE_THROUGH.
func syncDirectory(path string) error {
	_, err := os.Lstat(path)
	return err
}

func flushDirectory(path string) error { return syncDirectory(path) }

// Every flush is durable on Windows, so order across drives needs nothing more.
func sameDrive(string, []string) bool { return true }
