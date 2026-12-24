package markdownsyntax

import (
	"github.com/stretchr/testify/assert"
	"testing"
)

func TestScanMdLinks(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		options  MdLinkOptions
		expected []MdLink
	}{
		{
			name:    "basic link type",
			content: "[text](note.md)",
			options: DefaultMdLinkOptions,
			expected: []MdLink{
				{Target: "note.md", Text: "text", LinkType: MdLinkTypeBasic},
			},
		},
		{
			name:    "heading link type",
			content: "[text](note.md#heading)",
			options: DefaultMdLinkOptions,
			expected: []MdLink{
				{Target: "note.md#heading", Text: "text", LinkType: MdLinkTypeHeading},
			},
		},
		{
			name:    "embed link type",
			content: "![alt](image.png)",
			options: DefaultMdLinkOptions,
			expected: []MdLink{
				{Target: "image.png", Text: "alt", LinkType: MdLinkTypeEmbed},
			},
		},
		{
			name:    "angle destinations and titles",
			content: `[a](<My Note.md>) [b](<My Note.md#Part One> "T") ![c](<My Image.png> 'T') [d](note.md (T))`,
			options: DefaultMdLinkOptions,
			expected: []MdLink{
				{Target: "My Note.md", Text: "a", LinkType: MdLinkTypeBasic},
				{Target: "My Note.md#Part One", Text: "b", LinkType: MdLinkTypeHeading},
				{Target: "My Image.png", Text: "c", LinkType: MdLinkTypeEmbed},
				{Target: "note.md", Text: "d", LinkType: MdLinkTypeBasic},
			},
		},
		{
			name:     "a hash in a title is not an anchor",
			content:  `[a](<My Note.md> "issue #4") [b](<My Note.md#Part> "T") ![c](<My Image.png>)`,
			options:  MdLinkOptions{SkipAnchors: true, SkipEmbeds: true},
			expected: []MdLink{{Target: "My Note.md", Text: "a", LinkType: MdLinkTypeBasic}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := scanMdLinks(tt.content, tt.options)
			assert.Equal(t, tt.expected, result)
		})
	}
}
