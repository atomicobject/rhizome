package markdownsyntax

import (
	"regexp"
	"strings"
)

var (
	tableDelimiter     = regexp.MustCompile(`^[ \t]*\|?[ \t]*:?-+:?[ \t]*(\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*\r?$`)
	htmlBlockInterrupt = regexp.MustCompile(`^(?:<!--|<\?|<!\[CDATA\[|<![A-Za-z]|(?i:</?(?:address|article|aside|base|basefont|blockquote|body|caption|center|col|colgroup|dd|details|dialog|dir|div|dl|dt|fieldset|figcaption|figure|footer|form|frame|frameset|h[1-6]|head|header|hr|html|iframe|legend|li|link|main|menu|menuitem|nav|noframes|ol|optgroup|option|p|param|pre|script|search|section|style|summary|table|tbody|td|textarea|tfoot|th|thead|title|tr|track|ul)(?:[ \t>]|/>|$)))`)
)

// TableSpans locates pipe tables so a wikilink alias can use the table's
// escaped separator without treating ordinary prose with a pipe as a row.
func TableSpans(content string) []Span {
	var tables []Span
	var previous string
	prevDepth := 0
	inTable := false
	tableDepth := 0
	offset := 0
	for line := range strings.SplitAfterSeq(content, "\n") {
		row := strings.TrimSuffix(line, "\n")
		body, depth := stripBlockquotePrefix(row)
		switch {
		case inTable:
			if depth != tableDepth || endsPipeTable(body) {
				inTable = false
			} else {
				tables[len(tables)-1].End = offset + len(row)
			}
		case depth == prevDepth && strings.Contains(body, "|") && strings.Contains(previous, "|") && tableDelimiter.MatchString(body):
			tables = append(tables, linkSpan(offset-len(previous), offset+len(row)))
			inTable = true
			tableDepth = depth
		}
		previous = line
		prevDepth = depth
		offset += len(line)
	}
	return tables
}

func endsPipeTable(body string) bool {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return true
	}
	if _, fence := FenceDelimiter(body, ""); fence {
		return true
	}
	if isATXHeading(trimmed) || listItemStart.MatchString(trimmed) || isThematicBreak(trimmed) {
		return true
	}
	return trimmed[0] == '<' && htmlBlockInterrupt.MatchString(trimmed)
}

func isATXHeading(trimmed string) bool {
	hashes := ByteRun(trimmed, 0, '#')
	if hashes < 1 || hashes > 6 {
		return false
	}
	return hashes == len(trimmed) || trimmed[hashes] == ' ' || trimmed[hashes] == '\t'
}

func isThematicBreak(trimmed string) bool {
	if len(trimmed) < 3 {
		return false
	}
	marker := trimmed[0]
	if marker != '-' && marker != '*' && marker != '_' {
		return false
	}
	count := 0
	for i := 0; i < len(trimmed); i++ {
		switch trimmed[i] {
		case marker:
			count++
		case ' ', '\t':
		default:
			return false
		}
	}
	return count >= 3
}

func stripBlockquotePrefix(line string) (string, int) {
	depth := 0
	for {
		trimmed := strings.TrimLeft(line, " \t")
		if !strings.HasPrefix(trimmed, ">") {
			return line, depth
		}
		depth++
		line = trimmed[1:]
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			line = line[1:]
		}
	}
}

func escapedAliasTables(content string) []Span {
	if !strings.Contains(content, `\|`) {
		return nil
	}
	return TableSpans(content)
}
