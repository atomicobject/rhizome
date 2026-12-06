package coderefs

import (
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/ignore"
	"github.com/bmatcuk/doublestar/v4"
)

// discoveryFS wraps an fs.FS to prune excluded directories before doublestar.Glob
// descends into them, preserving glob and symlink semantics while avoiding walks
// through ignored build caches and dependencies.
type discoveryFS struct {
	fs.FS
	skipDirectory func(string) bool
}

// NewDiscoveryFS returns a directory-pruning fs.FS rooted at root that skips
// directories ignored by matcher (plus .git and .rhizome).
func NewDiscoveryFS(root string, matcher *ignore.Matcher) fs.FS {
	return NewDiscoveryFSWithSkip(os.DirFS(root), func(name string) bool {
		return skipIgnoredDirectory(name, matcher, nil)
	})
}

// NewDiscoveryFSWithSkip wraps fsys so ReadDir prunes any directory for which
// skipDir returns true.
func NewDiscoveryFSWithSkip(fsys fs.FS, skipDir func(string) bool) fs.FS {
	if skipDir == nil {
		return fsys
	}
	return discoveryFS{FS: fsys, skipDirectory: skipDir}
}

func (f discoveryFS) Stat(name string) (fs.FileInfo, error) {
	return fs.Stat(f.FS, name)
}

func (f discoveryFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if f.skipDirectory(name) {
		return nil, nil
	}
	entries, err := fs.ReadDir(f.FS, name)
	if err != nil {
		return nil, err
	}
	kept := make([]fs.DirEntry, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || !f.skipDirectory(path.Join(name, entry.Name())) {
			kept = append(kept, entry)
		}
	}
	return kept, nil
}

func skipIgnoredDirectory(name string, matcher *ignore.Matcher, excludes []string) bool {
	if name == "." || name == "" {
		return false
	}
	clean := path.Clean(strings.TrimPrefix(name, "./"))
	if clean == "." || clean == "" {
		return false
	}
	base := path.Base(clean)
	if base == ".git" || base == ".rhizome" {
		return true
	}
	if matcher != nil && matcher.IsIgnored(clean, true) {
		return true
	}
	for _, pattern := range excludes {
		// Only subtree globs prove that every descendant is excluded. A glob
		// matching a directory name alone may still admit files inside it.
		if strings.HasSuffix(pattern, "/**") {
			if match, _ := doublestar.Match(pattern, clean+"/"); match {
				return true
			}
		}
	}
	return false
}

// DiscoverFiles returns sorted canonical vault-relative code file paths under
// root matching cfg and not excluded by cfg.Excludes or matcher.
func DiscoverFiles(root string, cfg *Config, matcher *ignore.Matcher) ([]string, error) {
	if cfg == nil || !cfg.Enabled || len(cfg.Includes) == 0 {
		return nil, nil
	}
	return DiscoverFilesIn(os.DirFS(root), cfg, matcher)
}

// DiscoverFilesIn discovers code files inside fsys matching cfg and not
// excluded by cfg.Excludes or matcher in a single pruned directory walk,
// skipping directories and symlinks.
func DiscoverFilesIn(fsys fs.FS, cfg *Config, matcher *ignore.Matcher) ([]string, error) {
	if fsys == nil || cfg == nil || !cfg.Enabled || len(cfg.Includes) == 0 {
		return nil, nil
	}
	pruned := NewDiscoveryFSWithSkip(fsys, func(name string) bool {
		return skipIgnoredDirectory(name, matcher, cfg.Excludes)
	})
	includes := compileIncludeMatcher(cfg.Includes)
	var codeFiles []string
	walkErr := fs.WalkDir(pruned, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == "." {
				return err
			}
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if p != "." && skipIgnoredDirectory(p, matcher, cfg.Excludes) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		norm := string(paths.NormalizeCode(p))
		if norm == "" || norm == "." {
			return nil
		}
		if !includes.match(norm) {
			return nil
		}
		if !matchesExcludesAndIgnore(norm, cfg.Excludes, matcher) {
			return nil
		}
		codeFiles = append(codeFiles, norm)
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}
	sort.Strings(codeFiles)
	return codeFiles, nil
}

type includeMatcher struct {
	exts     map[string]struct{}
	fallback []string
}

func compileIncludeMatcher(includes []string) includeMatcher {
	var m includeMatcher
	for _, raw := range includes {
		if ext, ok := exactDoubleStarExt(raw); ok {
			if m.exts == nil {
				m.exts = make(map[string]struct{}, len(includes))
			}
			m.exts[ext] = struct{}{}
			continue
		}
		m.fallback = append(m.fallback, raw)
	}
	return m
}

func exactDoubleStarExt(pattern string) (string, bool) {
	if !strings.HasPrefix(pattern, "**/*.") {
		return "", false
	}
	ext := pattern[len("**/*"):]
	if len(ext) <= 1 || strings.Count(ext, ".") != 1 {
		return "", false
	}
	if strings.ContainsAny(ext, "*?[]{}\\/") {
		return "", false
	}
	if ext != strings.ToLower(ext) {
		return "", false
	}
	return ext, true
}

func (m includeMatcher) match(norm string) bool {
	if len(m.exts) > 0 {
		if ext := path.Ext(norm); ext != "" {
			if _, ok := m.exts[strings.ToLower(ext)]; ok {
				return true
			}
		}
	}
	for _, pattern := range m.fallback {
		if ok, _ := doublestar.Match(pattern, norm); ok {
			return true
		}
	}
	return false
}

// MatchesExcludes reports whether relPath matches any exclude glob pattern
// (such as code.ignore) or resides inside .git/.rhizome.
func MatchesExcludes(relPath string, excludes []string) bool {
	norm := string(paths.NormalizeCode(relPath))
	if norm == "" || norm == "." {
		return false
	}
	return !matchesExcludesAndIgnore(norm, excludes, nil)
}

// MatchesConfig reports whether relPath matches cfg.Includes without being
// excluded by cfg.Excludes or matcher.
func MatchesConfig(relPath string, cfg *Config, matcher *ignore.Matcher) bool {
	if cfg == nil || !cfg.Enabled || len(cfg.Includes) == 0 {
		return false
	}
	norm := string(paths.NormalizeCode(relPath))
	if norm == "" || norm == "." {
		return false
	}
	if !matchesExcludesAndIgnore(norm, cfg.Excludes, matcher) {
		return false
	}
	return compileIncludeMatcher(cfg.Includes).match(norm)
}

func matchesExcludesAndIgnore(norm string, excludes []string, matcher *ignore.Matcher) bool {
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".git" || seg == ".rhizome" {
			return false
		}
	}
	if matcher != nil && matcher.IsIgnored(norm, false) {
		return false
	}
	for _, excl := range excludes {
		if ok, _ := doublestar.Match(excl, norm); ok {
			return false
		}
	}
	return true
}
