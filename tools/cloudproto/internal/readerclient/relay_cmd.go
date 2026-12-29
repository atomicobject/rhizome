package readerclient

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const streamChunkBytes = 64 << 10

type RelayOptions struct {
	SocketPath string
	ObjectsDir string
}

func BuildRelayCommand(relayBin string, opts RelayOptions) ([]string, error) {
	if relayBin == "" || strings.ContainsRune(relayBin, '\x00') {
		return nil, fmt.Errorf("%w: relay_bin is required", ErrRelayValidation)
	}
	if opts.SocketPath == "" || strings.ContainsRune(opts.SocketPath, '\x00') {
		return nil, fmt.Errorf("%w: socket_path is required", ErrRelayValidation)
	}

	cmd := []string{relayBin, "--pooled", "--socket", opts.SocketPath}
	if opts.ObjectsDir != "" {
		if strings.ContainsRune(opts.ObjectsDir, '\x00') {
			return nil, fmt.Errorf("%w: objects_dir is invalid", ErrRelayValidation)
		}
		cmd = append(cmd, "--objects", opts.ObjectsDir)
	}
	return cmd, nil
}

func openObjectsRoot(dir string) (*os.Root, string, error) {
	if dir == "" || strings.ContainsRune(dir, '\x00') {
		return nil, "", fmt.Errorf("%w: object directory path is invalid", ErrRelayValidation)
	}
	clean := filepath.Clean(dir)
	fi, err := os.Lstat(clean)
	if err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return nil, "", fmt.Errorf("%w: object directory must not be a symlink", ErrRelayValidation)
		}
		if !fi.IsDir() {
			return nil, "", fmt.Errorf("%w: object directory path is not a directory", ErrRelayValidation)
		}
	} else if os.IsNotExist(err) {
		if mkErr := os.MkdirAll(clean, 0o700); mkErr != nil {
			return nil, "", fmt.Errorf("%w: create object directory: %v", ErrRelayValidation, mkErr)
		}
		if chErr := os.Chmod(clean, 0o700); chErr != nil {
			return nil, "", fmt.Errorf("%w: chmod object directory: %v", ErrRelayValidation, chErr)
		}
	} else {
		return nil, "", fmt.Errorf("%w: stat object directory: %v", ErrRelayValidation, err)
	}

	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return nil, "", fmt.Errorf("%w: resolve object directory: %v", ErrRelayValidation, err)
	}
	root, err := os.OpenRoot(resolved)
	if err != nil {
		return nil, "", fmt.Errorf("%w: open object directory: %v", ErrRelayValidation, err)
	}
	return root, resolved, nil
}

func openRegularNoFollow(root *os.Root, name string) (*os.File, error) {
	fi, err := root.Lstat(name)
	if err != nil {
		return nil, fmt.Errorf("%w: staged object inaccessible: %v", ErrRelayIntegrity, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: staged object target is a symlink", ErrRelayIntegrity)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: staged object path is not a regular file", ErrRelayIntegrity)
	}
	f, err := root.OpenFile(name, os.O_RDONLY|noFollow, 0)
	if err != nil {
		return nil, fmt.Errorf("%w: staged object inaccessible: %v", ErrRelayIntegrity, err)
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(fi, st) {
		_ = f.Close()
		return nil, fmt.Errorf("%w: staged object path is not a regular file", ErrRelayIntegrity)
	}
	return f, nil
}

func verifyStagedFile(root *os.Root, expectedDigest string, expectedSize int64) error {
	f, err := openRegularNoFollow(root, expectedDigest)
	if err != nil {
		return err
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return fmt.Errorf("%w: stat staged object: %v", ErrRelayIntegrity, err)
	}
	if st.Size() != expectedSize {
		return fmt.Errorf("%w: existing staged object size mismatch", ErrRelayIntegrity)
	}
	hasher := sha256.New()
	total, err := io.CopyBuffer(hasher, f, make([]byte, streamChunkBytes))
	if err != nil {
		return fmt.Errorf("%w: read staged object: %v", ErrRelayIntegrity, err)
	}
	gotDigest := hex.EncodeToString(hasher.Sum(nil))
	if total != expectedSize || subtle.ConstantTimeCompare([]byte(gotDigest), []byte(expectedDigest)) != 1 {
		return fmt.Errorf("%w: existing staged object sha256 mismatch", ErrRelayIntegrity)
	}
	return nil
}

func stageImmutableObject(root *os.Root, data []byte, digest string) (bool, error) {
	_, err := root.Lstat(digest)
	if err == nil {
		if err := verifyStagedFile(root, digest, int64(len(data))); err != nil {
			return false, err
		}
		return false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("%w: inspect staged object: %v", ErrRelayIntegrity, err)
	}

	var rnd [12]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return false, fmt.Errorf("%w: generate stage temp name: %v", ErrRelay, err)
	}
	tmpName := ".stage-" + hex.EncodeToString(rnd[:]) + ".tmp"
	f, err := root.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_EXCL|noFollow, 0o600)
	if err != nil {
		return false, fmt.Errorf("%w: create stage temp file: %v", ErrRelay, err)
	}
	for offset := 0; offset < len(data); offset += streamChunkBytes {
		end := min(offset+streamChunkBytes, len(data))
		if err := writeAll(f, data[offset:end]); err != nil {
			_ = f.Close()
			_ = root.Remove(tmpName)
			return false, fmt.Errorf("%w: write stage temp file: %v", ErrRelay, err)
		}
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = root.Remove(tmpName)
		return false, fmt.Errorf("%w: sync stage temp file: %v", ErrRelay, err)
	}
	if err := f.Close(); err != nil {
		_ = root.Remove(tmpName)
		return false, fmt.Errorf("%w: close stage temp file: %v", ErrRelay, err)
	}
	if err := root.Rename(tmpName, digest); err != nil {
		_ = root.Remove(tmpName)
		return false, fmt.Errorf("%w: commit staged object: %v", ErrRelay, err)
	}
	return true, nil
}
