package obsidian

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/ignore"
	"github.com/bmatcuk/doublestar/v4"
)

// DiscoverFilesAmong returns the files DiscoverFiles would return that are also
// in among. It reads only the directories above those files.
func DiscoverFilesAmong(cfg VaultDefinition, among []string) ([]string, error) {
	wanted := withDirectoriesAbove(among)
	walk, err := discover(cfg, func(relPath string, isDir bool) bool {
		file, ok := wanted[relPath]
		return file || isDir && ok
	})
	if err != nil {
		return nil, err
	}
	return walk.files, nil
}

// DiscoverFilesMatchingPaths returns the files DiscoverFiles would return that
// equal an input or lie below it. It reads only the directories above each
// input and those below it. An input that names the whole vault reads it all.
func DiscoverFilesMatchingPaths(cfg VaultDefinition, inputs []string) ([]string, error) {
	normalized := make([]string, 0, len(inputs))
	for _, input := range inputs {
		input = paths.Normalize(input).String()
		if input == "" || input == "." || input == "*" {
			return DiscoverFiles(cfg)
		}
		normalized = append(normalized, input)
	}
	wanted := withDirectoriesAbove(normalized)
	walk, err := discover(cfg, func(relPath string, isDir bool) bool {
		if _, ok := wanted[relPath]; ok && isDir {
			return true
		}
		for ; relPath != "." && relPath != "/"; relPath = path.Dir(relPath) {
			if wanted[relPath] {
				return true
			}
		}
		return false
	})
	if err != nil {
		return nil, err
	}
	return walk.files, nil
}

// withDirectoriesAbove maps each path to true and each directory above one to
// false.
func withDirectoriesAbove(files []string) map[string]bool {
	wanted := make(map[string]bool, 2*len(files))
	for _, file := range files {
		for dir := path.Dir(file); dir != "." && dir != "/"; dir = path.Dir(dir) {
			wanted[dir] = false
		}
	}
	for _, file := range files {
		wanted[file] = true
	}
	return wanted
}

// FilterAdmittedNotePaths filters candidate vault-relative note paths against
// current selection, hidden-directory, symlink-containment, and unified ignore
// rules without reading directory listings, keeping cost O(len(among) * depth)
// even in large flat directories.
func FilterAdmittedNotePaths(cfg VaultDefinition, among []string) ([]string, error) {
	for _, pattern := range cfg.Includes {
		if !doublestar.ValidatePattern(filepath.ToSlash(pattern)) {
			return nil, fmt.Errorf("include pattern %q: %w", pattern, doublestar.ErrBadPattern)
		}
	}
	root := discoveryRoot(cfg)
	if root == "" {
		return nil, errors.New(RhizomeVaultPathInvalidError)
	}
	rootInfo, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !rootInfo.IsDir() {
		return nil, fmt.Errorf("vault root %q is not a directory", root)
	}
	if len(among) == 0 {
		return nil, nil
	}

	matcher := LoadVaultIgnoreMatcher(root, cfg.Excludes)
	hardMatcher := LoadVaultHardIgnoreMatcher(root)
	var pathCase paths.CasePolicy
	if cfg.IsCollection() || len(cfg.Includes) > 0 {
		pathCase = paths.CasePolicyForWithHints(root, among)
	}

	dirOK := make(map[string]bool)
	seen := make(map[string]struct{}, len(among))
	out := make([]string, 0, len(among))
	for _, raw := range among {
		clean, err := paths.CleanNotePath(raw)
		if err != nil || clean == "" {
			continue
		}
		relPath := clean.String()
		if _, dup := seen[relPath]; dup {
			continue
		}
		seen[relPath] = struct{}{}

		if !admittedHiddenSegments(cfg, relPath, pathCase) {
			continue
		}
		if !cfg.IsCollection() && !IsDefaultNoteExtension(filepath.Ext(relPath)) {
			continue
		}
		if !notePathMatchesSelection(cfg, relPath, pathCase) {
			continue
		}
		if !admittedAncestorDirs(root, relPath, dirOK) {
			continue
		}

		visibilityMatcher := matcher
		if ignore.IsSystemContextPath(relPath) {
			if ignore.IsDefaultInfrastructurePath(relPath) {
				continue
			}
			visibilityMatcher = hardMatcher
		}
		if visibilityMatcher.IsIgnored(relPath, false) {
			continue
		}

		info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(relPath)))
		if err != nil || info.IsDir() {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, ok := SymlinkTargetInside(root, relPath)
			if !ok {
				continue
			}
			targetInfo, statErr := os.Stat(target)
			if statErr != nil || targetInfo.IsDir() {
				continue
			}
		}
		out = append(out, relPath)
	}
	return out, nil
}

// admittedAncestorDirs verifies every ancestor directory of relPath is a real
// (non-symlink) directory, matching fs.WalkDir without reading directory
// entries.
func admittedAncestorDirs(root, relPath string, cache map[string]bool) bool {
	parts := strings.Split(relPath, "/")
	if len(parts) <= 1 {
		return true
	}
	dir := ""
	for i := 0; i < len(parts)-1; i++ {
		if i == 0 {
			dir = parts[i]
		} else {
			dir = dir + "/" + parts[i]
		}
		ok, cached := cache[dir]
		if !cached {
			info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(dir)))
			ok = err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0
			cache[dir] = ok
		}
		if !ok {
			return false
		}
	}
	return true
}

func admittedHiddenSegments(cfg VaultDefinition, relPath string, pathCase paths.CasePolicy) bool {
	if strings.HasPrefix(path.Base(relPath), ".") {
		return false
	}
	parts := strings.Split(relPath, "/")
	for i := 0; i < len(parts)-1; i++ {
		if !strings.HasPrefix(parts[i], ".") {
			continue
		}
		prefix := pathCase.Key(strings.Join(parts[:i+1], "/")) + "/"
		explicit := false
		for _, pattern := range cfg.Includes {
			if strings.HasPrefix(pathCase.Key(filepath.ToSlash(pattern)), prefix) {
				explicit = true
				break
			}
		}
		if !explicit {
			return false
		}
	}
	return true
}
