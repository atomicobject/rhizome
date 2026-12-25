package markdownsyntax

import (
	"regexp"
	"sort"
	"strings"
)

// MarkdownCodeMask reports whether a byte offset of content lies in fenced,
// indented, or inline code, where Obsidian creates no links.
func CodeMask(content string) func(int) bool {
	spans := ProtectedSpans(content)
	return func(pos int) bool { return spanContains(spans, pos) }
}

// ProtectedSpans returns the code in content, which can be any part of a note.
func ProtectedSpans(content string) []Span { return protectedSpans(content, 0) }

// NoteProtectedSpans returns the code in a whole note. Fenced and inline code
// never continue from its frontmatter into its body.
func NoteProtectedSpans(content string) []Span {
	_, _, bodyStart, _ := FrontmatterSpan(content)
	return protectedSpans(content, bodyStart)
}

// NoteFencedCodeSpans returns the fenced code in a whole note. A fence never
// continues from its frontmatter into its body.
func NoteFencedCodeSpans(content string) []Span {
	_, _, bodyStart, _ := FrontmatterSpan(content)
	return fencedCodeSpans(content, bodyStart)
}

func fencedCodeSpans(content string, bodyStart int) []Span {
	spans := FencedCodeSpans(content[:bodyStart])
	for _, fence := range FencedCodeSpans(content[bodyStart:]) {
		spans = append(spans, linkSpan(bodyStart+fence.Start, bodyStart+fence.End))
	}
	return spans
}

func protectedSpans(content string, bodyStart int) []Span {
	blocks := append(fencedCodeSpans(content, bodyStart), indentedCodeSpans(content)...)
	blocks = MergeSpans(blocks)
	spans := append([]Span(nil), blocks...)
	runs := collectUnprotectedBacktickRuns(content, blocks)
	nextSameLength := make([]int, len(runs))
	nextByLength := make(map[int]int)
	for index := len(runs) - 1; index >= 0; index-- {
		if index+1 < len(runs) && runs[index].start < bodyStart && runs[index+1].start >= bodyStart {
			clear(nextByLength)
		}
		nextSameLength[index] = -1
		if next, found := nextByLength[runs[index].length]; found {
			nextSameLength[index] = next
		}
		nextByLength[runs[index].length] = index
	}
	for index := 0; index < len(runs); {
		closeIndex := nextSameLength[index]
		if closeIndex < 0 {
			index++
			continue
		}
		spans = append(spans, linkSpan(runs[index].start, runs[closeIndex].start+runs[closeIndex].length))
		index = closeIndex + 1
	}
	return MergeSpans(spans)
}

type backtickRun struct {
	start  int
	length int
}

func collectUnprotectedBacktickRuns(content string, blocks []Span) []backtickRun {
	var runs []backtickRun
	for i := 0; i < len(content); {
		if protected, ok := containingSpan(blocks, i); ok {
			i = protected.End
			continue
		}
		if content[i] != '`' || isBackslashEscaped(content, i) {
			i++
			continue
		}
		run := ByteRun(content, i, '`')
		runs = append(runs, backtickRun{start: i, length: run})
		i += run
	}
	return runs
}

// indentedCodeSpans follows CommonMark closely enough for link scanning: an
// indented line cannot interrupt a paragraph or continue a list item, so
// nested list items indented by tabs or four spaces keep their links.
func indentedCodeSpans(content string) []Span {
	var spans []Span
	prevParagraph, inCode, inList := false, false, false
	for lineStart := 0; lineStart < len(content); {
		lineEnd := strings.IndexByte(content[lineStart:], '\n')
		if lineEnd < 0 {
			lineEnd = len(content)
		} else {
			lineEnd += lineStart + 1
		}
		line := content[lineStart:lineEnd]
		trimmed := strings.TrimSpace(line)
		indented := strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t")
		switch {
		case trimmed == "":
			prevParagraph = false
		case indented && (inCode || !prevParagraph && !inList):
			inCode = true
			spans = append(spans, linkSpan(lineStart, lineEnd))
		case indented:
			prevParagraph = true
		default:
			inCode = false
			blockStart := strings.HasPrefix(line, "#") || strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")
			if listItemStart.MatchString(trimmed) {
				inList = true
			} else if !prevParagraph || blockStart {
				inList = false
			}
			prevParagraph = !strings.HasPrefix(trimmed, "#") &&
				!strings.HasPrefix(trimmed, "```") && !strings.HasPrefix(trimmed, "~~~")
		}
		lineStart = lineEnd
	}
	return spans
}

var listItemStart = regexp.MustCompile(`^([-*+]|\d{1,9}[.)])(\s|$)`)

func MergeSpans(spans []Span) []Span {
	if len(spans) == 0 {
		return nil
	}
	sort.Slice(spans, func(i, j int) bool {
		if spans[i].Start != spans[j].Start {
			return spans[i].Start < spans[j].Start
		}
		return spans[i].End < spans[j].End
	})
	out := spans[:1]
	for _, span := range spans[1:] {
		last := &out[len(out)-1]
		if span.Start <= last.End {
			if span.End > last.End {
				last.End = span.End
			}
			continue
		}
		out = append(out, span)
	}
	return out
}

// FencedCodeSpans returns each fenced code block, with its delimiter lines. A
// block that opens after a list marker starts at its fence, not at its line.
func FencedCodeSpans(content string) []Span {
	var spans []Span
	openStart, fence := 0, ""
	for lineStart := 0; lineStart < len(content); {
		lineEnd := len(content)
		if newline := strings.IndexByte(content[lineStart:], '\n'); newline >= 0 {
			lineEnd = lineStart + newline + 1
		}
		if next, toggled := FenceDelimiter(content[lineStart:lineEnd], fence); toggled {
			if fence == "" {
				openStart = lineStart
				if at, _ := fenceOpener(content[lineStart:lineEnd]); strings.TrimSpace(content[lineStart:lineStart+at]) != "" {
					openStart += at
				}
			} else {
				spans = append(spans, linkSpan(openStart, lineEnd))
			}
			fence = next
		}
		lineStart = lineEnd
	}
	if fence != "" {
		spans = append(spans, linkSpan(openStart, len(content)))
	}
	return spans
}

func ByteRun(content string, start int, value byte) int {
	end := start
	for end < len(content) && content[end] == value {
		end++
	}
	return end - start
}

func containingSpan(spans []Span, pos int) (Span, bool) {
	span, found, _ := containingSpanLookup(spans, pos)
	return span, found
}

func containingSpanLookup(spans []Span, pos int) (Span, bool, int) {
	low, high, steps := 0, len(spans), 0
	for low < high {
		steps++
		middle := low + (high-low)/2
		if spans[middle].Start <= pos {
			low = middle + 1
		} else {
			high = middle
		}
	}
	index := low - 1
	if index >= 0 && pos < spans[index].End {
		return spans[index], true, steps
	}
	return Span{}, false, steps
}

func Contains(spans []Span, pos int) bool {
	_, found, _ := containingSpanLookup(spans, pos)
	return found
}

func spanContains(spans []Span, pos int) bool { return Contains(spans, pos) }

func isBackslashEscaped(content string, pos int) bool {
	count := 0
	for pos > 0 && content[pos-1] == '\\' {
		count++
		pos--
	}
	return count%2 == 1
}

func linkSpan(start, end int) Span { return Span{Start: start, End: end, Present: true} }
