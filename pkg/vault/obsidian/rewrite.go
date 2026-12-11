package obsidian

import (
	"net/url"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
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

// protectedRegion represents a code block or inline code that should not be modified
type protectedRegion struct {
	placeholder string
	content     string
}

// extractProtectedRegions replaces fenced, indented, and inline code with
// placeholders so link rewriting touches exactly the links the scanners see.
func extractProtectedRegions(content string) (string, []protectedRegion) {
	spans := markdownsyntax.ProtectedSpans(content)
	if len(spans) == 0 {
		return content, nil
	}
	var b strings.Builder
	regions := make([]protectedRegion, 0, len(spans))
	cursor := 0
	for index, span := range spans {
		placeholder := "\x00CODE" + strconv.Itoa(index) + "\x00"
		b.WriteString(content[cursor:span.Start])
		b.WriteString(placeholder)
		regions = append(regions, protectedRegion{placeholder: placeholder, content: content[span.Start:span.End]})
		cursor = span.End
	}
	b.WriteString(content[cursor:])
	return b.String(), regions
}

// restoreProtectedRegions puts the original code blocks and inline code back
func restoreProtectedRegions(content string, regions []protectedRegion) string {
	result := content
	for _, region := range regions {
		result = strings.Replace(result, region.placeholder, region.content, 1)
	}
	return result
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
	rewriteWikiPattern     = regexp.MustCompile(`(!)?\[\[(.+?)\]\]`)
	rewriteMarkdownPattern = regexp.MustCompile(`(!)?\[([^\]]*)\]\(([^)]+)\)`)
)

func rewriteLinksInContent(content, oldPath, newPath string, basenameUnique, preserveDisplay bool, oldPathAliases ...string) (string, int) {
	// Protect code blocks and inline code from modification
	protectedContent, regions := extractProtectedRegions(content)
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

	rewriteCount := 0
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
		}
		if newFragment != "" {
			fragment = newFragment
		}
		rewriteCount++
		return replacement + fragment, true
	}

	protectedContent = rewriteWikiPattern.ReplaceAllStringFunc(protectedContent, func(match string) string {
		parts := rewriteWikiPattern.FindStringSubmatch(match)
		target, alias, _ := strings.Cut(parts[2], "|")
		replacement, ok := rewriteTarget(target, false)
		if !ok {
			return match
		}
		if preserveDisplay && alias == "" && parts[1] == "" {
			alias = target
		}
		if alias != "" {
			replacement += "|" + alias
		}
		return parts[1] + "[[" + replacement + "]]"
	})

	protectedContent = rewriteMarkdownPattern.ReplaceAllStringFunc(protectedContent, func(match string) string {
		parts := rewriteMarkdownPattern.FindStringSubmatch(match)
		href := strings.TrimSpace(parts[3])
		if strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://") {
			return match
		}
		replacement, ok := rewriteTarget(href, true)
		if !ok {
			return match
		}
		return parts[1] + "[" + parts[2] + "](" + replacement + ")"
	})

	return restoreProtectedRegions(protectedContent, regions), rewriteCount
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
