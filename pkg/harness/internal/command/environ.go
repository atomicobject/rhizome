package command

import (
	"runtime"
	"slices"
	"strings"
)

// Environ applies overlay to base in order: NAME=value sets NAME, and a bare
// NAME removes it, so a driver can keep a variable its parent exported away
// from the CLI it starts.
func Environ(base, overlay []string) []string {
	env := slices.Clone(base)
	for _, entry := range overlay {
		if strings.Contains(entry, "=") {
			env = append(env, entry)
			continue
		}
		env = slices.DeleteFunc(env, func(kv string) bool {
			name, _, _ := strings.Cut(kv, "=")
			return name == entry || runtime.GOOS == "windows" && strings.EqualFold(name, entry)
		})
	}
	return env
}
