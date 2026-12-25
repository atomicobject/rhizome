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
func SectionInlineProperties(content string) map[string][]string {
	props := markdownsyntax.ExtractInlineProperties(content)
	for _, span := range scanBulletMetadataInlineFields(content, []ByteRange{{Start: 0, End: len(content)}}) {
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
			keyStart := absoluteStart + field.keyStart
			keyEnd := absoluteStart + field.keyEnd
			valueStart := absoluteStart + field.valueStart
			valueEnd := absoluteStart + field.valueEnd
			out = append(out, InlineFieldSpan{
				Key:            field.key,
				Value:          strings.TrimSpace(trimmed[field.valueStart:field.valueEnd]),
				LineRange:      ByteRange{Start: offset, End: offset + len(line)},
				KeyRange:       ByteRange{Start: keyStart, End: keyEnd},
				ValueRange:     ByteRange{Start: valueStart, End: valueEnd},
				WholeRange:     ByteRange{Start: absoluteStart + field.wholeStart, End: absoluteStart + field.wholeEnd},
				PropertyKey:    field.key,
				AuthoringStyle: "INLINE_PROPERTY",
			})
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
		lineTrimOffset := strings.Index(line, trimmed)
		if lineTrimOffset < 0 {
			lineTrimOffset = 0
		}
		absoluteTrimStart := offset + lineTrimOffset
		keyStart := absoluteTrimStart + itemStart + field.keyStart
		keyEnd := absoluteTrimStart + itemStart + field.keyEnd
		valueStart := absoluteTrimStart + itemStart + field.valueStart
		valueEnd := absoluteTrimStart + itemStart + field.valueEnd
		out = append(out, InlineFieldSpan{
			Key:            field.key,
			Value:          strings.TrimSpace(item[field.valueStart:field.valueEnd]),
			LineRange:      ByteRange{Start: offset, End: offset + len(line)},
			KeyRange:       ByteRange{Start: keyStart, End: keyEnd},
			ValueRange:     ByteRange{Start: valueStart, End: valueEnd},
			WholeRange:     ByteRange{Start: offset, End: valueEnd},
			PropertyKey:    field.key,
			AuthoringStyle: "LIST_METADATA",
		})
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
			keyStart := absoluteTrimStart + field.keyStart
			keyEnd := absoluteTrimStart + field.keyEnd
			valueStart := absoluteTrimStart + field.valueStart
			valueEnd := absoluteTrimStart + field.valueEnd
			out = append(out, InlineFieldSpan{
				Key:            field.key,
				Value:          strings.TrimSpace(trimmed[field.valueStart:field.valueEnd]),
				LineRange:      ByteRange{Start: absoluteTrimStart + field.wholeStart, End: absoluteTrimStart + field.wholeEnd},
				KeyRange:       ByteRange{Start: keyStart, End: keyEnd},
				ValueRange:     ByteRange{Start: valueStart, End: valueEnd},
				WholeRange:     ByteRange{Start: absoluteTrimStart + field.wholeStart, End: absoluteTrimStart + field.wholeEnd},
				PropertyKey:    field.key,
				AuthoringStyle: "INLINE_PROPERTY",
			})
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
	// wholeStart and wholeEnd include the brackets of `(key:: value)`.
	wholeStart int
	wholeEnd   int
}

// inlineFieldOccurrences finds the fields on one line. A value runs to the next field or
// the end of the line, but not past a bracket that opened before its key, so
// `(priority:: low)` holds `low` and `(priority:: low (ish))` holds `low (ish)`.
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
		wholeStart := keyStart
		if open := TrimSpaceLeftBounded(line, 0, keyStart) - 1; open >= 0 && (line[open] == '(' || line[open] == '[') {
			wholeStart = open
		}
		found = append(found, listInlineFieldOccurrence{
			key:        key,
			keyStart:   keyStart,
			keyEnd:     idx,
			valueStart: valueStart,
			wholeStart: wholeStart,
		})
		cursor = idx + 2
	}
	out := make([]listInlineFieldOccurrence, 0, len(found))
	var open bracketDepth
	scanned := 0
	for idx, field := range found {
		valueEnd := len(line)
		if idx+1 < len(found) {
			valueEnd = found[idx+1].wholeStart
		}
		open.scan(line, scanned, field.keyStart, bracketDepth{})
		scanned = field.keyStart
		var inValue bracketDepth
		closer := inValue.scan(line, field.valueStart, valueEnd, open)
		if closer >= 0 {
			valueEnd = closer
		}
		valueEnd = TrimSpaceLeftBounded(line, field.valueStart, valueEnd)
		if trimTrailingMarkers && closer < 0 {
			valueEnd = trimListInlineValueEnd(line, field.valueStart, valueEnd)
		}
		if valueEnd <= field.valueStart {
			continue
		}
		field.valueEnd = valueEnd
		if field.wholeStart < field.keyStart && closer >= 0 && (line[field.wholeStart] == '(') == (line[closer] == ')') {
			field.wholeEnd = closer + 1
		} else {
			field.wholeStart, field.wholeEnd = field.keyStart, valueEnd
		}
		out = append(out, field)
	}
	return out
}

// bracketDepth counts the open `(` and `[`.
type bracketDepth [2]int

// scan counts the brackets in line[start:end]. It stops at a bracket that closes one in
// outer, and returns its offset, or -1 when there is none.
func (d *bracketDepth) scan(line string, start, end int, outer bracketDepth) int {
	for i := start; i < end; i++ {
		bracket := strings.IndexByte("([)]", line[i])
		kind := bracket % 2
		switch {
		case bracket < 0:
		case bracket < 2:
			d[kind]++
		case d[kind] > 0:
			d[kind]--
		case outer[kind] > 0:
			return i
		}
	}
	return -1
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
