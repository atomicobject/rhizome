package operations

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/coderefs"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

const indexedFileContextCoderefLimit = 100
const indexedFileContextLinkTargetLimit = 25

// CodeRefFromIndexed converts one occurrence-level persisted code-to-note
// reference into the shared coderefs.CodeRef shape.
func CodeRefFromIndexed(ref codeanchor.IndexedCodeNoteRef) coderefs.CodeRef {
	return coderefs.CodeRef{
		SourceFile: ref.CodePath,
		Language:   ref.Lang,
		Target:     ref.NotePath,
		Fragment:   ref.Fragment,
		RawTarget:  ref.RawTarget,
		Kind:       coderefs.RefKind(ref.Kind),
		Line:       ref.Line,
		Snippet:    ref.Snippet,
	}
}

// CodeRefsFromIndexed converts a slice of persisted code-to-note references.
func CodeRefsFromIndexed(refs []codeanchor.IndexedCodeNoteRef) []coderefs.CodeRef {
	if len(refs) == 0 {
		return nil
	}
	out := make([]coderefs.CodeRef, 0, len(refs))
	for _, ref := range refs {
		out = append(out, CodeRefFromIndexed(ref))
	}
	return out
}

// indexedCoderefsForRequestedFile reads occurrence-level persisted code-to-note
// references for a single requested code file directly from SQLite. Legacy rows
// that predate meta_json occurrence storage fall back to rescanning only that
// requested file against the indexed note whitelist.
func indexedCoderefsForRequestedFile(ctx context.Context, store *semdb.Store, codePath, absPath string) ([]coderefs.CodeRef, *obsidian.NotePathCache, bool, error) {
	if store == nil || strings.TrimSpace(codePath) == "" {
		return nil, nil, false, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, false, err
	}
	byFile, err := store.IndexedCodeNoteRefsForFiles(ctx, []string{codePath})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, nil, false, ctxErr
		}
		return nil, nil, false, nil
	}
	var indexedRefs []codeanchor.IndexedCodeNoteRef
	for _, list := range byFile {
		indexedRefs = append(indexedRefs, list...)
	}
	truncated := len(indexedRefs) >= indexedFileContextCoderefLimit
	if len(indexedRefs) > indexedFileContextCoderefLimit {
		indexedRefs = indexedRefs[:indexedFileContextCoderefLimit]
	}
	if len(indexedRefs) == 0 {
		return nil, nil, truncated, nil
	}

	notePaths := make([]string, 0, len(indexedRefs))
	allowed := make(map[string]struct{}, len(indexedRefs))
	legacyTargets := make(map[string]struct{})
	for _, ref := range indexedRefs {
		notePath := string(paths.EnsureNoteExtension(ref.NotePath, ".md"))
		if notePath == "" {
			continue
		}
		if _, exists := allowed[notePath]; !exists {
			allowed[notePath] = struct{}{}
			notePaths = append(notePaths, notePath)
		}
		if ref.Kind == "" && ref.Line == 0 {
			legacyTargets[notePath] = struct{}{}
		}
	}
	if len(notePaths) == 0 {
		return nil, nil, truncated, nil
	}

	aliasesByPath := make(map[string][]string)
	if rows, aliasErr := store.CurrentNotePropertyValues(ctx, notePaths, []string{"aliases"}, semdb.NotePropertySourceFrontmatter); aliasErr == nil {
		for _, row := range rows {
			alias := strings.TrimSpace(row.ValueText)
			if alias != "" {
				aliasesByPath[row.NotePath] = append(aliasesByPath[row.NotePath], alias)
			}
		}
	} else if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, nil, truncated, ctxErr
	}
	scopedCache := obsidian.BuildNotePathCacheWithAliases(notePaths, aliasesByPath)
	if err := ctx.Err(); err != nil {
		return nil, scopedCache, truncated, err
	}

	if len(legacyTargets) == 0 || strings.TrimSpace(absPath) == "" {
		return CodeRefsFromIndexed(indexedRefs), scopedCache, truncated, nil
	}

	content, readErr := os.ReadFile(absPath)
	if readErr != nil {
		return CodeRefsFromIndexed(indexedRefs), scopedCache, truncated, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, scopedCache, truncated, err
	}
	scanned, scanErr := coderefs.ScanFile(codePath, content, scopedCache)
	if scanErr != nil {
		return CodeRefsFromIndexed(indexedRefs), scopedCache, truncated, nil
	}
	rescannedByNote := make(map[string][]coderefs.CodeRef, len(legacyTargets))
	for _, ref := range scanned {
		notePath := string(paths.EnsureNoteExtension(ref.Target, ".md"))
		if _, ok := legacyTargets[notePath]; ok {
			rescannedByNote[notePath] = append(rescannedByNote[notePath], ref)
		}
	}
	out := make([]coderefs.CodeRef, 0, len(indexedRefs))
	emittedLegacy := make(map[string]struct{}, len(legacyTargets))
	for _, ref := range indexedRefs {
		notePath := string(paths.EnsureNoteExtension(ref.NotePath, ".md"))
		if ref.Kind == "" && ref.Line == 0 {
			if _, done := emittedLegacy[notePath]; done {
				continue
			}
			emittedLegacy[notePath] = struct{}{}
			if replaced := rescannedByNote[notePath]; len(replaced) > 0 {
				out = append(out, replaced...)
				continue
			}
		}
		out = append(out, CodeRefFromIndexed(ref))
	}
	if err := ctx.Err(); err != nil {
		return nil, scopedCache, truncated, err
	}
	return out, scopedCache, truncated, nil
}

// extendIndexedNotePathCache resolves only wikilinks extracted from the small
// set of documents selected for this request. It keeps ancestor and hub/MOC
// expansion behavior without reopening the vault-wide note inventory.
func extendIndexedNotePathCache(ctx context.Context, store *semdb.Store, cache *obsidian.NotePathCache, contents []string) (*obsidian.NotePathCache, bool, error) {
	if store == nil {
		return cache, false, nil
	}
	if err := ctx.Err(); err != nil {
		return cache, false, err
	}
	targets, truncated := indexedWikilinkTargets(contents, indexedFileContextLinkTargetLimit)
	if len(targets) == 0 {
		return cache, truncated, nil
	}

	pathSet := make(map[string]struct{})
	aliasesByPath := make(map[string][]string)
	if cache != nil {
		for notePath := range cache.NotePaths {
			pathSet[notePath] = struct{}{}
		}
		for _, notePath := range cache.Paths {
			pathSet[notePath] = struct{}{}
		}

	}

	directPaths, err := store.StoredNoteLinkCandidatePaths(ctx, targets)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return cache, truncated, ctxErr
		}
		return cache, truncated, nil
	}
	for _, notePath := range directPaths {
		pathSet[notePath] = struct{}{}
	}
	directCache := obsidian.BuildNotePathCache(directPaths)

	// Path/title matches outrank aliases in NotePathCache. Add every targeted
	// alias claimant so ambiguous aliases remain unresolved.
	for _, target := range targets {
		if _, ok := directCache.ResolveNote(target); ok {
			continue
		}
		notePaths, aliasErr := store.CurrentNotePathsByPropertyValue(
			ctx,
			"aliases",
			indexedAliasLookupValue(target),
			semdb.NotePropertySourceFrontmatter,
		)
		if aliasErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return cache, truncated, ctxErr
			}
			continue
		}
		for _, notePath := range notePaths {
			pathSet[notePath] = struct{}{}
		}
	}

	notePaths := make([]string, 0, len(pathSet))
	for notePath := range pathSet {
		notePaths = append(notePaths, notePath)
	}
	sort.Strings(notePaths)
	if rows, aliasErr := store.CurrentNotePropertyValues(ctx, notePaths, []string{"aliases"}, semdb.NotePropertySourceFrontmatter); aliasErr == nil {
		for _, row := range rows {
			if alias := strings.TrimSpace(row.ValueText); alias != "" {
				aliasesByPath[row.NotePath] = append(aliasesByPath[row.NotePath], alias)
			}
		}
	} else {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return cache, truncated, ctxErr
		}
		return cache, truncated, nil
	}
	return obsidian.BuildNotePathCacheWithAliases(notePaths, aliasesByPath), truncated, nil
}

func indexedAliasLookupValue(target string) string {
	target = strings.TrimSpace(target)
	if ext := filepath.Ext(target); strings.EqualFold(ext, ".md") {
		target = strings.TrimSuffix(target, ext)
	}
	return paths.LinkKey(strings.TrimSpace(target))
}

func indexedWikilinkTargets(contents []string, limit int) ([]string, bool) {
	if limit <= 0 {
		return nil, false
	}
	seen := make(map[string]struct{}, limit)
	targets := make([]string, 0, min(limit, len(contents)))
	for _, content := range contents {
		for _, match := range wikilinkPattern.FindAllStringSubmatch(content, -1) {
			if len(match) < 2 {
				continue
			}
			target := strings.TrimSpace(match[1])
			if pipe := strings.Index(target, "|"); pipe >= 0 {
				target = target[:pipe]
			}
			if hash := strings.Index(target, "#"); hash >= 0 {
				target = target[:hash]
			}
			target = strings.TrimSpace(target)
			if target == "" {
				continue
			}
			if _, ok := seen[target]; ok {
				continue
			}
			seen[target] = struct{}{}
			if len(targets) >= limit {
				return targets, true
			}
			targets = append(targets, target)
		}
	}
	return targets, false
}

func indexedExpansionSourceContents(linked []LinkedNoteContext, noteMgr obsidian.NoteReader, vaultDef obsidian.VaultDefinition, matchExpr []string) []string {
	if len(linked) == 0 || noteMgr == nil {
		return nil
	}
	_, expr, err := ParseInputsWithExpression(matchExpr)
	if err != nil || expr == nil {
		return nil
	}
	contents := make([]string, 0, min(len(linked), indexedFileContextLinkTargetLimit))
	for _, src := range linked {
		if src.Path == "" || !linkedNoteMatches(src, expr) {
			continue
		}
		content, readErr := noteMgr.GetContents(vaultDef, src.Path)
		if readErr != nil || content == "" {
			continue
		}
		contents = append(contents, content)
		if len(contents) >= indexedFileContextLinkTargetLimit {
			break
		}
	}
	return contents
}
