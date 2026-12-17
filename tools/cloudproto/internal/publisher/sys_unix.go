//go:build unix

package publisher

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type statMeta struct {
	mode    uint32
	size    int64
	mtimeNS int64
	ctimeNS int64
	ino     uint64
}

func exeName(base string) string {
	return base
}

func openNoFollowRead(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, fmt.Errorf("%w: refusing to follow symlink: %s", ErrUnsafeConfig, path)
		}
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

func openNoFollowCreateExcl(path string, mode os.FileMode) (*os.File, error) {
	flags := syscall.O_WRONLY | syscall.O_CREAT | syscall.O_EXCL | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
	fd, err := syscall.Open(path, flags, uint32(mode.Perm()))
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, fmt.Errorf("%w: refusing to follow symlink: %s", ErrUnsafeConfig, path)
		}
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

func lockOSFile(ctx context.Context, path string, blocking bool) (*os.File, error) {
	flags := syscall.O_RDWR | syscall.O_CREAT | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
	fd, err := syscall.Open(path, flags, 0o600)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, fmt.Errorf("%w: lock file must not be a symlink: %s", ErrUnsafeConfig, path)
		}
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return nil, err
	}
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			_ = f.Close()
			return nil, err
		}
		if !blocking {
			_ = f.Close()
			return nil, fmt.Errorf("%w: exclusive lock busy: %s", ErrLocked, path)
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, fmt.Errorf("%w: exclusive lock timed out: %s", ErrLocked, path)
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func unlockOSFile(f *os.File) error {
	if f == nil {
		return nil
	}
	_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
	return f.Close()
}

func syncDir(dirPath string) error {
	f, err := openNoFollowRead(dirPath)
	if err != nil {
		return err
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

func checkPrivateDirOwnerAndMode(path string, info os.FileInfo) error {
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%w: insecure directory permissions on %s", ErrUnsafeConfig, path)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("%w: unable to verify owner of %s", ErrUnsafeConfig, path)
	}
	if int(st.Uid) != os.Getuid() {
		return fmt.Errorf("%w: directory owner mismatch on %s", ErrUnsafeConfig, path)
	}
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
	if err := unix.Access(path, unix.X_OK); err != nil {
		return fmt.Errorf("%w: binary is not executable: %s", ErrUnsafeConfig, path)
	}
	return nil
}

func lookupTrustedBin(name string, dirs []string) (string, bool) {
	for _, dir := range dirs {
		cand := filepath.Join(dir, name)
		if err := checkExecutableRegular(cand); err == nil {
			return cand, true
		}
	}
	return "", false
}

func trustedGitSearchDirs() []string {
	return []string{"/usr/bin", "/usr/local/bin", "/opt/homebrew/bin", "/bin"}
}

func resolveFalseBin() string {
	if found, ok := lookupTrustedBin("false", []string{"/usr/bin", "/bin"}); ok {
		return found
	}
	return "/usr/bin/false"
}

func statFingerprintMeta(info os.FileInfo) statMeta {
	meta := statMeta{
		mode:    uint32(info.Mode()),
		size:    info.Size(),
		mtimeNS: info.ModTime().UnixNano(),
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		meta.mode = uint32(st.Mode)
		meta.ino = uint64(st.Ino)
		meta.ctimeNS = statCtimeNS(st)
	}
	return meta
}
