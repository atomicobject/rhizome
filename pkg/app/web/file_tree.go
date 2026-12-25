package web

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"

	"github.com/atomicobject/rhizome/pkg/paths"
)

func (s *Server) listTree(ctx context.Context, rel string, limit int) (TreeResponse, error) {
	if limit <= 0 {
		limit = 200
	}
	vaultPaths, err := paths.NewVaultPaths(s.cfg.VaultPath)
	if err != nil {
		return TreeResponse{}, err
	}
	readPath, err := resolveVaultReadPathIn(vaultPaths, rel)
	if err != nil {
		return TreeResponse{}, err
	}
	rel = readPath.rel
	info, err := os.Stat(readPath.abs)
	if err != nil {
		return TreeResponse{}, vaultReadError(rel, err)
	}
	if !info.IsDir() {
		return TreeResponse{}, errors.New("path is not a directory")
	}
	if ignoreMatcher := s.runtime.IgnoreMatcher(); ignoreMatcher != nil {
		if ignoreMatcher.IsIgnored(rel, true) || ignoreMatcher.IsIgnored(readPath.resolvedRel, true) {
			return TreeResponse{}, errors.New("path is ignored")
		}
	}

	entries, err := os.ReadDir(readPath.abs)
	if err != nil {
		return TreeResponse{}, vaultReadError(rel, err)
	}
	out := TreeResponse{Path: rel}
	// Each entry is still resolved and confined fresh in treeEntry; the cache
	// only spares classification from walking the vault root again per file.
	links := paths.NewSymlinkCache()

	for _, entry := range entries {
		name := entry.Name()
		candidate, ok := s.treeEntry(vaultPaths, rel, name)
		if !ok {
			continue
		}
		entryRel := candidate.path.rel
		kind, lang := "dir", ""
		if !candidate.isDir {
			if kind, lang = s.classifyFileCached(entryRel, links); kind == "" {
				continue
			}
		}
		out.Entries = append(out.Entries, TreeEntry{
			Name: name,
			Path: entryRel,
			Kind: kind,
			Lang: lang,
		})
	}

	sort.SliceStable(out.Entries, func(i, j int) bool {
		if out.Entries[i].Kind != out.Entries[j].Kind {
			return out.Entries[i].Kind == "dir"
		}
		return out.Entries[i].Name < out.Entries[j].Name
	})
	if len(out.Entries) > limit {
		out.Omitted = len(out.Entries) - limit
		out.Truncated = true
		out.Entries = out.Entries[:limit]
	}
	// Only directories that survive the limit need classifying and their children checked.
	// A directory keeps the language its name implies, such as docs.md.
	for i := range out.Entries {
		if entry := &out.Entries[i]; entry.Kind == "dir" {
			_, entry.Lang = s.classifyFileCached(entry.Path, links)
			entry.HasChildren = s.dirHasChildren(vaultPaths, entry.Path, links)
		}
	}
	return out, nil
}

func (s *Server) dirHasChildren(vaultPaths paths.VaultPaths, rel string, links *paths.SymlinkCache) bool {
	readPath, err := resolveVaultReadPathIn(vaultPaths, rel)
	if err != nil {
		return false
	}
	entries, err := os.ReadDir(readPath.abs)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		candidate, ok := s.treeEntry(vaultPaths, rel, entry.Name())
		if !ok {
			continue
		}
		if candidate.isDir {
			return true
		}
		kind, _ := s.classifyFileCached(candidate.path.rel, links)
		if kind != "" {
			return true
		}
	}
	return false
}

type vaultTreeEntry struct {
	path  vaultReadPath
	isDir bool
}

func (s *Server) treeEntry(vaultPaths paths.VaultPaths, parentRel, name string) (vaultTreeEntry, bool) {
	readPath, err := resolveVaultReadPathIn(vaultPaths, filepath.Join(parentRel, name))
	if err != nil {
		return vaultTreeEntry{}, false
	}
	info, err := os.Stat(readPath.abs)
	if err != nil {
		return vaultTreeEntry{}, false
	}
	if ignoreMatcher := s.runtime.IgnoreMatcher(); ignoreMatcher != nil &&
		(ignoreMatcher.IsIgnoredShallow(readPath.rel, info.IsDir()) ||
			ignoreMatcher.IsIgnored(readPath.resolvedRel, info.IsDir())) {
		return vaultTreeEntry{}, false
	}
	return vaultTreeEntry{path: readPath, isDir: info.IsDir()}, true
}
