package obsidian

import (
	"path"
	"strings"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/paths"
	"golang.org/x/text/unicode/norm"
)

// ResolveMdLink resolves a markdown link target to an actual note path.
// It handles relative paths and anchors.
func (c *NotePathCache) ResolveMdLink(link string, fromNote string) (string, bool) {
	resolved, ok := c.ResolveMdLinkTarget(link, fromNote)
	if !ok {
		return "", false
	}
	return resolved.Path, true
}

// ResolveMdLinkTarget returns the resolved note path plus any trailing fragment.
func (c *NotePathCache) ResolveMdLinkTarget(link string, fromNote string) (ResolvedNoteTarget, bool) {
	candidates := c.ResolveMdLinkCandidates(link, fromNote)
	if len(candidates) != 1 {
		return ResolvedNoteTarget{}, false
	}
	return candidates[0], true
}

// ResolveMdLinkCandidates returns canonical Markdown targets, preserving ambiguity
// and rejecting invalid authored paths before any basename or alias fallback.
//
// Markdown destinations with explicit path intent (root-anchored "/", relative
// "."/".." segments, directory-qualified paths, or colon/drive spellings) match
// only matching cached paths (including exact extensionless note paths) and never
// fall back to vault-wide basenames or frontmatter aliases. Non-anchored
// directory-qualified paths check source-relative exact identity, then
// vault-root-relative exact identity, then path-boundary suffix identity (for
// example, "notes/release-plan.md" matching "vault/notes/release-plan.md").
//
// Bare Markdown destinations (no path separators or relative/root markers)
// prefer exact sibling/root identity and otherwise retain basename ambiguity
// and author-chosen alias lookup.
func (c *NotePathCache) ResolveMdLinkCandidates(link string, fromNote string) []ResolvedNoteTarget {
	target, fragment := markdownsyntax.SplitMarkdownTarget(link)

	// If empty after removing anchor, it's a same-file anchor link
	if target == "" {
		return []ResolvedNoteTarget{{Path: fromNote, Fragment: fragment}}
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return nil
	}
	// Classify the decoded authored spelling before cleaning can erase a URI
	// authority, drive segment, directory marker, or explicit relative/root path intent.
	if len(target)-len(strings.TrimLeft(target, "/\\")) > 1 {
		return nil
	}
	slashed := strings.ReplaceAll(target, "\\", "/")
	if isDirectoryOnlyMarkdownTarget(slashed) {
		return nil
	}
	rootAnchored := strings.HasPrefix(slashed, "/")
	authoredPath := strings.TrimPrefix(slashed, "/")
	relativeAnchored := hasDotPathSegment(authoredPath)
	hasDir := strings.Contains(authoredPath, "/")
	firstSeparator := strings.IndexAny(authoredPath, ":/")
	colonPath := firstSeparator >= 0 && authoredPath[firstSeparator] == ':'
	resolvedPath, authoredTarget := mdLinkPaths(slashed, fromNote)
	if colonPath && authoredTarget != authoredPath {
		return nil
	}

	if _, err := paths.CleanRelPath(resolvedPath); err != nil {
		firstSep := strings.IndexAny(resolvedPath, ":/\\")
		if firstSep < 0 || resolvedPath[firstSep] != ':' {
			return nil
		}
		colonPath = true
	}

	// An authored Markdown path is stronger evidence than a basename. Keep
	// exact resolved targets (such as root README.md or a local sibling)
	// resolvable even when other directories share that basename.
	explicitPath := colonPath || rootAnchored || relativeAnchored || hasDir
	if explicitPath || fromNote != "" {
		if candidates := c.resolveExactPathCandidates(resolvedPath, fragment); len(candidates) > 0 {
			return candidates
		}
	} else if c != nil {
		c.ensureMutable()
		if candidates := c.explicitPathCandidates[paths.LinkKey(resolvedPath)]; len(candidates) > 0 {
			return c.targets(exactPathCandidates(candidates, resolvedPath, true), fragment)
		}
	}
	if colonPath || rootAnchored || relativeAnchored {
		return nil
	}
	if hasDir {
		// Directory-qualified Markdown links without ./, ../, or / (such as
		// vault-root paths emitted by link-safe moves or Obsidian/code-comment
		// subpaths) may match an exact vault-root-relative note or a
		// path-boundary suffix match, never a bare basename or alias.
		if _, err := paths.CleanRelPath(authoredTarget); err == nil {
			if resolvedPath != authoredTarget {
				if candidates := c.resolveExactPathCandidates(authoredTarget, fragment); len(candidates) > 0 {
					return candidates
				}
			}
			return c.resolvePathSuffixCandidates(authoredTarget, fragment)
		}
		return nil
	}

	return c.resolveNotePathCandidates(authoredTarget, fragment)
}

func (c *NotePathCache) resolvePathSuffixCandidates(target, fragment string) []ResolvedNoteTarget {
	if c == nil || target == "" || target == "." {
		return nil
	}
	c.ensureMutable()
	ext := path.Ext(target)
	explicitExt := ext != "" && (strings.EqualFold(ext, ".md") || strings.EqualFold(ext, ".html") || strings.EqualFold(ext, ".htm") || c.HasNoteExtension(ext))
	base := path.Base(target)
	if explicitExt {
		base = strings.TrimSuffix(base, ext)
	}
	suffixFolded := "/" + paths.LinkKey(target)
	suffixExact := "/" + norm.NFC.String(target)
	var matched []string
	var exact []string
	for _, candidate := range c.pathCandidates[paths.LinkKey(base)] {
		candPath := candidate
		if !explicitExt {
			candPath = strings.TrimSuffix(candidate, path.Ext(candidate))
		}
		if !strings.HasSuffix(paths.LinkKey(candPath), suffixFolded) {
			continue
		}
		matched = append(matched, candidate)
		if strings.HasSuffix(norm.NFC.String(candPath), suffixExact) {
			exact = append(exact, candidate)
		}
	}
	if len(matched) == 0 {
		return nil
	}
	if len(exact) == 1 {
		return c.targets(exact, fragment)
	}
	return c.targets(matched, fragment)
}

func (c *NotePathCache) resolveExactPathCandidates(target, fragment string) []ResolvedNoteTarget {
	if c == nil || target == "" || target == "." {
		return nil
	}
	c.ensureMutable()
	if candidates := c.explicitPathCandidates[paths.LinkKey(target)]; len(candidates) > 0 {
		return c.targets(exactPathCandidates(candidates, target, true), fragment)
	}
	if ext := path.Ext(target); ext != "" && (strings.EqualFold(ext, ".md") || strings.EqualFold(ext, ".html") || strings.EqualFold(ext, ".htm") || c.HasNoteExtension(ext)) {
		return nil
	}
	var exact []string
	for _, candidate := range c.pathCandidates[paths.LinkKey(target)] {
		if paths.LinkKey(strings.TrimSuffix(candidate, path.Ext(candidate))) == paths.LinkKey(target) {
			exact = append(exact, candidate)
		}
	}
	if len(exact) == 0 {
		return nil
	}
	return c.targets(exactPathCandidates(exact, target, false), fragment)
}

func isDirectoryOnlyMarkdownTarget(slashed string) bool {
	return slashed == "." || slashed == ".." ||
		strings.HasSuffix(slashed, "/") ||
		strings.HasSuffix(slashed, "/.") ||
		strings.HasSuffix(slashed, "/..")
}

func hasDotPathSegment(slashed string) bool {
	for _, seg := range strings.Split(slashed, "/") {
		if seg == "." || seg == ".." {
			return true
		}
	}
	return false
}

// MdLinkLookupPaths returns every path ResolveMdLinkCandidates looks up for
// link, so callers can load only the notes that could claim them.
func MdLinkLookupPaths(link string, fromNote string) []string {
	target, _ := markdownsyntax.SplitMarkdownTarget(link)
	relative, authored := mdLinkPaths(strings.TrimSpace(target), fromNote)
	return []string{relative, authored}
}

// mdLinkPaths returns the vault paths a decoded target names relative to its
// source note and relative to the vault root.
func mdLinkPaths(target, fromNote string) (relative, authored string) {
	slashed := strings.ReplaceAll(target, "\\", "/")
	authored = paths.Normalize(strings.TrimPrefix(slashed, "/")).String()
	joined := slashed
	if !strings.HasPrefix(slashed, "/") && fromNote != "" {
		if dir := path.Dir(strings.ReplaceAll(fromNote, "\\", "/")); dir != "." {
			joined = dir + "/" + slashed
		}
	}
	return paths.Normalize(strings.TrimSpace(strings.TrimPrefix(joined, "/"))).String(), authored
}
