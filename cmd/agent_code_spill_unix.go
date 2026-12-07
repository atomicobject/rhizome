//go:build !windows

package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func fallbackSpillLocation() (root, dir string, ok bool) {
	root = os.TempDir()
	return root, filepath.Join(root, fmt.Sprintf("rhizome-%s-%d", spillDirName, os.Getuid())), true
}

func createPrivateDir(dir string) error {
	return os.Mkdir(dir, 0o700)
}

// verifyPrivateDir checks that an existing spill directory is a real directory
// owned by the current user with no group or world permissions, preventing
// another local user from pre-creating a shared temp directory to replace or
// delete spilled results.
func verifyPrivateDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("%s is a symlink or not a directory", dir)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s has insecure permissions %04o", dir, info.Mode().Perm())
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("cannot verify owner of %s", dir)
	}
	if int(stat.Uid) != os.Getuid() {
		return fmt.Errorf("%s is owned by uid %d, not current user %d", dir, stat.Uid, os.Getuid())
	}
	return nil
}
