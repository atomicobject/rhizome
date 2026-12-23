package schemadoc

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAdmissionGuideDescribesAdditionalCondition(t *testing.T) {
	schema := testCustomSchema(t, `type Assertion @node(paths:["assertions/**/*.md"]){title:String}
extend type Assertion @admit(matches:["products:alpha OR NOT has:products"])`)
	guide, err := RenderGuideMarkdown(schema, GuideOptions{Types: []string{"Assertion"}})
	require.NoError(t, err)
	require.Contains(t, guide, "admission: must additionally match at least one @admit expression: `products:alpha OR NOT has:products`")
	require.Contains(t, guide, "assertions/**/*.md")
}

func TestGuideListsDeclaredTypeAliases(t *testing.T) {
	schema := testCustomSchema(t, `type RawTranscript @node(paths:["raw/*.md"], declaredTypes:["raw-transcript"]){title:String}`)
	guide, err := RenderGuideMarkdown(schema, GuideOptions{Types: []string{"RawTranscript"}})
	require.NoError(t, err)
	require.Contains(t, guide, "set `type: RawTranscript`")
	require.Contains(t, guide, "also accepted as declared `type`: `raw-transcript`")
}

func TestGuideAuthorsTheTypeSpellingSelectorsRequire(t *testing.T) {
	for _, tc := range []struct{ name, selectors, admit, want string }{
		{"selector requires the alias", `matches:["sources/_raw AND type:raw-transcript"]`, "", "raw-transcript"},
		{"a path also selects", `paths:["raw/*.md"], matches:["type:raw-transcript"]`, "", "RawTranscript"},
		{"selector accepts either name", `matches:["type:RawTranscript OR type:raw-transcript"]`, "", "RawTranscript"},
		{"selector excludes the alias", `matches:["raw AND NOT type:raw-transcript"]`, "", "RawTranscript"},
		{"admission requires the alias", `paths:["raw/*.md"]`, `@admit(matches:["type:raw-transcript"])`, "raw-transcript"},
		{"admission narrows the selectors", `matches:["type:transcript OR type:raw-transcript"]`, `@admit(matches:["type:transcript"])`, "transcript"},
		{"selector ignores link brackets, YAML needs quotes", `matches:["type:Meeting"]`, "", `"[[Meeting]]"`},
		{"selector accepts either alias", `matches:["type:raw-transcript OR type:transcript"]`, "", "raw-transcript"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			schema := testCustomSchema(t, `type RawTranscript @node(`+tc.selectors+`, declaredTypes:["raw-transcript", "transcript", "[[Meeting]]"])`+tc.admit+` {title:String}`)
			guide, err := RenderGuideMarkdown(schema, GuideOptions{Types: []string{"RawTranscript"}})
			require.NoError(t, err)
			require.Contains(t, guide, "set `type: "+tc.want+"`")
			require.Contains(t, guide, "---\ntype: "+tc.want+"\n")
		})
	}
}
