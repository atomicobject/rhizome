package obsidian

// Docs: [List + prompt matching DSL](docs/reference/domain/List + prompt matching DSL.md)

import (
	"regexp"
	"strings"
	"unicode"
)

// FuzzyMatch determines if a file path matches a search pattern
// Used for non-interactive file filtering in the list and prompt commands
func FuzzyMatch(pattern, path string) bool {
	if pattern == "" || path == "" {
		return false
	}

	pattern = strings.ToLower(pattern)
	path = strings.ToLower(path)
	if dirPattern, contentPattern, ok := strings.Cut(pattern, "/"); ok {
		if strings.Contains(contentPattern, "/") {
			return false
		}
		dir, content, hasContent := strings.Cut(path, "/")
		if !matchesDirectory(dirPattern, dir) {
			return false
		}
		return contentPattern == "" || (hasContent && matchesContent(contentPattern, content, true))
	}

	if strings.Contains(pattern, ".") {
		for segment := range strings.SplitSeq(path, "/") {
			if matchesContent(pattern, segment, false) {
				return true
			}
		}
		return false
	}
	return matchesContent(pattern, path, false)
}

func matchesDirectory(pattern, dir string) bool {
	if strings.ContainsAny(pattern, "*?") {
		return wildcardMatch(pattern, dir, true)
	}
	if len(pattern) == 1 {
		return strings.HasPrefix(dir, pattern)
	}
	return dir == pattern
}

func matchesContent(pattern, searchText string, anchorWildcards bool) bool {
	if strings.ContainsAny(pattern, "*?") {
		return wildcardMatch(pattern, searchText, anchorWildcards)
	}

	words := strings.FieldsFunc(pattern, func(r rune) bool {
		return r == '-' || r == '_' || r == '.' || unicode.IsSpace(r)
	})
	for _, word := range words {
		for {
			index := strings.Index(searchText, word)
			if index == -1 {
				return false
			}
			if index == 0 || isDelimiter(searchText[index-1]) {
				searchText = searchText[index+len(word):]
				break
			}
			searchText = searchText[index+1:]
		}
	}

	return true
}

func isDelimiter(b byte) bool {
	switch b {
	case '/', '-', '_', ' ', '.', ',', '(', ')':
		return true
	default:
		return false
	}
}

func wildcardMatch(pattern, text string, anchored bool) bool {
	var builder strings.Builder
	if anchored {
		builder.WriteString("^")
	}
	for _, ch := range pattern {
		switch ch {
		case '*':
			builder.WriteString(".*")
		case '?':
			builder.WriteString(".")
		case '.', '+', '(', ')', '|', '[', ']', '{', '}', '^', '$', '\\':
			builder.WriteString("\\")
			builder.WriteRune(ch)
		default:
			builder.WriteRune(ch)
		}
	}
	if anchored {
		builder.WriteString("$")
	}
	matched, err := regexp.MatchString(builder.String(), text)
	return err == nil && matched
}
