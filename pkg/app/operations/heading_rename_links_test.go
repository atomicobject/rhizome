package operations

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/vault/health"
	"github.com/stretchr/testify/require"
)

// applyHeadingRename renames "Old part" in A.md and returns the notes on disk.
func applyHeadingRename(t *testing.T, notes map[string]string, newHeading string) (RenameHeadingResult, map[string]string) {
	t.Helper()
	root := t.TempDir()
	for path, body := range notes {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, path), []byte(body), 0o644))
	}
	result, err := RenameHeading(stubVault{path: root}, RenameHeadingParams{
		NoteMetadata: testkit.NoteMetadataIndexer(t), Path: "A.md", OldHeading: "Old part", NewHeading: newHeading, Apply: true,
	})
	require.NoError(t, err)
	after := map[string]string{}
	for path := range notes {
		body, err := os.ReadFile(filepath.Join(root, path))
		require.NoError(t, err)
		after[path] = string(body)
	}
	return result, after
}

func TestRenameHeadingRewritesLinksInTheAuthoredStyle(t *testing.T) {
	t.Parallel()
	const note = "# A\n\n## Old part\n\n### Child\n"
	for name, tc := range map[string]struct{ newHeading, link, want string }{
		"slug":                       {"New part", "[x](A.md#old-part)", "[x](A.md#new-part)"},
		"slug drops punctuation":     {"What's new?", "[x](A.md#old-part)", "[x](A.md#whats-new)"},
		"encoded slug":               {"Café au lait", "[x](A.md#old%2Dpart)", "[x](A.md#caf%C3%A9-au-lait)"},
		"percent-encoded text":       {"New (big) part", "[x](A.md#Old%20part)", "[x](A.md#New%20%28big%29%20part)"},
		"angle-bracket text":         {"New part", "[x](<A.md#Old part>)", "[x](<A.md#New part>)"},
		"title is kept":              {"New part", `[x](A.md#old-part "T")`, `[x](A.md#new-part "T")`},
		"nested Markdown":            {"New part", "[x](A.md#A#Old%20part)", "[x](A.md#A#New%20part)"},
		"encoded separator":          {"New part", "[x](A.md#A%23Old%20part)", "[x](A.md#A%23New%20part)"},
		"table cell alias":           {"New part", `| [[A#Old part\|x]] |`, `| [[A#New part\|x]] |`},
		"quoted frontmatter":         {"What's new: all", "---\nref: \"[[A#Old part]]\"\n---", "---\nref: \"[[A#What's new: all]]\"\n---"},
		"angle reference definition": {"New part", "[r]: <A.md#Old part> 'T'", "[r]: <A.md#New part> 'T'"},
		"YAML comment":               {"New part", "---\nx: 1 # [[A#Old part]]\n---", "---\nx: 1 # [[A#New part]]\n---"},
		"reference definition":       {"New part", "[x][r]\n\n[r]: A.md#old-part 'T'", "[x][r]\n\n[r]: A.md#new-part 'T'"},
		"nested wikilink":            {"New part", "[[A#A#Old part]]", "[[A#A#New part]]"},
		"renamed parent":             {"New part", "[[A#Old part#Child|c]]", "[[A#New part#Child|c]]"},
		"Obsidian punctuation":       {"New part", "[[A#Old: part]]", "[[A#New part]]"},
		"alias target":               {"New part", "[[The A#Old part]]", "[[The A#New part]]"},
		"backticks in a wikilink":    {"The `new` part", "[[A#Old part]]", "[[A#The new part]]"},
		"backticks in Markdown text": {"The `new` part", "[x](A.md#Old%20part)", "[x](A.md#The%20%60new%60%20part)"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result, after := applyHeadingRename(t, map[string]string{"A.md": "---\naliases: [The A]\n---\n" + note, "B.md": tc.link + "\n"}, tc.newHeading)
			require.Equal(t, tc.want+"\n", after["B.md"])
			require.Equal(t, 1, result.Rewritten)
			require.Empty(t, result.Skipped)
			require.Empty(t, result.Message)
		})
	}
}

func TestRenameHeadingRewritesMarkdownLinksBySource(t *testing.T) {
	t.Parallel()
	_, after := applyHeadingRename(t, map[string]string{
		"A.md":       "# A\n\n[self](#old-part)\n\n## Old part\n",
		"dir/B.md":   "[up](../A.md#old-part) [own](#old-part) [sibling](A.md#old-part)\n\n## Old part\n",
		"dir/A.md":   "## Old part\n",
		"repeats.md": "[1](A.md#old-part) [2](A.md#old-part), [[A.md#Old part]]\n",
	}, "New part")
	require.Equal(t, map[string]string{
		"A.md":       "# A\n\n[self](#new-part)\n\n## New part\n",
		"dir/B.md":   "[up](../A.md#new-part) [own](#old-part) [sibling](A.md#old-part)\n\n## Old part\n",
		"dir/A.md":   "## Old part\n",
		"repeats.md": "[1](A.md#new-part) [2](A.md#new-part), [[A.md#New part]]\n",
	}, after)
}

func TestRenameHeadingKeepsLinksToHeadingsSharingASlug(t *testing.T) {
	t.Parallel()
	const links = "[first](A.md#old-part) [second](A.md#old-part-1) [new](A.md#new-part)\n"
	for name, tc := range map[string]struct{ note, want string }{
		// The renamed heading held #old-part, so the other one takes it over.
		"renamed first": {
			"## Old part\n\n## Old part!\n\n## New part?\n",
			"[first](A.md#new-part) [second](A.md#old-part) [new](A.md#new-part-1)\n",
		},
		"renamed second": {
			"## Old part!\n\n## Old part\n\n## New part?\n",
			"[first](A.md#old-part) [second](A.md#new-part) [new](A.md#new-part-1)\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result, after := applyHeadingRename(t, map[string]string{"A.md": tc.note, "B.md": links}, "New part")
			require.Equal(t, tc.want, after["B.md"])
			require.Empty(t, result.Skipped)
		})
	}
}

func TestRenameHeadingReportsEveryLinkLeftBroken(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ file, body, newHeading, reason string }{
		"Markdown link in code":       {"B.md", "\n`[x](A.md#old-part)`\n", "New part", "code_block"},
		"definition in code":          {"B.md", "```\n[r]: A.md#old-part\n```\n", "New part", "code_block"},
		"link in another heading":     {"B.md", "\n## [x](A.md#old-part)\n\n[c](#xamdold-part)\n", "New part", "unsafe_rewrite_range"},
		"escape in a YAML string":     {"B.md", "---\nref: \"[[A#Old part]]\"\nfolder: 'C:\\temp'\n---\n", `C:\temp`, "unsafe_rewrite_range"},
		"quote ends a YAML string":    {"B.md", "---\nref: \"[[A#Old part]]\"\n---\n", `A "quote"`, "unsafe_rewrite_range"},
		"reads as a block ID":         {"B.md", "\n[[A#Old part]]\n", "`^1.2.3`", "unsafe_rewrite_range"},
		"escapes the closing bracket": {"B.md", "\n[[A#Old part]]\n", `C:\`, "unsafe_rewrite_range"},
		"HTML note":                   {"B.html", "<p>\n<a href=\"A.md#old-part\">x</a></p>\n", "New part", "unsafe_rewrite_range"},
		"new heading has no slug":     {"B.md", "\n[x](A.md#old-part)\n", "🎉", "unsafe_rewrite_range"},
		"slug in a wikilink":          {"B.md", "\n[[A#old-part]]\n", "New part", "ambiguous_target"},
		"unknown parent":              {"B.md", "\n[[A#Gone#Old part]]\n", "New part", "ambiguous_target"},
		"near-match Markdown slug":    {"B.md", "\n[x](A.md#old-prt)\n", "New part", "ambiguous_target"},
		"near-match wikilink text":    {"B.md", "\n[[A#Old prt]]\n", "New part", "ambiguous_target"},
		"near-match inside a chain":   {"B.md", "\n[[A#A#Old prt]]\n", "New part", "ambiguous_target"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result, after := applyHeadingRename(t, map[string]string{"A.md": "# A\n\n## Old part\n", tc.file: tc.body}, tc.newHeading)
			require.Equal(t, tc.body, after[tc.file])
			require.Len(t, result.Skipped, 1)
			require.Equal(t, "heading_rename_skipped", result.Skipped[0].Code)
			require.Equal(t, tc.reason, result.Skipped[0].Reason)
			require.Equal(t, tc.file, result.Skipped[0].SourceNote)
			require.Equal(t, 2, result.Skipped[0].Line)
			require.Empty(t, result.Message)
		})
	}
}

func TestRenameHeadingLeavesOtherHeadingsAlone(t *testing.T) {
	t.Parallel()
	// Each fragment resembles the renamed heading but opens another one.
	const links = "[a](A.md#old-part-2) [[A#Old parts]] [b](https://example.com/A.md#old-part) [[A#^old-part]] [[A]]\n"
	result, after := applyHeadingRename(t, map[string]string{"A.md": "## Old part\n\n## Old part 2\n\n## Old parts\n\ntext ^old-part\n", "B.md": links}, "New part")
	require.Equal(t, links, after["B.md"])
	require.Empty(t, result.Skipped)
	require.Equal(t, "no inbound heading references remain", result.Message)
}

func TestRenameHeadingReportsOnlyHTMLLinksThatOpenTheHeading(t *testing.T) {
	t.Parallel()
	// Web links and a link to the heading titled "Old%20part" open something else.
	result, _ := applyHeadingRename(t, map[string]string{
		"A.md":     "## Old part\n\n## Old%20part\n",
		"B.html":   "<p><a href=\"https://example.com/A.md#old-part\">x</a> <a href=\"//example.com/A.md#old-part\">x</a> <a href=\"A.md#Old%2520part\">x</a>\n<a href=\"A.md#Old%20part\">x</a></p>\n",
		"web.html": "<head><base href=\"https://example.com/\"></head><p><a href=\"A.md#old-part\">x</a></p>\n",
	}, "New part")
	require.Equal(t, 1, result.MatchedReferences)
	require.Len(t, result.Skipped, 1)
	require.Equal(t, "B.html", result.Skipped[0].SourceNote)
	require.Equal(t, 2, result.Skipped[0].Line)
}

func TestRenameHeadingReadsNestedAndBlockFragmentsAsValidationDoes(t *testing.T) {
	t.Parallel()
	// "Parent#Old part" is two headings, not the one titled "Parent Old part".
	const links = "[[A#Parent#Child]] [x](A.md#Parent#Child) [y](A.md#%5Eold-part)\n"
	result, after := applyHeadingRename(t, map[string]string{"A.md": "# Parent\n\n## Child\n\n## Old part\n\n## Parent Old part\n\ntext ^old-part\n", "B.md": links + "[[A#Parent#Old part]]\n"}, "New part")
	require.Equal(t, links+"[[A#Parent#New part]]\n", after["B.md"])
	require.Equal(t, 1, result.MatchedReferences)
	require.Empty(t, result.Skipped)
}

func TestRenameHeadingReportsTextThatOpensAnotherSlug(t *testing.T) {
	t.Parallel()
	// A slug wins over heading text, so #getting-started opens the first heading.
	const links = "[x](A.md#Old%20part) [y](A.md#old-part) [[A#Old part]]\n"
	result, after := applyHeadingRename(t, map[string]string{"A.md": "## Getting started\n\n## Old part\n", "B.md": links}, "getting-started")
	require.Equal(t, "[x](A.md#Old%20part) [y](A.md#getting-started-1) [[A#getting-started]]\n", after["B.md"])
	require.Len(t, result.Skipped, 1)
	require.Equal(t, "unsafe_rewrite_range", result.Skipped[0].Reason)
}

func TestRenameHeadingReportsLinksTheNewHeadingTakesOver(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ note, link, newHeading string }{
		"repeated slug": {"## Overview\n\n## Old part\n\n## Overview\n", "[x](A.md#overview-1)", "Overview 1"},
		"exact text":    {"## Plan B\n\n## Old part\n", "[[A#Plan: B]]", "Plan: B"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result, after := applyHeadingRename(t, map[string]string{"A.md": tc.note, "B.md": tc.link}, tc.newHeading)
			require.Equal(t, tc.link, after["B.md"])
			require.Len(t, result.Skipped, 1)
			require.Equal(t, "unsafe_rewrite_range", result.Skipped[0].Reason)
			require.Empty(t, result.Message)
		})
	}
}

func TestRenameHeadingKeepsEscapedYAMLQuotesValid(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	const source = "---\nref: \"[[A#Old \\\"part\\\"]]\"\n---\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "A.md"), []byte("## Old \"part\"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "B.md"), []byte(source), 0o644))
	result, err := RenameHeading(stubVault{path: root}, RenameHeadingParams{
		NoteMetadata: testkit.NoteMetadataIndexer(t), Path: "A.md", OldHeading: `Old "part"`, NewHeading: `New "part"`, Apply: true,
	})
	require.NoError(t, err)
	require.Len(t, result.Skipped, 1)
	require.Equal(t, "unsafe_rewrite_range", result.Skipped[0].Reason)
	got, err := os.ReadFile(filepath.Join(root, "B.md"))
	require.NoError(t, err)
	require.Equal(t, source, string(got))
}

func TestRenameHeadingFindsEveryHeadingALinkCanName(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ before, want string }{
		"closing hashes":              {"## Old part ##\n", "## New part ##\n"},
		"closing hashes and block ID": {"## Old part ## ^id\n", "## New part ## ^id\n"},
		"nonbreaking space":           {"## \u00a0Old part\n", "## \u00a0New part\n"},
		"indented, wide marker":       {"  ##   Old part\r\n", "  ##   New part\r\n"},
		"underlined":                  {"Old part\n--------\n", "New part\n--------\n"},
		"frontmatter comment":         {"---\n# Old part\nx: 1\n---\n\n## Old part\n", "---\n# Old part\nx: 1\n---\n\n## New part\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, after := applyHeadingRename(t, map[string]string{"A.md": tc.before, "B.md": "[[A#Old part]]\n"}, "New part")
			require.Equal(t, map[string]string{"A.md": tc.want, "B.md": "[[A#New part]]\n"}, after)
			require.True(t, health.NoteHasFragment(after["A.md"], "New part"))
		})
	}
}

func TestRenameHeadingRefusesTextThatIsNoLongerThatHeading(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	const before = "Old part\n--------\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "A.md"), []byte(before), 0o644))
	_, err := RenameHeading(stubVault{path: root}, RenameHeadingParams{
		NoteMetadata: testkit.NoteMetadataIndexer(t), Path: "A.md", OldHeading: "Old part", NewHeading: "1. Intro", Apply: true,
	})
	require.ErrorContains(t, err, "does not read back")
	got, err := os.ReadFile(filepath.Join(root, "A.md"))
	require.NoError(t, err)
	require.Equal(t, before, string(got))
}
