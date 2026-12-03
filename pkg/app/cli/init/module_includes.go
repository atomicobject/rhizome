package init

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

// EnsureModuleSourceIncludes adds exact source paths without replacing a person's
// other include rules. LocalConfig's patch writer preserves unrelated values.
func EnsureModuleSourceIncludes(ctx context.Context, root string, sources []string, formats noteformat.Registry) error {
	if len(sources) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	for _, p := range sources {
		if p == "" || p == "." || filepath.IsAbs(p) || filepath.ToSlash(filepath.Clean(p)) != p || p == ".." || strings.HasPrefix(p, "../") || strings.ContainsAny(p, `\*?[]`) {
			return fmt.Errorf("module source must be an exact repository-relative path: %q", p)
		}
		if err := checkModuleSourceLocation(root, p); err != nil {
			return err
		}
	}
	_, err = appendModuleIncludes(ctx, root, sources, func(source string, includes []string) bool {
		return moduleSourceIncluded(source, includes, formats)
	})
	return err
}

// AddNoteIncludes appends the include patterns a module computed that the
// configuration does not already list, and returns them. Modules decide
// coverage themselves; this only refuses duplicates and patterns outside the
// repository.
func AddNoteIncludes(ctx context.Context, root string, patterns []string) ([]string, error) {
	for _, p := range patterns {
		if p == "" || filepath.IsAbs(p) || strings.HasPrefix(p, "/") || filepath.ToSlash(filepath.Clean(p)) != p || p == ".." || strings.HasPrefix(p, "../") || strings.Contains(p, `\`) || !doublestar.ValidatePattern(p) {
			return nil, fmt.Errorf("note include must be a repository-relative glob: %q", p)
		}
	}
	return appendModuleIncludes(ctx, root, patterns, func(p string, includes []string) bool { return slices.Contains(includes, p) })
}

// appendModuleIncludes adds each entry `included` does not find under the
// configuration lock and refreshes the managed guidance that lists includes.
// An absent list starts with **/*.md, the discovery default it replaces.
func appendModuleIncludes(ctx context.Context, root string, entries []string, included func(entry string, includes []string) bool) ([]string, error) {
	var added []string
	err := repoconfig.UpdateLocalConfig(ctx, root, func(cfg *repoconfig.LocalConfig) error {
		includes := append([]string(nil), cfg.Notes.Includes...)
		if len(includes) == 0 {
			includes = []string{notediscovery.LegacyDefaultInclude}
		}
		added = nil
		for _, entry := range entries {
			if !included(entry, includes) {
				includes = append(includes, entry)
				added = append(added, entry)
			}
		}
		if len(added) > 0 {
			if cfg.UsesYAMLAnchors() {
				return fmt.Errorf(".rhizome/config.yml uses YAML anchors or aliases, which rzm cannot rewrite; add these to notes.includes by hand: %s", strings.Join(added, ", "))
			}
			cfg.Notes.Includes = includes
		}
		guidance, err := prepareModuleGuidance(root, *cfg)
		if err != nil {
			return err
		}
		_, err = guidance.apply(nil)
		return err
	})
	return added, err
}

func checkModuleSourceLocation(root, source string) error {
	for candidate := filepath.Join(root, filepath.FromSlash(source)); ; candidate = filepath.Dir(candidate) {
		_, err := os.Lstat(candidate)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		resolved, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			return err
		}
		if resolved != root && !strings.HasPrefix(resolved, root+string(os.PathSeparator)) {
			return fmt.Errorf("module source escapes repository: %s", source)
		}
		return nil
	}
}

func prepareModuleGuidance(root string, cfg repoconfig.LocalConfig) (*preparedFiles, error) {
	section, err := renderRhizomeMd(cfg)
	if err != nil {
		return nil, err
	}
	record, _ := loadGeneratedFiles(root)
	plan := &filePlan{}
	for _, rel := range []string{"AGENTS.md", "CLAUDE.md"} {
		file := filepath.Join(root, rel)
		data, err := os.ReadFile(file)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if err = checkManagedFences(rel, string(data)); err != nil {
			return nil, err
		}
		if rel == "CLAUDE.md" && (claudeDocIncludesAgentsMd(file) || sameFile(filepath.Join(root, "AGENTS.md"), file)) {
			continue
		}
		if _, found := managedBlockBody(string(data), "rhizome"); !found {
			continue
		}
		plan.docs = append(plan.docs, generatedDoc{
			rel: rel, blocks: []managedDocBlock{{key: "rhizome", content: section}},
			preserve: staleTemplateBlocks(string(data), generatedDoc{}),
		})
	}
	return classifyFilePlan(root, plan, record)
}

func moduleSourceIncluded(source string, includes []string, formats noteformat.Registry) bool {
	provider, found := formats.ProviderForPath(paths.RelPath(source))
	if !found {
		return false
	}
	descriptor := provider.Descriptor()
	for _, pattern := range includes {
		hiddenCovered := true
		for _, part := range strings.Split(source, "/") {
			if strings.HasPrefix(part, ".") && !strings.Contains(pattern, part+"/") {
				hiddenCovered = false
			}
		}
		if !hiddenCovered {
			continue
		}
		if descriptor.OwnershipPolicy == noteformat.OwnershipDefault {
			if filepath.ToSlash(strings.TrimSpace(pattern)) == notediscovery.LegacyDefaultInclude ||
				paths.CaseExact.Match(filepath.ToSlash(pattern), source) ||
				paths.CaseExact.MatchTerminalExtension(pattern, source, descriptor.Extensions, false) {
				return true
			}
			continue
		}
		if notediscovery.MatchesExplicitInclude(pattern, paths.RelPath(source), descriptor.Extensions) {
			return true
		}
	}
	return false
}
