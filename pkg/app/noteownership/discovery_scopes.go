package noteownership

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/paths"
)

// discoveryScopes holds the files and directory subtrees of a scoped discovery.
type discoveryScopes map[string]struct{}

func (s discoveryScopes) contain(path string) bool {
	for {
		if _, ok := s[path]; ok {
			return true
		}
		parent := strings.LastIndexByte(path, '/')
		if parent < 0 {
			return false
		}
		path = path[:parent]
	}
}

func (s discoveryScopes) sorted() []string {
	return slices.Sorted(maps.Keys(s))
}

func canonicalDiscoveryScopes(raw []paths.RelPath) (discoveryScopes, error) {
	result := make(discoveryScopes, len(raw))
	for _, path := range raw {
		clean, err := paths.CleanRelPath(path.String())
		if err != nil || clean == "" || clean != path {
			return nil, fmt.Errorf("ownership discovery scope must be canonical and vault-relative: %q", path)
		}
		result[clean.String()] = struct{}{}
	}
	return result, nil
}
