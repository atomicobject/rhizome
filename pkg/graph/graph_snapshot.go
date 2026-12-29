package graph

import (
	"os"
	"sort"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// GraphSnapshot is the source-neutral input consumed by graph analysis and
// backlink derivation. Producers may build it from live note content or from
// persisted metadata rows.
type GraphSnapshot struct {
	Nodes map[string]GraphSnapshotNode
	Edges []GraphSnapshotEdge
}

// GraphSnapshotNode contains the raw note facts graph consumers need.
type GraphSnapshotNode struct {
	Path        string
	Tags        []string
	ContentTime time.Time
	Size        int64
}

// GraphSnapshotEdge records one resolved note link. LinkType identifies the
// rendered link family (wikilink or mdlink); Subtype preserves backlink shape.
type GraphSnapshotEdge struct {
	Source   string
	Target   string
	LinkType string
	Subtype  markdownsyntax.BacklinkType
	Fragment string
}

// BuildGraphSnapshot builds a source-neutral graph input from a NoteReader.
// It is the filesystem/snapshot-provider adapter; algorithms consume only the
// returned DTO.
func BuildGraphSnapshot(vaultDef obsidian.VaultDefinition, note obsidian.NoteReader, options GraphAnalysisOptions) (*GraphSnapshot, error) {
	entries, err := graphNoteEntries(vaultDef, note)
	if err != nil {
		return nil, err
	}
	entries = mergeGraphDocEntries(entries, discoverGraphDocEntries(vaultDef, options))
	allNotes := make([]string, 0, len(entries))
	for i := range entries {
		allNotes = append(allNotes, entries[i].Path)
		if entries[i].Frontmatter == nil {
			if fm, fmErr := markdownsyntax.ExtractFrontmatter(entries[i].Content); fmErr == nil && fm != nil {
				entries[i].Frontmatter = fm
			}
		}
	}
	cache := obsidian.BuildNotePathCacheWithAliases(allNotes, obsidian.AliasesFromNoteEntries(entries))

	snapshot := &GraphSnapshot{
		Nodes: make(map[string]GraphSnapshotNode, len(entries)),
		Edges: make([]GraphSnapshotEdge, 0),
	}
	for _, entry := range entries {
		path := NormalizeSnapshotPath(entry.Path)
		if path == "" {
			continue
		}
		tags := append([]string(nil), entry.Tags...)
		if len(tags) == 0 {
			tags = extractTagsWithFrontmatter(entry.Frontmatter, entry.Content)
		}
		contentTime := entry.ContentTime
		if contentTime.IsZero() {
			contentTime, _ = ResolveContentTime(path, entry.Content)
		}
		snapshot.Nodes[path] = GraphSnapshotNode{
			Path:        path,
			Tags:        tags,
			ContentTime: contentTime,
			Size:        int64(len([]byte(entry.Content))),
		}

		links := markdownsyntax.ScanAllLinks(entry.Content, options.WikilinkOptions, markdownsyntax.MdLinkOptions(options.WikilinkOptions))
		snapshot.appendLinks(vaultDef, cache, path, links, nil)
	}
	snapshot.Normalize()
	return snapshot, nil
}

func (s *GraphSnapshot) appendLinks(
	vaultDef obsidian.VaultDefinition,
	cache *obsidian.NotePathCache,
	source string,
	links []markdownsyntax.LinkDetail,
	targets map[string]struct{},
) {
	for _, detail := range links {
		if (detail.LinkType == "wikilink" && !vaultDef.SupportsWikilinks()) ||
			(detail.LinkType == "mdlink" && !vaultDef.SupportsMarkdownLinks()) {
			continue
		}
		resolved, ok := resolveGraphSnapshotLink(cache, source, detail)
		if !ok {
			continue
		}
		target := NormalizeSnapshotPath(resolved.Path)
		if target == "" || target == source {
			continue
		}
		if targets != nil {
			if _, wanted := targets[target]; !wanted {
				continue
			}
		}
		s.Edges = append(s.Edges, GraphSnapshotEdge{
			Source:   source,
			Target:   target,
			LinkType: detail.LinkType,
			Subtype:  markdownsyntax.BacklinkType(detail.Subtype),
			Fragment: resolved.Fragment,
		})
	}
}

func discoverGraphDocEntries(vaultDef obsidian.VaultDefinition, options GraphAnalysisOptions) []obsidian.NoteEntry {
	if !options.IncludeDocsInGraph || vaultDef.BasePath() == "" {
		return nil
	}
	discoveryDef := vaultDef
	if discoveryDef.IsCollection() {
		discoveryDef.Includes = []string{"**/*.md"}
	}
	candidates, err := obsidian.DiscoverFiles(discoveryDef)
	if err != nil {
		return nil
	}
	vaultPaths, err := paths.NewVaultPaths(vaultDef.BasePath())
	if err != nil {
		return nil
	}
	docPatterns := obsidian.NormalizeDocPatterns(options.DocPatterns)
	docMinBytes := options.DocMinBytes
	if docMinBytes <= 0 {
		docMinBytes = 200
	}

	entries := make([]obsidian.NoteEntry, 0)
	for _, candidate := range candidates {
		path := paths.NormalizeNotePath(candidate)
		if path == "" || !obsidian.MatchDocPatternNormalized(path.String(), docPatterns) {
			continue
		}
		abs, err := vaultPaths.AbsNotePath(path)
		if err != nil {
			continue
		}
		content, err := os.ReadFile(abs.String())
		if err != nil {
			continue
		}
		trimmed := strings.TrimSpace(string(content))
		if len(trimmed) < docMinBytes && !strings.Contains(trimmed, "[[") {
			continue
		}
		var contentTime time.Time
		if info, statErr := os.Stat(abs.String()); statErr == nil {
			contentTime = info.ModTime()
		}
		entries = append(entries, obsidian.NoteEntry{
			Path:        path.String(),
			Content:     trimmed,
			ContentTime: contentTime,
		})
	}
	return entries
}

func mergeGraphDocEntries(entries, docEntries []obsidian.NoteEntry) []obsidian.NoteEntry {
	existing := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		existing[NormalizeSnapshotPath(entry.Path)] = struct{}{}
	}
	for _, entry := range docEntries {
		path := NormalizeSnapshotPath(entry.Path)
		if _, ok := existing[path]; ok {
			continue
		}
		entries = append(entries, entry)
		existing[path] = struct{}{}
	}
	return entries
}

func graphNoteEntries(vaultDef obsidian.VaultDefinition, note obsidian.NoteReader) ([]obsidian.NoteEntry, error) {
	allNotes, err := note.GetNotesList(vaultDef)
	if err != nil {
		return nil, err
	}
	entries := make([]obsidian.NoteEntry, 0, len(allNotes))
	for _, path := range allNotes {
		content, err := note.GetContents(vaultDef, path)
		if err != nil {
			return nil, err
		}
		var contentTime time.Time
		// The filesystem reader can provide mtime without changing the mock and
		// remote-reader contract. Snapshot providers carry their own timestamp.
		if _, filesystemReader := note.(*obsidian.Note); filesystemReader {
			contentTime, _ = note.GetModTime(vaultDef, path)
		}
		entries = append(entries, obsidian.NoteEntry{Path: path, Content: content, ContentTime: contentTime})
	}
	return entries, nil
}

func resolveGraphSnapshotLink(cache *obsidian.NotePathCache, source string, detail markdownsyntax.LinkDetail) (obsidian.ResolvedNoteTarget, bool) {
	switch detail.LinkType {
	case "wikilink":
		return cache.ResolveNoteTarget(detail.Target)
	case "mdlink":
		return cache.ResolveMdLinkTarget(detail.Target, source)
	default:
		return obsidian.ResolvedNoteTarget{}, false
	}
}

// NormalizeSnapshotPath returns the graph key for a note path, or an empty string for blank input.
func NormalizeSnapshotPath(path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	return paths.NormalizeNotePath(path).String()
}

// Normalize canonicalizes and deterministically orders a graph snapshot.
func (s *GraphSnapshot) Normalize() {
	if s == nil {
		return
	}
	nodes := make(map[string]GraphSnapshotNode, len(s.Nodes))
	for key, node := range s.Nodes {
		path := NormalizeSnapshotPath(node.Path)
		if path == "" {
			path = NormalizeSnapshotPath(key)
		}
		if path == "" {
			continue
		}
		node.Path = path
		node.Tags = append([]string(nil), node.Tags...)
		sort.Strings(node.Tags)
		nodes[path] = node
	}
	s.Nodes = nodes

	edges := make([]GraphSnapshotEdge, 0, len(s.Edges))
	seen := make(map[string]struct{}, len(s.Edges))
	for _, edge := range s.Edges {
		edge.Source = NormalizeSnapshotPath(edge.Source)
		edge.Target = NormalizeSnapshotPath(edge.Target)
		if edge.Source == "" || edge.Target == "" || edge.Source == edge.Target {
			continue
		}
		if _, ok := nodes[edge.Source]; !ok {
			continue
		}
		if _, ok := nodes[edge.Target]; !ok {
			continue
		}
		key := edge.Source + "\x00" + edge.Target + "\x00" + edge.LinkType + "\x00" + string(edge.Subtype) + "\x00" + edge.Fragment
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		edges = append(edges, edge)
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].Source != edges[j].Source {
			return edges[i].Source < edges[j].Source
		}
		if edges[i].Target != edges[j].Target {
			return edges[i].Target < edges[j].Target
		}
		if edges[i].LinkType != edges[j].LinkType {
			return graphLinkTypeRank(edges[i].LinkType) < graphLinkTypeRank(edges[j].LinkType)
		}
		if edges[i].Subtype != edges[j].Subtype {
			return edges[i].Subtype < edges[j].Subtype
		}
		return edges[i].Fragment < edges[j].Fragment
	})
	s.Edges = edges
}

func graphLinkTypeRank(linkType string) int {
	switch linkType {
	case "wikilink":
		return 0
	case "mdlink":
		return 1
	default:
		return 2
	}
}

func graphSnapshotAdjacency(snapshot *GraphSnapshot, options GraphAnalysisOptions, applyDocPolicy bool) (map[string]map[string]struct{}, map[string][]string, map[string]time.Time) {
	adjacency := make(map[string]map[string]struct{})
	tags := make(map[string][]string)
	times := make(map[string]time.Time)
	if snapshot == nil {
		return adjacency, tags, times
	}
	linkedDocs := make(map[string]struct{})
	if applyDocPolicy {
		for _, edge := range snapshot.Edges {
			if edge.LinkType == "wikilink" {
				linkedDocs[edge.Source] = struct{}{}
			}
		}
	}
	docPatterns := obsidian.NormalizeDocPatterns(options.DocPatterns)
	docMinBytes := options.DocMinBytes
	if docMinBytes <= 0 {
		docMinBytes = 200
	}
	for path, node := range snapshot.Nodes {
		if applyDocPolicy && obsidian.MatchDocPatternNormalized(path, docPatterns) {
			if !options.IncludeDocsInGraph {
				continue
			}
			if node.Size < int64(docMinBytes) {
				if _, linked := linkedDocs[path]; !linked {
					continue
				}
			}
		}
		if _, skip := options.ExcludedPaths[path]; skip {
			continue
		}
		if len(options.IncludedPaths) > 0 {
			if _, ok := options.IncludedPaths[path]; !ok {
				continue
			}
		}
		adjacency[path] = make(map[string]struct{})
		if options.IncludeTags && len(node.Tags) > 0 {
			tags[path] = append([]string(nil), node.Tags...)
		}
		if !node.ContentTime.IsZero() {
			times[path] = node.ContentTime
		}
	}
	for _, edge := range snapshot.Edges {
		// Vault graph algorithms historically operate on wikilinks. Markdown
		// edges remain available to backlink consumers on the same DTO.
		if edge.LinkType != "wikilink" {
			continue
		}
		if options.SkipEmbeds && edge.Subtype == markdownsyntax.BacklinkTypeEmbed {
			continue
		}
		if options.SkipAnchors && (edge.Subtype == markdownsyntax.BacklinkTypeHeading || edge.Subtype == markdownsyntax.BacklinkTypeBlock) {
			continue
		}
		if _, ok := adjacency[edge.Source]; !ok {
			continue
		}
		if _, ok := adjacency[edge.Target]; !ok {
			continue
		}
		adjacency[edge.Source][edge.Target] = struct{}{}
	}
	return adjacency, tags, times
}

// CollectBacklinksFromGraph derives first-degree backlinks without reading
// note content. Every requested target is represented in the result.
func CollectBacklinksFromGraph(snapshot *GraphSnapshot, targets []string, suppressedTags []string) map[string][]obsidian.Backlink {
	result := make(map[string][]obsidian.Backlink, len(targets))
	targetSet := make(map[string]struct{}, len(targets))
	for _, target := range targets {
		path := NormalizeSnapshotPath(target)
		targetSet[path] = struct{}{}
		result[path] = []obsidian.Backlink{}
	}
	if snapshot == nil {
		return result
	}
	seen := make(map[string]map[string]struct{}, len(targets))
	for _, edge := range snapshot.Edges {
		if _, ok := targetSet[edge.Target]; !ok {
			continue
		}
		if node, ok := snapshot.Nodes[edge.Source]; ok && containsSuppressedTags(node.Tags, suppressedTags) {
			continue
		}
		if seen[edge.Target] == nil {
			seen[edge.Target] = make(map[string]struct{})
		}
		key := edge.Source + "\x00" + edge.Fragment
		if _, ok := seen[edge.Target][key]; ok {
			continue
		}
		seen[edge.Target][key] = struct{}{}
		result[edge.Target] = append(result[edge.Target], obsidian.Backlink{
			Referrer: edge.Source,
			LinkType: edge.Subtype,
			Fragment: edge.Fragment,
		})
	}
	for target := range result {
		sort.Slice(result[target], func(i, j int) bool {
			if result[target][i].Referrer != result[target][j].Referrer {
				return result[target][i].Referrer < result[target][j].Referrer
			}
			if result[target][i].LinkType != result[target][j].LinkType {
				return result[target][i].LinkType < result[target][j].LinkType
			}
			return result[target][i].Fragment < result[target][j].Fragment
		})
	}
	return result
}
