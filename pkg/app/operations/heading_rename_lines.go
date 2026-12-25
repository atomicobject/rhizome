package operations

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
)

var trailingHeadingBlockIDRE = regexp.MustCompile(`\s+\^([A-Za-z0-9_-]+)\s*$`)

// noteHeadings is every heading of one note in source order.
type noteHeadings []markdownsyntax.MarkdownTarget

func headingsIn(content string) noteHeadings {
	var headings noteHeadings
	for _, target := range markdownsyntax.EnumerateMarkdownTargets(content) {
		if target.Kind == markdownsyntax.MarkdownTargetHeading {
			headings = append(headings, target)
		}
	}
	return headings
}

// named returns the headings whose text matches, ignoring case and outer space.
func (headings noteHeadings) named(heading string) []int {
	want := markdownsyntax.NormalizeMarkdownHeadingFragment(heading)
	var matches []int
	for i, candidate := range headings {
		if candidate.NormalizedText == want {
			matches = append(matches, i)
		}
	}
	return matches
}

// find returns the heading a text fragment opens: the exact text, else the
// first heading Obsidian treats as equal. It returns -1 when none matches.
func (headings noteHeadings) find(fragment string) int {
	if exact := headings.named(fragment); len(exact) > 0 {
		return exact[0]
	}
	want := markdownsyntax.ObsidianHeadingKey(fragment)
	if want == "" {
		return -1
	}
	for i, candidate := range headings {
		if markdownsyntax.ObsidianHeadingKey(candidate.Text) == want {
			return i
		}
	}
	return -1
}

func (headings noteHeadings) slugs() []string {
	anchors := markdownsyntax.HeadingAnchors{}
	slugs := make([]string, len(headings))
	for i, heading := range headings {
		slugs[i] = anchors.Next(heading.Text)
	}
	return slugs
}

// headingTextSpan locates only the heading text, so a rename keeps the markers,
// closing hashes, block ID, spacing, and line ending as written.
func headingTextSpan(content string, heading markdownsyntax.MarkdownTarget) (int, int) {
	line := content[heading.StartByte:heading.EndByte]
	rest := strings.TrimLeftFunc(line, unicode.IsSpace)
	firstLine, _, _ := strings.Cut(line, "\n")
	if _, _, atx := markdownsyntax.ATXHeading(strings.TrimRight(firstLine, "\r")); atx {
		rest = strings.TrimLeftFunc(rest[heading.Level:], unicode.IsSpace)
	}
	start := heading.EndByte - len(rest)
	return start, start + len(heading.Text)
}

// checkNewHeading rejects a new heading that incoming links could not name
// uniquely: link syntax characters would split the rewritten wikilink, and a
// name shared with another heading in the note makes the fragment ambiguous.
func checkNewHeading(headings noteHeadings, renamed int, newHeading string) error {
	if strings.ContainsAny(newHeading, "|#[]\r\n") || strings.HasPrefix(newHeading, "^") || trailingHeadingBlockIDRE.MatchString(newHeading) {
		return fmt.Errorf("new heading %q contains characters a heading link cannot use: | # [ ], a leading ^, or a trailing ^block-id", newHeading)
	}
	for _, other := range headings.named(newHeading) {
		if other != renamed {
			return fmt.Errorf("new heading %q already exists in the note", newHeading)
		}
	}
	return nil
}
