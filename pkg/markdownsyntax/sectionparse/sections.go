package sectionparse

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
)

// Node is a source-span section parsed from markdown headings.
type Node struct {
	ID               string
	NotePath         string
	Title            string
	Level            int
	BlockID          string
	MalformedBlockID string
	// RepeatedBlockID is an authored block ID that an earlier section owns.
	RepeatedBlockID string
	StartByte       int
	EndByte         int
	Content         string
	Children        []*Node
}

// Parse returns source-spanned markdown heading sections, excluding headings
// inside fenced code blocks.
func Parse(notePath, content string) []*Node {
	lines := strings.Split(content, "\n")
	lineOffsets := make([]int, len(lines)+1)
	for i := 0; i < len(lines); i++ {
		lineOffsets[i+1] = lineOffsets[i] + len(lines[i]) + 1
	}

	type rawSection struct {
		title            string
		level            int
		startByte        int
		endByte          int
		blockID          string
		malformedBlockID string
	}

	raw := make([]rawSection, 0)
	active := make([]int, 0)
	protected := markdownsyntax.NoteProtectedSpans(content)
	_, _, bodyStart, _ := markdownsyntax.FrontmatterSpan(content)
	for i, line := range lines {
		trim := strings.TrimSpace(line)
		leadingSpaces := CountLeadingSpaces(line)
		if lineOffsets[i] < bodyStart || leadingSpaces > 3 || markdownsyntax.Contains(protected, lineOffsets[i]+leadingSpaces) {
			continue
		}
		if len(active) > 0 {
			identifierLine := trim
			listItem, itemID := false, ""
			if content, ok := sectionListItemContent(trim); ok {
				identifierLine = content
				listItem = true
				// A metadata bullet, such as `- id:: ^x`, names the section. Any
				// other list item, which only spaces can indent, owns its block ID.
				key, _, _ := strings.Cut(content, "::")
				if strings.HasPrefix(line[leadingSpaces:], trim) && !markdownsyntax.IsMetadataKey(strings.TrimSpace(key)) {
					itemID, _ = ItemBlockID(content)
				}
			}
			if candidate, malformed, ok := ProseBlockIDCandidate(trim); ok && !listItem {
				current := active[len(active)-1]
				if malformed {
					if raw[current].malformedBlockID == "" {
						raw[current].malformedBlockID = candidate
					}
					continue
				}
				if raw[current].blockID == "" {
					raw[current].blockID = candidate
				}
			}
			if candidate, ok := InlineIdentifierBlockID(identifierLine); ok {
				current := active[len(active)-1]
				if !markdownsyntax.ValidBlockID(candidate) {
					if raw[current].malformedBlockID == "" {
						raw[current].malformedBlockID = candidate
					}
					continue
				}
				if raw[current].blockID == "" && candidate != itemID {
					raw[current].blockID = candidate
				}
			}
		}
		hashes, title, ok := markdownsyntax.ATXHeading(line)
		if !ok {
			continue
		}
		headingBlockID := ""
		if candidate, _, ok := ProseBlockIDCandidate(title); ok {
			headingBlockID = candidate
		}
		startByte := lineOffsets[i]
		if len(raw) > 0 {
			for idx := len(raw) - 1; idx >= 0; idx-- {
				if raw[idx].endByte != 0 {
					continue
				}
				if raw[idx].level >= hashes {
					raw[idx].endByte = startByte
					continue
				}
				break
			}
		}
		for len(active) > 0 && raw[active[len(active)-1]].level >= hashes {
			active = active[:len(active)-1]
		}
		raw = append(raw, rawSection{
			title:            title,
			level:            hashes,
			startByte:        startByte,
			malformedBlockID: headingBlockID,
		})
		active = append(active, len(raw)-1)
	}
	for i := range raw {
		if raw[i].endByte == 0 {
			raw[i].endByte = len(content)
		}
	}
	if len(raw) == 0 {
		return nil
	}

	root := make([]*Node, 0)
	stack := make([]*Node, 0)
	owned := map[string]bool{}
	for _, item := range raw {
		node := &Node{
			ID:               fmt.Sprintf("%s#%s-%d", notePath, markdownsyntax.HeadingSlug(item.title), item.startByte),
			NotePath:         notePath,
			Title:            item.title,
			Level:            item.level,
			MalformedBlockID: item.malformedBlockID,
			StartByte:        item.startByte,
			EndByte:          item.endByte,
			Content:          SubstringBytes(content, item.startByte, item.endByte),
		}
		// The first section with a block ID owns it. A repeat, such as a pasted
		// copy, keeps its positional ID, so neither section hides the other.
		switch {
		case item.blockID == "":
		case owned[item.blockID]:
			node.RepeatedBlockID = item.blockID
		default:
			owned[item.blockID] = true
			node.BlockID = item.blockID
			node.ID = fmt.Sprintf("%s#^%s", notePath, item.blockID)
		}
		for len(stack) > 0 && stack[len(stack)-1].Level >= node.Level {
			stack = stack[:len(stack)-1]
		}
		if len(stack) == 0 {
			root = append(root, node)
		} else {
			parent := stack[len(stack)-1]
			parent.Children = append(parent.Children, node)
		}
		stack = append(stack, node)
	}
	return root
}

func sectionListItemContent(line string) (string, bool) {
	line = strings.TrimSpace(line)
	if len(line) >= 2 && (line[0] == '-' || line[0] == '*' || line[0] == '+') && (line[1] == ' ' || line[1] == '\t') {
		return strings.TrimSpace(line[2:]), true
	}
	index := 0
	for index < len(line) && line[index] >= '0' && line[index] <= '9' {
		index++
	}
	if index == 0 || index+1 >= len(line) || (line[index] != '.' && line[index] != ')') || (line[index+1] != ' ' && line[index+1] != '\t') {
		return "", false
	}
	return strings.TrimSpace(line[index+2:]), true
}

// Flatten returns parsed sections in pre-order, the order intel doc sections
// persist and search display reads by chunk index.
func Flatten(nodes []*Node) []*Node {
	var out []*Node
	for _, node := range nodes {
		if node != nil {
			out = append(out, node)
			out = append(out, Flatten(node.Children)...)
		}
	}
	return out
}

// UnwrapSingleH1Root returns children of a lone H1 wrapper when present.
func UnwrapSingleH1Root(nodes []*Node) []*Node {
	if len(nodes) != 1 {
		return nodes
	}
	only := nodes[0]
	if only == nil || only.Level != 1 || len(only.Children) == 0 {
		return nodes
	}
	return only.Children
}

func CountLeadingSpaces(s string) int {
	count := 0
	for _, r := range s {
		if r != ' ' {
			return count
		}
		count++
	}
	return count
}

// CheckboxToken reads a leading `[ ]` or `[x]`. It returns whether the box is
// checked and the token's length.
func CheckboxToken(s string) (bool, int, bool) {
	if len(s) < 3 || s[0] != '[' || s[2] != ']' {
		return false, 0, false
	}
	switch s[1] {
	case ' ':
		return false, 3, true
	case 'x', 'X':
		return true, 3, true
	default:
		return false, 0, false
	}
}

// ItemBlockID returns the block ID that a list item's text gives the item, or
// the malformed ID it tries to give. The text starts after the list marker.
func ItemBlockID(line string) (id, malformed string) {
	line = strings.TrimSpace(line)
	if _, end, ok := CheckboxToken(line); ok {
		line = strings.TrimSpace(line[end:])
	}
	if candidate, malformed, ok := ProseBlockIDCandidate(line); ok {
		if malformed {
			return "", candidate
		}
		return candidate, ""
	}
	if candidate, ok := InlineIdentifierBlockID(line); ok {
		if !markdownsyntax.ValidBlockID(candidate) {
			return "", candidate
		}
		return candidate, ""
	}
	return "", ""
}

func ProseBlockIDCandidate(trimmed string) (string, bool, bool) {
	clean := stripInlineCodeSpans(trimmed)
	trim := strings.TrimSpace(clean)
	if strings.HasPrefix(trim, "^") {
		rest := strings.TrimSpace(strings.TrimPrefix(trim, "^"))
		if rest == "" {
			return "", false, false
		}
		if markdownsyntax.ValidBlockID(rest) {
			return rest, false, true
		}
		return rest, true, true
	}
	for i := 0; i < len(clean); i++ {
		if clean[i] != '^' {
			continue
		}
		if i > 0 && !isBlockIDBoundary(rune(clean[i-1])) {
			continue
		}
		token := firstBlockIDToken(clean[i+1:])
		if token == "" || !markdownsyntax.ValidBlockID(token) {
			continue
		}
		return token, false, true
	}
	return "", false, false
}

func InlineIdentifierBlockID(line string) (string, bool) {
	line = stripInlineCodeSpans(line)
	idx := strings.Index(line, "::")
	if idx <= 0 {
		return "", false
	}
	key := strings.TrimSpace(line[:idx])
	value := strings.TrimSpace(line[idx+2:])
	if key == "" || !strings.HasPrefix(value, "^") {
		return "", false
	}
	candidate := strings.TrimSpace(strings.TrimPrefix(value, "^"))
	if candidate == "" {
		return "", false
	}
	return candidate, true
}

func stripInlineCodeSpans(line string) string { return markdownsyntax.MaskProtected(line) }

func firstBlockIDToken(s string) string {
	s = strings.TrimLeft(s, " \t")
	if s == "" {
		return ""
	}
	end := 0
	for end < len(s) {
		r := rune(s[end])
		if isBlockIDBoundary(r) {
			break
		}
		end++
	}
	return strings.TrimRight(s[:end], ".,;:)")
}

func isBlockIDBoundary(r rune) bool {
	return unicode.IsSpace(r) || r == '(' || r == '[' || r == '{'
}

func SubstringBytes(s string, start, end int) string {
	if start < 0 {
		start = 0
	}
	if end > len(s) {
		end = len(s)
	}
	if start >= end {
		return ""
	}
	return s[start:end]
}
