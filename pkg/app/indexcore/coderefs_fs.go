package indexcore

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/atomicobject/rhizome/pkg/paths"
)

var errCodeRefNotRegular = errors.New("code ref file is a symlink or non-regular file")

// vaultCodeReader enforces symlink-free vault containment when statting and
// reading code files for code-to-note link extraction.
type vaultCodeReader struct {
	root         *os.Root
	verifiedDirs map[string]struct{}
}

func openVaultCodeReader(vaultRoot string) (*vaultCodeReader, error) {
	root, err := os.OpenRoot(vaultRoot)
	if err != nil {
		return nil, fmt.Errorf("open vault root for code refs: %w", err)
	}
	return &vaultCodeReader{
		root:         root,
		verifiedDirs: make(map[string]struct{}),
	}, nil
}

func (r *vaultCodeReader) Close() error {
	if r == nil || r.root == nil {
		return nil
	}
	return r.root.Close()
}

func (r *vaultCodeReader) stat(relPath string) (os.FileInfo, string, error) {
	clean, err := paths.CleanRelPath(relPath)
	if err != nil || clean == "" {
		return nil, "", errCodeRefNotRegular
	}
	slash := clean.String()
	parts := strings.Split(slash, "/")
	cur := ""
	for i := 0; i < len(parts)-1; i++ {
		if i == 0 {
			cur = parts[0]
		} else {
			cur = cur + "/" + parts[i]
		}
		if _, ok := r.verifiedDirs[cur]; ok {
			continue
		}
		info, err := r.root.Lstat(cur)
		if err != nil {
			return nil, "", err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return nil, "", errCodeRefNotRegular
		}
		r.verifiedDirs[cur] = struct{}{}
	}
	info, err := r.root.Lstat(slash)
	if err != nil {
		return nil, "", err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, "", errCodeRefNotRegular
	}
	return info, slash, nil
}

func (r *vaultCodeReader) read(relPath string) ([]byte, error) {
	content, _, err := r.readWithStat(relPath)
	return content, err
}

func (r *vaultCodeReader) readWithStat(relPath string) ([]byte, os.FileInfo, error) {
	_, slash, err := r.stat(relPath)
	if err != nil {
		return nil, nil, err
	}
	f, err := r.root.Open(slash)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errCodeRefNotRegular
	}
	content, err := io.ReadAll(f)
	if err != nil {
		return nil, nil, err
	}
	return content, info, nil
}

func isCodeFileMissingOrExcluded(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, errCodeRefNotRegular)
}
