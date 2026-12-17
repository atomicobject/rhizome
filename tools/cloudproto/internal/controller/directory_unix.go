//go:build unix

package controller

import (
	"os"
	"syscall"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func privateDir(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := fi.Sys().(*syscall.Stat_t)
	if !fi.IsDir() || fi.Mode().Perm()&0077 != 0 || !ok || stat.Uid != uint32(os.Getuid()) {
		return hosted.ErrDenied
	}
	return nil
}
