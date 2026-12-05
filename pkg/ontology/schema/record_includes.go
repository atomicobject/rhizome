package schema

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/bmatcuk/doublestar/v4"
)

// AutomaticRecordIncludes returns sorted, deduplicated, non-hidden doublestar
// patterns from compiled RECORD @source(paths: [...]) declarations that
// explicitly authorize a single registered explicit-include note format
// provider. Hidden path segments remain opt-in through explicit notes.includes,
// and broad globs or default-ownership formats are never added.
func (s *Schema) AutomaticRecordIncludes(registry noteformat.Registry) []string {
	if s == nil || len(s.Types) == 0 {
		return nil
	}
	seen := make(map[string]struct{})
	var includes []string
	for _, noteType := range s.Types {
		if noteType == nil || noteType.Record == nil {
			continue
		}
		for _, raw := range noteType.SourcePaths {
			pattern, ok := normalizeAutomaticRecordInclude(raw, registry)
			if !ok {
				continue
			}
			if _, exists := seen[pattern]; exists {
				continue
			}
			seen[pattern] = struct{}{}
			includes = append(includes, pattern)
		}
	}
	sort.Strings(includes)
	return includes
}

// LoadAutomaticRecordIncludes loads the vault's compiled ontology schema (from
// cache when unchanged) and returns its automatic RECORD source include
// patterns for registered explicit-include note format providers. Missing or
// invalid ontology files return nil so configuration loading stays fail-soft;
// invalid SDL is surfaced by ontology and validation callers.
func LoadAutomaticRecordIncludes(vaultPath string, registry noteformat.Registry) []string {
	if strings.TrimSpace(vaultPath) == "" {
		return nil
	}
	compiled, err := LoadSchema(vaultPath)
	if err != nil {
		return nil
	}
	return compiled.AutomaticRecordIncludes(registry)
}

func normalizeAutomaticRecordInclude(raw string, registry noteformat.Registry) (string, bool) {
	pattern := filepath.ToSlash(strings.TrimSpace(raw))
	if pattern == "" || filepath.IsAbs(pattern) || strings.HasPrefix(pattern, "/") || strings.Contains(pattern, `\`) {
		return "", false
	}
	if !doublestar.ValidatePattern(pattern) {
		return "", false
	}
	for _, segment := range strings.Split(pattern, "/") {
		if segment == "" || segment == ".." || strings.HasPrefix(segment, ".") {
			return "", false
		}
	}
	extensions, ok := paths.ExplicitTerminalExtensions(pattern)
	if !ok || !isSingleExplicitIncludeProvider(extensions, registry) {
		return "", false
	}
	return pattern, true
}

func isSingleExplicitIncludeProvider(extensions []string, registry noteformat.Registry) bool {
	if len(extensions) == 0 {
		return false
	}
	var providerID noteformat.FormatID
	for _, ext := range extensions {
		provider, ok := registry.ProviderForPath(paths.RelPath("record" + ext))
		if !ok {
			return false
		}
		desc := provider.Descriptor()
		if desc.OwnershipPolicy != noteformat.OwnershipExplicitInclude {
			return false
		}
		if providerID == "" {
			providerID = desc.ID
		} else if desc.ID != providerID {
			return false
		}
	}
	return providerID != ""
}
