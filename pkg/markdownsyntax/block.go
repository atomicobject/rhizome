package markdownsyntax

import (
	"regexp"
	"strings"
	"unicode"
)

func ValidBlockID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

func TrailingBlockID(line string) (string, int, int, bool) {
	return trailingMarkdownBlockID(line, MaskProtected(line))
}

// FenceDelimiter recognizes a complete fence run and requires an equally long
// matching close with no trailing content. Its state is the authored run.
func FenceDelimiter(line, current string) (string, bool) {
	if current == "" {
		_, run := fenceOpener(line)
		return run, run != ""
	}
	line = strings.TrimLeft(line, " \t")
	if line == "" || line[0] != current[0] {
		return current, false
	}
	if run := ByteRun(line, 0, line[0]); run >= len(current) && strings.Trim(line[run:], " \t\r\n") == "" {
		return "", true
	}
	return current, false
}

var listMarkers = regexp.MustCompile(`^(?:[ \t]*(?:[-*+]|\d{1,9}[.)])[ \t]+(?:\[[ xX]\][ \t]+)?)+`)

// fenceOpener returns the opening fence run on line and its offset. The run may
// follow list markers, and any indentation is allowed because a fence in a
// nested list item is still code. A backtick after a backtick run makes the
// line inline code.
func fenceOpener(line string) (int, string) {
	start := len(line) - len(strings.TrimLeft(line, " \t"))
	if start < len(line) && line[start] != '`' && line[start] != '~' && (strings.Contains(line, "```") || strings.Contains(line, "~~~")) {
		start = len(listMarkers.FindString(line))
	}
	if start >= len(line) || line[start] != '`' && line[start] != '~' {
		return 0, ""
	}
	run := ByteRun(line, start, line[start])
	if run < 3 || line[start] == '`' && strings.Contains(line[start+run:], "`") {
		return 0, ""
	}
	return start, line[start : start+run]
}
