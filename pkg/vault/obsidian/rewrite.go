package obsidian

import (
	"bytes"
	"net/url"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"unicode"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
)

// IsCaseInsensitiveFS returns true if the current OS typically uses a case-insensitive filesystem.
// macOS and Windows are case-insensitive by default; Linux is case-sensitive.
func IsCaseInsensitiveFS() bool {
	return runtime.GOOS == "darwin" || runtime.GOOS == "windows"
}

// pathsEqual compares two paths, using case-insensitive comparison on macOS/Windows.
func pathsEqual(a, b string) bool {
	if IsCaseInsensitiveFS() {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// NormalizeForComparison returns a string suitable for use as a map key when
// detecting duplicates. On case-insensitive filesystems (macOS/Windows), this
// lowercases the string; on Linux it returns it unchanged.
func NormalizeForComparison(s string) string {
	if IsCaseInsensitiveFS() {
		return strings.ToLower(s)
	}
	return s
}

// RewriteLinksInContent updates internal wikilinks and markdown links targeting oldPath to point to newPath.
// It preserves alias text and fragments (headings/block refs) and returns the rewritten content plus count of replacements.
// Use RewriteLinksInContentWithOptions to disable basename matching for ambiguous names.
func RewriteLinksInContent(content, oldPath, newPath string) (string, int) {
	return RewriteLinksInContentWithOptions(content, oldPath, newPath, true)
}

// RewriteLinksInContentWithOptions is like RewriteLinksInContent but allows controlling basename matching.
// It skips links inside fenced code blocks and inline code spans to match Obsidian behavior.
// It compares link text only. A caller that knows which note holds the content
// must use RewriteLinkPaths, which can resolve a relative link.
func RewriteLinksInContentWithOptions(content, oldPath, newPath string, basenameUnique bool) (string, int) {
	return rewriteLinksInContent(content, oldPath, newPath, basenameUnique, false)
}

// RewriteLinksPreservingDisplay retargets exactly the links a broken-link
// repair reviewed: the fragment must match oldPath's fragment (an empty one
// matches only unfragmented links), and a wikilink without display text keeps
// what the reader saw by taking its original target as the alias
// (`[[Old]]` becomes `[[New|Old]]`).
func RewriteLinksPreservingDisplay(content, oldPath, newPath string, basenameUnique bool) (string, int) {
	return rewriteLinksInContent(content, oldPath, newPath, basenameUnique, true)
}

var (
	// The legacy pattern finds links the structured scanner rejects, chiefly
	// destinations with bare spaces.
	rewriteLegacyMarkdownPattern = regexp.MustCompile(`\[[^\]]*\]\(([^)]+)\)`)
	rewriteEscapePattern         = regexp.MustCompile(`\\(?:!?\[|[\]\\])`)
	rewriteAngleEscaper          = strings.NewReplacer("<", "%3C", ">", "%3E")
)

type rewriteEdit struct {
	start, end int
	text       string
}

func rewriteLinksInContent(content, oldPath, newPath string, basenameUnique, preserveDisplay bool) (string, int) {
	oldPath, oldFragment := splitRewriteFragment(oldPath)
	newPath, newFragment := splitRewriteFragment(newPath)

	oldExt := strings.ToLower(filepath.Ext(oldPath))
	if oldExt == "" {
		oldExt = ".md"
	}
	newExt := strings.ToLower(filepath.Ext(newPath))
	if newExt == "" {
		newExt = oldExt
	}

	oldNorm := NormalizeWithDefaultExt(oldPath, oldExt)
	oldBase := strings.TrimSuffix(oldNorm, oldExt)
	// Also match against just the filename (no folder), since Obsidian wikilinks often omit the path
	oldBasename := baseName(oldBase)
	newNorm := NormalizeWithDefaultExt(newPath, newExt)
	newBasename := baseName(strings.TrimSuffix(newNorm, newExt))
	matchesFullPath := func(targetNorm, targetBase string) bool {
		return pathsEqual(targetNorm, oldNorm) || pathsEqual(targetBase, oldBase)
	}

	rewriteTarget := func(target string, markdown bool) (path, newFrag string, encoded, ok bool) {
		base, fragment := splitRewriteFragment(target)
		if (oldFragment != "" || preserveDisplay) && fragment != oldFragment {
			return "", "", false, false
		}

		decoded := base
		if markdown {
			decoded = markdownsyntax.DecodeMarkdownPath(base)
		}
		ext := filepath.Ext(decoded)
		hadExt := ext != ""
		if hadExt && !strings.EqualFold(ext, oldExt) {
			return "", "", false, false
		}
		if !hadExt {
			ext = oldExt
		}
		norm := NormalizeWithDefaultExt(decoded, ext)
		stem := strings.TrimSuffix(norm, ext)

		var replacement string
		switch {
		case basenameUnique && pathsEqual(stem, oldBasename) && !pathsEqual(stem, oldBase):
			replacement = newBasename
			if hadExt {
				replacement += ext
			}
		case matchesFullPath(norm, stem):
			replacement = newNorm
			if !hadExt {
				replacement = strings.TrimSuffix(replacement, newExt)
			}
		default:
			return "", "", false, false
		}

		if newFragment != "" {
			fragment = newFragment
		}
		return replacement, fragment, decoded != base, true
	}

	var tables []markdownsyntax.Span
	if preserveDisplay {
		tables = markdownsyntax.TableSpans(content)
	}
	var edits []rewriteEdit
	visitLinks(content, func(link AuthoredLink) {
		path, fragment, encoded, ok := rewriteTarget(link.target, link.Markdown)
		if !ok {
			return
		}
		replacement := path + fragment
		if encoded {
			replacement = url.PathEscape(path) + fragment
		} else if link.Markdown {
			replacement = rewriteAngleEscaper.Replace(path) + fragment
		}
		switch {
		case !link.Markdown && preserveDisplay && !link.embed && !link.hasDisplay:
			sep := "|"
			if markdownsyntax.Contains(tables, link.Start) {
				sep = `\|`
			}
			replacement += sep + link.target
		case link.Markdown && !link.angled && !link.Loose && bareDestinationNeedsAngles(replacement):
			if link.titled {
				replacement = "<" + replacement + ">"
				break
			}
			replacement = markdownsyntax.EncodeMarkdownPath(path) + strings.ReplaceAll(fragment, " ", "%20")
		}
		edits = append(edits, rewriteEdit{link.Start, link.Start + len(link.target), replacement})
	})
	return applyRewriteEdits(content, edits)
}

// AuthoredLink is one internal link at its exact place in a note's source.
type AuthoredLink struct {
	Markdown bool
	Path     string // as written, without the fragment
	// Loose marks a Markdown destination with bare spaces. Readers do not open
	// it, but its author meant a link, so rewrites keep it current.
	Loose bool
	// Start is the byte offset of Path in the content.
	Start int

	target                            string
	angled, titled, embed, hasDisplay bool
}

// Spell returns path as this link must write it: percent-encoded where the
// destination already was or would not parse otherwise. It reports false when
// the link's syntax cannot hold path at all.
func (link AuthoredLink) Spell(path string) (string, bool) {
	if !link.Markdown {
		if strings.Contains(path, "`") && !strings.Contains(link.Path, "`") {
			return "", false // It can open a code span with any later backtick.
		}
		links := markdownsyntax.ScanStructuredLinks("[[" + path + "]]")
		return path, len(links) == 1 && links[0].Path == path && links[0].Display == ""
	}
	encoded := markdownsyntax.DecodeMarkdownPath(link.Path) != link.Path
	if !encoded && markdownsyntax.DecodeMarkdownPath(path) == path && !strings.ContainsAny(path, "#`") {
		if link.Loose {
			return path, true
		}
		probe := "[x](" + path + ")"
		if link.angled {
			probe = "[x](<" + path + ">)"
		}
		links := markdownsyntax.ScanStructuredLinks(probe)
		if len(links) == 1 && links[0].Kind == markdownsyntax.StructuredLinkMarkdown && links[0].Path == path {
			return path, true
		}
	}
	return markdownsyntax.EncodeMarkdownPath(path), true
}

// RewriteLinkPaths offers every internal link outside code to rewrite and
// replaces the paths of those it accepts. Fragments, titles, display text and
// all other bytes stay as written. It reports false when a new path changes how
// the rest of the note reads, as when a quote ends a quoted property.
func RewriteLinkPaths(content string, rewrite func(AuthoredLink) (string, bool)) (string, bool) {
	var edits []rewriteEdit
	links := 0
	visitLinks(content, func(link AuthoredLink) {
		links++
		if replacement, ok := rewrite(link); ok {
			edits = append(edits, rewriteEdit{link.Start, link.Start + len(link.Path), replacement})
		}
	})
	if len(edits) == 0 {
		return content, true
	}
	rewritten, _ := applyRewriteEdits(content, edits)
	visitLinks(rewritten, func(AuthoredLink) { links-- })
	if _, err := markdownsyntax.ExtractFrontmatter(rewritten); err != nil {
		if _, err := markdownsyntax.ExtractFrontmatter(content); err == nil {
			return rewritten, false
		}
	}
	return rewritten, links == 0
}

func visitLinks(content string, visit func(AuthoredLink)) {
	// Masks keep byte offsets, so matches index the authored content directly.
	protected := markdownsyntax.ProtectedSpans(content)
	masked := markdownsyntax.MaskProtected(content)
	legacy := rewriteEscapePattern.ReplaceAllFunc([]byte(masked), func(escape []byte) []byte {
		return bytes.Repeat([]byte(" "), len(escape))
	})
	var visitStructured func(slice string, offset int)
	visitStructured = func(slice string, offset int) {
		for _, link := range markdownsyntax.ScanStructuredLinks(slice) {
			rawStart, rawEnd := offset+link.RawSpan.Start, offset+link.RawSpan.End
			start, end := offset+link.TargetSpan.Start, offset+link.TargetSpan.End
			authored := AuthoredLink{Path: link.Path, target: link.Target, Start: start, embed: link.Embed, hasDisplay: link.DisplaySpan.Valid()}
			if link.Kind != markdownsyntax.StructuredLinkMarkdown {
				// The scan of the whole note already found a label's wikilinks.
				if offset == 0 {
					visit(authored)
				}
				continue
			}
			displayStart, displayEnd := offset+link.DisplaySpan.Start, offset+link.DisplaySpan.End
			// Hide this link from the legacy pass but leave its label, which can
			// hold a nested image.
			for i := rawStart; i < rawEnd; i++ {
				if !link.DisplaySpan.Valid() || i < displayStart || i >= displayEnd {
					legacy[i] = ' '
				}
			}
			if link.DisplaySpan.Valid() && strings.Contains(link.Display, "](") {
				visitStructured(slice[link.DisplaySpan.Start:link.DisplaySpan.End], displayStart)
			}
			if markdownsyntax.Contains(protected, rawStart) || markdownsyntax.Contains(protected, start) || (end > start && markdownsyntax.Contains(protected, end-1)) {
				continue
			}
			authored.Markdown = true
			authored.angled = content[start-1] == '<'
			authored.titled = strings.TrimSpace(content[end:rawEnd-1]) != ""
			visit(authored)
		}
	}
	visitStructured(content, 0)
	for _, match := range rewriteLegacyMarkdownPattern.FindAllSubmatchIndex(legacy, -1) {
		href := content[match[2]:match[3]]
		start := match[2] + len(href) - len(strings.TrimLeftFunc(href, unicode.IsSpace))
		href = strings.TrimSpace(href)
		if strings.HasPrefix(href, "//") || strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://") {
			continue
		}
		path, _ := splitRewriteFragment(href)
		visit(AuthoredLink{Markdown: true, Path: path, Loose: true, target: href, Start: start})
	}
}

func applyRewriteEdits(content string, edits []rewriteEdit) (string, int) {
	sort.Slice(edits, func(i, j int) bool { return edits[i].start < edits[j].start })
	var b strings.Builder
	last, count := 0, 0
	for _, edit := range edits {
		if edit.start < last {
			continue // A wikilink inside a rewritten Markdown destination.
		}
		b.WriteString(content[last:edit.start])
		b.WriteString(edit.text)
		last = edit.end
		count++
	}
	b.WriteString(content[last:])
	return b.String(), count
}

func bareDestinationNeedsAngles(target string) bool {
	if strings.ContainsAny(target, " \t\n\r") {
		return true
	}
	probe := "[x](" + target + ` "T")`
	links := markdownsyntax.ScanStructuredLinks(probe)
	return len(links) != 1 || links[0].Kind != markdownsyntax.StructuredLinkMarkdown || links[0].Target != target
}

func splitRewriteFragment(target string) (string, string) {
	if hash := strings.Index(target, "#"); hash >= 0 {
		return target[:hash], target[hash:]
	}
	return target, ""
}

// baseName returns the last element of a path (the filename without directory).
func baseName(path string) string {
	// Handle both forward and back slashes
	path = strings.ReplaceAll(path, "\\", "/")
	if idx := strings.LastIndex(path, "/"); idx >= 0 {
		return path[idx+1:]
	}
	return path
}
