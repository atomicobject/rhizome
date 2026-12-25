package operations

import (
	"net/url"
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
	fragmentUnsafe   // names the heading, but no fragment can name the new one
	fragmentNearMiss // names no heading, but resembles the renamed one
)

// headingLink is an authored link with a heading fragment, before its target
// note is known.
type headingLink struct {
	source  notemeta.NoteLinkSource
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
			case slug != r.renamed && next == r.beforeSlugs[slug]:
				return "", fragmentUnaffected
			case next == "" || indexOf(r.afterSlugs, next) != slug:
				return "", fragmentUnsafe
			}
			return encode(next), fragmentRewritten
		}
	}

	// A nested fragment (`Parent#Child`) names one heading per part. Heading
	// text can itself hold a hash, so the whole fragment is tried first.
	parts := []string{fragment}
	if r.before.find(decode(fragment)) < 0 {
		parts = strings.Split(fragment, "#")
	}
	names, broken, near := false, false, false
	for i, part := range parts {
		text := decode(part)
		if strings.TrimSpace(text) == "" {
			continue
		}
		switch r.before.find(text) {
		case r.renamed:
			names = true
			parts[i] = encode(r.linkText(markdown))
		case -1:
			broken = true
			near = near || r.resembles(text)
		}
	}
	switch {
	case broken && (names || near):
		return "", fragmentNearMiss
	case !names || broken:
		return "", fragmentUnaffected
	case r.after.find(r.linkText(markdown)) != r.renamed:
		return "", fragmentUnsafe
	}
	return strings.Join(parts, "#"), fragmentRewritten
}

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

// links returns the links in one note whose fragment the rename affects.
// Target notes are not resolved yet. editable notes use Markdown syntax, which
// adds reference definitions and links shown in code.
func (r headingRename) links(source notemeta.NoteLinkSource, editable bool) []headingLink {
	var links []headingLink
	add := func(fact noteformat.UnresolvedAuthoredLinkFact, inCode bool) {
		if fact.Fragment == "" || strings.HasPrefix(fact.Fragment, "^") {
			return
		}
		target := fact.TargetRange.StartByte
		angle := target > 0 && source.Content[target-1] == '<'
		next, outcome := r.rewrite(fact.Fragment, fact.Resolution != noteformat.LinkResolutionNoteReference, angle)
		if outcome == fragmentUnaffected {
			return
		}
		if !editable && outcome == fragmentRewritten {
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
	for _, link := range markdownsyntax.ScanMarkdownReferenceDefinitions(source.Content) {
		add(headingLinkFact(link, 0), false)
	}
	for _, span := range markdownsyntax.ProtectedSpans(source.Content) {
		for _, link := range markdownsyntax.ScanCommentLinks(span.Text(source.Content)) {
			add(headingLinkFact(link, span.Start), true)
		}
	}
	return links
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
