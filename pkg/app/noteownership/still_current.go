package noteownership

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// StillCurrent reports that a second walk would observe the requested paths as
// the complete walk behind this snapshot did: the same exact names on disk,
// each for the same file with the same time and size. A path that is on disk
// but was not observed, such as one below an ignored folder, reports false.
func (s Snapshot) StillCurrent(vault obsidian.VaultDefinition, requested map[string]struct{}) bool {
	vaultPaths, err := paths.NewVaultPaths(vault.BasePath())
	if err != nil || vaultPaths.Root() == "" {
		return false
	}
	observed := make(map[string]Candidate, len(requested))
	for _, candidate := range s.candidates {
		if _, ok := requested[candidate.Path.String()]; ok && candidate.Present {
			observed[candidate.Path.String()] = candidate
		}
	}
	names := diskNames{}
	links := paths.NewSymlinkCache()
	for path := range requested {
		candidate, present := observed[path]
		if names.has(vaultPaths.Root(), path) != present {
			return false
		}
		if candidate.AbsPath == "" { // absent, or ignored and never opened
			continue
		}
		abs, err := vaultPaths.AbsCached(candidate.Path, links)
		if err != nil || abs != candidate.AbsPath {
			return false
		}
		info, err := os.Stat(abs.String())
		if err != nil || !info.Mode().IsRegular() || info.ModTime().Unix() != candidate.ModTime || info.Size() != candidate.Size {
			return false
		}
	}
	return true
}

// diskNames holds the entry names of each listed directory. A name lookup
// through the filesystem would accept another case on macOS and Windows.
type diskNames map[string]map[string]struct{}

func (d diskNames) has(root, path string) bool {
	dir := filepath.FromSlash(root)
	for _, name := range strings.Split(path, "/") {
		entries, listed := d[dir]
		if !listed {
			entries = map[string]struct{}{}
			found, _ := os.ReadDir(dir) // an unreadable folder has no names
			for _, entry := range found {
				entries[entry.Name()] = struct{}{}
			}
			d[dir] = entries
		}
		if _, ok := entries[name]; !ok {
			return false
		}
		dir = filepath.Join(dir, name)
	}
	return true
}
