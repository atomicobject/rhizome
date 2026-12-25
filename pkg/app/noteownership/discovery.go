// Package noteownership discovers exclusive note/code ownership and prepares
// source-only ownership transitions. It has no indexing or bootstrap imports.
package noteownership

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/ignore"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

const MarkdownFormatID noteformat.FormatID = "markdown"

// Candidate is one exclusive result from the single ownership walk.
// Its fields contain values only. Snapshot accessors always return copies.
type Candidate struct {
	Path          paths.RelPath
	PreviousOwner notediscovery.Owner
	Owner         notediscovery.Owner
	Provider      noteformat.FormatID
	Language      codeanchor.Lang
	Present       bool
	AbsPath       paths.AbsPath
	ModTime       int64
	Size          int64
}

// Snapshot is the immutable result of one discovery pass.
type Snapshot struct {
	candidates []Candidate
}

func newSnapshot(candidates []Candidate) (Snapshot, error) {
	result := append([]Candidate(nil), candidates...)
	sort.Slice(result, func(i, j int) bool {
		return result[i].Path.String() < result[j].Path.String()
	})
	for index, candidate := range result {
		path, err := paths.CleanRelPath(candidate.Path.String())
		if err != nil || path == "" || path != candidate.Path {
			return Snapshot{}, fmt.Errorf("ownership candidate path is not canonical: %q", candidate.Path)
		}
		if index > 0 && result[index-1].Path == candidate.Path {
			return Snapshot{}, fmt.Errorf("ownership candidate repeats path %q", candidate.Path)
		}
	}
	return Snapshot{candidates: result}, nil
}

func (s Snapshot) Candidates() []Candidate {
	return append([]Candidate(nil), s.candidates...)
}

func (s Snapshot) PresentNoteCandidates() []Candidate {
	return s.filter(func(candidate Candidate) bool {
		return candidate.Present && candidate.Owner == notediscovery.Note
	})
}

func (s Snapshot) CodeCandidates() []Candidate {
	return s.filter(func(candidate Candidate) bool {
		return candidate.Present && candidate.Owner == notediscovery.Code
	})
}

func (s Snapshot) OtherCandidates() []Candidate {
	return s.filter(func(candidate Candidate) bool {
		return candidate.Owner != notediscovery.Note && candidate.Owner != notediscovery.Code
	})
}

func (s Snapshot) OwnershipChangeCandidates() []Candidate {
	return s.filter(func(candidate Candidate) bool {
		return Target(candidate.PreviousOwner) != Target(candidate.Owner)
	})
}

func (s Snapshot) NoteKeepPaths() []paths.NotePath {
	result := make([]paths.NotePath, 0, len(s.candidates))
	for _, candidate := range s.candidates {
		if candidate.Present && candidate.Owner == notediscovery.Note {
			result = append(result, paths.NotePath(candidate.Path))
		}
	}
	return result
}

func (s Snapshot) CodeKeepPaths() []paths.CodePath {
	result := make([]paths.CodePath, 0, len(s.candidates))
	for _, candidate := range s.candidates {
		if candidate.Present && candidate.Owner == notediscovery.Code {
			result = append(result, paths.CodePath(candidate.Path))
		}
	}
	return result
}

// RetiredPaths is the deterministic set whose durable target is unowned.
func (s Snapshot) RetiredPaths() []paths.RelPath {
	result := make([]paths.RelPath, 0, len(s.candidates))
	for _, candidate := range s.candidates {
		if Target(candidate.Owner) == notediscovery.Unowned {
			result = append(result, candidate.Path)
		}
	}
	return result
}

func (s Snapshot) filter(keep func(Candidate) bool) []Candidate {
	result := make([]Candidate, 0, len(s.candidates))
	for _, candidate := range s.candidates {
		if keep(candidate) {
			result = append(result, candidate)
		}
	}
	return result
}

// Target maps ignored paths to their durable unowned representation.
func Target(owner notediscovery.Owner) notediscovery.Owner {
	if owner == notediscovery.Ignored || owner == notediscovery.Unowned {
		return notediscovery.Unowned
	}
	return owner
}

// DiscoveryInput injects caller-owned code eligibility. CodeLanguage returns
// an empty language for unsupported files and runs only inside code roots.
type DiscoveryInput struct {
	VaultDefinition    obsidian.VaultDefinition
	Registry           noteformat.Registry
	CodeRoots          []paths.AbsPath
	CodeLanguage       func(paths.CodePathRef) codeanchor.Lang
	PersistedNotePaths []paths.NotePath
	PersistedCodePaths []paths.CodePath
}

// Discover makes exactly one vault walk. notediscovery remains a pure plan:
// filesystem state and persisted ownership are composed here, not in it.
func Discover(ctx context.Context, input DiscoveryInput) (Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	vaultPaths, err := paths.NewVaultPaths(input.VaultDefinition.BasePath())
	if err != nil || vaultPaths.Root() == "" {
		return Snapshot{}, fmt.Errorf("ownership discovery vault base path is required")
	}
	selector, err := CompileSelector(SelectorInput{
		VaultDefinition: input.VaultDefinition,
		Registry:        input.Registry,
		CodeRoots:       input.CodeRoots,
		CodeLanguage:    input.CodeLanguage,
	})
	if err != nil {
		return Snapshot{}, err
	}
	previous, err := persistedOwners(input.PersistedNotePaths, input.PersistedCodePaths)
	if err != nil {
		return Snapshot{}, err
	}
	candidates := make(map[string]Candidate)
	walkStarted := time.Now()
	links := paths.NewSymlinkCache()
	err = filepath.WalkDir(vaultPaths.Root(), discoveryWalk(ctx, selector, links, candidates))
	if err == nil {
		err = keepIndexedContextNotes(ctx, selector, links, previous, func(string) bool { return true }, candidates)
	}
	indexingperf.ObserveLatency(ctx, indexingperf.FsWalk, time.Since(walkStarted))
	if err != nil {
		return Snapshot{}, err
	}
	for path, owner := range previous {
		candidate, found := candidates[path]
		if !found {
			candidate = Candidate{Path: paths.RelPath(path), Owner: notediscovery.Unowned}
		}
		candidate.PreviousOwner = owner
		candidates[path] = candidate
	}
	for path, candidate := range candidates {
		if _, found := previous[path]; !found {
			candidate.PreviousOwner = notediscovery.Unowned
			candidates[path] = candidate
		}
	}
	result := make([]Candidate, 0, len(candidates))
	for _, candidate := range candidates {
		result = append(result, candidate)
	}
	return newSnapshot(result)
}

// DiscoverScoped observes only the requested files and directory subtrees.
// Persisted owners in the requested scope remain candidates even when their
// current filesystem path is absent, so deletion and ownership hand-off
// transitions stay explicit.
func DiscoverScoped(ctx context.Context, input DiscoveryInput, requested []paths.RelPath) (Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	vaultPaths, err := paths.NewVaultPaths(input.VaultDefinition.BasePath())
	if err != nil || vaultPaths.Root() == "" {
		return Snapshot{}, fmt.Errorf("ownership discovery vault base path is required")
	}
	selector, err := CompileSelector(SelectorInput{
		VaultDefinition: input.VaultDefinition,
		Registry:        input.Registry,
		CodeRoots:       input.CodeRoots,
		CodeLanguage:    input.CodeLanguage,
	})
	if err != nil {
		return Snapshot{}, err
	}
	scopes, err := canonicalDiscoveryScopes(requested)
	if err != nil {
		return Snapshot{}, err
	}
	previous, err := persistedOwners(input.PersistedNotePaths, input.PersistedCodePaths)
	if err != nil {
		return Snapshot{}, err
	}
	candidates := make(map[string]Candidate)
	walkStarted := time.Now()
	links := paths.NewSymlinkCache()
	for _, scope := range scopes {
		if err := discoverScope(ctx, selector, links, scope, candidates); err != nil {
			return Snapshot{}, err
		}
	}
	inScope := func(path string) bool { return inDiscoveryScope(path, scopes) }
	if err := keepIndexedContextNotes(ctx, selector, links, previous, inScope, candidates); err != nil {
		return Snapshot{}, err
	}
	indexingperf.ObserveLatency(ctx, indexingperf.FsWalk, time.Since(walkStarted))
	for path, owner := range previous {
		if !inDiscoveryScope(path, scopes) {
			continue
		}
		candidate, found := candidates[path]
		if !found {
			candidate = Candidate{Path: paths.RelPath(path), Owner: notediscovery.Unowned}
		}
		candidate.PreviousOwner = owner
		candidates[path] = candidate
	}
	for path, candidate := range candidates {
		if _, found := previous[path]; !found {
			candidate.PreviousOwner = notediscovery.Unowned
			candidates[path] = candidate
		}
	}
	result := make([]Candidate, 0, len(candidates))
	for _, candidate := range candidates {
		result = append(result, candidate)
	}
	return newSnapshot(result)
}

// StillCurrent reports that each present candidate among the paths is still the
// file the walk saw, so a complete snapshot needs no second walk.
func (s Snapshot) StillCurrent(requested map[string]struct{}) bool {
	for _, candidate := range s.candidates {
		if _, ok := requested[candidate.Path.String()]; !ok || !candidate.Present {
			continue
		}
		info, err := os.Stat(candidate.AbsPath.String())
		if err != nil || !info.Mode().IsRegular() || info.ModTime().Unix() != candidate.ModTime || info.Size() != candidate.Size {
			return false
		}
	}
	return true
}

// discoverScope observes one file or directory subtree.
func discoverScope(ctx context.Context, selector Selector, links *paths.SymlinkCache, scope paths.RelPath, candidates map[string]Candidate) error {
	if symlinkedFile(selector.vaultPaths.Root(), scope) {
		return discoverSymlinkedNote(ctx, selector, scope, candidates)
	}
	abs, err := selector.vaultPaths.Abs(scope)
	if err != nil {
		return err
	}
	statStarted := time.Now()
	info, err := os.Stat(abs.String())
	indexingperf.ObserveLatency(ctx, indexingperf.FsStat, time.Since(statStarted))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.IsDir() {
		return filepath.WalkDir(abs.String(), discoveryWalk(ctx, selector, links, candidates))
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	return discoverFile(ctx, selector, links, abs.String(), fs.FileInfoToDirEntry(info), candidates)
}

// keepIndexedContextNotes observes the indexed CONTEXT.md notes below folders a
// user exclude prunes: the exclude does not hide them. Validation's discovery
// finds new ones, so ownership need not walk excluded trees a second time.
func keepIndexedContextNotes(ctx context.Context, selector Selector, links *paths.SymlinkCache, previous map[string]notediscovery.Owner, inScope func(string) bool, candidates map[string]Candidate) error {
	for path, owner := range previous {
		if _, found := candidates[path]; found || owner != notediscovery.Note || !ignore.IsSystemContextPath(path) || !inScope(path) {
			continue
		}
		// Checked first: ExistingSpelling would list a folder that became a symlink out of the vault.
		if !walkReaches(selector.vaultPaths.Root(), path) {
			continue
		}
		if name, ok := selector.vaultPaths.ExistingSpelling(paths.RelPath(path)); !ok || name.String() != path {
			continue
		}
		if err := discoverScope(ctx, selector, links, paths.RelPath(path), candidates); err != nil {
			return err
		}
	}
	return nil
}

// symlinkedFile reports whether path is a symlink to an in-vault target that a
// full walk would reach: walks never enter a symlinked directory.
func symlinkedFile(root string, path paths.RelPath) bool {
	name := filepath.FromSlash(path.String())
	link, err := os.Lstat(filepath.Join(root, name))
	if err != nil || link.Mode()&fs.ModeSymlink == 0 {
		return false
	}
	return walkReaches(root, path.String())
}

// walkReaches reports whether path resolves inside the vault and has no
// symlinked parent.
func walkReaches(root, path string) bool {
	if _, inside := obsidian.SymlinkTargetInside(root, path); !inside {
		return false
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	name := filepath.FromSlash(path)
	dir, err := filepath.EvalSymlinks(filepath.Join(root, filepath.Dir(name)))
	return err == nil && dir == filepath.Join(resolvedRoot, filepath.Dir(name))
}

func canonicalDiscoveryScopes(raw []paths.RelPath) ([]paths.RelPath, error) {
	seen := make(map[string]struct{}, len(raw))
	result := make([]paths.RelPath, 0, len(raw))
	for _, path := range raw {
		clean, err := paths.CleanRelPath(path.String())
		if err != nil || clean == "" || clean != path {
			return nil, fmt.Errorf("ownership discovery scope must be canonical and vault-relative: %q", path)
		}
		if _, exists := seen[clean.String()]; !exists {
			seen[clean.String()] = struct{}{}
			result = append(result, clean)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].String() < result[j].String() })
	return result, nil
}

func inDiscoveryScope(path string, scopes []paths.RelPath) bool {
	for _, scope := range scopes {
		if path == scope.String() || strings.HasPrefix(path, scope.String()+"/") {
			return true
		}
	}
	return false
}

func discoveryWalk(ctx context.Context, selector Selector, links *paths.SymlinkCache, candidates map[string]Candidate) fs.WalkDirFunc {
	return func(abs string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			skip, err := selector.skipDirectory(abs, entry.Name(), links)
			if err != nil {
				return err
			}
			if skip {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(entry.Name(), ".") {
			return nil
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			rel, err := filepath.Rel(selector.vaultPaths.Root(), abs)
			if err != nil {
				return err
			}
			path, err := paths.CleanRelPath(filepath.ToSlash(rel))
			if err != nil || path.String() != filepath.ToSlash(rel) {
				return nil // a name no ownership path can spell
			}
			return discoverSymlinkedNote(ctx, selector, path, candidates)
		}
		if entry.Type()&fs.ModeType != 0 {
			return nil
		}
		return discoverFile(ctx, selector, links, abs, entry, candidates)
	}
}

func discoverFile(ctx context.Context, selector Selector, links *paths.SymlinkCache, abs string, entry fs.DirEntry, candidates map[string]Candidate) error {
	rel, err := selector.vaultPaths.RelStrictCached(abs, links)
	if err != nil {
		return err
	}
	selection, err := selector.SelectCached(rel, links)
	if err != nil {
		return err
	}
	if selection.Owner == notediscovery.Ignored {
		candidates[selection.Path.String()] = Candidate{Path: selection.Path, Owner: notediscovery.Ignored, Present: true}
		return nil
	}
	statStarted := time.Now()
	info, err := entry.Info()
	indexingperf.ObserveLatency(ctx, indexingperf.FsStat, time.Since(statStarted))
	if err != nil || !info.Mode().IsRegular() {
		return err
	}
	absPath, err := selector.vaultPaths.AbsCached(rel, links)
	if err != nil || absPath == "" {
		return fmt.Errorf("resolve ownership candidate %q: %w", rel, err)
	}
	language := selection.Language
	if selection.Owner != notediscovery.Code {
		language = ""
	}
	candidates[selection.Path.String()] = Candidate{Path: selection.Path, Owner: selection.Owner, Provider: selection.Provider, Language: language, Present: true, AbsPath: absPath, ModTime: info.ModTime().Unix(), Size: info.Size()}
	return nil
}

// discoverSymlinkedNote admits a note symlink under its own in-vault name, as
// obsidian.DiscoverFiles does. Without it, validation adds the note, the next
// full walk retires it, and every start repeats a complete publication.
func discoverSymlinkedNote(ctx context.Context, selector Selector, rel paths.RelPath, candidates map[string]Candidate) error {
	target, inside := obsidian.SymlinkTargetInside(selector.vaultPaths.Root(), rel.String())
	if !inside {
		return nil
	}
	statStarted := time.Now()
	info, err := os.Stat(target)
	indexingperf.ObserveLatency(ctx, indexingperf.FsStat, time.Since(statStarted))
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	selection, err := selector.Select(rel)
	if err != nil || selection.Owner != notediscovery.Note {
		return err
	}
	candidates[selection.Path.String()] = Candidate{Path: selection.Path, Owner: selection.Owner, Provider: selection.Provider, Present: true, AbsPath: paths.AbsPath(target), ModTime: info.ModTime().Unix(), Size: info.Size()}
	return nil
}

func persistedOwners(notes []paths.NotePath, code []paths.CodePath) (map[string]notediscovery.Owner, error) {
	result := make(map[string]notediscovery.Owner, len(notes)+len(code))
	for _, path := range notes {
		clean, err := paths.CleanRelPath(path.String())
		if err != nil || clean == "" {
			return nil, fmt.Errorf("persisted note ownership path %q is invalid", path)
		}
		result[clean.String()] = notediscovery.Note
	}
	for _, path := range code {
		clean, err := paths.CleanRelPath(path.String())
		if err != nil || clean == "" {
			return nil, fmt.Errorf("persisted code ownership path %q is invalid", path)
		}
		if prior, found := result[clean.String()]; found && prior != notediscovery.Code {
			return nil, fmt.Errorf("persisted ownership path %q has conflicting note and code owners", clean)
		}
		result[clean.String()] = notediscovery.Code
	}
	return result, nil
}
