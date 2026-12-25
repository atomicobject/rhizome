package noteownership

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/paths"
)

// maxLookups is where looking paths up one by one stops being cheaper than a walk.
const maxLookups = 256

// StillCurrent reports that another complete walk would observe the requested
// paths as this complete snapshot did. It looks each one up again and needs the
// same answer, so any doubt is false. The lookup alone cannot tell a walk's
// result: it also accepts another spelling of a name and follows a folder that
// is now a symlink. Those two are checked here.
func (s Snapshot) StillCurrent(ctx context.Context, input DiscoveryInput, requested []paths.RelPath) bool {
	scopes, err := canonicalDiscoveryScopes(requested)
	if err != nil || len(scopes) > maxLookups {
		return false
	}
	again, err := DiscoverScoped(ctx, input, scopes)
	if err != nil {
		return false
	}
	walked := s.filter(func(candidate Candidate) bool { return inDiscoveryScope(candidate.Path.String(), scopes) })
	if !slices.Equal(walked, again.candidates) {
		return false
	}
	folders := map[string]map[string]bool{}
	for _, candidate := range walked {
		if candidate.Present && !walkedTo(folders, input.VaultDefinition.BasePath(), candidate.Path.String()) {
			return false
		}
	}
	return true
}

// walkedTo reports that each folder of the path is a real directory holding the
// next name exactly as spelled. folders caches entry names, true for directories.
func walkedTo(folders map[string]map[string]bool, root, path string) bool {
	dir, names := root, strings.Split(path, "/")
	for i, name := range names {
		entries, listed := folders[dir]
		if !listed {
			entries = map[string]bool{}
			found, _ := os.ReadDir(dir) // an unreadable folder has no names
			for _, entry := range found {
				entries[entry.Name()] = entry.IsDir()
			}
			folders[dir] = entries
		}
		isDir, exists := entries[name]
		if !exists || (!isDir && i < len(names)-1) {
			return false
		}
		dir = filepath.Join(dir, name)
	}
	return true
}
