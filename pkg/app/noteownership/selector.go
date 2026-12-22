package noteownership

import (
	"fmt"
	"path/filepath"
	"strings"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/ignore"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// SelectorInput composes the immutable ownership rules for one vault.
type SelectorInput struct {
	VaultDefinition obsidian.VaultDefinition
	Registry        noteformat.Registry
	CodeRoots       []paths.AbsPath
	CodeLanguage    func(paths.CodePathRef) codeanchor.Lang
}

// Selection is the provider-aware exclusive decision for one canonical path.
// CodeCandidate reports language eligibility before note/code exclusivity.
type Selection struct {
	Path          paths.RelPath
	Owner         notediscovery.Owner
	Provider      noteformat.FormatID
	Language      codeanchor.Lang
	CodeCandidate bool
	Eligible      bool
}

// Selector is an immutable, concurrency-safe single-path view of the same
// plan used by Discover. It does not inspect the filesystem for file content.
type Selector struct {
	vaultPaths paths.VaultPaths
	plan       *notediscovery.Plan
	matcher    *ignore.Matcher
	hard       *ignore.Matcher
	codeRoots  map[string]struct{}
	language   func(paths.CodePathRef) codeanchor.Lang
	ignored    map[string]bool
	includes   []string
	pathCase   paths.CasePolicy
}

func CompileSelector(input SelectorInput) (Selector, error) {
	vaultPaths, err := paths.NewVaultPaths(input.VaultDefinition.BasePath())
	if err != nil || vaultPaths.Root() == "" {
		return Selector{}, fmt.Errorf("ownership selector vault base path is required")
	}
	mode := notediscovery.ClassicVault
	if input.VaultDefinition.IsCollection() {
		mode = notediscovery.CollectionVault
	}
	matcher := obsidian.LoadVaultIgnoreMatcher(vaultPaths.Root(), input.VaultDefinition.Excludes)
	hard := obsidian.LoadVaultHardIgnoreMatcher(vaultPaths.Root())
	pathCase := vaultPaths.Case()
	plan, err := notediscovery.Compile(notediscovery.Config{
		Mode: mode, Includes: input.VaultDefinition.Includes, Registry: input.Registry,
		Ignore: func(rel paths.RelPath) bool {
			// System context notes bypass user excludes, as in obsidian.DiscoverFiles.
			if ignore.IsSystemContextPath(rel.String()) {
				return ignore.IsDefaultInfrastructurePath(rel.String()) || hard.IsIgnored(rel.String(), false)
			}
			return matcher.IsIgnored(rel.String(), false)
		},
		Case: pathCase,
	})
	if err != nil {
		return Selector{}, err
	}
	return Selector{vaultPaths: vaultPaths, plan: plan, matcher: matcher, hard: hard, codeRoots: codeRoots(input.CodeRoots), language: input.CodeLanguage, ignored: defaultIgnoredDirs(), includes: input.VaultDefinition.Includes, pathCase: pathCase}, nil
}

func (s Selector) Select(raw paths.RelPath) (Selection, error) {
	return s.SelectCached(raw, nil)
}

// SelectCached is Select sharing one read request's symlink resolutions, so a
// read that selects many paths resolves each directory once. Write admission
// and discovery use Select, which resolves fresh.
func (s Selector) SelectCached(raw paths.RelPath, links *paths.SymlinkCache) (Selection, error) {
	path, err := paths.CleanRelPath(raw.String())
	if err != nil || path == "" || path != raw {
		return Selection{}, fmt.Errorf("ownership selector path must be canonical and vault-relative: %q", raw)
	}
	if !s.traversalEligible(path) {
		return Selection{Path: path, Owner: notediscovery.Unowned}, nil
	}
	initial, err := s.plan.Classify(path, false)
	if err != nil {
		return Selection{}, err
	}
	if initial.Owner == notediscovery.Ignored {
		return Selection{Path: initial.Path, Owner: initial.Owner, Eligible: true}, nil
	}
	absPath, err := s.vaultPaths.AbsCached(path, links)
	if err != nil || absPath == "" {
		return Selection{}, fmt.Errorf("resolve ownership selector path %q: %w", path, err)
	}
	codePath, err := s.vaultPaths.RelCodeStrict(path.String())
	if err != nil {
		return Selection{}, err
	}
	language := codeanchor.Lang("")
	// AbsCached already resolved symlinks; resolving its result again returns the
	// same path, so compare its normalized spelling directly.
	if s.language != nil && inCodeRoots(filepath.ToSlash(filepath.Clean(absPath.String())), s.codeRoots) {
		language = codeanchor.Lang(strings.TrimSpace(string(s.language(paths.CodePathRef{Rel: codePath, Abs: absPath}))))
	}
	decision, err := s.plan.Classify(path, language != "")
	if err != nil {
		return Selection{}, err
	}
	codeCandidate := language != ""
	if decision.Owner != notediscovery.Code {
		language = ""
	}
	return Selection{Path: decision.Path, Owner: decision.Owner, Provider: decision.Provider, Language: language, CodeCandidate: codeCandidate, Eligible: true}, nil
}

func (s Selector) traversalEligible(path paths.RelPath) bool {
	parts := strings.Split(path.String(), "/")
	hidden := ""
	for index, part := range parts {
		if strings.HasPrefix(part, ".") {
			if index == len(parts)-1 {
				return false
			}
			hidden = strings.Join(parts[:index+1], "/")
		}
		if index < len(parts)-1 && s.ignored[part] {
			return false
		}
	}
	return hidden == "" || s.explicitlyIncludesFile(hidden, path.String()) ||
		ignore.IsSystemContextPath(path.String()) && s.explicitlyIncluded(hidden)
}

// directoryScope reports whether discovery skips a directory, or enters it only
// for the system context notes that a user exclude does not hide.
func (s Selector) directoryScope(abs string, name string) (skip, contextOnly bool, err error) {
	rel, err := s.vaultPaths.RelStrict(filepath.Clean(abs))
	if err != nil {
		return false, false, err
	}
	if abs != s.vaultPaths.Root() && (strings.HasPrefix(name, ".") && !s.explicitlyIncluded(rel.String()) || s.ignored[name]) {
		return true, false, nil
	}
	if rel == "" || !s.matcher.IsIgnoredShallow(rel.String(), true) {
		return false, false, nil
	}
	skip = s.hard.IsIgnoredShallow(rel.String(), true)
	return skip, !skip, nil
}

// explicitlyIncluded reports whether an include names a path inside the hidden
// directory dir literally, such as `.kb/curation/_conflicts.md` for `.kb`. Broad
// globs never reach hidden directories; obsidian discovery applies the same rule.
func (s Selector) explicitlyIncluded(dir string) bool {
	for _, pattern := range s.includes {
		if strings.HasPrefix(s.pathCase.Key(filepath.ToSlash(pattern)), s.pathCase.Key(dir)+"/") {
			return true
		}
	}
	return false
}

// explicitlyIncludesFile reports whether a file below the hidden directory dir
// matches an include that names a path inside dir, comparing a default note
// extension without case as obsidian discovery does.
func (s Selector) explicitlyIncludesFile(dir, file string) bool {
	for _, pattern := range s.includes {
		pattern = filepath.ToSlash(pattern)
		if strings.HasPrefix(s.pathCase.Key(pattern), s.pathCase.Key(dir)+"/") && obsidian.MatchesNoteInclude(s.pathCase, pattern, file) {
			return true
		}
	}
	return false
}

func defaultIgnoredDirs() map[string]bool {
	result := make(map[string]bool)
	for _, name := range ignore.DefaultIgnoreDirnames() {
		if name = strings.TrimSpace(name); name != "" {
			result[name] = true
		}
	}
	return result
}

func codeRoots(roots []paths.AbsPath) map[string]struct{} {
	result := make(map[string]struct{}, len(roots))
	for _, root := range roots {
		if path := paths.NormalizeAbsPathForCompare(root.String()); path != "" {
			result[path] = struct{}{}
		}
	}
	return result
}

func inCodeRoots(abs string, roots map[string]struct{}) bool {
	for root := range roots {
		if abs == root || strings.HasPrefix(abs, root+"/") {
			return true
		}
	}
	return false
}
