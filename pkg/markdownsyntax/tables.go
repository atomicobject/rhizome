package markdownsyntax

import (
	"regexp"
	"strings"
)

var tableDelimiter = regexp.MustCompile(`^[ \t]*\|?[ \t]*:?-+:?[ \t]*(\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*\r?$`)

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
	if isATXHeading(trimmed) || listItemStart.MatchString(trimmed) {
		return true
	}
	return isThematicBreak(trimmed)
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
