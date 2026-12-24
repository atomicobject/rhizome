package obsidian

import (
	"bytes"
	"net/url"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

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
// Old path alternatives belong to the same move and match against the same
// original content; they do not add another basename owner or rewrite pass.
func RewriteLinksInContentWithOptions(content, oldPath, newPath string, basenameUnique bool, oldPathAliases ...string) (string, int) {
	return rewriteLinksInContent(content, oldPath, newPath, basenameUnique, false, oldPathAliases...)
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
	rewriteWikiPattern = regexp.MustCompile(`(!)?\[\[(.+?)\]\]`)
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

func rewriteLinksInContent(content, oldPath, newPath string, basenameUnique, preserveDisplay bool, oldPathAliases ...string) (string, int) {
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
	oldNorms := []string{oldNorm}
	for _, alias := range oldPathAliases {
		oldNorms = append(oldNorms, NormalizeWithDefaultExt(alias, oldExt))
	}
	matchesFullPath := func(targetNorm, targetBase string) bool {
		for _, candidate := range oldNorms {
			if pathsEqual(targetNorm, candidate) || pathsEqual(targetBase, strings.TrimSuffix(candidate, oldExt)) {
				return true
			}
		}
		return false
	}

	rewriteTarget := func(target string, markdown bool) (string, bool) {
		base, fragment := splitRewriteFragment(target)
		if (oldFragment != "" || preserveDisplay) && fragment != oldFragment {
			return "", false
		}

		decoded := base
		if markdown {
			decoded = markdownsyntax.DecodeMarkdownPath(base)
		}
		ext := filepath.Ext(decoded)
		hadExt := ext != ""
		if hadExt && !strings.EqualFold(ext, oldExt) {
			return "", false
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
			return "", false
		}

		if decoded != base {
			replacement = url.PathEscape(replacement)
		} else if markdown {
			replacement = rewriteAngleEscaper.Replace(replacement)
		}
		if newFragment != "" {
			fragment = newFragment
		}
		return replacement + fragment, true
	}

	// Masks keep byte offsets, so matches index the authored content directly.
	protected := markdownsyntax.ProtectedSpans(content)
	masked := markdownsyntax.MaskProtected(content)
	var edits []rewriteEdit
	for _, match := range rewriteWikiPattern.FindAllStringSubmatchIndex(masked, -1) {
		start, end := match[4], match[5]
		target, alias, _ := strings.Cut(content[start:end], "|")
		replacement, ok := rewriteTarget(target, false)
		if !ok {
			continue
		}
		if alias != "" {
			end = start + len(target)
		} else if preserveDisplay && match[2] < 0 {
			replacement += "|" + target
		}
		edits = append(edits, rewriteEdit{start, end, replacement})
	}

	legacy := rewriteEscapePattern.ReplaceAllFunc([]byte(masked), func(escape []byte) []byte {
		return bytes.Repeat([]byte(" "), len(escape))
	})
	var visitStructured func(slice string, offset int)
	visitStructured = func(slice string, offset int) {
		for _, link := range markdownsyntax.ScanStructuredLinks(slice) {
			if link.Kind != markdownsyntax.StructuredLinkMarkdown {
				continue
			}
			rawStart, rawEnd := offset+link.RawSpan.Start, offset+link.RawSpan.End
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
			start, end := offset+link.TargetSpan.Start, offset+link.TargetSpan.End
			if markdownsyntax.Contains(protected, rawStart) || markdownsyntax.Contains(protected, start) || (end > start && markdownsyntax.Contains(protected, end-1)) {
				continue
			}
			replacement, ok := rewriteTarget(link.Target, true)
			if !ok {
				continue
			}
			titled := strings.TrimSpace(content[end:rawEnd-1]) != ""
			if content[start-1] != '<' && titled && bareDestinationNeedsAngles(replacement) {
				replacement = "<" + replacement + ">"
			}
			edits = append(edits, rewriteEdit{start, end, replacement})
		}
	}
	visitStructured(content, 0)
	for _, match := range rewriteLegacyMarkdownPattern.FindAllSubmatchIndex(legacy, -1) {
		start, end := match[2], match[3]
		href := strings.TrimSpace(content[start:end])
		if strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://") {
			continue
		}
		if replacement, ok := rewriteTarget(href, true); ok {
			edits = append(edits, rewriteEdit{start, end, replacement})
		}
	}
	return applyRewriteEdits(content, edits)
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
