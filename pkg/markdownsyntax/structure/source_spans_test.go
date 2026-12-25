package structure

import (
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestParseMarkdownListSourceSpans_CapturesListAndCheckboxOwnership(t *testing.T) {
	content := strings.TrimLeft(`
---
type: Meeting
ignored:
  - [ ] not an item
---

## Action Items

- [ ] Update SPEC-0042 assigned-to:: Gabe #action-item
  wrapped continuation with [[Context]]
  - nested child detail
- [x] Already done #action-item ^done-1

`+"```md"+`
- [ ] ignored code fence #action-item
`+"```"+`

- Plain follow-up #note-item
`, "\n")

	items := ParseMarkdownListSourceSpans("notes/meeting.md", content)
	require.Len(t, items, 4)

	first := items[0]
	require.Equal(t, CheckboxItem, first.Shape)
	require.Equal(t, "notes/meeting.md#item-", first.ID[:len("notes/meeting.md#item-")])
	require.Equal(t, "notes/meeting.md", first.NotePath)
	require.NotNil(t, first.Checkbox)
	require.False(t, first.Checkbox.Checked)
	require.Equal(t, "[ ]", content[first.Checkbox.TokenRange.Start:first.Checkbox.TokenRange.End])
	require.Equal(t, "- [ ] ", content[first.MarkerRange.Start:first.MarkerRange.End])
	require.Equal(t, "Update SPEC-0042", first.Title)
	require.Contains(t, first.Content, "wrapped continuation")
	require.Contains(t, first.Content, "nested child detail")
	require.NotContains(t, first.Content, "Already done")
	require.Len(t, first.Children, 1)
	require.Equal(t, first.ID, first.Children[0].ParentID)
	require.Len(t, first.OwnContentRanges, 1)
	require.Contains(t, content[first.OwnContentRanges[0].Start:first.OwnContentRanges[0].End], "wrapped continuation")
	require.NotContains(t, content[first.OwnContentRanges[0].Start:first.OwnContentRanges[0].End], "nested child detail")
	require.NotEmpty(t, first.Markers)
	require.Equal(t, "#action-item", first.Markers[0].Value)
	require.True(t, first.Range.Valid(len(content)))
	require.True(t, first.ContentRange.Valid(len(content)))

	nested := items[1]
	require.Equal(t, ListItem, nested.Shape)
	require.Equal(t, first.ID, nested.ParentID)
	require.Contains(t, nested.Content, "nested child detail")

	done := items[2]
	require.Equal(t, CheckboxItem, done.Shape)
	require.Equal(t, "Already done", done.Title)
	require.NotNil(t, done.Checkbox)
	require.True(t, done.Checkbox.Checked)
	require.Equal(t, "done-1", done.BlockID)
	require.Equal(t, "notes/meeting.md#^done-1", done.ID)

	plain := items[3]
	require.Equal(t, ListItem, plain.Shape)
	require.Nil(t, plain.Checkbox)
	require.Contains(t, plain.Content, "Plain follow-up")
}

func TestParseMarkdownListSourceSpans_IgnoresInlineCodeIdentifierBlockIDExamples(t *testing.T) {
	items := ParseMarkdownListSourceSpans("notes/spec.md", "- Prefer a metadata bullet such as `- id:: ^SPEC-0023-US1`.\n")
	require.Len(t, items, 1)
	require.Empty(t, items[0].BlockID)
	require.Empty(t, items[0].MalformedBlockID)
}

func TestParseMarkdownListSourceSpans_KeepsTopLevelSiblingAfterNestedDetail(t *testing.T) {
	content := strings.TrimLeft(`
#### Acceptance Criteria

- **Mixed result handles**: Search returns code anchors and note sections with stable handles.
  Scenario: code and notes both match

  - Given nested context
  - Then nested bullets remain criterion detail

- Results stay compact and support continuation when truncated.
`, "\n")

	items := ParseMarkdownListSourceSpans("docs/specs/product/search.md", content)
	require.Len(t, items, 4)
	require.Equal(t, "Mixed result handles", items[0].Title)
	require.Empty(t, items[0].ParentID)
	require.Equal(t, items[0].ID, items[1].ParentID)
	require.Equal(t, items[0].ID, items[2].ParentID)
	require.Equal(t, "Results stay compact and support continuation when truncated.", items[3].Title)
	require.Empty(t, items[3].ParentID)
	require.NotContains(t, items[0].Content, "Results stay compact")
}

func TestParseStartsNewListAfterHeading(t *testing.T) {
	content := "- one\n\n## Next\n  - two\n"
	spans := ParseMarkdownListSourceSpans("note.md", content)
	require.Len(t, spans, 2)
	require.Empty(t, spans[1].ParentID)
	require.NoError(t, noteformat.ValidateStructureFacts(Parse("note.md", content), len(content)))
}

func TestParseKeepsListItemsWithTheirAuthoredParent(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		want          []string // child < parent, in source order
	}{
		{"item owns its id field", "# A\n\n## Items\n\n- first id:: ^x\n- second\n",
			[]string{"A < ", "Items < A", "first id:: < Items", "second < Items"}},
		{"heading comment in a fence", "- [ ] parent\n  ```\n  # comment\n  ```\n  - [ ] child\n",
			[]string{"parent < ", "child < parent"}},
		{"duplicate block ids", "# A\n- a ^x\n  - b\n- c ^x\n\n## D\n^x\n\n- e\n",
			[]string{"A < ", "a < A", "b < a", "c < A", "D < A", "e < D"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			facts := Parse("note.md", tc.content)
			require.NoError(t, noteformat.ValidateStructureFacts(facts, len(tc.content)))
			titles := map[noteformat.OwnerKey]string{}
			var got []string
			for _, owner := range facts.Owners[1:] {
				titles[owner.Key] = owner.Title.Value
				got = append(got, owner.Title.Value+" < "+titles[owner.Parent])
			}
			require.Equal(t, tc.want, got)
		})
	}
}

func TestParseGivesAnIdentifierFieldOneOwner(t *testing.T) {
	for content, want := range map[string][]string{
		"## Items\n- first id:: ^x\n":   {"first id:: ^x"},
		"## Items\n- [ ] id:: ^x\n":     {"id:: ^x"},
		"## Items\n- id:: ^x\n- text\n": {"Items ^x"},
		"## Items\nid:: ^x\n- text\n":   {"Items ^x"},
		// The item takes the first ID on its line and leaves the other.
		"## Items\n- a ^y id:: ^x\n": {"Items ^x", "a ^y id:: ^y"},
		// The heading and list parsers must agree on where each code fence ends.
		"## Items\n\u00a0~~~\n- a id:: ^x\n":                        {"a id:: ^x"},
		"## Items\n```\n```\u00a0\n- a id:: ^y\n```\n- b id:: ^x\n": {"b id:: ^x"},
		"---\nd: |\n  ~~~\n---\n~~~\n# code\n- a ^y\n~~~\n- b ^x\n": {"b ^x"},
		// A checkbox is not part of the text that names the item.
		"## Items\n- [ ] ^(a|b)$ id:: ^x\n": {"Items ^x"},
	} {
		var got []string
		for _, owner := range Parse("note.md", content).Owners {
			for _, locator := range owner.Locators {
				if locator.Kind == noteformat.FragmentTargetBlock {
					got = append(got, owner.Title.Value+" ^"+locator.Value)
				}
			}
		}
		require.Equal(t, want, got, content)
	}
}

func TestParseKeepsFencedLinesInTheirListItem(t *testing.T) {
	content := "- parent\n  ```sh\n  # comment\n  ```\n  after\n\n# Next\n"
	items := ParseMarkdownListSourceSpans("note.md", content)
	require.Len(t, items, 1)
	require.Equal(t, strings.TrimSuffix(content, "# Next\n"), items[0].Content)
}

func TestParseReadsNoMarkersOrFieldsInAnItemsFence(t *testing.T) {
	content := "- parent #real\n  ```sh\n  # comment\n  #action-item\n  status:: fenced\n  ```\n  status:: open\n"
	facts := Parse("note.md", content)
	require.Len(t, facts.Owners, 2)
	item := facts.Owners[1]
	require.Len(t, item.Markdown.Markers, 1)
	require.Equal(t, "#real", item.Markdown.Markers[0].Value)
	require.Len(t, item.Properties, 1)
	field := item.Properties[0].ValueRange.Range
	require.Equal(t, "open", content[field.StartByte:field.EndByte])
	require.Equal(t, "```sh\n# comment\n#action-item\nstatus:: fenced\n```", item.Markdown.ItemDetail.Value)
}

func TestParseKeepsHeadingLevelsWhenABlockIDRepeats(t *testing.T) {
	var levels []int
	for _, owner := range Parse("note.md", "# A\n^same\n## B\n^same\n### C\n").Owners[1:] {
		levels = append(levels, owner.Markdown.HeadingLevel)
	}
	require.Equal(t, []int{1, 2, 3}, levels)
}

// Section text has no frontmatter, even when it starts with a horizontal rule.
func TestSectionInlinePropertiesIgnoresCodeBelowARule(t *testing.T) {
	require.Empty(t, SectionInlineProperties("---\n```yaml\n---\nstatus:: code\n- owner:: code\n```\n"))
}
