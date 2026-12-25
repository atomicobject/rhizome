package ontology

import (
	"testing"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	mdstructure "github.com/atomicobject/rhizome/pkg/markdownsyntax/structure"
	"github.com/stretchr/testify/require"
)

func TestOntologyLexersRespectExactFenceBoundaries(t *testing.T) {
	for _, fence := range []struct{ name, open, decoy, close string }{
		{"mixed delimiter", "```md", "~~~", "```"},
		{"shorter closer", "````md", "```", "````"},
		{"illegal closer suffix", "~~~md", "~~~ still code", "~~~"},
	} {
		t.Run(fence.name, func(t *testing.T) {
			content := fence.open + "\n## Hidden\nstatus:: hidden\n[[Hidden]]\n- [ ] Hidden #action-item ^hidden\n" + fence.decoy + "\n## Also Hidden\nstatus:: hidden-too\n[[AlsoHidden]]\n" + fence.close + "\n\n## Visible\nstatus:: visible\n\n[[Visible]]\n- [ ] Visible #action-item ^visible\n"
			sections := ParseSections("notes/source.md", content)
			require.Len(t, sections, 1)
			require.Equal(t, "Visible", sections[0].Title)
			props := SectionInlineProperties(content)
			require.Equal(t, []string{"visible"}, props["status"])
			spans := scanInlineFields(content, []ByteRange{{End: len(content)}})
			require.Len(t, spans, 1)
			require.Equal(t, "visible", spans[0].Value)
			links := ScanMarkdownBodyLinks(content, markdownsyntax.DefaultWikilinkOptions, markdownsyntax.DefaultMdLinkOptions)
			require.Len(t, links, 1)
			require.Equal(t, "Visible", links[0].Detail.Target)
			nodes := mdstructure.ParseMarkdownListSourceSpans("notes/source.md", content, nil)
			require.Len(t, nodes, 1)
			require.Equal(t, "visible", nodes[0].BlockID)
		})
	}
}

func TestScanMarkdownBodyLinksPreservesMultilineAngleLinksAndLineNumbers(t *testing.T) {
	content := "---\nrelated: \"[front](<Front.md>)\"\n---\n\nSee [Guide](<My Guide.md#Part One>\n\"Readable title\")\nand [[Next]].\n"
	links := ScanMarkdownBodyLinks(content, markdownsyntax.DefaultWikilinkOptions, markdownsyntax.DefaultMdLinkOptions)
	require.Equal(t, []scannedMarkdownLink{
		{Line: 5, Detail: markdownsyntax.LinkDetail{Target: "My Guide.md#Part One", LinkType: "mdlink", Subtype: "heading"}},
		{Line: 7, Detail: markdownsyntax.LinkDetail{Target: "Next", LinkType: "wikilink", Subtype: "basic"}},
	}, links)
}
