package markdownsyntax

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestScanStructuredLinksReportsExactComponentSpans(t *testing.T) {
	content := "💡 See [[Folder/Spec-0005#^SPEC-0005-US1|SPEC-0005]] and [SPEC-0005](../spec.md#^SPEC-0005-US1)."

	links := ScanStructuredLinks(content)
	require.Len(t, links, 2)

	assertStructuredLink(t, content, links[0], StructuredLink{
		Kind:     StructuredLinkWikilink,
		Target:   "Folder/Spec-0005#^SPEC-0005-US1",
		Path:     "Folder/Spec-0005",
		Fragment: "^SPEC-0005-US1",
		Display:  "SPEC-0005",
	})
	assertStructuredLink(t, content, links[1], StructuredLink{
		Kind:     StructuredLinkMarkdown,
		Target:   "../spec.md#^SPEC-0005-US1",
		Path:     "../spec.md",
		Fragment: "^SPEC-0005-US1",
		Display:  "SPEC-0005",
	})

	require.Equal(t, "[[Folder/Spec-0005#^SPEC-0005-US1|SPEC-0005]]", links[0].RawSpan.Text(content))
	require.Equal(t, "[SPEC-0005](../spec.md#^SPEC-0005-US1)", links[1].RawSpan.Text(content))
}

func TestScanStructuredLinksEmbedsAndSameNoteFragments(t *testing.T) {
	content := "![[Asset#section]] then ![alt](img.png) and [[#^block]]"

	links := ScanStructuredLinks(content)
	require.Len(t, links, 3)

	require.True(t, links[0].Embed)
	require.Equal(t, "![[Asset#section]]", links[0].RawSpan.Text(content))
	require.Equal(t, "Asset", links[0].PathSpan.Text(content))
	require.Equal(t, "section", links[0].FragmentSpan.Text(content))
	require.False(t, links[0].DisplaySpan.Valid())

	require.True(t, links[1].Embed)
	require.Equal(t, "![alt](img.png)", links[1].RawSpan.Text(content))
	require.Equal(t, "alt", links[1].DisplaySpan.Text(content))
	require.False(t, links[1].FragmentSpan.Valid())

	require.Equal(t, "", links[2].Path)
	require.True(t, links[2].PathSpan.Valid())
	require.Equal(t, "", links[2].PathSpan.Text(content))
	require.Equal(t, "^block", links[2].FragmentSpan.Text(content))
}

func TestScanStructuredLinksSkipsCodeAndExternalTargets(t *testing.T) {
	content := strings.Join([]string{
		"[[kept-wiki]] [kept-md](kept.md)",
		"`[[inline-wiki]] [inline-md](inline.md)`",
		"```markdown",
		"[[fenced-wiki]] [fenced-md](fenced.md)",
		"```",
		"~~~",
		"[[tilde-wiki]] [tilde-md](tilde.md)",
		"~~~",
		"[web](https://example.com) [mail](mailto:test@example.com)",
	}, "\n")

	links := ScanStructuredLinks(content)
	require.Len(t, links, 2)
	require.Equal(t, "kept-wiki", links[0].Target)
	require.Equal(t, "kept.md", links[1].Target)
}

func TestStructuredLinkComponentSpansSupportPreciseRewrite(t *testing.T) {
	content := "Prose SPEC-0005; [[old.md#old-fragment|SPEC-0005]]; [SPEC-0005](old.md#old-fragment)."
	links := ScanStructuredLinks(content)
	require.Len(t, links, 2)

	type replacement struct {
		span Span
		text string
	}
	var replacements []replacement
	for _, link := range links {
		replacements = append(replacements,
			replacement{span: link.PathSpan, text: "new.md"},
			replacement{span: link.FragmentSpan, text: "new-fragment"},
			replacement{span: link.DisplaySpan, text: "SPEC-0006"},
		)
	}
	sort.Slice(replacements, func(i, j int) bool { return replacements[i].span.Start > replacements[j].span.Start })
	for _, replacement := range replacements {
		content = content[:replacement.span.Start] + replacement.text + content[replacement.span.End:]
	}

	require.Equal(t, "Prose SPEC-0005; [[new.md#new-fragment|SPEC-0006]]; [SPEC-0006](new.md#new-fragment).", content)
}

func TestScanStructuredLinksSkipsEscapedOpenersAndEmbeds(t *testing.T) {
	content := `\[[literal wiki]] \![[literal embed]] \[literal md](no.md) \![literal image](no.png) \\[[real]]`

	links := ScanStructuredLinks(content)
	require.Len(t, links, 1)
	require.Equal(t, "real", links[0].Target)
	require.Equal(t, `[[real]]`, links[0].RawSpan.Text(content))
}

func TestScanWikilinksSkipsEscapedOpenersAndEmbeds(t *testing.T) {
	content := `\[[literal]] \![[literal embed]] \\[[real]]`

	links := ScanWikilinks(content, DefaultWikilinkOptions)
	require.Len(t, links, 1)
	require.Equal(t, "real", links[0].Target)
}

func TestScanWikilinksIgnoresEscapedClosingDelimiter(t *testing.T) {
	content := `[[target\]]suffix]]`

	links := ScanWikilinks(content, DefaultWikilinkOptions)
	require.Len(t, links, 1)
	require.Equal(t, `target\]]suffix`, links[0].Target)
	require.Equal(t, content, links[0].Raw)
}

func TestScanStructuredLinksParsesNestedAndEscapedMarkdownDelimiters(t *testing.T) {
	content := `[outer [inner] and escaped \]](folder/SPEC-0005_(draft).md#frag)`

	links := ScanStructuredLinks(content)
	require.Len(t, links, 1)
	require.Equal(t, `outer [inner] and escaped \]`, links[0].Display)
	require.Equal(t, "folder/SPEC-0005_(draft).md", links[0].Path)
	require.Equal(t, "frag", links[0].Fragment)
	require.Equal(t, content, links[0].RawSpan.Text(content))
}

func TestScanStructuredLinksIsolatesAngleDestinationAndTitle(t *testing.T) {
	content := `[SPEC-0005](<Folder/My Spec.md#details> "Readable title")`

	links := ScanStructuredLinks(content)
	require.Len(t, links, 1)
	require.Equal(t, "Folder/My Spec.md#details", links[0].Target)
	require.Equal(t, "Folder/My Spec.md", links[0].Path)
	require.Equal(t, "details", links[0].Fragment)
	require.Equal(t, "Folder/My Spec.md#details", links[0].TargetSpan.Text(content))
	require.Equal(t, content, links[0].RawSpan.Text(content))

	require.Equal(t, []string{"Folder/My Spec.md#details"}, ExtractMdLinks(content, DefaultMdLinkOptions))
}

func TestScanStructuredLinksMarkdownDestinations(t *testing.T) {
	type link struct {
		raw, target, path, fragment, display string
		embed                                bool
	}
	for _, tc := range []struct {
		name, content string
		want          []link
	}{
		{"spaces", `see [x](<../My Notes/A B.md>).`, []link{{raw: `[x](<../My Notes/A B.md>)`, target: "../My Notes/A B.md", path: "../My Notes/A B.md", display: "x"}}},
		{"heading", `[x](<A B.md#Part One>)`, []link{{raw: `[x](<A B.md#Part One>)`, target: "A B.md#Part One", path: "A B.md", fragment: "Part One", display: "x"}}},
		{"block", `[x](<A B.md#^b-1>)`, []link{{raw: `[x](<A B.md#^b-1>)`, target: "A B.md#^b-1", path: "A B.md", fragment: "^b-1", display: "x"}}},
		{"same note", `[x](<#Part One>)`, []link{{raw: `[x](<#Part One>)`, target: "#Part One", fragment: "Part One", display: "x"}}},
		{"encoded hash", `[x](<A%23B C.md#d>)`, []link{{raw: `[x](<A%23B C.md#d>)`, target: "A%23B C.md#d", path: "A%23B C.md", fragment: "d", display: "x"}}},
		{"double title", `[x](<A B.md> "T (1) \" > #2")`, []link{{raw: `[x](<A B.md> "T (1) \" > #2")`, target: "A B.md", path: "A B.md", display: "x"}}},
		{"single title", `[x]( <A B.md>   'T \' t' )`, []link{{raw: `[x]( <A B.md>   'T \' t' )`, target: "A B.md", path: "A B.md", display: "x"}}},
		{"paren title", `[x](<A B.md> (T))`, []link{{raw: `[x](<A B.md> (T))`, target: "A B.md", path: "A B.md", display: "x"}}},
		{"title on next line", "[x](<A B.md>\n\"T\")", []link{{raw: "[x](<A B.md>\n\"T\")", target: "A B.md", path: "A B.md", display: "x"}}},
		{"bare with title", `[x](a.md#h "T")`, []link{{raw: `[x](a.md#h "T")`, target: "a.md#h", path: "a.md", fragment: "h", display: "x"}}},
		{"parentheses", `[x](<A (draft).md>) [y](b_(1).md)`, []link{
			{raw: `[x](<A (draft).md>)`, target: "A (draft).md", path: "A (draft).md", display: "x"},
			{raw: `[y](b_(1).md)`, target: "b_(1).md", path: "b_(1).md", display: "y"},
		}},
		{"escapes stay authored", `[a \[b\]](<A\>B\(1\) C.md>)`, []link{{raw: `[a \[b\]](<A\>B\(1\) C.md>)`, target: `A\>B\(1\) C.md`, path: `A\>B\(1\) C.md`, display: `a \[b\]`}}},
		{"embed", `![alt](<My Image.png> "T")`, []link{{raw: `![alt](<My Image.png> "T")`, target: "My Image.png", path: "My Image.png", display: "alt", embed: true}}},
		{"escaped openers", `\[x](<A B.md>) \![x](<A B.md>)`, nil},
		{"title needs whitespace", `[x](<A B.md>"T") [y](<A B.md>'T') [z](<A B.md>(T))`, nil},
		{"code", "`[x](<A B.md>)`\n\n```\n[x](<A B.md>)\n```\n\n    [x](<A B.md>)\n", nil},
		{"external", `[a](<https://example.com/a b.md>) [b](<mailto:a@example.com>) [c](<//example.com/a b.md> "T")`, nil},
		{"empty", `[a](<>) [b](<  >)`, nil},
		{"unterminated", `[x](<A B.md)`, nil},
		{"trailing text", `[x](<A B.md> junk)`, nil},
		{"line breaks", "[a](<A\nB.md>) [b](<A\\\nB.md>) [c](<A\rB.md>) [d](<A\\\r\nB.md>)", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []link
			for _, l := range ScanStructuredLinks(tc.content) {
				require.Equal(t, l.Target, l.TargetSpan.Text(tc.content))
				require.Equal(t, l.Path, l.PathSpan.Text(tc.content))
				require.Equal(t, l.Fragment, l.FragmentSpan.Text(tc.content))
				require.Equal(t, l.Display, l.DisplaySpan.Text(tc.content))
				require.Equal(t, filepath.ToSlash(l.Target), l.ResolverInput())
				got = append(got, link{l.RawSpan.Text(tc.content), l.Target, l.Path, l.Fragment, l.Display, l.Embed})
			}
			require.Equal(t, tc.want, got)
		})
	}
}

func TestStructuredLinkResolverInputMatchesScanAllLinks(t *testing.T) {
	content := `[[Target|Label]] and [Spec](<Folder/My Spec.md#details> "Readable title")`
	links := ScanStructuredLinks(content)
	require.Len(t, links, 2)
	details := ScanAllLinks(content, DefaultWikilinkOptions, DefaultMdLinkOptions)
	require.Len(t, details, 2)
	for i, want := range []string{"Target", "Folder/My Spec.md#details"} {
		require.Equal(t, want, links[i].ResolverInput())
		require.Equal(t, want, details[i].Target)
	}
}

func TestScanStructuredLinksRequiresLegalFenceCloser(t *testing.T) {
	content := strings.Join([]string{
		"```markdown",
		"[[code-one]]",
		"```go",
		"[code-two](code.md)",
		"```",
		"[[live]] [live](live.md)",
	}, "\n")

	links := ScanStructuredLinks(content)
	require.Len(t, links, 2)
	require.Equal(t, "live", links[0].Target)
	require.Equal(t, "live.md", links[1].Target)
}

func TestScanStructuredLinksDoesNotRescanInsideWikilink(t *testing.T) {
	content := `[[note|[label](other.md)]] and [real](real.md)`

	links := ScanStructuredLinks(content)
	require.Len(t, links, 2)
	require.Equal(t, StructuredLinkWikilink, links[0].Kind)
	require.Equal(t, "note", links[0].Target)
	require.Equal(t, StructuredLinkMarkdown, links[1].Kind)
	require.Equal(t, "real.md", links[1].Target)
}

func TestScanStructuredLinksMalformedMarkdownFailsClosed(t *testing.T) {
	tests := []string{
		`[nested [label](x.md)`,
		`[label](folder/(broken.md)`,
		`[label](old.md "unterminated)`,
		`[label](<old.md)`,
	}
	for _, content := range tests {
		t.Run(content, func(t *testing.T) {
			require.Empty(t, ScanStructuredLinks(content))
		})
	}
}

func TestScanStructuredLinksMalformedLabelIsBoundedToItsLine(t *testing.T) {
	content := "[broken [nested](no.md)\n[real](yes.md)"

	links := ScanStructuredLinks(content)
	require.Len(t, links, 1)
	require.Equal(t, "yes.md", links[0].Target)
}

func TestScanStructuredLinksSkipsIndentedCodeBlocks(t *testing.T) {
	content := strings.Join([]string{
		"    [[four-space-wiki]] [four-space-md](four.md)",
		"\t[[tab-wiki]] [tab-md](tab.md)",
		"[[live-wiki]] [live-md](live.md)",
	}, "\n")

	links := ScanStructuredLinks(content)
	require.Len(t, links, 2)
	require.Equal(t, "live-wiki", links[0].Target)
	require.Equal(t, "live.md", links[1].Target)
}

func TestScanStructuredLinksMalformedProtectedWikiCannotSwallowLiveLink(t *testing.T) {
	content := "`[[malformed` then [[live]] and [live](live.md)"

	links := ScanStructuredLinks(content)
	require.Len(t, links, 2)
	require.Equal(t, "live", links[0].Target)
	require.Equal(t, "live.md", links[1].Target)
}

func TestScanStructuredLinksSkipsEveryURISchemeAndProtocolRelativeTarget(t *testing.T) {
	content := strings.Join([]string{
		"[https](https://example.com)", "[http](HTTP://EXAMPLE.COM)",
		"[mail](mailto:test@example.com)", "[tel](tel:+1234567890)",
		"[ftp](ftp://files.example.com)", "[file](file:///path/to/file)",
		"[data](data:text/plain,hi)", "[javascript](javascript:alert(1))",
		"[custom](vscode://file/test.md)", "[network](//example.com/test.md)",
		"[local](docs/local.md)", "[relative](./relative.md)",
		"[parent](../parent.md)", "[absolute](/absolute.md)",
		"[note](note.md)",
	}, " ")
	links := ScanStructuredLinks(content)
	got := make([]string, len(links))
	for i, link := range links {
		got[i] = link.Target
	}
	require.Equal(t, []string{"docs/local.md", "./relative.md", "../parent.md", "/absolute.md", "note.md"}, got)
}

func TestStructuredLinkSourceValidationRejectsForgedAndSameLengthStaleContent(t *testing.T) {
	content := "[[SPEC-0075]]"
	link := ScanStructuredLinks(content)[0]

	require.True(t, ValidateStructuredLinkSource(content, link))
	require.False(t, ValidateStructuredLinkSource("[[SPEC-9999]]", link))
	forged := link
	forged.Path = "SPEC-9999"
	require.False(t, ValidateStructuredLinkSource(content, forged))
}

func TestStructuredLinkScanValidationRejectsDroppedDuplicatedAndReorderedLinks(t *testing.T) {
	content := "[[one]] and [two](two.md)"
	links := ScanStructuredLinks(content)

	require.True(t, ValidateStructuredLinkScan(content, links))
	require.False(t, ValidateStructuredLinkScan(content, links[:1]))
	require.False(t, ValidateStructuredLinkScan(content, []StructuredLink{links[0], links[0]}))
	require.False(t, ValidateStructuredLinkScan(content, []StructuredLink{links[1], links[0]}))
}

func TestStructuredLinkSnapshotSealsEmptyScanAndStableSourceIdentity(t *testing.T) {
	content := "plain prose with no links"
	first := ScanStructuredLinkSnapshot(content)
	second := ScanStructuredLinkSnapshot(content)

	require.Empty(t, first.Links)
	require.NotEmpty(t, first.SourceFingerprint)
	require.Equal(t, first.SourceFingerprint, second.SourceFingerprint)
	validated, err := first.ValidatedSnapshot()
	require.NoError(t, err)
	require.Equal(t, first.SourceFingerprint, validated.SourceFingerprint)
	require.False(t, ValidateStructuredLinkScan(content, nil), "a bare empty slice cannot attest a completed scan")

	first.SourceFingerprint = "forged"
	_, err = first.ValidatedSnapshot()
	require.Error(t, err)

	nonEmpty := ScanStructuredLinkSnapshot("[[target]]")
	nonEmpty.Links[0].Target = "forged"
	_, err = nonEmpty.ValidatedSnapshot()
	require.Error(t, err)
}

func TestContainingSpanLookupHasLogarithmicBound(t *testing.T) {
	spans := make([]Span, 1<<14)
	for index := range spans {
		spans[index] = linkSpan(index*4, index*4+2)
	}

	span, found, steps := containingSpanLookup(spans, spans[len(spans)-1].Start)
	require.True(t, found)
	require.Equal(t, spans[len(spans)-1], span)
	require.LessOrEqual(t, steps, 15)
}

func TestScanStructuredLinksHandlesManyProtectedAndLiveSpans(t *testing.T) {
	var content strings.Builder
	const count = 2_000
	for index := 0; index < count; index++ {
		fmt.Fprintf(&content, "`[hidden-%d](hidden.md)` [live-%d](live-%d.md)\n", index, index, index)
	}

	snapshot := ScanStructuredLinkSnapshot(content.String())
	require.Len(t, snapshot.Links, count)
	require.NoError(t, snapshot.Validate())
}

func assertStructuredLink(t *testing.T, content string, got, want StructuredLink) {
	t.Helper()
	require.Equal(t, want.Kind, got.Kind)
	require.Equal(t, want.Target, got.Target)
	require.Equal(t, want.Path, got.Path)
	require.Equal(t, want.Fragment, got.Fragment)
	require.Equal(t, want.Display, got.Display)
	require.Equal(t, got.Target, got.TargetSpan.Text(content))
	require.Equal(t, got.Path, got.PathSpan.Text(content))
	require.Equal(t, got.Fragment, got.FragmentSpan.Text(content))
	require.Equal(t, got.Display, got.DisplaySpan.Text(content))
}

func TestScanStructuredLinksHandlesEscapedPipeInTables(t *testing.T) {
	t.Parallel()
	content := "| Guide | Status |\n| --- | --- |\n| [[Project Guide#Intro\\|label]] | kept |\n[[Project Guide#Intro\\|short]]\n#todo | [[Project Guide#Intro\\|tag]]\n## Next\n[[Note\\|heading]]\n\n> [!note]\n> | Guide | Status |\n> | --- | --- |\n> | [[Project Guide#Intro\\|callout]] | kept |\n\nProse [[Note\\|literal]]\n"
	links := ScanStructuredLinks(content)
	require.Len(t, links, 6)
	assertStructuredLink(t, content, links[0], StructuredLink{
		Kind:     StructuredLinkWikilink,
		Target:   "Project Guide#Intro",
		Path:     "Project Guide",
		Fragment: "Intro",
		Display:  "label",
	})
	assertStructuredLink(t, content, links[1], StructuredLink{
		Kind:     StructuredLinkWikilink,
		Target:   "Project Guide#Intro",
		Path:     "Project Guide",
		Fragment: "Intro",
		Display:  "short",
	})
	assertStructuredLink(t, content, links[2], StructuredLink{
		Kind:     StructuredLinkWikilink,
		Target:   "Project Guide#Intro",
		Path:     "Project Guide",
		Fragment: "Intro",
		Display:  "tag",
	})
	assertStructuredLink(t, content, links[3], StructuredLink{
		Kind:    StructuredLinkWikilink,
		Target:  `Note\`,
		Path:    `Note\`,
		Display: "heading",
	})
	assertStructuredLink(t, content, links[4], StructuredLink{
		Kind:     StructuredLinkWikilink,
		Target:   "Project Guide#Intro",
		Path:     "Project Guide",
		Fragment: "Intro",
		Display:  "callout",
	})
	assertStructuredLink(t, content, links[5], StructuredLink{
		Kind:    StructuredLinkWikilink,
		Target:  `Note\`,
		Path:    `Note\`,
		Display: "literal",
	})
}
