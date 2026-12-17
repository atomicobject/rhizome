//go:build !unix

package publisher

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
)

type statMeta struct {
	mode    uint32
	size    int64
	mtimeNS int64
	ctimeNS int64
	ino     uint64
}

func exeName(base string) string {
	if runtime.GOOS == "windows" {
		return base + ".exe"
	}
	return base
}

func openNoFollowRead(path string) (*os.File, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: refusing to follow symlink: %s", ErrUnsafeConfig, path)
	}
	return os.Open(path)
}

func openNoFollowCreateExcl(path string, mode os.FileMode) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
}

func lockOSFile(_ context.Context, path string, _ bool) (*os.File, error) {
	info, err := os.Lstat(path)
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: lock file must not be a symlink: %s", ErrUnsafeConfig, path)
	}
	return os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
}

func unlockOSFile(f *os.File) error {
	if f == nil {
		return nil
	}
	return f.Close()
}

func syncDir(string) error {
	return nil
}

func checkPrivateDirOwnerAndMode(string, os.FileInfo) error {
	return nil
}

func checkExecutableRegular(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("%w: binary unavailable: %s", ErrUnsafeConfig, path)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: binary is not a regular file: %s", ErrUnsafeConfig, path)
	}
	return nil
}

func lookupTrustedBin(name string, _ []string) (string, bool) {
	found, err := exec.LookPath(exeName(name))
	if err != nil {
		return "", false
	}
	return found, true
}

func trustedGitSearchDirs() []string {
	return nil
}

func resolveFalseBin() string {
	return "false"
}

func statFingerprintMeta(info os.FileInfo) statMeta {
	return statMeta{
		mode:    uint32(info.Mode()),
		size:    info.Size(),
		mtimeNS: info.ModTime().UnixNano(),
	}
}
