package markdownsyntax

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMarkdownLinkValue(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]string{
		"[Ada](a.md)":                "a.md",
		" [Ada](../p/a.md#Role) ":    "../p/a.md#Role",
		"[Ada](<a b.md>)":            "a b.md",
		`[Ada](a.md "Ada L.")`:       "a.md",
		"[Ada [L.]](a.md)":           "a.md",
		"[Ada](a_(b).md)":            "a_(b).md",
		"[[a]]":                      "",
		"a.md":                       "",
		"see [Ada](a.md)":            "",
		"[Ada](a.md) (lead)":         "",
		"[Ada](a.md), [Bea](b.md)":   "",
		"![Ada](a.md)":               "",
		"[Ada](https://example.com)": "",
		"[Ada]":                      "",
		"":                           "",
	} {
		got, ok := MarkdownLinkValue(value)
		require.Equal(t, want, got, value)
		require.Equal(t, want != "", ok, value)
	}
}
