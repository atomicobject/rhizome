package structure

import (
	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/markdownsyntax/sectionparse"

	"strings"
)

type CheckboxState struct {
	Checked    bool
	TokenRange ByteRange
}

type MarkerSpan struct {
	Value string
	Range ByteRange
}

// SourceSpan is a schema-free parsed markdown ownership span.
//
// WHY: source spans answer "which bytes does this markdown construct own?"
// before ontology projection answers "does this construct become a typed
// embedded node?" Inline editing and replay need this ownership layer so list
// items, checkbox tokens, nested children, marker tags, and block locators have
// one source of truth independent of schema matching.
type SourceSpan struct {
	ID               string
	NotePath         string
	Shape            Shape
	Level            int // Heading level. Zero for a list item.
	Title            string
	ParentID         string
	Children         []*SourceSpan
	BlockID          string
	MalformedBlockID string
	RepeatedBlockID  string
	MarkerRange      ByteRange
	Markers          []MarkerSpan
	Checkbox         *CheckboxState
	Range            ByteRange
	ContentRange     ByteRange
	OwnContentRanges []ByteRange
	Content          string
}

func ParseMarkdownListSourceSpans(notePath, content string) []*SourceSpan {
	lines := strings.Split(content, "\n")
	lineOffsets := make([]int, len(lines)+1)
	for i := 0; i < len(lines); i++ {
		lineOffsets[i+1] = lineOffsets[i] + len(lines[i]) + 1
	}

	frontmatter := frontmatterRange(content)
	raw := make([]rawMarkdownItem, 0)
	var headings, fencedHeadings []int
	fence := ""
	for i, line := range lines {
		start := lineOffsets[i]
		if frontmatter.Valid(len(content)) && start < frontmatter.End {
			continue
		}
		inFence := fence != ""
		fence, _ = markdownsyntax.FenceDelimiter(line, fence)
		if inFence {
			if fence == "" {
				fencedHeadings = nil
			} else if isTopLevelATXHeading(line) {
				fencedHeadings = append(fencedHeadings, start)
			}
			continue
		}
		if isTopLevelATXHeading(line) {
			headings = append(headings, start)
			continue
		}
		item, ok := parseListItemStart(line, start)
		if !ok {
			continue
		}
		item.segment = len(headings)
		raw = append(raw, item)
	}
	// A fence that never closes hides no heading, so a stray opener cannot make
	// an item own the rest of the note.
	headings = append(headings, fencedHeadings...)
	assignListParents(raw)

	out := make([]*SourceSpan, 0, len(raw))
	byIndex := make(map[int]*SourceSpan, len(raw))
	for idx := range raw {
		raw[idx].sourceEndByte = listItemEndByte(raw, idx, headings, len(content))
		span := markdownSourceSpanFromRaw(notePath, content, raw[idx])
		out = append(out, span)
		byIndex[idx] = span
	}
	for idx := range raw {
		parentIdx := raw[idx].parentIndex
		if parentIdx < 0 {
			continue
		}
		child := byIndex[idx]
		parent := byIndex[parentIdx]
		if child == nil || parent == nil {
			continue
		}
		child.ParentID = parent.ID
		parent.Children = append(parent.Children, child)
	}
	for idx := range raw {
		span := byIndex[idx]
		if span == nil {
			continue
		}
		childRanges := make([]ByteRange, 0, len(span.Children))
		for _, child := range span.Children {
			if child == nil {
				continue
			}
			childRanges = append(childRanges, child.Range)
		}
		span.OwnContentRanges = subtractByteRanges(span.ContentRange, childRanges)
	}
	return out
}

func sectionSourceSpans(nodes []*sectionparse.Node) []*SourceSpan {
	out := make([]*SourceSpan, 0)
	var walk func([]*sectionparse.Node, *SourceSpan)
	walk = func(current []*sectionparse.Node, parent *SourceSpan) {
		for _, section := range current {
			if section == nil {
				continue
			}
			span := &SourceSpan{
				ID:               section.ID,
				NotePath:         section.NotePath,
				Shape:            Section,
				Level:            section.Level,
				Title:            section.Title,
				BlockID:          section.BlockID,
				MalformedBlockID: section.MalformedBlockID,
				RepeatedBlockID:  section.RepeatedBlockID,
				Range:            ByteRange{Start: section.StartByte, End: section.EndByte},
				ContentRange:     ByteRange{Start: section.StartByte, End: section.EndByte},
				Content:          section.Content,
			}
			out = append(out, span)
			if parent != nil {
				span.ParentID = parent.ID
				parent.Children = append(parent.Children, span)
			}
			walk(section.Children, span)
			childRanges := make([]ByteRange, 0, len(span.Children))
			for _, child := range span.Children {
				if child == nil {
					continue
				}
				childRanges = append(childRanges, child.Range)
			}
			span.OwnContentRanges = subtractByteRanges(span.ContentRange, childRanges)
		}
	}
	walk(nodes, nil)
	return out
}
