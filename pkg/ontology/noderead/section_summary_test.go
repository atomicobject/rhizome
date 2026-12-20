package noderead

import (
	"context"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/stretchr/testify/require"
)

func TestSectionSummaryHydratesFromIndexAndPreview(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault, store, schema := buildFixture(t, `type ProductSpec @node(paths: ["specs/product.md"]) {
 abstract: Section @contains(level: H2, heading: "Summary") @display(role: SUMMARY)
 }`, "# Product\n\n## Summary\n\nFirst paragraph.\n\nSecond paragraph.\n")
	ref := ontology.NodeRef{NotePath: "specs/product.md", Kind: ontology.NodeKindNote}
	// A nil NoteReader makes any source projection fail: summary hydration must
	// use the persisted compact field row.
	scope := NewService(vault, nil, store, schema).NewScope(ScopeOptions{})
	records, err := scope.Hydrate(ctx, []ontology.NodeRef{ref}, HydrateOptions{Profile: HydrateSummary})
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.Equal(t, []string{"First paragraph. Second paragraph."}, records[0].InlineProps["abstract"])
	overlay := &ReadOverlay{SourceFormat: "markdown", UpdatedContentByPath: map[string]string{"specs/product.md": "# Product\n\n## Summary\n\nStaged prose.\n"}}
	scope = NewService(vault, nil, store, schema).NewScope(ScopeOptions{ReadOverlay: overlay})
	records, err = scope.Hydrate(ctx, []ontology.NodeRef{ref}, HydrateOptions{Profile: HydrateSummary})
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.Equal(t, []string{"Staged prose."}, records[0].InlineProps["abstract"])
}

func TestTitleRoleHydratesAsNoteTitleFromIndexAndPreview(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault, store, schema := buildFixture(t, `type ProductSpec @node(paths: ["specs/product.md"]) {
 headline: String @field(source: "headline") @display(role: TITLE)
 }`, "---\nheadline: Committed headline\n---\nBody.\n")
	ref := ontology.NodeRef{NotePath: "specs/product.md", Kind: ontology.NodeKindNote}
	// A nil NoteReader makes any source projection fail: the title must come
	// from the persisted field row.
	scope := NewService(vault, nil, store, schema).NewScope(ScopeOptions{})
	records, err := scope.Hydrate(ctx, []ontology.NodeRef{ref}, HydrateOptions{Profile: HydrateSummary})
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.Equal(t, "Committed headline", records[0].Title)
	overlay := &ReadOverlay{SourceFormat: "markdown", UpdatedContentByPath: map[string]string{"specs/product.md": "---\nheadline: Staged headline\n---\nBody.\n"}}
	scope = NewService(vault, nil, store, schema).NewScope(ScopeOptions{ReadOverlay: overlay})
	records, err = scope.Hydrate(ctx, []ontology.NodeRef{ref}, HydrateOptions{Profile: HydrateSummary})
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.Equal(t, "Staged headline", records[0].Title)
}
