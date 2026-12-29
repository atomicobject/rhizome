package query

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDeclaredTypeAliasNeverBecomesAGraphQLType(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type RawTranscript @node(paths: ["raw/*.md"], declaredTypes: ["raw-transcript", "raw-file"]) { summary: String }
type RawAudio @node(paths: ["raw/*.md"], declaredTypes: ["raw-file"]) { summary: String }
`, map[string]string{
		"raw/a.md":   "---\ntype: raw-transcript\nsummary: resolved\n---\n",
		"raw/b.md":   "---\ntype: raw-file\nsummary: ambiguous\n---\n",
		"other/c.md": "---\ntype: raw-transcript\nsummary: no selector\n---\n",
	})
	for path, want := range map[string]string{"raw/a.md": "RawTranscript", "raw/b.md": "UntypedNote", "other/c.md": "UntypedNote"} {
		prepared, errs := Prepare(env.execSchema, `{ note(path: "`+path+`") { __typename } }`)
		require.Empty(t, errs)
		result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
		require.Empty(t, result.Errors)
		require.Equal(t, want, result.Data["note"].(map[string]any)["__typename"], path)
	}
}

func TestUnknownAndMismatchedDeclaredTypesStayUntypedAcrossSingleAndBatchReads(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type Product @node(paths: ["products/*.md"]) {
  sku: String
}
type RawTranscript @node(paths: ["raw/*.md"], declaredTypes: ["raw-transcript"]) {
  summary: String
}
type Other @node(default: true) {
  title: String!
  role: String
}
`, map[string]string{
		"loose/Alpha (2).md": "---\ntitle: Cy Ng\ntype: Nope\nrole: lead\n---\n",
		"loose/Alpha.md":     "---\ntitle: Plain Default\nrole: member\n---\n",
		"loose/explicit.md":  "---\ntitle: Explicit Default\ntype: Other\nrole: member\n---\n",
		"other/out.md":       "---\ntitle: Mismatched Product\ntype: Product\nsku: OUT-1\n---\n",
		"products/in.md":     "---\ntitle: Valid Product\ntype: product\nsku: IN-1\n---\n",
		"raw/a.md":           "---\ntitle: Valid Alias\ntype: raw-transcript\nsummary: ok\n---\n",
		"other/alias.md":     "---\ntitle: Mismatched Alias\ntype: raw-transcript\nsummary: nope\n---\n",
	})

	type expectation struct {
		path              string
		typename          string
		resolvedType      string
		refTypeName       any
		declaredType      any
		assessmentResType any
		untypedMatches    bool
		frontmatterType   any
	}
	cases := []expectation{
		{
			path: "loose/Alpha (2).md", typename: "UntypedNote", resolvedType: "", refTypeName: nil,
			declaredType: "Nope", assessmentResType: nil, untypedMatches: true, frontmatterType: "Nope",
		},
		{
			path: "loose/Alpha.md", typename: "Other", resolvedType: "Other", refTypeName: "Other",
			declaredType: nil, assessmentResType: "Other", untypedMatches: false, frontmatterType: nil,
		},
		{
			path: "loose/explicit.md", typename: "UntypedNote", resolvedType: "", refTypeName: nil,
			declaredType: "Other", assessmentResType: nil, untypedMatches: true, frontmatterType: "Other",
		},
		{
			path: "other/out.md", typename: "UntypedNote", resolvedType: "", refTypeName: nil,
			declaredType: "Product", assessmentResType: nil, untypedMatches: true, frontmatterType: "Product",
		},
		{
			path: "products/in.md", typename: "Product", resolvedType: "Product", refTypeName: "Product",
			declaredType: "product", assessmentResType: "Product", untypedMatches: false, frontmatterType: "product",
		},
		{
			path: "raw/a.md", typename: "RawTranscript", resolvedType: "RawTranscript", refTypeName: "RawTranscript",
			declaredType: "raw-transcript", assessmentResType: "RawTranscript", untypedMatches: false, frontmatterType: "raw-transcript",
		},
		{
			path: "other/alias.md", typename: "UntypedNote", resolvedType: "", refTypeName: nil,
			declaredType: "raw-transcript", assessmentResType: nil, untypedMatches: true, frontmatterType: "raw-transcript",
		},
	}

	deps := env.deps(nil)

	// 1. Single node(ref:), note(path:), and resolve(ref:) reads.
	for _, tc := range cases {
		prepared, errs := PrepareWithVariables(env.execSchema, `query($ref: String!) {
  node(ref: $ref) {
    __typename
    resolvedType
    ref { typeName }
    ... on UntypedNote { untypedTitle: title }
    ... on Other { role }
    ... on NoteNode { frontmatter }
    workspace { assessment { declaredType resolvedType } }
  }
  note(path: $ref) {
    __typename
    resolvedType
    ref { typeName }
    ... on UntypedNote { untypedTitle: title }
  }
  resolve(ref: $ref) {
    found
    resolvedType
    ref { typeName }
  }
}`, map[string]any{"ref": tc.path})
		require.Empty(t, errs, tc.path)
		res := Execute(context.Background(), deps, env.schema, prepared)
		require.Empty(t, res.Errors, tc.path)

		node := res.Data["node"].(map[string]any)
		require.Equal(t, tc.typename, node["__typename"], tc.path)
		require.Equal(t, tc.resolvedType, node["resolvedType"], tc.path)
		require.Equal(t, tc.refTypeName, node["ref"].(map[string]any)["typeName"], tc.path)
		if tc.untypedMatches {
			require.Contains(t, node, "untypedTitle", tc.path)
			require.NotContains(t, node, "role", tc.path)
		} else {
			require.NotContains(t, node, "untypedTitle", tc.path)
		}
		fm := node["frontmatter"].(map[string]any)
		if tc.frontmatterType == nil {
			require.NotContains(t, fm, "type", tc.path)
		} else {
			require.Equal(t, tc.frontmatterType, fm["type"], tc.path)
		}
		assessment := node["workspace"].(map[string]any)["assessment"].(map[string]any)
		require.Equal(t, tc.declaredType, assessment["declaredType"], tc.path)
		require.Equal(t, tc.assessmentResType, assessment["resolvedType"], tc.path)

		note := res.Data["note"].(map[string]any)
		require.Equal(t, tc.typename, note["__typename"], tc.path)
		require.Equal(t, tc.resolvedType, note["resolvedType"], tc.path)
		require.Equal(t, tc.refTypeName, note["ref"].(map[string]any)["typeName"], tc.path)
		if tc.untypedMatches {
			require.Contains(t, note, "untypedTitle", tc.path)
		} else {
			require.NotContains(t, note, "untypedTitle", tc.path)
		}

		resolved := res.Data["resolve"].(map[string]any)
		require.Equal(t, true, resolved["found"], tc.path)
		require.Equal(t, tc.resolvedType, resolved["resolvedType"], tc.path)
		require.Equal(t, tc.refTypeName, resolved["ref"].(map[string]any)["typeName"], tc.path)
	}

	// 2. Batch nodes(refs:) and multi-alias resolve(ref:) reads.
	allRefs := make([]string, len(cases))
	for i, tc := range cases {
		allRefs[i] = tc.path
	}
	batchNodesQ, errs := PrepareWithVariables(env.execSchema, `query($refs: [String!]!) {
  nodes(refs: $refs, first: 20) {
    items {
      ref { typeName }
      node {
        __typename
        resolvedType
        ... on UntypedNote { untypedTitle: title }
      }
    }
  }
}`, map[string]any{"refs": toAnySlice(allRefs)})
	require.Empty(t, errs)
	batchNodesRes := Execute(context.Background(), deps, env.schema, batchNodesQ)
	require.Empty(t, batchNodesRes.Errors)
	items := batchNodesRes.Data["nodes"].(map[string]any)["items"].([]any)
	require.Len(t, items, len(cases))
	for i, tc := range cases {
		item := items[i].(map[string]any)
		require.Equal(t, tc.refTypeName, item["ref"].(map[string]any)["typeName"], tc.path)
		node := item["node"].(map[string]any)
		require.Equal(t, tc.typename, node["__typename"], tc.path)
		require.Equal(t, tc.resolvedType, node["resolvedType"], tc.path)
		if tc.untypedMatches {
			require.Contains(t, node, "untypedTitle", tc.path)
		} else {
			require.NotContains(t, node, "untypedTitle", tc.path)
		}
	}

	multiResolveQ, multiResolveVars := buildMultiResolveQuery(allRefs, false)
	preparedMultiResolve, errs := PrepareWithVariables(env.execSchema, multiResolveQ, multiResolveVars)
	require.Empty(t, errs)
	multiResolveRes := Execute(context.Background(), deps, env.schema, preparedMultiResolve)
	require.Empty(t, multiResolveRes.Errors)
	for i, tc := range cases {
		got := multiResolveRes.Data[fmt.Sprintf("r%d", i)].(map[string]any)
		require.Equal(t, true, got["found"], tc.path)
		require.Equal(t, tc.resolvedType, got["resolvedType"], tc.path)
		require.Equal(t, tc.refTypeName, got["ref"].(map[string]any)["typeName"], tc.path)
	}
}
