package obsidian

import (
	"path"

	"github.com/atomicobject/rhizome/pkg/paths"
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
