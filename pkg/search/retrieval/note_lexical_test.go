package retrieval

import (
	"context"
	"testing"

	"github.com/atomicobject/rhizome/pkg/search"
	"github.com/stretchr/testify/require"
)

func TestNoteLexicalRetriever_IgnoresDocTokens(t *testing.T) {
	ctx := context.Background()
	r := &NoteLexicalRetriever{
		PathSource: NotePathSourceFunc(func(context.Context) ([]string, error) {
			return []string{
				"docs/hubs/Search (Hub).MD",
				"docs/hubs/Vision + Operating Model (Hub).md",
			}, nil
		}),
	}

	results, err := r.Retrieve(ctx, search.QuerySpec{
		Text:   "search documentation",
		Limits: search.Limits{Total: 5},
	})
	require.NoError(t, err)
	require.NotEmpty(t, results)
	require.Equal(t, "docs/hubs/Search (Hub).MD", results[0].Path)
}

func TestNoteLexicalRetrieverMarksExactTitleWithoutClippingOtherEvidence(t *testing.T) {
	r := &NoteLexicalRetriever{PathSource: NotePathSourceFunc(func(context.Context) ([]string, error) {
		return []string{"docs/hubs/Search (Hub).md", "docs/hubs/Search Operations.md"}, nil
	})}
	results, err := r.Retrieve(context.Background(), search.QuerySpec{Text: "search (hub)", Limits: search.Limits{Total: 5}})
	require.NoError(t, err)
	require.Equal(t, "docs/hubs/Search (Hub).md", results[0].Path)
	types := map[string]bool{}
	for _, evidence := range results[0].Evidence {
		types[evidence.Type] = true
	}
	require.True(t, types["note_title_match"])
	require.True(t, types["note_title_exact"])
}

func TestNoteLexicalRetrieverUsesAuthoritativeCatalogTitle(t *testing.T) {
	r := &NoteLexicalRetriever{
		PathSource: NotePathSourceFunc(func(context.Context) ([]string, error) {
			return []string{"docs/specs/effort-note-frozen-section-inline-display.md", "docs/efforts/effort-note-frozen-section-inline-display.md"}, nil
		}),
		CatalogSource: NoteCatalogSourceFunc(func(context.Context) ([]NoteCatalogEntry, error) {
			return []NoteCatalogEntry{
				{Path: "docs/specs/effort-note-frozen-section-inline-display.md", Title: "Effort Note Frozen Section Rendering"},
				{Path: "docs/efforts/effort-note-frozen-section-inline-display.md", Title: "Implementation effort"},
			}, nil
		}),
	}
	results, err := r.Retrieve(context.Background(), search.QuerySpec{Text: "Effort Note Frozen Section Rendering", Limits: search.Limits{Total: 5}})
	require.NoError(t, err)
	require.Equal(t, "docs/specs/effort-note-frozen-section-inline-display.md", results[0].Path)
	require.True(t, hasEvidenceType(results[0].Evidence, "note_title_exact"))
}

func TestNoteLexicalPathPrefixIsLiteral(t *testing.T) {
	require.True(t, pathMatchesPrefix("docs/100%/a_b.md", []string{"docs/100%"}))
	require.False(t, pathMatchesPrefix("docs/100x/a-b.md", []string{"docs/100%"}))
	require.False(t, pathMatchesPrefix("Docs/100%/a_b.md", []string{"docs/100%"}))
	require.False(t, pathMatchesPrefix("docs/100-other/a_b.md", []string{"docs/100"}))
}

func TestNoteLexicalRetrieverUsesBoundedTypoFallbackOnlyForBroadIntent(t *testing.T) {
	r := &NoteLexicalRetriever{PathSource: NotePathSourceFunc(func(context.Context) ([]string, error) {
		return []string{"docs/hubs/Search.md", "docs/hubs/Embeddings.md"}, nil
	})}
	results, err := r.Retrieve(context.Background(), search.QuerySpec{Text: "serach", Intent: search.IntentSearch, Limits: search.Limits{Total: 5}})
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Equal(t, "docs/hubs/Search.md", results[0].Path)
	require.Equal(t, "typo_title_match", results[0].Evidence[0].Type)

	results, err = r.Retrieve(context.Background(), search.QuerySpec{Text: "serach", Intent: search.IntentGoToDef, Limits: search.Limits{Total: 5}})
	require.NoError(t, err)
	require.Empty(t, results)
}

func TestNoteLexicalRetrieverRejectsUnrelatedTypoMatches(t *testing.T) {
	for _, query := range []string{"semantic query", "query"} {
		t.Run(query, func(t *testing.T) {
			r := &NoteLexicalRetriever{PathSource: NotePathSourceFunc(func(context.Context) ([]string, error) {
				return []string{"notes/Every.md"}, nil
			})}
			results, err := r.Retrieve(context.Background(), search.QuerySpec{Text: query, Intent: search.IntentSearch})
			require.NoError(t, err)
			require.Empty(t, results)
		})
	}
}

func TestNoteLexicalRetrieverDoesNotCorrectOneWordOfMultiwordQuery(t *testing.T) {
	r := &NoteLexicalRetriever{PathSource: NotePathSourceFunc(func(context.Context) ([]string, error) {
		return []string{"notes/Search.md"}, nil
	})}
	results, err := r.Retrieve(context.Background(), search.QuerySpec{Text: "semantic serach", Intent: search.IntentSearch})
	require.NoError(t, err)
	require.Empty(t, results)
}

func TestNoteLexicalRetrieverRejectsStopwordSubstringsAndMatchesWholeConcepts(t *testing.T) {
	r := &NoteLexicalRetriever{PathSource: NotePathSourceFunc(func(context.Context) ([]string, error) {
		return []string{"docs/Show Theme.md", "docs/Search Operations.md", "docs/Research.md"}, nil
	})}
	results, err := r.Retrieve(context.Background(), search.QuerySpec{Text: "how does the search work", Limits: search.Limits{Total: 10}})
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Equal(t, "docs/Search Operations.md", results[0].Path)
}

func TestNoteLexicalRetrieverSharesQuotedCamelAndPluralConcepts(t *testing.T) {
	r := &NoteLexicalRetriever{PathSource: NotePathSourceFunc(func(context.Context) ([]string, error) {
		return []string{"docs/Search Services.md", "docs/Other.md"}, nil
	})}
	results, err := r.Retrieve(context.Background(), search.QuerySpec{Text: `"SearchService" documentation`, Limits: search.Limits{Total: 10}})
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Equal(t, "docs/Search Services.md", results[0].Path)
}

func TestNoteLexicalRetrieverDistinguishesSingleDigitTitles(t *testing.T) {
	r := &NoteLexicalRetriever{
		PathSource: NotePathSourceFunc(func(context.Context) ([]string, error) {
			return []string{
				"phases/phase-1.md",
				"phases/phase-2.md",
				"phases/phase-12.md",
				"phases/phase-20.md",
				"notes/note-2.md",
				"docs/document-2.md",
			}, nil
		}),
		CatalogSource: NoteCatalogSourceFunc(func(context.Context) ([]NoteCatalogEntry, error) {
			return []NoteCatalogEntry{
				{Path: "phases/phase-1.md", Title: "Phase 1 Scoping"},
				{Path: "phases/phase-2.md", Title: "Phase 2 Rollout"},
				{Path: "phases/phase-12.md", Title: "Phase 12 Archive"},
				{Path: "phases/phase-20.md", Title: "Phase 20 Review"},
				{Path: "notes/note-2.md", Title: "Note 2"},
				{Path: "docs/document-2.md", Title: "Document 2 Summary"},
			}, nil
		}),
	}

	results, err := r.Retrieve(context.Background(), search.QuerySpec{Text: "Phase 2", Limits: search.Limits{Total: 10}})
	require.NoError(t, err)
	require.Len(t, results, 4, "digit-only Note 2 must not match Phase 2")
	require.Equal(t, "phases/phase-2.md", results[0].Path)
	require.Equal(t, 1.0, results[0].Evidence[0].RawScore)
	for _, other := range results[1:] {
		require.Equal(t, 0.5, other.Evidence[0].RawScore)
	}

	doc2, err := r.Retrieve(context.Background(), search.QuerySpec{Text: "document 2", Limits: search.Limits{Total: 10}})
	require.NoError(t, err)
	require.Len(t, doc2, 1)
	require.Equal(t, "docs/document-2.md", doc2[0].Path)

	bare, err := r.Retrieve(context.Background(), search.QuerySpec{Text: "2", Limits: search.Limits{Total: 10}})
	require.NoError(t, err)
	require.Empty(t, bare)

	require.Equal(t, 1.0, tokenMatchScore([]string{"phase", "2"}, "Phase 2"))
	require.Equal(t, 0.5, tokenMatchScore([]string{"phase", "2"}, "Phase 12"))
	require.Equal(t, 0.5, tokenMatchScore([]string{"phase", "2"}, "Phase 20"))
	require.Equal(t, 0.0, tokenMatchScore([]string{"phase", "2"}, "Note 2"))
	require.Equal(t, 0.0, tokenMatchScore([]string{"plain", "text", "7"}, "n77"))

	typoRetriever := &NoteLexicalRetriever{
		PathSource: NotePathSourceFunc(func(context.Context) ([]string, error) {
			return []string{"sprints/sprint-1.md", "sprints/sprint-7.md"}, nil
		}),
		CatalogSource: NoteCatalogSourceFunc(func(context.Context) ([]NoteCatalogEntry, error) {
			return []NoteCatalogEntry{
				{Path: "sprints/sprint-1.md", Title: "Sprint 1"},
				{Path: "sprints/sprint-7.md", Title: "Sprint 7"},
			}, nil
		}),
	}
	typoResults, err := typoRetriever.Retrieve(context.Background(), search.QuerySpec{Text: "sprnt 7", Intent: search.IntentSearch, Limits: search.Limits{Total: 10}})
	require.NoError(t, err)
	require.Len(t, typoResults, 2)
	require.Equal(t, "sprints/sprint-7.md", typoResults[0].Path, "typo recovery keeps working with a single digit and ranks the matching digit first")
	require.Equal(t, "typo_title_match", typoResults[0].Evidence[0].Type)
}
