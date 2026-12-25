package structure

import (
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/stretchr/testify/require"
)

// A fence inside a list item is part of the item, so text in it never ends the
// item and never reads as the item's own fields, tags, or child items.
func TestListItemKeepsFencedCode(t *testing.T) {
	cases := map[string]string{
		"heading":                 "  ```md\n  ### step\n  ```\n",
		"comment at column zero":  "  ```sh\n# comment\n  ```\n",
		"comment after a blank":   "  ```sh\n  ls\n\n# comment\n  ```\n",
		"tilde":                   "  ~~~sh\n  # comment\n  ~~~\n",
		"shorter run inside":      "  ````md\n  ```\n  # comment\n  ```\n  ````\n",
		"other delimiter inside":  "  ~~~md\n  ```\n  # comment\n  ~~~\n",
		"deeper indent":           "      ```sh\n  # comment\n      ```\n",
		"tab indent":              "\t```sh\n\t# comment\n# comment\n\t```\n",
		"fields, tags, and items": "  ```md\n  # comment\n  owner:: Fenced\n  #fenced\n  - item\n  - key:: value\n  ```\n",
	}
	for name, fence := range cases {
		for _, eol := range []string{"\n", "\r\n"} {
			t.Run(name+strings.ReplaceAll(eol, "\r\n", " crlf"), func(t *testing.T) {
				item := "- First #task\n" + fence + "  owner:: Gabe #late\n  - Child\n    state:: open\n"
				content := strings.ReplaceAll("# Note\n\n"+item+"- Second\n\n## Next\n\nstatus:: done\n", "\n", eol)
				spans := ParseMarkdownListSourceSpans("note.md", content)
				require.Equal(t, []string{"First", "Child", "Second"}, titles(spans))
				first := spans[0]
				require.Equal(t, strings.ReplaceAll(item, "\n", eol), first.Content)
				require.Equal(t, []*SourceSpan{spans[1]}, first.Children)
				require.Equal(t, []string{"owner=Gabe"}, fields(content, first))
				require.Equal(t, []string{"state=open"}, fields(content, spans[1]))
				require.Equal(t, []string{"#task", "#late"}, markers(first))
				require.NoError(t, noteformat.ValidateStructureFacts(Parse("note.md", content), len(content)))
			})
		}
	}
}

func TestListItemFenceOnTheMarkerLine(t *testing.T) {
	for _, marker := range []string{"- ", "1. ", "- [ ] ", "- 1) "} {
		t.Run(marker, func(t *testing.T) {
			item := marker + "```sh\n  # comment\n  a:: b\n  ```\n  owner:: Gabe\n"
			content := item + "- Second\n\n## Next\n\n- Third\n\n```sh\n# code\n```\n"
			spans := ParseMarkdownListSourceSpans("note.md", content)
			require.Len(t, spans, 3)
			require.Equal(t, item, spans[0].Content)
			require.Equal(t, []string{"owner=Gabe"}, fields(content, spans[0]))
			facts := Parse("note.md", content)
			require.Contains(t, ownerTitles(facts), "Next")
		})
	}
}

// Inline code written with three backticks is not a fence.
func TestListItemTripleBacktickInlineCodeIsNotAFence(t *testing.T) {
	content := "- ```one``` owner:: Gabe\n  ```two``` state:: open\n- Second\n\n## Next\n\n```sh\n# code\n```\n"
	spans := ParseMarkdownListSourceSpans("note.md", content)
	require.Len(t, spans, 2)
	require.Equal(t, []string{"owner=Gabe", "state=open"}, fields(content, spans[0]))
	require.Contains(t, ownerTitles(Parse("note.md", content)), "Next")
}

// A stray opener must not hand the rest of the note to the item, where
// deleting the item would delete it.
func TestListItemWithUnclosedFenceEndsAtNextHeading(t *testing.T) {
	content := "- First\n  ```sh\n  code:: x\n\n## Next\n\nProse.\n"
	spans := ParseMarkdownListSourceSpans("note.md", content)
	require.Len(t, spans, 1)
	require.Equal(t, "- First\n  ```sh\n  code:: x\n\n", spans[0].Content)
	require.Empty(t, fields(content, spans[0]))
}

func TestListItemDetailKeepsFencedLinesThatLookLikeFields(t *testing.T) {
	content := "- First\n  owner:: Gabe\n  ```cpp\n  # comment\n  std::vector<int> x;\n  - key:: value\n  ```\n  After.\n"
	spans := ParseMarkdownListSourceSpans("note.md", content)
	require.Len(t, spans, 1)
	_, _, detail := SourceSpanItemParts(content, spans[0])
	require.Equal(t, "```cpp\n# comment\nstd::vector<int> x;\n- key:: value\n```\nAfter.", detail)
}

func titles(spans []*SourceSpan) []string {
	out := make([]string, 0, len(spans))
	for _, span := range spans {
		out = append(out, span.Title)
	}
	return out
}

func fields(content string, span *SourceSpan) []string {
	var out []string
	for _, field := range ScanInlineFieldsInListOwnContent(content, span.OwnContentRanges) {
		out = append(out, field.Key+"="+field.Value)
	}
	return out
}

func markers(span *SourceSpan) []string {
	var out []string
	for _, marker := range span.Markers {
		out = append(out, marker.Value)
	}
	return out
}

func ownerTitles(facts *noteformat.StructureFacts) []string {
	var out []string
	for _, owner := range facts.Owners {
		if owner.Title != nil {
			out = append(out, owner.Title.Value)
		}
	}
	return out
}
