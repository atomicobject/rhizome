package graph

import (
	"strings"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// CollectBacklinks finds first-degree backlinks for the provided targets.
// Each target key is present in the returned map, even if it has no backlinks.
// Options allow skipping anchors or embeds; suppressedTags removes referrers that contain those tags.
// This function also scans markdown links if the vault definition supports them.

func CollectBacklinks(vaultDef obsidian.VaultDefinition, note obsidian.NoteReader, targets []string, options markdownsyntax.WikilinkOptions, suppressedTags []string) (map[string][]obsidian.Backlink, error) {
	if len(targets) == 0 {
		return map[string][]obsidian.Backlink{}, nil
	}
	snapshot, err := BuildGraphSnapshot(vaultDef, note, GraphAnalysisOptions{WikilinkOptions: options})
	if err != nil {
		return nil, err
	}
	return CollectBacklinksFromGraph(snapshot, targets, suppressedTags), nil
}

// CollectBacklinksFromSources derives first-degree backlinks for targets by
// scanning only the supplied candidate source entries against cache. Every
// requested target is present in the returned map, even if it has no backlinks.
func CollectBacklinksFromSources(
	vaultDef obsidian.VaultDefinition,
	targets []string,
	sources []obsidian.NoteEntry,
	cache *obsidian.NotePathCache,
	options markdownsyntax.WikilinkOptions,
	suppressedTags []string,
) map[string][]obsidian.Backlink {
	targetSet := make(map[string]struct{}, len(targets))
	snapshot := &GraphSnapshot{
		Nodes: make(map[string]GraphSnapshotNode, len(targets)+len(sources)),
		Edges: make([]GraphSnapshotEdge, 0),
	}
	for _, target := range targets {
		path := normalizeGraphSnapshotPath(target)
		if path == "" {
			continue
		}
		targetSet[path] = struct{}{}
		snapshot.Nodes[path] = GraphSnapshotNode{Path: path}
	}
	if len(targetSet) == 0 || len(sources) == 0 || cache == nil {
		return CollectBacklinksFromGraph(snapshot, targets, suppressedTags)
	}
	mdOpts := markdownsyntax.MdLinkOptions(options)
	for _, entry := range sources {
		sourcePath := normalizeGraphSnapshotPath(entry.Path)
		if sourcePath == "" {
			continue
		}
		var tags []string
		if len(suppressedTags) > 0 {
			tags = append([]string(nil), entry.Tags...)
			if len(tags) == 0 {
				tags = extractTags(entry.Content)
			}
		}
		snapshot.Nodes[sourcePath] = GraphSnapshotNode{
			Path: sourcePath,
			Tags: tags,
		}
		if len(suppressedTags) > 0 && containsSuppressedTags(tags, suppressedTags) {
			continue
		}
		for _, detail := range markdownsyntax.ScanAllLinks(entry.Content, options, mdOpts) {
			if (detail.LinkType == "wikilink" && !vaultDef.SupportsWikilinks()) ||
				(detail.LinkType == "mdlink" && !vaultDef.SupportsMarkdownLinks()) {
				continue
			}
			resolved, ok := resolveGraphSnapshotLink(cache, sourcePath, detail)
			if !ok {
				continue
			}
			target := normalizeGraphSnapshotPath(resolved.Path)
			if target == "" || target == sourcePath {
				continue
			}
			if _, wanted := targetSet[target]; !wanted {
				continue
			}
			snapshot.Edges = append(snapshot.Edges, GraphSnapshotEdge{
				Source:   sourcePath,
				Target:   target,
				LinkType: detail.LinkType,
				Subtype:  markdownsyntax.BacklinkType(detail.Subtype),
				Fragment: resolved.Fragment,
			})
		}
	}
	snapshot.Normalize()
	return CollectBacklinksFromGraph(snapshot, targets, suppressedTags)
}

func containsSuppressedTags(tags []string, suppressedTags []string) bool {
	if len(tags) == 0 || len(suppressedTags) == 0 {
		return false
	}
	tagSet := make(map[string]struct{}, len(tags))
	for _, tag := range tags {
		norm := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(tag, "#")))
		if norm == "" {
			continue
		}
		tagSet[norm] = struct{}{}
	}
	for _, suppressed := range suppressedTags {
		norm := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(suppressed, "#")))
		if norm == "" {
			continue
		}
		if _, ok := tagSet[norm]; ok {
			return true
		}
	}
	return false
}
