package schemadoc

import (
	"fmt"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func validationTraps(t *testing.T, schemaBody, typeName string) []string {
	t.Helper()
	schema := testCustomSchema(t, schemaBody)
	// Unbounded recursion overflows this stack at once instead of filling memory.
	defer debug.SetMaxStack(debug.SetMaxStack(4 << 20))
	text, err := RenderGuideMarkdown(schema, GuideOptions{Types: []string{typeName}})
	require.NoError(t, err)
	_, page, found := strings.Cut(text, "\n## "+typeName+"\n")
	require.True(t, found)
	_, traps, found := strings.Cut(page, "### Validation Traps\n")
	require.True(t, found)
	var notes []string
	for _, line := range strings.Split(strings.TrimPrefix(traps, "\n"), "\n") {
		note, ok := strings.CutPrefix(line, "- ")
		if !ok {
			break
		}
		notes = append(notes, note)
	}
	return notes
}

func TestRenderMarkdown_ValidationTrapsStopAtRepeatedSectionType(t *testing.T) {
	const selfContaining = `
type Part implements Section {
  code: String! @field(sourceKind: INLINE)
  back: Part @contains(level: H3, heading: "Back")
}

type Doc @node(paths: ["docs/*.md"]) {
  part: Part @contains(level: H2, heading: "Part")
  other: Part @contains(level: H2, heading: "Other")
}
`
	const throughTwoTypes = `
type Left implements Section {
  right: Right @contains(level: H3, heading: "Right")
}

type Right implements Section {
  code: String! @field(sourceKind: INLINE)
  left: Left @contains(level: H4, heading: "Left")
}
`
	selector := "the note must still match this type's selectors; `type:` alone is not enough"
	missing := func(path string) string { return "missing `" + path + "` raises `missing_required_field`" }
	multiple := func(path string) string { return "multiple `" + path + "` values raise `field_shape_mismatch`" }
	duplicate := func(path string) string { return "duplicate `" + path + "` headings raise `duplicate_section`" }

	for _, tc := range []struct {
		name, schema, typeName string
		want                   []string
	}{
		{"self", selfContaining, "Part", []string{missing("code"), multiple("code"), duplicate("back")}},
		{"self from a note", selfContaining, "Doc", []string{
			selector,
			duplicate("part"), missing("part.code"), multiple("part.code"), duplicate("part.back"),
			duplicate("other"), missing("other.code"), multiple("other.code"), duplicate("other.back"),
		}},
		{"through two types", throughTwoTypes, "Left", []string{
			duplicate("right"), missing("right.code"), multiple("right.code"), duplicate("right.left"),
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, validationTraps(t, tc.schema, tc.typeName))
		})
	}
}

func TestRenderMarkdown_SkeletonStopsAtRepeatedSectionType(t *testing.T) {
	schema := testCustomSchema(t, `
type Part implements Section {
  back: Part @contains(level: H3, heading: "Back")
  front: Part @contains(level: H3, heading: "Front")
}

type Doc @node(paths: ["docs/*.md"]) {
  part: Part @contains(level: H2, heading: "Part")
  other: Part @contains(level: H2, heading: "Other")
}
`)
	text, err := RenderGuideMarkdown(schema, GuideOptions{Types: []string{"Doc"}})
	require.NoError(t, err)
	require.Contains(t, text, "---\n\n## Part\n\n### Back\n\n### Front\n\n## Other\n\n### Back\n\n### Front\n```")
}

// Seven section types that all contain each other have thousands of paths
// between them. The guide must expand each type once, not each path.
func TestRenderMarkdown_ExpandsDenseSectionCycleOncePerType(t *testing.T) {
	const types = 7
	var body strings.Builder
	body.WriteString("type Doc @node(paths: [\"docs/*.md\"]) {\n  root: S0 @contains(level: H2, heading: \"Root\")\n}\n")
	for i := range types {
		fmt.Fprintf(&body, "type S%d implements Section {\n", i)
		for j := range types {
			if i != j {
				fmt.Fprintf(&body, "  to%d: S%d @contains(level: H3, heading: \"Topic %d\")\n", j, j, j)
			}
		}
		body.WriteString("}\n")
	}
	schema := testCustomSchema(t, body.String())
	text, err := RenderGuideMarkdown(schema, GuideOptions{Types: []string{"Doc"}})
	require.NoError(t, err)
	require.Equal(t, types*(types-1), strings.Count(text, "\n### Topic"))
	require.Equal(t, 1+types*(types-1), strings.Count(text, "headings raise `duplicate_section`"))
}
