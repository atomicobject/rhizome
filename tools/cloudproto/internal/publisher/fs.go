package publisher

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func randomHex(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func mkdirPrivate(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("%w: expected real directory at %s", ErrUnsafeConfig, dir)
	}
	return os.Chmod(dir, 0o700)
}

func ensurePrivateDirChecked(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("%w: insecure projection directory: %s", ErrUnsafeConfig, dir)
	}
	return checkPrivateDirOwnerAndMode(dir, info)
}

func readFileNoFollow(filePath string, maxBytes int64) ([]byte, error) {
	f, err := openNoFollowRead(filePath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: expected regular file: %s", ErrUnsafeConfig, filePath)
	}
	if maxBytes > 0 && info.Size() > maxBytes {
		return nil, fmt.Errorf("%w: file exceeds %d bytes: %s", ErrUnsafeTree, maxBytes, filePath)
	}
	if maxBytes > 0 {
		data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
		if err != nil {
			return nil, err
		}
		if int64(len(data)) > maxBytes {
			return nil, fmt.Errorf("%w: file exceeded %d bytes while reading: %s", ErrUnsafeTree, maxBytes, filePath)
		}
		return data, nil
	}
	return io.ReadAll(f)
}

func sha256FileNoFollow(filePath string, maxBytes int64) (string, int64, error) {
	f, err := openNoFollowRead(filePath)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	if !info.Mode().IsRegular() {
		return "", 0, fmt.Errorf("%w: expected regular file: %s", ErrUnsafeConfig, filePath)
	}
	if maxBytes > 0 && info.Size() > maxBytes {
		return "", 0, fmt.Errorf("%w: file exceeds %d bytes: %s", ErrUnsafeTree, maxBytes, filePath)
	}
	h := sha256.New()
	var r io.Reader = f
	if maxBytes > 0 {
		r = io.LimitReader(f, maxBytes+1)
	}
	n, err := io.Copy(h, r)
	if err != nil {
		return "", 0, err
	}
	if maxBytes > 0 && n > maxBytes {
		return "", 0, fmt.Errorf("%w: file exceeded %d bytes while reading: %s", ErrUnsafeTree, maxBytes, filePath)
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func ensureSafeSubdir(rootDir string, relParts []string, mode os.FileMode) (string, error) {
	info, err := os.Lstat(rootDir)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", fmt.Errorf("%w: root directory is not a real directory: %s", ErrUnsafeConfig, rootDir)
	}
	cur := rootDir
	for _, seg := range relParts {
		if seg == "" || seg == "." || seg == ".." || strings.ContainsAny(seg, `/\`) {
			return "", fmt.Errorf("%w: unsafe directory segment: %q", ErrUnsafeTree, seg)
		}
		cur = filepath.Join(cur, seg)
		st, err := os.Lstat(cur)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
			if err := os.Mkdir(cur, mode); err != nil {
				return "", err
			}
			continue
		}
		if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
			return "", fmt.Errorf("%w: non-directory or symlink in path: %s", ErrUnsafeConfig, cur)
		}
	}
	return cur, nil
}

func atomicWriteBytes(dst string, data []byte, mode os.FileMode) error {
	if info, err := os.Lstat(dst); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("%w: refusing to replace non-regular target: %s", ErrUnsafeConfig, dst)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tok, err := randomHex(8)
	if err != nil {
		return err
	}
	// Non-.md suffix prevents the watcher from indexing partial temp files before rename.
	tmpPath := filepath.Join(filepath.Dir(dst), ".tmp-"+tok+".part")
	f, err := openNoFollowCreateExcl(tmpPath, mode)
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, mode); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func writePrivateFile(dst string, data []byte) error {
	f, err := openNoFollowCreateExcl(dst, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return syncDir(filepath.Dir(dst))
}

func walkTreeEntries(base string, skipTop map[string]struct{}) (regular, specials, emptyDirs map[string]struct{}, err error) {
	regular = make(map[string]struct{})
	specials = make(map[string]struct{})
	emptyDirs = make(map[string]struct{})

	var walk func(cur, prefix string, isRoot bool) (bool, error)
	walk = func(cur, prefix string, isRoot bool) (bool, error) {
		entries, err := os.ReadDir(cur)
		if err != nil {
			return false, err
		}
		hasAny := false
		for _, entry := range entries {
			name := entry.Name()
			if isRoot {
				if _, skip := skipTop[name]; skip {
					continue
				}
			}
			hasAny = true
			rel := name
			if prefix != "" {
				rel = prefix + "/" + name
			}
			full := filepath.Join(cur, name)
			info, err := os.Lstat(full)
			if err != nil {
				return false, err
			}
			mode := info.Mode()
			switch {
			case mode&os.ModeSymlink != 0:
				specials[rel] = struct{}{}
			case mode.IsDir():
				subHas, err := walk(full, rel, false)
				if err != nil {
					return false, err
				}
				if !subHas {
					emptyDirs[rel] = struct{}{}
				}
			case mode.IsRegular():
				regular[rel] = struct{}{}
			default:
				specials[rel] = struct{}{}
			}
		}
		return hasAny, nil
	}
	_, err = walk(base, "", true)
	return regular, specials, emptyDirs, err
}

func removeEmptyDirsUnder(base string) {
	var prune func(cur string, isRoot bool) bool
	prune = func(cur string, isRoot bool) bool {
		entries, err := os.ReadDir(cur)
		if err != nil {
			return false
		}
		empty := true
		for _, entry := range entries {
			full := filepath.Join(cur, entry.Name())
			info, err := os.Lstat(full)
			if err != nil {
				empty = false
				continue
			}
			if info.Mode()&os.ModeSymlink == 0 && info.IsDir() {
				if prune(full, false) {
					if err := os.Remove(full); err != nil {
						empty = false
					}
					continue
				}
			}
			empty = false
		}
		return !isRoot && empty
	}
	prune(base, true)
}

type cleanBaseline struct {
	Version int               `json:"version"`
	Head    *string           `json:"head"`
	Files   map[string]string `json:"files"`
}

func (p *Publisher) loadCleanBaseline() (*cleanBaseline, error) {
	raw, err := readFileNoFollow(p.baselinePath, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if errors.Is(err, ErrUnsafeConfig) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: corrupt clean baseline state: %v", ErrUnsafeConfig, err)
	}
	var payload cleanBaseline
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("%w: corrupt clean baseline state: %v", ErrUnsafeConfig, err)
	}
	if payload.Version != 1 || payload.Files == nil {
		return nil, nil
	}
	if payload.Head != nil {
		if _, err := validateCommitOID(*payload.Head); err != nil {
			return nil, nil
		}
	}
	for _, sha := range payload.Files {
		if !isValidSHA256Hex(sha) {
			return nil, nil
		}
	}
	return &payload, nil
}

func (p *Publisher) saveCleanBaseline(head string, files map[string]string) error {
	if p.saveBaselineHook != nil {
		return p.saveBaselineHook(head, files)
	}
	if files == nil {
		files = map[string]string{}
	}
	var headPtr *string
	if head != "" {
		h := head
		headPtr = &h
	}
	payload, err := json.Marshal(cleanBaseline{Version: 1, Head: headPtr, Files: files})
	if err != nil {
		return err
	}
	return atomicWriteBytes(p.baselinePath, payload, 0o600)
}
