package structure

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Item fields, section fields, and the section properties that validation reads must agree.
func TestInlineFieldsEndAtTheirBrackets(t *testing.T) {
	for _, tc := range []struct {
		line   string
		values map[string][]string
	}{
		{"(a:: 1)", map[string][]string{"a": {"1"}}},
		{"[ a:: 1 ]", map[string][]string{"a": {"1"}}},
		{"(a:: 1) [b:: 2] then text", map[string][]string{"a": {"1"}, "b": {"2"}}},
		{"(a:: 1 b:: 2)", map[string][]string{"a": {"1"}, "b": {"2"}}},
		{"a:: 1 (b:: 2)", map[string][]string{"a": {"1"}, "b": {"2"}}},
		{"a:: 1 (see b:: 2) end", map[string][]string{"a": {"1"}, "b": {"2"}}},
		{"(a:: 1 (ish) [x])", map[string][]string{"a": {"1 (ish) [x]"}}},
		{"[a:: [[Note (old)]]]", map[string][]string{"a": {"[[Note (old)]]"}}},
		{"([a:: 1]) text", map[string][]string{"a": {"1"}}},
		{"a:: see (this) and [that]", map[string][]string{"a": {"see (this) and [that]"}}},
		{"a:: 1) and :(", map[string][]string{"a": {"1) and :("}}},
		{"(a:: )", map[string][]string{}},
		{"[a:: 1 :(] [b:: 2 :) x]", map[string][]string{"a": {"1 :("}, "b": {"2 :) x"}}},
		{"(a:: [Close ) here](x)) end", map[string][]string{"a": {"[Close ) here](x)"}}},
		{"(a:: 1 `)` more) end", map[string][]string{"a": {"1 `)` more"}}},
		{"Type `(` a:: 1 ) later", map[string][]string{"a": {"1 ) later"}}},
		{"(see [x) a:: 1", map[string][]string{"a": {"1"}}},
	} {
		t.Run(tc.line, func(t *testing.T) {
			all := []ByteRange{{Start: 0, End: len(tc.line)}}
			for _, spans := range [][]InlineFieldSpan{ScanSectionInlineFields(tc.line, all), ScanInlineFieldsInListOwnContent(tc.line, all)} {
				got := map[string][]string{}
				for _, span := range spans {
					got[span.Key] = append(got[span.Key], span.Value)
				}
				require.Equal(t, tc.values, got)
			}
			require.Equal(t, tc.values, SectionInlineProperties(tc.line))
		})
	}
}

func TestSectionInlinePropertiesKeepsWrappedValuesAroundBrackets(t *testing.T) {
	require.Equal(t, map[string][]string{"owner": {"Al", "Bo"}, "summary": {"A long value that wraps"}},
		SectionInlineProperties("(owner:: Al) summary:: A long value\nthat wraps (owner:: Bo)\n"))
	require.Equal(t, map[string][]string{"steps": {"one", "two", "three"}, "owner": {"Al"}},
		SectionInlineProperties("steps:: one\n\n(steps:: two) (owner:: Al) `count:: 99`\n\nsteps:: three\n"))
	require.Equal(t, map[string][]string{
		"summary": {"A long value that wraps"}, "owner": {"Al"}, "note": {"Uses (std::map) here and there"},
	}, SectionInlineProperties("summary:: A long value\nthat wraps (owner:: Al) loose text\nmore text\n\nnote:: Uses (std::map) here\nand there\n"))
	require.Equal(t, map[string][]string{"state": {"open"}, "owner": {"Sam"}},
		SectionInlineProperties("- Item\n\t[state:: open]\n\towner:: Sam\n"))
	require.Equal(t, map[string][]string{"state": {"open"}, "owner": {"Sam"}},
		SectionInlineProperties("(state:: open)\n    owner:: Sam\n"))
}

func TestHasUnpairedMark(t *testing.T) {
	for text, want := range map[string]bool{
		"plain": false, "(a) [b (c)]": false, "`(` code": false,
		"a (": true, ":)": true, "[a (]": true, "a ` b": true,
	} {
		require.Equal(t, want, HasUnpairedMark(text), text)
	}
}
