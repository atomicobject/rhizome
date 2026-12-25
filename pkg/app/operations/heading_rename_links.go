package operations

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/notemeta"
)

// headingRename answers what one heading rename does to a link fragment.
type headingRename struct {
	renamed                 int
	newHeading              string
	before, after           noteHeadings
	beforeSlugs, afterSlugs []string
}

type fragmentOutcome int

const (
	fragmentUnaffected fragmentOutcome = iota
	fragmentRewritten
	fragmentUnsafe   // opens the wrong heading after the rename, or cannot be edited
	fragmentNearMiss // names no heading, but resembles the renamed one
)

// headingLink is an authored link with a heading fragment, before its target
// note is known.
type headingLink struct {
	source  *notemeta.NoteLinkSource
	fact    noteformat.UnresolvedAuthoredLinkFact
	inCode  bool
	outcome fragmentOutcome
	next    string
}

// rewrite returns the fragment that names the same heading after the rename.
// Markdown fragments may be slugs or percent-encoded text, and keep that style.
// Renaming can also move the -1, -2 suffix of another heading with the same slug.
func (r headingRename) rewrite(fragment string, markdown, angle bool) (string, fragmentOutcome) {
	encode := func(text string) string { return text }
	decode := encode
	if markdown {
		decode = markdownsyntax.DecodeMarkdownPath
		encode = func(text string) string { return encodeHeadingFragment(text, fragment, angle) }
		slug := indexOf(r.beforeSlugs, decode(fragment))
		if slug < 0 && r.before.find(decode(fragment)) < 0 {
			slug = indexOf(r.beforeSlugs, strings.ToLower(decode(fragment)))
		}
		if slug >= 0 {
			next := r.afterSlugs[slug]
			switch {
			case next == "" || indexOf(r.afterSlugs, next) != slug:
				return "", fragmentUnsafe // Another heading now owns the anchor.
			case slug != r.renamed && next == r.beforeSlugs[slug]:
				return "", fragmentUnaffected
			}
			return encode(next), fragmentRewritten
		}
	}

	// A nested fragment (`Parent#Child`) names one heading per part. Markdown
	// fragments are decoded before they are split, so %23 also separates.
	separator := wikilinkPartSeparator
	if markdown {
		separator = markdownPartSeparator
	}
	parts := separator.Split(fragment, -1)
	unresolved := func(part string) bool { return strings.TrimSpace(part) != "" && r.before.find(decode(part)) < 0 }
	if slices.ContainsFunc(parts, unresolved) && len(r.before.named(decode(fragment))) > 0 {
		parts = []string{fragment} // The heading text itself holds a hash.
	}
	names, broken, near, taken := false, false, false, false
	for i, part := range parts {
		text := decode(part)
		if strings.TrimSpace(text) == "" {
			continue
		}
		switch opens := r.before.find(text); opens {
		case r.renamed:
			names = true
			parts[i] = encode(r.linkText(markdown))
		case -1:
			broken = true
			near = near || r.resembles(text)
		default:
			taken = taken || r.after.find(text) != opens
		}
	}
	switch {
	case broken && (names || near):
		return "", fragmentNearMiss
	case taken && !broken:
		return "", fragmentUnsafe // The new heading text matches a link to another heading.
	case !names || broken:
		return "", fragmentUnaffected
	case r.after.find(r.linkText(markdown)) != r.renamed || strings.HasPrefix(r.linkText(markdown), "^"):
		return "", fragmentUnsafe
	case markdown && len(parts) == 1 && !slices.Contains([]int{-1, r.renamed}, indexOf(r.afterSlugs, r.newHeading)):
		return "", fragmentUnsafe // The new text is another heading's slug, and slugs win.
	}
	var next strings.Builder
	separators := separator.FindAllString(fragment, -1)
	for i, part := range parts {
		if i > 0 {
			next.WriteString(separators[i-1])
		}
		next.WriteString(part)
	}
	return next.String(), fragmentRewritten
}

var (
	wikilinkPartSeparator = regexp.MustCompile(`#`)
	markdownPartSeparator = regexp.MustCompile(`#|%23`)
)

// linkText is the new heading as a link writes it. Backticks inside a wikilink
// would open a code span and end the link; Obsidian ignores them in headings.
func (r headingRename) linkText(markdown bool) string {
	if markdown || !strings.Contains(r.newHeading, "`") {
		return r.newHeading
	}
	return strings.Join(strings.Fields(strings.ReplaceAll(r.newHeading, "`", " ")), " ")
}

func (r headingRename) resembles(fragment string) bool {
	fragment = markdownsyntax.NormalizeMarkdownHeadingFragment(fragment)
	return headingRenameDistanceAtMost(fragment, r.before[r.renamed].NormalizedText, 2) ||
		headingRenameDistanceAtMost(fragment, r.beforeSlugs[r.renamed], 2)
}

var (
	bareFragmentEscaper  = strings.NewReplacer("%", "%25", " ", "%20", "\t", "%09", "(", "%28", ")", "%29", "<", "%3C", ">", "%3E", "\\", "%5C", "`", "%60")
	angleFragmentEscaper = strings.NewReplacer("%", "%25", "<", "%3C", ">", "%3E", "\\", "%5C", "`", "%60")
)

func encodeHeadingFragment(text, authored string, angle bool) string {
	switch {
	case markdownsyntax.DecodeMarkdownPath(authored) != authored:
		return url.PathEscape(text)
	case angle:
		return angleFragmentEscaper.Replace(text)
	default:
		return bareFragmentEscaper.Replace(text)
	}
}

func indexOf(values []string, want string) int {
	for i, value := range values {
		if value == want {
			return i
		}
	}
	return -1
}

// links returns the links in one note that may open the renamed heading.
// elsewhere drops links already known to open another note, so a vault-wide scan
// keeps only a few. editable notes use Markdown syntax, which adds reference
// definitions and links shown in code.
func (r headingRename) links(source *notemeta.NoteLinkSource, editable bool, elsewhere func(noteformat.UnresolvedAuthoredLinkFact) bool) []headingLink {
	var links []headingLink
	add := func(fact noteformat.UnresolvedAuthoredLinkFact, inCode bool) {
		markdown := fact.Resolution != noteformat.LinkResolutionNoteReference
		if end := fact.TargetRange.EndByte; !markdown && strings.HasSuffix(fact.Fragment, `\`) && strings.HasPrefix(source.Content[end:], "|") {
			// In a table cell, `\|` separates the alias. The backslash is not heading text.
			fact.Fragment, fact.Target = strings.TrimSuffix(fact.Fragment, `\`), strings.TrimSuffix(fact.Target, `\`)
			fact.FragmentRange.Range.EndByte--
		}
		if fact.Resolution == noteformat.LinkResolutionURI {
			fact.Fragment = url.PathEscape(fact.Fragment) // HTML fragments arrive decoded.
		}
		anchor := fact.Fragment
		if markdown {
			anchor = markdownsyntax.DecodeMarkdownPath(anchor)
		}
		if anchor == "" || strings.HasPrefix(anchor, "^") {
			return
		}
		target := fact.TargetRange.StartByte
		angle := target > 0 && source.Content[target-1] == '<'
		next, outcome := r.rewrite(fact.Fragment, markdown, angle)
		if outcome == fragmentUnaffected || elsewhere(fact) {
			return
		}
		if outcome == fragmentRewritten && (!editable || !inCode && !safeToEdit(source, fact, next)) {
			outcome = fragmentUnsafe
		}
		links = append(links, headingLink{source: source, fact: fact, inCode: inCode, outcome: outcome, next: next})
	}
	for _, fact := range source.AuthoredLinks {
		add(fact, false)
	}
	if !editable {
		return links
	}
	protected := markdownsyntax.ProtectedSpans(source.Content)
	for _, link := range markdownsyntax.ScanMarkdownReferenceDefinitions(source.Content, nil) {
		add(headingLinkFact(link, 0), markdownsyntax.Contains(protected, link.RawSpan.Start))
	}
	for _, span := range protected {
		for _, link := range markdownsyntax.ScanCommentLinks(span.Text(source.Content)) {
			add(headingLinkFact(link, span.Start), true)
		}
	}
	return links
}

// safeToEdit reports whether replacing the fragment changes only the link. The
// link must read back with the new fragment. An edit inside a heading would
// rename that heading and break its own links, and an edit inside frontmatter
// must leave YAML that still holds the new link.
func safeToEdit(source *notemeta.NoteLinkSource, fact noteformat.UnresolvedAuthoredLinkFact, next string) bool {
	start, fragment := fact.RawRange.StartByte, fact.FragmentRange.Range
	raw := applyHeadingEdits(source.Content[start:fact.RawRange.EndByte], []headingEdit{{fragment.StartByte - start, fragment.EndByte - start, next}})
	links := append(markdownsyntax.ScanStructuredLinks(raw), markdownsyntax.ScanMarkdownReferenceDefinitions(raw, nil)...)
	if !slices.ContainsFunc(links, func(link markdownsyntax.StructuredLink) bool {
		return link.RawSpan.Start == 0 && link.RawSpan.End == len(raw) && strings.TrimSuffix(link.Fragment, `\`) == next
	}) {
		return false
	}
	for _, target := range source.FragmentTargets {
		if target.Kind == noteformat.FragmentTargetHeading && target.Range.Range.StartByte <= start && start < target.Range.Range.EndByte {
			return false
		}
	}
	_, _, bodyStart, ok := markdownsyntax.FrontmatterSpan(source.Content)
	if !ok || start >= bodyStart {
		return true
	}
	if _, err := markdownsyntax.ExtractFrontmatter(source.Content); err != nil {
		return true // Malformed already.
	}
	// The YAML must read the fragment literally: the same data as an edit that
	// needs no quoting, with the new text in its place.
	const plain = "RzmHeadingFragment"
	dataWith := func(text string) (string, error) {
		data, err := markdownsyntax.ExtractFrontmatter(applyHeadingEdits(source.Content, []headingEdit{{fragment.StartByte, fragment.EndByte, text}}))
		return fmt.Sprint(data), err
	}
	want, wantErr := dataWith(plain)
	got, gotErr := dataWith(next)
	return wantErr == nil && gotErr == nil && got == strings.ReplaceAll(want, plain, next)
}

// headingLinkFact is the projected form of a link the note projection omits.
func headingLinkFact(link markdownsyntax.StructuredLink, offset int) noteformat.UnresolvedAuthoredLinkFact {
	at := func(span markdownsyntax.Span) noteformat.SourceRange {
		return noteformat.SourceRange{StartByte: offset + span.Start, EndByte: offset + span.End}
	}
	resolution := noteformat.LinkResolutionRelativePath
	if link.Kind == markdownsyntax.StructuredLinkWikilink {
		resolution = noteformat.LinkResolutionNoteReference
	}
	fact := noteformat.UnresolvedAuthoredLinkFact{
		Resolution: resolution, ResolverInput: link.ResolverInput(),
		Target: link.Target, Path: link.Path, Fragment: link.Fragment,
		RawRange: at(link.RawSpan), TargetRange: at(link.TargetSpan),
		PathRange: noteformat.OptionalSourceRange{Present: true, Range: at(link.PathSpan)},
	}
	if link.FragmentSpan.Valid() {
		fact.FragmentRange = noteformat.OptionalSourceRange{Present: true, Range: at(link.FragmentSpan)}
	}
	return fact
}
