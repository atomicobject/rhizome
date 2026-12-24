package ontology

import (
	"strings"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
)

type scannedMarkdownLink struct {
	Line   int
	Detail markdownsyntax.LinkDetail
}

// ScanMarkdownBodyLinks returns wikilinks and markdown links from prose body lines only.
// It skips leading YAML frontmatter, fenced code blocks, and inline code spans while
// preserving original 1-based line numbers from the source content.
func ScanMarkdownBodyLinks(content string, wikiOpts markdownsyntax.WikilinkOptions, mdOpts markdownsyntax.MdLinkOptions) []scannedMarkdownLink {
	_, _, bodyStart, _ := markdownsyntax.FrontmatterSpan(content)
	links := markdownsyntax.ScanStructuredLinks(content)
	out := make([]scannedMarkdownLink, 0, len(links))
	line, pos := 1, 0
	for _, link := range links {
		if link.RawSpan.Start < bodyStart {
			continue
		}
		line += strings.Count(content[pos:link.RawSpan.Start], "\n")
		pos = link.RawSpan.Start
		switch link.Kind {
		case markdownsyntax.StructuredLinkWikilink:
			if wikiOpts.SkipEmbeds && link.Embed || wikiOpts.SkipAnchors && link.FragmentSpan.Valid() {
				continue
			}
			subtype := markdownsyntax.BacklinkTypeBasic
			switch {
			case link.Embed:
				subtype = markdownsyntax.BacklinkTypeEmbed
			case link.DisplaySpan.Valid():
				subtype = markdownsyntax.BacklinkTypeAlias
			case strings.HasPrefix(link.Fragment, "^"):
				subtype = markdownsyntax.BacklinkTypeBlock
			case link.FragmentSpan.Valid():
				subtype = markdownsyntax.BacklinkTypeHeading
			}
			out = append(out, scannedMarkdownLink{
				Line:   line,
				Detail: markdownsyntax.LinkDetail{Target: link.Target, LinkType: "wikilink", Subtype: string(subtype)},
			})
		case markdownsyntax.StructuredLinkMarkdown:
			if mdOpts.SkipEmbeds && link.Embed || mdOpts.SkipAnchors && strings.Contains(link.Target, "#") {
				continue
			}
			subtype := markdownsyntax.MdLinkTypeBasic
			switch {
			case link.Embed:
				subtype = markdownsyntax.MdLinkTypeEmbed
			case link.FragmentSpan.Valid():
				subtype = markdownsyntax.MdLinkTypeHeading
			}
			out = append(out, scannedMarkdownLink{
				Line:   line,
				Detail: markdownsyntax.LinkDetail{Target: link.ResolverInput(), LinkType: "mdlink", Subtype: string(subtype)},
			})
		}
	}
	return out
}

// markdownProjectionStructuredLinks is the explicit Markdown-only adapter for
// an already-authorized ontology projection. Generic consumers must use
// provider facts or persisted rows; descriptor-only note formats never reach
// this boundary.
func markdownProjectionStructuredLinks(projection *NodeProjection) []markdownsyntax.StructuredLink {
	content := markdownProjectionContent(projection)
	if content == "" {
		return nil
	}
	return markdownsyntax.ScanStructuredLinks(content)
}

func markdownProjectionContent(projection *NodeProjection) string {
	if projection == nil || projection.Snapshot == nil {
		return ""
	}
	if projection.Ref.Kind == NodeKindNote {
		return projection.Snapshot.Content
	}
	if node := projection.Snapshot.SectionsByID[projection.Ref.NodeID]; node != nil {
		return node.Content
	}
	if span := projection.Snapshot.SourceSpansByID[projection.Ref.NodeID]; span != nil {
		return span.Content
	}
	return ""
}
