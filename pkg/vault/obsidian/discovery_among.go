package obsidian

import "path"

// DiscoverFilesAmong returns the files DiscoverFiles would return that are also
// in among. It reads only the directories above those files.
func DiscoverFilesAmong(cfg VaultDefinition, among []string) ([]string, error) {
	wanted := make(map[string]bool, 2*len(among))
	for _, file := range among {
		for dir := path.Dir(file); dir != "." && dir != "/"; dir = path.Dir(dir) {
			wanted[dir] = false
		}
	}
	for _, file := range among {
		wanted[file] = true
	}
	walk, err := discover(cfg, wanted)
	if err != nil {
		return nil, err
	}
	return walk.files, nil
}
