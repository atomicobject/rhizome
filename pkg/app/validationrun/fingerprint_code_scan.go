package validationrun

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/vault/coderefs"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/bmatcuk/doublestar/v4"
)

// hashCodeScanFiles hashes the live code.scan files read by
// RunIdentifierBlockIDMigration (default ontology check) and orphan-block-ids
// via coderefs.ScanConfigured.
func hashCodeScanFiles(ctx context.Context, h hashWriter, root string, local *repoconfig.LocalConfig, buf []byte) error {
	includes, excludes := repoconfig.NormalizeCodeRefPatterns(*local)
	if len(includes) == 0 {
		writeFingerprintField(h, "code-scan", "none")
		return nil
	}
	seen := make(map[string]struct{})
	var matched []string
	var errs []string
	fsys := os.DirFS(root)
	addMatches := func(matches []string) {
		for _, match := range matches {
			excluded := false
			for _, excl := range excludes {
				if ok, _ := doublestar.Match(excl, match); ok {
					excluded = true
					break
				}
			}
			if excluded {
				continue
			}
			if _, ok := seen[match]; ok {
				continue
			}
			seen[match] = struct{}{}
			info, statErr := os.Stat(filepath.Join(root, filepath.FromSlash(match)))
			if statErr != nil {
				errs = append(errs, match+":"+sanitizeRootError(root, statErr))
				continue
			}
			if info.IsDir() || info.Size() > coderefs.MaxFileSizeBytes {
				continue
			}
			matched = append(matched, filepath.ToSlash(match))
		}
	}
	var everyDir, other []string
	for _, pattern := range includes {
		if isEveryDirNamePattern(pattern) {
			everyDir = append(everyDir, pattern)
		} else {
			other = append(other, pattern)
		}
	}
	if len(everyDir) > 0 {
		matches, err := globEveryDirNames(ctx, fsys, everyDir)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			for _, pattern := range everyDir {
				errs = append(errs, pattern+":"+sanitizeRootError(root, err))
			}
		} else {
			addMatches(matches)
		}
	}
	for _, pattern := range other {
		if err := ctx.Err(); err != nil {
			return err
		}
		matches, err := doublestar.Glob(fsys, pattern, doublestar.WithFailOnIOErrors())
		if err != nil {
			errs = append(errs, pattern+":"+sanitizeRootError(root, err))
			continue
		}
		addMatches(matches)
	}
	sort.Strings(errs)
	for _, msg := range errs {
		writeFingerprintField(h, "code-scan-err", msg)
	}
	sort.Strings(matched)
	for _, rel := range matched {
		if err := ctx.Err(); err != nil {
			return err
		}
		hashStreamedFile(h, "code-scan", rel, filepath.Join(root, filepath.FromSlash(rel)), root, buf)
	}
	return nil
}

// isEveryDirNamePattern reports a valid "**/<name>" pattern whose name has no
// slash, alternation, escape or "**". doublestar.Glob expands every such
// pattern by the same whole-tree walk, testing only entry names.
func isEveryDirNamePattern(pattern string) bool {
	name, ok := strings.CutPrefix(pattern, "**/")
	return ok && name != "" && !strings.ContainsAny(name, "/{}\\") &&
		!strings.Contains(name, "**") && doublestar.ValidatePattern(pattern)
}

// globEveryDirNames returns the union of doublestar.Glob(fsys, pattern,
// doublestar.WithFailOnIOErrors()) over "**/<name>" patterns in one walk
// instead of one walk per pattern. It performs Glob's file system calls in
// Glob's order: it follows symlinked directories, ignores entries that no
// longer exist and stops at the first other error, which Glob would return for
// each pattern. Like Glob, it relies on the kernel's symlink limit to end
// symlink cycles.
func globEveryDirNames(ctx context.Context, fsys fs.FS, patterns []string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := fs.Stat(fsys, ".")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if !info.IsDir() {
		return nil, nil
	}
	names := make([]string, len(patterns))
	for i, pattern := range patterns {
		names[i] = strings.TrimPrefix(pattern, "**/")
	}
	var matches []string
	var walk func(dir string) error
	walk = func(dir string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, err := fs.ReadDir(fsys, dir)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		for _, entry := range entries {
			for _, name := range names {
				if ok, _ := doublestar.Match(name, entry.Name()); ok {
					matches = append(matches, path.Join(dir, entry.Name()))
					break
				}
			}
		}
		for _, entry := range entries {
			child := path.Join(dir, entry.Name())
			isDir := entry.IsDir()
			if entry.Type()&fs.ModeSymlink != 0 {
				target, err := fs.Stat(fsys, child)
				if err != nil {
					if errors.Is(err, fs.ErrNotExist) {
						continue
					}
					return err
				}
				isDir = target.IsDir()
			}
			if isDir {
				if err := walk(child); err != nil {
					return err
				}
			}
		}
		return nil
	}
	err = walk(".")
	return matches, err
}
