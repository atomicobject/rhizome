package obsidian

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/ignore"
	"github.com/bmatcuk/doublestar/v4"
)

// discoveryFS opens the vault root for discovery walks; tests swap it to count
// directory reads.
var discoveryFS = os.DirFS

// DiscoverFiles returns files that belong to the configured vault's note
// selection. Classic vaults retain their Markdown-only compatibility default;
// collection includes may select any registered note format.
// For collection-style vaults (globs), matching paths are returned relative to cfg.Root.
// For classic vaults (Path), returned paths are relative to cfg.Path.
//
// Both vault types apply unified ignore semantics:
//   - DefaultIgnorePatterns (node_modules, vendor, etc.)
//   - root + nested .gitignore patterns
//   - .rhizome/ignore patterns from vault root (if present; falls back to .obsidianignore)
//   - User-provided Excludes from VaultDefinition
//
// Include globs use doublestar; ignore rules use gitignore semantics. Both
// vault types share one walk that prunes ignored directories before reading
// them.
func DiscoverFiles(cfg VaultDefinition) ([]string, error) {
	walk, err := discover(cfg, nil)
	if err != nil {
		return nil, err
	}
	return walk.files, nil
}

// A nil wanted selects every path. Otherwise it maps each wanted file to true and
// each directory above one to false.
func discover(cfg VaultDefinition, wanted map[string]bool) (*discoveryWalk, error) {
	for _, pattern := range cfg.Includes {
		if !doublestar.ValidatePattern(filepath.ToSlash(pattern)) {
			return nil, fmt.Errorf("include pattern %q: %w", pattern, doublestar.ErrBadPattern)
		}
	}
	root := discoveryRoot(cfg)
	if root == "" {
		return nil, errors.New(RhizomeVaultPathInvalidError)
	}
	return discoverByWalk(cfg, root, wanted)
}

// LoadVaultIgnoreMatcher builds a matcher that is used by file discovery and the cache.
// It applies (in precedence order):
//   - DefaultIgnorePatterns (only when .rhizome/ignore and .obsidianignore are missing/empty)
//   - root + nested .gitignore
//   - .rhizome/ignore (if present; falls back to legacy .obsidianignore)
//   - userExcludes (typically from VaultDefinition.Excludes)
//
// All patterns use gitignore-like syntax (including negations: !pattern).
func LoadVaultIgnoreMatcher(root string, userExcludes []string) *ignore.Matcher {
	return ignore.LoadUnifiedMatcher(root, withoutEmpty(userExcludes))
}

func withoutEmpty(patterns []string) []string {
	return slices.DeleteFunc(slices.Clone(patterns), func(p string) bool { return p == "" })
}

// LoadVaultHardIgnoreMatcher builds the visibility matcher for system notes.
// Ordinary note-selection excludes are not part of this matcher.
func LoadVaultHardIgnoreMatcher(root string) *ignore.Matcher {
	return ignore.LoadUnifiedMatcher(root, nil)
}

// NotePathMatchesIncludes reports whether a vault-relative note path is in scope
// for the vault definition's include globs. Classic vaults include all note paths.
// Spellings compare under the vault root filesystem's case policy.
func NotePathMatchesIncludes(cfg VaultDefinition, relPath string) bool {
	if !cfg.IsCollection() {
		return true
	}
	return notePathMatchesIncludes(cfg, relPath, paths.CasePolicyFor(cfg.BasePath()))
}

func notePathMatchesIncludes(cfg VaultDefinition, relPath string, pathCase paths.CasePolicy) bool {
	relPath = filepath.ToSlash(strings.TrimSpace(relPath))
	if relPath == "" {
		return false
	}
	includes := cfg.Includes
	if len(includes) == 0 {
		includes = []string{legacyDefaultInclude}
	}
	for _, pattern := range includes {
		if !explicitlyIncludesHiddenParents(pattern, relPath, pathCase) {
			continue
		}
		if filepath.ToSlash(strings.TrimSpace(pattern)) == legacyDefaultInclude && IsDefaultNoteExtension(filepath.Ext(relPath)) {
			return true
		}
		if pattern == ignore.SystemContextFilename || strings.HasSuffix(filepath.ToSlash(pattern), "/"+ignore.SystemContextFilename) {
			if pathCase.Match(filepath.ToSlash(pattern), relPath) {
				return true
			}
			continue
		}
		if MatchesNoteInclude(pathCase, pattern, relPath) {
			return true
		}
	}
	return false
}

func explicitlyIncludesHiddenParents(pattern, relPath string, pathCase paths.CasePolicy) bool {
	parts := strings.Split(relPath, "/")
	pattern = pathCase.Key(filepath.ToSlash(pattern))
	for i, part := range parts[:len(parts)-1] {
		if strings.HasPrefix(part, ".") && !strings.HasPrefix(pattern, pathCase.Key(strings.Join(parts[:i+1], "/"))+"/") {
			return false
		}
	}
	return true
}

// NotePathMatchesSelection admits Rhizome's system context convention even
// when ordinary collection includes do not select it.
func NotePathMatchesSelection(cfg VaultDefinition, relPath string) bool {
	return ignore.IsSystemContextPath(relPath) || NotePathMatchesIncludes(cfg, relPath)
}

func notePathMatchesSelection(cfg VaultDefinition, relPath string, pathCase paths.CasePolicy) bool {
	return ignore.IsSystemContextPath(relPath) || !cfg.IsCollection() || notePathMatchesIncludes(cfg, relPath, pathCase)
}

// discoverByWalk walks root once, pruning hidden and ignored directories, and
// admits note files the vault definition selects. Collection includes are
// matched per file, so ignored subtrees such as node_modules are never read.
func discoverByWalk(cfg VaultDefinition, root string, wanted map[string]bool) (*discoveryWalk, error) {
	cfg.Includes, cfg.Excludes = slices.Clone(cfg.Includes), slices.Clone(cfg.Excludes)
	walk := &discoveryWalk{
		FS: discoveryFS(root), cfg: cfg, root: root,
		listings: map[string][]fs.DirEntry{}, ignores: map[string][]string{}, links: map[string]bool{},
	}
	matcher := ignore.LoadUnifiedMatcherWithReader(root, withoutEmpty(cfg.Excludes), walk.readIgnore)
	hardMatcher := ignore.LoadUnifiedMatcherWithReader(root, nil, walk.readIgnore)
	pathCase := paths.CasePolicyFor(root)

	err := fs.WalkDir(walk, ".", func(relPath string, d fs.DirEntry, err error) error {
		if err != nil {
			if relPath == "." {
				return err
			}
			return fs.SkipDir
		}
		if wanted != nil && relPath != "." {
			file, ok := wanted[string(paths.Normalize(relPath))]
			if d.IsDir() && !ok {
				return fs.SkipDir
			}
			if !d.IsDir() && !file {
				return nil
			}
		}
		if d.IsDir() {
			if relPath == "." {
				return nil
			}
			if strings.HasPrefix(d.Name(), ".") {
				explicit := false
				for _, pattern := range cfg.Includes {
					if strings.HasPrefix(pathCase.Key(filepath.ToSlash(pattern)), pathCase.Key(relPath)+"/") {
						explicit = true
						break
					}
				}
				if !explicit {
					return fs.SkipDir
				}
			}
			if matcher.IsIgnoredShallow(relPath, true) && hardMatcher.IsIgnoredShallow(relPath, true) {
				return fs.SkipDir
			}
			return nil
		}

		if strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		if !cfg.IsCollection() && !IsDefaultNoteExtension(filepath.Ext(d.Name())) {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			_, walk.links[relPath] = SymlinkTargetInside(root, relPath)
			if !walk.links[relPath] {
				return nil
			}
		}
		if !notePathMatchesSelection(cfg, relPath, pathCase) {
			return nil
		}

		visibilityMatcher := matcher
		if ignore.IsSystemContextPath(relPath) {
			if ignore.IsDefaultInfrastructurePath(relPath) {
				return nil
			}
			visibilityMatcher = hardMatcher
		}
		if visibilityMatcher.IsIgnored(relPath, false) {
			return nil
		}

		walk.files = append(walk.files, paths.NormalizeNotePath(relPath).String())
		return nil
	})
	if err != nil {
		return nil, err
	}
	walk.dropListedAbsences()
	return walk, nil
}

// SymlinkTargetInside resolves a symlinked entry and reports whether its target
// is under the (resolved) vault root. RelStrict cannot decide this: it deliberately
// retries against the unresolved root so vaults reached through a symlink keep
// stable keys, which also admits a file that links outside the vault.
func SymlinkTargetInside(root, relPath string) (string, bool) {
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", false
	}
	target, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(relPath)))
	if err != nil {
		return "", false
	}
	return target, target == resolvedRoot || strings.HasPrefix(target, resolvedRoot+string(filepath.Separator))
}

// DefaultNoteExtensions are the extensions of the note formats that own
// files by default, Markdown and HTML. The built-in registry test keeps this
// list equal to the providers' declarations.
var DefaultNoteExtensions = []string{".md", ".html", ".htm"}

// legacyDefaultInclude is the include Rhizome once wrote for every note; it
// selects every default note format (see notediscovery.LegacyDefaultInclude).
const legacyDefaultInclude = "**/*.md"

// IsDefaultNoteExtension reports, ignoring case, whether ext belongs to a
// default note format.
func IsDefaultNoteExtension(ext string) bool {
	for _, candidate := range DefaultNoteExtensions {
		if strings.EqualFold(ext, candidate) {
			return true
		}
	}
	return false
}

// MatchesNoteInclude reports whether an include pattern selects relPath under
// pathCase, comparing a terminal default note extension without case, as the
// ownership plan does: `docs/**/*.html` selects `docs/Guide.HTML`.
func MatchesNoteInclude(pathCase paths.CasePolicy, pattern, relPath string) bool {
	pattern = filepath.ToSlash(pattern)
	return pathCase.Match(pattern, relPath) || pathCase.MatchTerminalExtension(pattern, relPath, DefaultNoteExtensions, false)
}

// WatchRoots watches the full collection root because system CONTEXT.md can occur
// at any depth, regardless of configured note include patterns.
func (d VaultDefinition) WatchRoots() []string {
	if d.IsCollection() {
		return []string{d.Root}
	}
	return []string{d.Path}
}
