package codeanchor

import (
	"path/filepath"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/markdownsyntax/sectionparse"
)

// extractMarkdownIntelDocSections splits an already-authorized Markdown source
// into sections and produces intel doc sections + FTS rows. Other providers
// must supply their own section projection; this seam never treats their bytes
// as Markdown.
func extractMarkdownIntelDocSections(intelPath string, content string) ([]IntelDocSection, []IntelEdge, []IntelFTSRow) {
	sections := flattenParsedSections(sectionparse.Parse(intelPath, content))

	// Fallback: whole-file single section when no headings.
	if len(sections) == 0 {
		sections = append(sections, sec{
			title:     filepath.Base(intelPath),
			level:     1,
			startByte: 0,
			endByte:   len(content),
		})
	}

	var outSections []IntelDocSection
	var ftsRows []IntelFTSRow
	for _, s := range sections {
		if s.endByte < s.startByte {
			s.endByte = s.startByte
		}
		slug := markdownsyntax.HeadingSlug(s.title)
		sectionID := intelDocSectionID(intelPath, slug, s.startByte)
		body := sectionparse.SubstringBytes(content, s.startByte, s.endByte)
		outSections = append(outSections, IntelDocSection{
			SectionID:    sectionID,
			SourceNodeID: s.nodeID,
			Path:         intelPath,
			Title:        s.title,
			Level:        int64(s.level),
			StartByte:    int64(s.startByte),
			EndByte:      int64(s.endByte),
			Content:      body,
			Fingerprint:  sha256Hex(body),
			// UpdatedAt set by store if zero
		})
		ftsRows = append(ftsRows, IntelFTSRow{
			ItemType: "doc_section",
			ItemID:   sectionID,
			Path:     intelPath,
			Title:    s.title,
			Body:     body,
		})
	}

	return outSections, nil, ftsRows
}

type sec struct {
	nodeID    string
	title     string
	level     int
	startByte int
	endByte   int
}

func flattenParsedSections(nodes []*sectionparse.Node) []sec {
	var out []sec
	for _, node := range sectionparse.Flatten(nodes) {
		out = append(out, sec{
			title:     node.Title,
			nodeID:    node.ID,
			level:     node.Level,
			startByte: node.StartByte,
			endByte:   node.EndByte,
		})
	}
	return out
}
