package paths

import (
	"path"
	"strings"
)

// CleanRelPath validates and cleans a vault-root-relative path.
// It returns ErrOutsideVault if the path is absolute, contains a drive letter,
// or escapes the vault via ".." segments.
func CleanRelPath(p string) (RelPath, error) {
	clean, err := cleanRelPath(p)
	if err != nil {
		return RelPath(""), err
	}
	return RelPath(clean), nil
}

// RelFromDir returns the slash path that reaches target from dir, both relative
// to the same root. It works on the text alone and touches no file.
func RelFromDir(dir, target string) string {
	from, to := pathSegments(dir), pathSegments(target)
	shared := 0
	for shared < len(from) && shared < len(to) && from[shared] == to[shared] {
		shared++
	}
	return path.Join(strings.Repeat("../", len(from)-shared), path.Join(to[shared:]...), ".")
}

func pathSegments(p string) []string {
	if p = path.Clean(p); p != "." {
		return strings.Split(p, "/")
	}
	return nil
}
