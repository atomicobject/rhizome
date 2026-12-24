package operations

import (
	"context"
	"errors"
	"os"
	"path"
	"sort"
	"strings"

	vaultgraph "github.com/atomicobject/rhizome/pkg/graph"
	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

type admittedNotesFilter interface {
	FilterAdmittedNotes(obsidian.VaultDefinition, []string) ([]string, error)
}

func backlinkWikilinkOptions(params ListParams) markdownsyntax.WikilinkOptions {
	return markdownsyntax.WikilinkOptions{
		SkipAnchors: params.SkipAnchors || params.WikilinkOptions.SkipAnchors,
		SkipEmbeds:  params.SkipEmbeds || params.WikilinkOptions.SkipEmbeds,
	}
}

func loadBacklinks(vaultDef obsidian.VaultDefinition, note obsidian.NoteReader, store *semdb.Store, matches []string, params ListParams) error {
	if !params.IncludeBacklinks || params.Backlinks == nil {
		return nil
	}
	if len(matches) == 0 {
		*params.Backlinks = map[string][]obsidian.Backlink{}
		return nil
	}

	opts := backlinkWikilinkOptions(params)
	if backlinks, usedStore, err := collectBacklinksWithStore(context.Background(), vaultDef, note, store, matches, opts, params.SuppressedTags); err != nil {
		return err
	} else if usedStore {
		*params.Backlinks = backlinks
		return nil
	}

	backlinks, err := vaultgraph.CollectBacklinks(vaultDef, note, matches, opts, params.SuppressedTags)
	if err != nil {
		return err
	}
	*params.Backlinks = backlinks
	return nil
}

// collectBacklinksWithStore derives first-degree backlinks proportionally to
// the matched targets and their referring notes when a ready metadata index is
// available. It seeks candidate referrers from graph_doc_edges (without caps),
// filters them through scoped ignore/discovery rules when supported by note,
// builds a scoped NotePathCache covering all path and alias competitors for the
// requested targets, and scans only those referring notes' live content so
// authored fragments, anchor/embed options, link preference, suppression tags,
// and exact ordering match CollectBacklinks.
//
// Freshness and format boundary (matching ListFiles's metadataStoreReady contract):
//   - Unindexed/new targets missing from notes fall back to live scanning.
//   - Live edits, link removals, suppression tag changes, deletions, and newly
//     applied ignore rules on indexed referrers are observed on read.
//   - A new link added on disk inside a previously non-referring note (or a new
//     unindexed referrer file) targeting an already-indexed note is not
//     discovered until reindexed, avoiding an O(N_vault) disk walk.
//   - Literal Markdown/wikilink syntax inside .html notes is not indexed as a
//     graph_doc_edges note link (HTML notes extract HTML links via their format
//     provider), whereas live CollectBacklinks scans raw bytes for Markdown syntax.
func collectBacklinksWithStore(
	ctx context.Context,
	vaultDef obsidian.VaultDefinition,
	note obsidian.NoteReader,
	store *semdb.Store,
	targets []string,
	options markdownsyntax.WikilinkOptions,
	suppressedTags []string,
) (map[string][]obsidian.Backlink, bool, error) {
	if note == nil || store == nil || !metadataStoreReady(ctx, vaultDef, note, store) {
		return nil, false, nil
	}

	normalizedTargets := make([]string, 0, len(targets))
	seenTarget := make(map[string]struct{}, len(targets))
	for _, raw := range targets {
		norm := normalizeBacklinkTargetPath(raw)
		if norm == "" {
			continue
		}
		if _, ok := seenTarget[norm]; ok {
			continue
		}
		seenTarget[norm] = struct{}{}
		normalizedTargets = append(normalizedTargets, norm)
	}
	if len(normalizedTargets) == 0 {
		return emptyBacklinksResult(targets), true, nil
	}
	sort.Strings(normalizedTargets)

	// Confirm every requested target exists in the indexed note table. Explicit
	// file inputs can match a newly created or renamed note on disk before the
	// index catches up; fall back to live scanning for those unindexed targets.
	existingTargets, err := store.ExistingIndexedNotePaths(ctx, normalizedTargets)
	if err != nil {
		return nil, false, nil
	}
	for _, target := range normalizedTargets {
		if _, ok := existingTargets[target]; !ok {
			return nil, false, nil
		}
	}

	referrers, err := store.GraphDocNoteLinkSourcesByTargets(ctx, normalizedTargets)
	if err != nil {
		return nil, false, nil
	}
	if len(referrers) == 0 {
		return emptyBacklinksResult(targets), true, nil
	}

	// Re-verify candidate referrers against current ignore/include/exclude rules
	// directly without enumerating directory siblings so a newly ignored referrer
	// is excluded in O(len(referrers) * depth) even in large flat directories.
	if filter, ok := note.(admittedNotesFilter); ok {
		admitted, err := filter.FilterAdmittedNotes(vaultDef, referrers)
		if err != nil {
			return nil, false, nil
		}
		referrers = admitted
		if len(referrers) == 0 {
			return emptyBacklinksResult(targets), true, nil
		}
	}

	entries := make([]obsidian.NoteEntry, 0, len(referrers))
	for _, referrer := range referrers {
		content, err := note.GetContents(vaultDef, referrer)
		if err != nil {
			if isMissingBacklinkSourceError(err) {
				continue
			}
			return nil, true, err
		}
		entries = append(entries, obsidian.NoteEntry{
			Path:    referrer,
			Content: content,
		})
	}
	if len(entries) == 0 {
		return emptyBacklinksResult(targets), true, nil
	}

	cache, err := scopedBacklinkNotePathCache(ctx, store, vaultDef, normalizedTargets, entries, options)
	if err != nil {
		return nil, false, nil
	}

	return vaultgraph.CollectBacklinksFromSources(
		vaultDef,
		targets,
		entries,
		cache,
		options,
		suppressedTags,
	), true, nil
}

func scopedBacklinkNotePathCache(
	ctx context.Context,
	store *semdb.Store,
	vaultDef obsidian.VaultDefinition,
	targets []string,
	entries []obsidian.NoteEntry,
	options markdownsyntax.WikilinkOptions,
) (*obsidian.NotePathCache, error) {
	aliasesByPath, err := store.NoteAliasesByPaths(ctx, targets)
	if err != nil {
		return nil, err
	}

	baseKeySet := backlinkTargetLookupKeySet(targets, aliasesByPath)
	lookupKeySet := make(map[string]struct{}, len(baseKeySet))
	for k := range baseKeySet {
		lookupKeySet[k] = struct{}{}
	}
	if vaultDef.SupportsMarkdownLinks() {
		addSourceRelativeMarkdownShadowKeys(lookupKeySet, baseKeySet, entries, options)
	}
	lookupKeys := make([]string, 0, len(lookupKeySet))
	for key := range lookupKeySet {
		lookupKeys = append(lookupKeys, key)
	}
	sort.Strings(lookupKeys)

	pathCandidates, err := store.NotePathsByLinkKeys(ctx, lookupKeys)
	if err != nil {
		return nil, err
	}
	aliasCandidates, err := store.NoteAliasPathsByKeys(ctx, lookupKeys)
	if err != nil {
		return nil, err
	}

	candidateSet := make(map[string]struct{}, len(targets)+len(pathCandidates)+len(aliasCandidates))
	for _, p := range targets {
		candidateSet[p] = struct{}{}
	}
	for _, p := range pathCandidates {
		candidateSet[p] = struct{}{}
	}
	extraAliasOwners := make([]string, 0, len(aliasCandidates))
	for _, p := range aliasCandidates {
		candidateSet[p] = struct{}{}
		if _, loaded := aliasesByPath[p]; !loaded {
			extraAliasOwners = append(extraAliasOwners, p)
		}
	}
	if len(extraAliasOwners) > 0 {
		sort.Strings(extraAliasOwners)
		extraAliases, err := store.NoteAliasesByPaths(ctx, extraAliasOwners)
		if err != nil {
			return nil, err
		}
		for notePath, aliases := range extraAliases {
			aliasesByPath[notePath] = aliases
		}
	}

	candidates := make([]string, 0, len(candidateSet))
	for p := range candidateSet {
		candidates = append(candidates, p)
	}
	sort.Strings(candidates)
	return obsidian.BuildNotePathCacheWithAliases(candidates, aliasesByPath), nil
}

// backlinkTargetLookupKeySet returns every note_key_full, note_key_base,
// explicit path, and alias LinkKey that can resolve to or shadow a link to any
// requested target.
func backlinkTargetLookupKeySet(targets []string, aliasesByPath map[string][]string) map[string]struct{} {
	keySet := make(map[string]struct{}, len(targets)*3+len(aliasesByPath)*2)
	for _, target := range targets {
		canonical := paths.Normalize(strings.TrimSpace(target)).String()
		if canonical == "" {
			continue
		}
		addLookupKeyVariants(keySet, canonical)
		for _, alias := range aliasesByPath[target] {
			addLookupKeyVariants(keySet, alias)
		}
	}
	return keySet
}

func addLookupKeyVariants(keySet map[string]struct{}, raw string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return
	}
	add := func(s string) {
		key := paths.LinkKey(s)
		if key == "" {
			return
		}
		keySet[key] = struct{}{}
		if base := path.Base(key); base != "" && base != "." && base != "/" {
			keySet[base] = struct{}{}
		}
	}
	add(trimmed)
	if ext := path.Ext(trimmed); ext != "" {
		add(strings.TrimSuffix(trimmed, ext))
	}
}

// addSourceRelativeMarkdownShadowKeys adds source-relative path and alias keys
// for Markdown links in candidate referrers whose authored target could fall
// back to a requested target (e.g. from refs/ref.md, `[x](Foo)` tries
// `refs/Foo` before falling back to `Foo`). Loading any competitor matching
// `refs/Foo` prevents the scoped cache from falling back when the full vault
// resolves the link to another note.
func addSourceRelativeMarkdownShadowKeys(
	lookupKeySet map[string]struct{},
	baseKeySet map[string]struct{},
	entries []obsidian.NoteEntry,
	options markdownsyntax.WikilinkOptions,
) {
	mdOpts := markdownsyntax.MdLinkOptions(options)
	for _, entry := range entries {
		dir := path.Dir(normalizeBacklinkTargetPath(entry.Path))
		if dir == "." || dir == "/" || dir == "" {
			continue
		}
		for _, detail := range markdownsyntax.ScanAllLinks(entry.Content, options, mdOpts) {
			if detail.LinkType != "mdlink" {
				continue
			}
			rawTarget, _ := markdownsyntax.SplitMarkdownTarget(detail.Target)
			rawTarget = strings.TrimSpace(rawTarget)
			if rawTarget == "" || strings.HasPrefix(rawTarget, "/") {
				continue
			}
			authoredTarget := paths.Normalize(strings.TrimPrefix(rawTarget, "/")).String()
			if authoredTarget == "" || !markdownLinkCouldFallbackToTarget(authoredTarget, baseKeySet) {
				continue
			}
			relTarget := paths.Normalize(strings.TrimSpace(strings.TrimPrefix(path.Join(dir, strings.ReplaceAll(rawTarget, "\\", "/")), "/"))).String()
			if relTarget == "" || relTarget == authoredTarget {
				continue
			}
			addLookupKeyVariants(lookupKeySet, relTarget)
		}
	}
}

func markdownLinkCouldFallbackToTarget(authoredTarget string, baseKeySet map[string]struct{}) bool {
	if _, ok := baseKeySet[paths.LinkKey(authoredTarget)]; ok {
		return true
	}
	baseName := authoredTarget
	if ext := path.Ext(baseName); strings.EqualFold(ext, ".md") {
		baseName = strings.TrimSuffix(baseName, ext)
	}
	key := paths.LinkKey(baseName)
	if _, ok := baseKeySet[key]; ok {
		return true
	}
	if base := path.Base(key); base != "" && base != "." && base != "/" {
		if _, ok := baseKeySet[base]; ok {
			return true
		}
	}
	return false
}

func normalizeBacklinkTargetPath(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	return paths.NormalizeNotePath(raw).String()
}

func emptyBacklinksResult(targets []string) map[string][]obsidian.Backlink {
	out := make(map[string][]obsidian.Backlink, len(targets))
	for _, target := range targets {
		out[normalizeBacklinkTargetPath(target)] = []obsidian.Backlink{}
	}
	return out
}

func isMissingBacklinkSourceError(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, os.ErrNotExist) || err.Error() == obsidian.NoteDoesNotExistError
}
