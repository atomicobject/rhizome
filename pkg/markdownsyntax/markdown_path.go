package markdownsyntax

import (
	"net/url"
	"strings"
)

// DecodeMarkdownPath decodes URL path escapes exactly once. A plus is literal;
// malformed escapes retain their authored bytes for compatibility.
func DecodeMarkdownPath(path string) string {
	decoded, err := url.PathUnescape(path)
	if err != nil {
		return path
	}
	return decoded
}

// EncodeMarkdownPath escapes destination syntax while preserving folder slashes.
func EncodeMarkdownPath(path string) string {
	segments := strings.Split(path, "/")
	for i := range segments {
		segments[i] = url.PathEscape(segments[i])
	}
	// A colon in the first segment can otherwise turn a relative path into a URI.
	segments[0] = strings.ReplaceAll(segments[0], ":", "%3A")
	return strings.Join(segments, "/")
}

// SplitMarkdownTarget separates the authored fragment before URL decoding, so
// an encoded hash in the filename cannot become a fragment delimiter. It also
// accepts a complete angle destination with an optional title, as authored
// between a link's parentheses; anything else stays literal.
func SplitMarkdownTarget(target string) (path, fragment string) {
	path, fragment, _ = strings.Cut(unwrapAngleDestination(target), "#")
	return DecodeMarkdownPath(path), DecodeMarkdownPath(fragment)
}

func unwrapAngleDestination(target string) string {
	start := skipMarkdownSpace(target, 0)
	if start == len(target) || target[start] != '<' {
		return target
	}
	// The parser reads up to a link's closing parenthesis, so supply one.
	destination, ok := parseAngleMarkdownDestination(target+")", start)
	if !ok || destination.outerClose != len(target) {
		return target
	}
	if inner := target[destination.targetStart:destination.targetEnd]; strings.TrimSpace(inner) != "" {
		return inner
	}
	return target
}
