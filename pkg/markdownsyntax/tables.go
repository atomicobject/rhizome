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
		case !strings.Contains(body, "|"):
			inTable = false
		case inTable && depth == tableDepth:
			tables[len(tables)-1].End = offset + len(row)
		case depth == prevDepth && strings.Contains(previous, "|") && tableDelimiter.MatchString(body):
			tables = append(tables, linkSpan(offset-len(previous), offset+len(row)))
			inTable = true
			tableDepth = depth
		default:
			inTable = false
		}
		previous = line
		prevDepth = depth
		offset += len(line)
	}
	return tables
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
