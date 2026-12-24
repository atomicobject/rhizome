package markdownsyntax

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSplitMarkdownTarget(t *testing.T) {
	for _, tc := range []struct{ target, path, fragment string }{
		{"note.md", "note.md", ""},
		{"Folder/My Spec.md#Part One", "Folder/My Spec.md", "Part One"},
		{" Folder/My Spec.md ", " Folder/My Spec.md ", ""},
		{"A%23B.md#c%20d", "A#B.md", "c d"},
		{`Folder\My Spec.md`, `Folder\My Spec.md`, ""},
		{"", "", ""},

		{"<Folder/My Spec.md>", "Folder/My Spec.md", ""},
		{"<Folder/My Spec.md#Part One>", "Folder/My Spec.md", "Part One"},
		{"<A%23B C.md#^b%201>", "A#B C.md", "^b 1"},
		{"<#Part One>", "", "Part One"},
		{` <My Spec.md>  "T #2 > (x)" `, "My Spec.md", ""},
		{`<My Spec.md#a> 'T'`, "My Spec.md", "a"},
		{`<My Spec.md> (T)`, "My Spec.md", ""},
		{`<Folder\My Spec.md>`, `Folder\My Spec.md`, ""},
		{`<A\>B.md>`, `A\>B.md`, ""},
		{"<https://example.com/a.md>", "https://example.com/a.md", ""},

		{"<unterminated.md", "<unterminated.md", ""},
		{"<>", "<>", ""},
		{"<  >", "<  >", ""},
		{"<a.md> junk", "<a.md> junk", ""},
		{`<a.md>"T"`, `<a.md>"T"`, ""},
		{`<a.md> "T" junk`, `<a.md> "T" junk`, ""},
		{`<a.md> "T`, `<a.md> "T`, ""},
		{"<a.md> (T", "<a.md> (T", ""},
		{"<a.md>) x", "<a.md>) x", ""},
		{"<literal>.md", "<literal>.md", ""},
		{"a <b>.md", "a <b>.md", ""},
		{"<a\\\nb.md>", "<a\\\nb.md>", ""},
	} {
		t.Run(tc.target, func(t *testing.T) {
			path, fragment := SplitMarkdownTarget(tc.target)
			require.Equal(t, tc.path, path)
			require.Equal(t, tc.fragment, fragment)
		})
	}
}
