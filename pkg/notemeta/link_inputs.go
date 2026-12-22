package notemeta

import (
	"context"
	"path"
	"strings"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// Basename keys deliberately overapproximate source-relative and URI lookup.
// A namespace change may reproject an extra same-name source, but cannot omit
// a formerly unresolved or ambiguous reference.
func linkInputKeys(input string) []string {
	input = paths.LinkKey(strings.TrimSpace(strings.ReplaceAll(input, "\\", "/")))
	if input == "" {
		return nil
	}
	base := path.Base(input)
	keys := []string{base}
	if ext := path.Ext(base); ext != "" {
		keys = append(keys, strings.TrimSuffix(base, ext))
	}
	return dedupeStrings(keys)
}

func projectionLinkInputRows(vault obsidian.VaultDefinition, entry projectedNoteEntry) []semdb.NoteLinkInputRow {
	keys := map[string]struct{}{semdb.NoteLinkInputsComplete: {}}
	for _, link := range entry.Links {
		if !resolutionSupported(vault, link.Resolution) {
			continue
		}
		lookup := linkLookupPath(entry.Source.Path().String(), entry.Projection.Facts.DocumentBase, link)
		inputs := linkInputKeys(lookup)
		if lookup != "" && link.Resolution == noteformat.LinkResolutionRelativePath {
			// Resolution decodes Markdown destinations, so [x](My%20Note.md) names "My Note".
			// Keys use only the file name; the folder may hold a literal percent sign.
			inputs = append(inputs, linkInputKeys(markdownsyntax.DecodeMarkdownPath(path.Base(lookup)))...)
		}
		for _, key := range inputs {
			keys[key] = struct{}{}
		}
	}
	rows := make([]semdb.NoteLinkInputRow, 0, len(keys))
	for _, key := range sortedKeys(keys) {
		rows = append(rows, semdb.NoteLinkInputRow{NotePath: entry.Source.Path().String(), LookupKey: key})
	}
	return rows
}

func topologyLookupKeys(pathsList []string, oldAliases, newAliases map[string][]string) []string {
	keys := map[string]struct{}{}
	for _, notePath := range pathsList {
		for _, key := range linkInputKeys(notePath) {
			keys[key] = struct{}{}
		}
		for _, aliases := range [][]string{oldAliases[notePath], newAliases[notePath]} {
			for _, alias := range aliases {
				for _, key := range linkInputKeys(alias) {
					keys[key] = struct{}{}
				}
			}
		}
	}
	return sortedKeys(keys)
}

// topologyDependentPaths returns the lookup keys whose resolution the changed
// namespace owners can alter, and the persisted sources outside this batch
// that use those keys.
func topologyDependentPaths(ctx context.Context, store Store, namespaceChanges []string, storedAliases map[string][]string, entries []projectedNoteEntry, deletedPaths []string) (keys, dependents []string, err error) {
	keys = topologyLookupKeys(namespaceChanges, storedAliases, overlayProjectionAliasesForDelta(storedAliases, entries, deletedPaths))
	sources, err := store.NoteLinkInputSources(ctx, keys)
	if err != nil {
		return nil, nil, err
	}
	included := make(map[string]bool, len(entries)+len(deletedPaths))
	for _, path := range append(projectedPaths(entries), deletedPaths...) {
		included[path] = true
	}
	for _, source := range sources {
		if !included[source] {
			dependents = append(dependents, source)
		}
	}
	return keys, dependents, nil
}
