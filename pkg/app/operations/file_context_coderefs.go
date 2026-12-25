package operations

import (
	"context"
	"github.com/bmatcuk/doublestar/v4"
	"os"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/coderefs"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

// ScanConfiguredCodeRefsForInputs scans only explicit code-file inputs that
// match the vault's coderef include/exclude policy. It resolves links against
// the live note set, including aliases when the reader exposes them.
func ScanConfiguredCodeRefsForInputs(ctx context.Context, vaultDef obsidian.VaultDefinition, noteReader obsidian.NoteReader, inputs []string) (map[string][]coderefs.CodeRef, error) {
	localCfg, err := repoconfig.LoadLocalConfig(vaultDef.BasePath())
	if err != nil {
		return nil, err
	}
	includes, excludes := repoconfig.NormalizeCodeRefPatterns(*localCfg)
	if len(includes) == 0 {
		return nil, nil
	}

	notes, err := noteReader.GetNotesList(vaultDef)
	if err != nil {
		return nil, err
	}
	noteCache, err := NoteLinkCache(ctx, vaultDef, noteReader, notes)
	if err != nil {
		return nil, err
	}
	vaultPaths, err := paths.NewVaultPaths(vaultDef.BasePath())
	if err != nil {
		return nil, err
	}

	refsByFile := make(map[string][]coderefs.CodeRef)
	for _, input := range inputs {
		rel, abs, resolveErr := paths.ResolveCodeInputWithVaultPaths(vaultPaths, input)
		if resolveErr != nil {
			return nil, resolveErr
		}
		if !matchesAnyCodeRefPattern(rel.String(), includes) || matchesAnyCodeRefPattern(rel.String(), excludes) {
			continue
		}
		info, statErr := os.Stat(abs.String())
		if statErr != nil {
			return nil, statErr
		}
		if !info.Mode().IsRegular() {
			continue
		}
		content, readErr := os.ReadFile(abs.String())
		if readErr != nil {
			return nil, readErr
		}
		refs, scanErr := coderefs.ScanFile(rel.String(), content, noteCache)
		if scanErr != nil {
			return nil, scanErr
		}
		if len(refs) > 0 {
			refsByFile[rel.String()] = refs
		}
	}

	return refsByFile, nil
}

// NoteLinkCache resolves authored links against notes, including the aliases
// the reader exposes. Without loaded facts it reads every note for its aliases.
func NoteLinkCache(ctx context.Context, vaultDef obsidian.VaultDefinition, noteReader obsidian.NoteReader, notes []string) (*obsidian.NotePathCache, error) {
	aliases, err := noteAliasesFromReader(ctx, vaultDef, noteReader, notes)
	if err != nil {
		return nil, err
	}
	return obsidian.BuildNotePathCacheWithAliases(notes, aliases), nil
}

func noteAliasesFromReader(ctx context.Context, vaultDef obsidian.VaultDefinition, noteReader obsidian.NoteReader, notes []string) (map[string][]string, error) {
	facts := NoteFactsFromReader(noteReader)
	if facts.persisted != nil && facts.persisted.store != nil {
		if aliases, err := facts.persisted.store.CurrentNoteAliases(ctx); err == nil {
			return aliases, nil
		}
	}
	if len(facts.byPath) > 0 {
		out := make(map[string][]string)
		for path, entry := range facts.byPath {
			if aliases := obsidian.AliasListFromFrontmatter(entry.Frontmatter); len(aliases) > 0 {
				out[path] = aliases
			}
		}
		return out, nil
	}
	if noteReader == nil || len(notes) == 0 {
		return nil, nil
	}
	out := make(map[string][]string)
	for _, notePath := range notes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		content, err := noteReader.GetContents(vaultDef, notePath)
		if err != nil || content == "" {
			continue
		}
		fm, err := markdownsyntax.ExtractFrontmatter(content)
		if err != nil || fm == nil {
			continue
		}
		if aliases := obsidian.AliasListFromFrontmatter(fm); len(aliases) > 0 {
			out[notePath] = aliases
		}
	}
	return out, nil
}

func matchesAnyCodeRefPattern(path string, patterns []string) bool {
	for _, pattern := range patterns {
		if matched, err := doublestar.Match(pattern, path); err == nil && matched {
			return true
		}
	}
	return false
}
