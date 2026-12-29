package web

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/atomicobject/rhizome/pkg/app/agentapi"
	mcpapi "github.com/atomicobject/rhizome/pkg/app/mcp"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/stretchr/testify/require"
)

func TestMapSearchResponseOnlyPublishesSourceBackedSnippets(t *testing.T) {
	resp, err := (&Server{}).mapSearchResponse(t.Context(), agentapi.SemanticQueryResponse{
		Matches: []mcpapi.SemanticMatchPayload{
			{
				Type:    "note",
				Path:    "docs/spec.md",
				Title:   "Search contract",
				Heading: "Search contract",
				Preview: "Search contract",
			},
			{
				Type:        "code",
				Path:        "pkg/search/service.go",
				Title:       "Service.Search",
				Preview:     "func (s *Service) Search(ctx context.Context, spec QuerySpec)",
				ContentKind: "excerpt",
				StartLine:   81,
			},
			{
				Type:        "note",
				Path:        "docs/duplicate.md",
				Title:       "Duplicate",
				Preview:     "variant of docs/spec.md; read if needed",
				ContentKind: "stub",
			},
		},
	})
	require.NoError(t, err)

	require.Len(t, resp.Matches, 3)
	require.Equal(t, "unavailable", resp.Matches[0].SnippetStatus)
	require.Empty(t, resp.Matches[0].Snippet)
	require.Equal(t, "available", resp.Matches[1].SnippetStatus)
	require.Contains(t, resp.Matches[1].Snippet, "Service")
	require.Equal(t, 81, resp.Matches[1].StartLine)
	require.Equal(t, "unavailable", resp.Matches[2].SnippetStatus)
	require.Empty(t, resp.Matches[2].Snippet)
}

func TestMapSearchResponsePreservesCanonicalNoteTargets(t *testing.T) {
	ref := &ontology.NodeRef{NotePath: "docs/spec.md", Fragment: "requirements-1234", Kind: "structural"}
	resp, err := (&Server{}).mapSearchResponse(t.Context(), agentapi.SemanticQueryResponse{
		Matches: []mcpapi.SemanticMatchPayload{{
			Type:     "note",
			Path:     "docs/spec.md",
			NoteType: "TechnicalSpec",
			NodeRef:  ref,
		}},
	})
	require.NoError(t, err)

	require.Len(t, resp.Matches, 1)
	require.Equal(t, ref, resp.Matches[0].NodeRef)
	require.Equal(t, "TechnicalSpec", resp.Matches[0].NoteType)
}

func TestMapSearchResponseStopsOnCanceledContext(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := (&Server{}).mapSearchResponse(ctx, agentapi.SemanticQueryResponse{
		Matches: []mcpapi.SemanticMatchPayload{{
			Type: "note",
			Path: "reports/typed-report.html",
		}},
	})
	require.ErrorIs(t, err, context.Canceled)
}

func TestVisibleDisplaySnippetFiltersSupplementalAndBoundsUTF8(t *testing.T) {
	t.Parallel()

	regions := []noteformat.SearchRegionFact{
		{Origin: noteformat.SearchRegionDerived, Kind: noteformat.SearchRegionVisible, Text: "Quarterly report", MediaType: "text/html"},
		{Origin: noteformat.SearchRegionDerived, Kind: noteformat.SearchRegionSupplemental, Text: `const secret = "script";`, MediaType: "text/javascript"},
		{Origin: noteformat.SearchRegionDerived, Kind: noteformat.SearchRegionVisible, Text: "  Revenue   grew.\n", MediaType: "text/html"},
		{Origin: noteformat.SearchRegionDerived, Kind: noteformat.SearchRegionVisible, Text: "Open the interactive prototype", MediaType: "text/html"},
	}

	got, truncated := visibleDisplaySnippet(regions, "Quarterly report", "Quarterly report", displaySnippetMaxBytes)
	require.False(t, truncated)
	require.Equal(t, "Revenue grew. Open the interactive prototype", got)

	empty, truncated := visibleDisplaySnippet([]noteformat.SearchRegionFact{
		{Origin: noteformat.SearchRegionDerived, Kind: noteformat.SearchRegionSupplemental, Text: "console.log(1)", MediaType: "text/javascript"},
	}, "Script only", "", displaySnippetMaxBytes)
	require.False(t, truncated)
	require.Empty(t, empty)

	// Place a 3-byte ellipsis rune across the ellipsis-reserved cutoff with no spaces.
	longToken := strings.Repeat("a", displaySnippetMaxBytes-len(displaySnippetEllipsis)-1) + "…tail"
	bounded, truncated := visibleDisplaySnippet([]noteformat.SearchRegionFact{
		{Origin: noteformat.SearchRegionDerived, Kind: noteformat.SearchRegionVisible, Text: longToken, MediaType: "text/html"},
	}, "Long", "", displaySnippetMaxBytes)
	require.True(t, truncated)
	require.LessOrEqual(t, len(bounded), displaySnippetMaxBytes)
	require.True(t, utf8.ValidString(bounded))
	require.True(t, strings.HasSuffix(bounded, displaySnippetEllipsis))
	require.Equal(t, strings.Repeat("a", displaySnippetMaxBytes-len(displaySnippetEllipsis)-1)+displaySnippetEllipsis, bounded)
}
