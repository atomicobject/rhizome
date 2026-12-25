package structure

import (
	"sort"
	"strings"
	"unicode"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
)

func ScanInlineFields(content string, ranges []ByteRange) []InlineFieldSpan {
	return scanInlineFieldRanges(content, ranges, ScanInlineFieldsInSegment)
}

func scanInlineFieldRanges(content string, ranges []ByteRange, scan func(string, int) []InlineFieldSpan) []InlineFieldSpan {
	out := make([]InlineFieldSpan, 0)
	for _, r := range ranges {
		if r.Valid(len(content)) && r.Len() > 0 {
			out = append(out, scan(content[r.Start:r.End], r.Start)...)
		}
	}
	return out
}

func ScanSectionInlineFields(content string, ranges []ByteRange) []InlineFieldSpan {
	out := ScanInlineFields(content, ranges)
	out = append(out, scanBulletMetadataInlineFields(content, ranges)...)
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].WholeRange.Start < out[j].WholeRange.Start
	})
	return out
}

// SectionInlineProperties extracts inline properties from section-owned
// markdown. Unlike note-wide extraction, it also accepts lightweight metadata
// bullets such as `- status:: ready`, which are scoped to section-backed
// embedded nodes.
//
// ExtractInlineProperties joins wrapped lines but reads no key inside brackets, so a line
// with such a field comes from the scanner that edits use.
func SectionInlineProperties(content string) map[string][]string {
	all := []ByteRange{{Start: 0, End: len(content)}}
	spans := ScanInlineFields(content, all)
	var prose strings.Builder
	var fields []InlineFieldSpan
	cursor := 0
	for first := 0; first < len(spans); {
		line, start := spans[first].LineRange, spans[first].WholeRange.Start
		next, bracketed := first, false
		for ; next < len(spans) && spans[next].LineRange == line; next++ {
			// `(std::map)` is prose, as it is outside brackets.
			spaced := spans[next].ValueRange.Start > spans[next].KeyRange.End+len("::")
			bracketed = bracketed || spans[next].Brackets.Len() > 0 && spaced
		}
		if bracketed {
			if brackets := spans[first].Brackets; brackets.Len() > 0 {
				start = min(start, brackets.Start)
			}
			prose.WriteString(content[cursor:start] + "\n\n")
			cursor = line.End
			fields = append(fields, spans[first:next]...)
		}
		first = next
	}
	prose.WriteString(content[cursor:])
	props := markdownsyntax.ExtractInlineProperties(prose.String())
	for _, span := range append(fields, scanBulletMetadataInlineFields(content, all)...) {
		props[span.PropertyKey] = append(props[span.PropertyKey], span.Value)
	}
	return props
}

func ScanInlineFieldsInSegment(segment string, baseOffset int) []InlineFieldSpan {
	lines := strings.SplitAfter(segment, "\n")
	if len(lines) == 0 {
		return nil
	}
	out := make([]InlineFieldSpan, 0)
	protected := markdownsyntax.CodeMask(segment)
	offset := baseOffset
	for _, rawLine := range lines {
		line := rawLine
		trimmed := strings.TrimSpace(strings.TrimRight(line, "\n"))
		if protected(offset-baseOffset) || trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "|") {
			offset += len(line)
			continue
		}
		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "+ ") {
			offset += len(line)
			continue
		}
		if len(trimmed) > 1 && trimmed[0] >= '0' && trimmed[0] <= '9' && strings.Contains(trimmed, ". ") {
			offset += len(line)
			continue
		}
		fields := inlineFieldOccurrences(trimmed, false)
		if len(fields) == 0 {
			offset += len(line)
			continue
		}
		lineTrimOffset := strings.Index(line, trimmed)
		if lineTrimOffset < 0 {
			lineTrimOffset = 0
		}
		absoluteStart := offset + lineTrimOffset
		for _, field := range fields {
			out = append(out, field.span(trimmed, absoluteStart, ByteRange{Start: offset, End: offset + len(line)}, "INLINE_PROPERTY"))
		}
		offset += len(line)
	}
	return out
}

func scanBulletMetadataInlineFields(content string, ranges []ByteRange) []InlineFieldSpan {
	return scanInlineFieldRanges(content, ranges, scanBulletMetadataInlineFieldsInSegment)
}

func scanBulletMetadataInlineFieldsInSegment(segment string, baseOffset int) []InlineFieldSpan {
	lines := strings.SplitAfter(segment, "\n")
	out := make([]InlineFieldSpan, 0)
	protected := markdownsyntax.CodeMask(segment)
	offset := baseOffset
	for _, rawLine := range lines {
		line := rawLine
		trimmedLine := strings.TrimRight(line, "\n")
		trimmed := strings.TrimSpace(trimmedLine)
		if protected(offset-baseOffset) || trimmed == "" {
			offset += len(line)
			continue
		}
		itemStart, ok := markdownsyntax.UnorderedListItemContentStart(trimmed)
		if !ok {
			offset += len(line)
			continue
		}
		for itemStart < len(trimmed) && (trimmed[itemStart] == ' ' || trimmed[itemStart] == '\t') {
			itemStart++
		}
		item := trimmed[itemStart:]
		field, ok := bulletMetadataFieldOccurrence(item)
		if !ok {
			offset += len(line)
			continue
		}
		var others []listInlineFieldOccurrence
		for _, other := range inlineFieldOccurrences(item, false) {
			if other.keyStart == 0 || !other.standsInBrackets() {
				continue
			}
			if others == nil {
				field.valueEnd = TrimSpaceLeftBounded(item, field.valueStart, ItemTextEnd(0, other.whole, other.brackets))
			}
			others = append(others, other)
		}
		itemOffset := offset + max(strings.Index(line, trimmed), 0) + itemStart
		lineRange := ByteRange{Start: offset, End: offset + len(line)}
		if field.valueEnd > field.valueStart {
			first := field.span(item, itemOffset, lineRange, "LIST_METADATA")
			first.WholeRange = ByteRange{Start: offset, End: first.ValueRange.End}
			out = append(out, first)
		}
		for _, other := range others {
			out = append(out, other.span(item, itemOffset, lineRange, "LIST_METADATA"))
		}
		offset += len(line)
	}
	return out
}

func bulletMetadataFieldOccurrence(item string) (listInlineFieldOccurrence, bool) {
	idx := strings.Index(item, "::")
	if idx <= 0 {
		return listInlineFieldOccurrence{}, false
	}
	key := strings.TrimSpace(item[:idx])
	if !markdownsyntax.IsMetadataKey(key) {
		return listInlineFieldOccurrence{}, false
	}
	valueStart := idx + 2
	for valueStart < len(item) && unicode.IsSpace(rune(item[valueStart])) {
		valueStart++
	}
	valueEnd := TrimSpaceLeftBounded(item, valueStart, len(item))
	if valueEnd <= valueStart {
		return listInlineFieldOccurrence{}, false
	}
	return listInlineFieldOccurrence{
		key:        key,
		keyStart:   0,
		keyEnd:     idx,
		valueStart: valueStart,
		valueEnd:   valueEnd,
	}, true
}

func ScanInlineFieldsInListOwnContent(content string, ranges []ByteRange) []InlineFieldSpan {
	return scanInlineFieldRanges(content, ranges, ScanInlineFieldsInListSegment)
}

func ScanInlineFieldsInListSegment(segment string, baseOffset int) []InlineFieldSpan {
	lines := strings.SplitAfter(blankFences(segment), "\n")
	out := make([]InlineFieldSpan, 0)
	offset := baseOffset
	for _, rawLine := range lines {
		line := rawLine
		trimmed := strings.TrimSpace(strings.TrimRight(line, "\n"))
		if trimmed == "" {
			offset += len(line)
			continue
		}
		fields := inlineFieldOccurrences(trimmed, true)
		if len(fields) == 0 {
			offset += len(line)
			continue
		}
		lineTrimOffset := strings.Index(line, trimmed)
		if lineTrimOffset < 0 {
			lineTrimOffset = 0
		}
		absoluteTrimStart := offset + lineTrimOffset
		for _, field := range fields {
			out = append(out, field.span(trimmed, absoluteTrimStart, field.whole.shift(absoluteTrimStart), "INLINE_PROPERTY"))
		}
		offset += len(line)
	}
	return out
}

type listInlineFieldOccurrence struct {
	key        string
	keyStart   int
	keyEnd     int
	valueStart int
	valueEnd   int
	whole      ByteRange // with the brackets of `(key:: value)`
	brackets   ByteRange // the closest pair around the key, which other text may share
}

// standsInBrackets leaves out `(std::map)`, which is prose, as it is outside brackets.
func (f listInlineFieldOccurrence) standsInBrackets() bool {
	return f.brackets.Len() > 0 && f.valueStart > f.keyEnd+len("::")
}

func (f listInlineFieldOccurrence) span(text string, offset int, line ByteRange, style string) InlineFieldSpan {
	return InlineFieldSpan{
		Key:            f.key,
		Value:          strings.TrimSpace(text[f.valueStart:f.valueEnd]),
		LineRange:      line,
		KeyRange:       ByteRange{Start: offset + f.keyStart, End: offset + f.keyEnd},
		ValueRange:     ByteRange{Start: offset + f.valueStart, End: offset + f.valueEnd},
		WholeRange:     f.whole.shift(offset),
		Brackets:       f.brackets.shift(offset),
		PropertyKey:    f.key,
		AuthoringStyle: style,
	}
}

// inlineFieldOccurrences finds the fields on one line. A value runs to the next field or
// the end of the line, but not out of the brackets around its key, so `(priority:: low)`
// holds `low` and `(priority:: low (ish))` holds `low (ish)`.
func inlineFieldOccurrences(line string, trimTrailingMarkers bool) []listInlineFieldOccurrence {
	found := make([]listInlineFieldOccurrence, 0)
	for cursor := 0; cursor < len(line); {
		relative := strings.Index(line[cursor:], "::")
		if relative < 0 {
			break
		}
		idx := cursor + relative
		keyStart := idx - 1
		for keyStart >= 0 && isInlineKeyLikeRune(rune(line[keyStart])) {
			keyStart--
		}
		keyStart++
		key := strings.TrimSpace(line[keyStart:idx])
		if !markdownsyntax.IsMetadataKey(key) || !inlineKeyHasBoundary(line, keyStart) {
			cursor = idx + 2
			continue
		}
		valueStart := idx + 2
		for valueStart < len(line) && unicode.IsSpace(rune(line[valueStart])) {
			valueStart++
		}
		found = append(found, listInlineFieldOccurrence{
			key:        key,
			keyStart:   keyStart,
			keyEnd:     idx,
			valueStart: valueStart,
		})
		cursor = idx + 2
	}
	setFieldBrackets(line, found)
	out := make([]listInlineFieldOccurrence, 0, len(found))
	for idx, field := range found {
		valueEnd := len(line)
		if idx+1 < len(found) {
			next := found[idx+1]
			valueEnd = next.keyStart
			if next.brackets.Len() > 0 && next.brackets.Start >= field.valueStart {
				valueEnd = next.brackets.Start
			}
		}
		closes := field.brackets.Len() > 0 && field.brackets.End <= valueEnd
		if closes {
			valueEnd = field.brackets.End - 1
		}
		valueEnd = TrimSpaceLeftBounded(line, field.valueStart, valueEnd)
		if trimTrailingMarkers && !closes {
			valueEnd = trimListInlineValueEnd(line, field.valueStart, valueEnd)
		}
		if valueEnd <= field.valueStart {
			continue
		}
		field.valueEnd = valueEnd
		field.whole = ByteRange{Start: field.keyStart, End: valueEnd}
		if closes && strings.TrimSpace(line[field.brackets.Start+1:field.keyStart]) == "" {
			field.whole = field.brackets
		}
		out = append(out, field)
	}
	return out
}

// setFieldBrackets gives each field the closest `( )` or `[ ]` around its key.
func setFieldBrackets(line string, fields []listInlineFieldOccurrence) {
	if len(fields) == 0 || !strings.ContainsAny(line, ")]") {
		return
	}
	pairs := bracketPairs(line)
	var open []int
	at := 0
	for f := range fields {
		for ; at < fields[f].keyStart; at++ {
			if other, paired := pairs[at]; paired && other > at {
				open = append(open, at)
			} else if paired {
				open = open[:len(open)-1]
			}
		}
		if len(open) > 0 {
			start := open[len(open)-1]
			fields[f].brackets = ByteRange{Start: start, End: pairs[start] + 1}
		}
	}
}

// bracketPairs maps each paired bracket of a line to its other half. Square brackets pair
// first and round ones only within them, as in a Markdown link, so `:(` in one field cannot
// pair with `:)` in the next. Brackets in inline code and those without a pair are text.
func bracketPairs(line string) map[int]int {
	inCode := func(int) bool { return false }
	if strings.Contains(line, "`") {
		inCode = markdownsyntax.CodeMask(line)
	}
	pairs := map[int]int{}
	pair := func(open []int, end int) []int {
		start := open[len(open)-1]
		pairs[start], pairs[end] = end, start
		return open[:len(open)-1]
	}
	var square, round []int
	for i := range len(line) {
		if line[i] == '[' && !inCode(i) {
			square = append(square, i)
		} else if line[i] == ']' && len(square) > 0 && !inCode(i) {
			square = pair(square, i)
		}
	}
	outside := []int{0} // how many open round brackets each enclosing square pair must keep
	for i := range len(line) {
		_, paired := pairs[i]
		switch {
		case line[i] == '[' && paired:
			outside = append(outside, len(round))
		case line[i] == ']' && paired:
			round = round[:outside[len(outside)-1]]
			outside = outside[:len(outside)-1]
		case line[i] == '(' && !inCode(i):
			round = append(round, i)
		case line[i] == ')' && len(round) > outside[len(outside)-1] && !inCode(i):
			round = pair(round, i)
		}
	}
	return pairs
}

func inlineKeyHasBoundary(line string, keyStart int) bool {
	if keyStart <= 0 {
		return true
	}
	return !isInlineKeyLikeRune(rune(line[keyStart-1]))
}

func trimListInlineValueEnd(line string, valueStart, valueEnd int) int {
	valueEnd = TrimSpaceLeftBounded(line, valueStart, valueEnd)
	for {
		tokenStart := TrailingListMetadataTokenStart(line, valueStart, valueEnd)
		if tokenStart < 0 {
			return valueEnd
		}
		valueEnd = TrimSpaceLeftBounded(line, valueStart, tokenStart)
	}
}

func TrimSpaceLeftBounded(line string, start, end int) int {
	for end > start && unicode.IsSpace(rune(line[end-1])) {
		end--
	}
	return end
}

func TrailingListMetadataTokenStart(line string, start, end int) int {
	cursor := end - 1
	for cursor >= start && !unicode.IsSpace(rune(line[cursor])) {
		cursor--
	}
	tokenStart := cursor + 1
	if tokenStart >= end {
		return -1
	}
	token := line[tokenStart:end]
	switch {
	case strings.HasPrefix(token, "#") && len(token) > 1 && isMarkerCharString(token[1:]):
		return tokenStart
	case strings.HasPrefix(token, "^") && markdownsyntax.ValidBlockID(strings.TrimPrefix(token, "^")):
		return tokenStart
	default:
		return -1
	}
}

func isMarkerCharString(s string) bool {
	for _, r := range s {
		if !isMarkerChar(r) {
			return false
		}
	}
	return true
}

func isInlineKeyLikeRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_'
}
