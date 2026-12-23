//go:build !windows

package sourcetxn

import (
	"errors"
	"os"
	"syscall"
)

func syncDirectory(path string) error {
	return withDirectory(path, (*os.File).Sync)
}

// flushDirectory is flushFile for a directory's entries.
func flushDirectory(path string) error {
	return withDirectory(path, flushFile)
}

func withDirectory(path string, sync func(*os.File) error) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := sync(dir); err != nil && !errors.Is(err, os.ErrInvalid) {
		return err
	}
	return nil
}

// sameDrive reports whether orderWrites on dir also orders writes in others.
func sameDrive(dir string, others []string) bool {
	var want syscall.Stat_t
	if syscall.Stat(dir, &want) != nil {
		return false
	}
	for _, other := range others {
		var got syscall.Stat_t
		if syscall.Stat(other, &got) != nil || got.Dev != want.Dev {
			return false
		}
	}
	return true
}
