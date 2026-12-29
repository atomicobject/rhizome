package search

import (
	"context"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/search/knowledge"
	"github.com/stretchr/testify/require"
)

func TestCoalesceMarkdownHeadingCandidatesMergesLexicalAndOntologyInAnyOrder(t *testing.T) {
	path := "notes/guides/Lamp.md"
	owner := knowledge.NoteHandle(path)
	authoredID := path + "#burner-39"
	catalogID := "3e9381092c004a663707935d2c0ff1dbc065fde476fb396da5f2918607613adc"
	parentID := "9acc1581c546ef146fa9384753d45778acd540e970af37beba5740fa7c965d5f"

	bareLexical := Candidate{
		SourceRef: SourceRef{
			Path:       path,
			Title:      "Burner",
			ChunkIndex: 2,
			NoteID:     path,
			NodeID:     authoredID,
			NodeRef: &ontology.NodeRef{
				NotePath:  path,
				Fragment:  "burner-39",
				NodeID:    authoredID,
				Kind:      ontology.NodeKindSection,
				StartByte: 39,
				EndByte:   86,
			},
		},
		Handle: knowledge.Handle{Kind: knowledge.KindFile, ID: path, Fragments: []string{"doc", "sec-burner"}},
		Owner:  owner,
		Type:   "doc_section",
		Evidence: []Evidence{
			{Type: "intel_doc_match", RawScore: 0.88, Source: "pkg/store", Details: map[string]string{"snippet": "Brass burner controls flame height."}},
			{Type: "query_specificity", RawScore: 0.9, Source: "queryframe"},
		},
	}

	typedOnto := Candidate{
		SourceRef: SourceRef{
			Path:         path,
			Title:        "Burner",
			Heading:      "Burner",
			Breadcrumb:   "notes/guides/Lamp.md > GuideSection > Burner",
			Kind:         "ontology_node",
			Granularity:  "node_body",
			ChunkIndex:   0,
			NoteID:       path,
			NodeID:       catalogID,
			ParentNodeID: parentID,
			NodeRef: &ontology.NodeRef{
				NotePath:   path,
				Fragment:   "burner-39",
				NodeID:     authoredID,
				TypeName:   "GuideSection",
				Kind:       ontology.NodeKindSection,
				StartByte:  39,
				EndByte:    86,
				Structural: "fp-burner",
			},
		},
		Handle: knowledge.NodeChunkHandle(catalogID, path, "node_body", 0),
		Owner:  owner,
		Type:   "note",
		Evidence: []Evidence{
			{Type: "note_vector_similarity", RawScore: 0.72, Source: "pkg/semantic"},
			{Type: "query_specificity", RawScore: 0.5, Source: "queryframe"},
		},
	}

	orders := [][]Candidate{
		{bareLexical, typedOnto},
		{typedOnto, bareLexical},
	}
	var first Candidate
	for i, order := range orders {
		got := coalesceMarkdownHeadingCandidates(order)
		require.Len(t, got, 1, "order %d", i)
		merged := got[0]
		require.Equal(t, "note", merged.Type)
		require.Equal(t, "ontology_node", merged.Kind)
		require.Equal(t, catalogID, merged.NodeID)
		require.Equal(t, parentID, merged.ParentNodeID)
		require.Equal(t, 0, merged.ChunkIndex, "must keep ontology node chunk ordinal, not doc_section file index")
		require.NotNil(t, merged.NodeRef)
		require.Equal(t, "GuideSection", merged.NodeRef.TypeName)
		require.Equal(t, "fp-burner", merged.NodeRef.Structural)
		require.True(t, HasEvidence(merged.Evidence, "intel_doc_match"))
		require.True(t, HasEvidence(merged.Evidence, "note_vector_similarity"))
		var specScores []float64
		for _, ev := range merged.Evidence {
			if ev.Type == "query_specificity" {
				specScores = append(specScores, ev.RawScore)
			}
		}
		require.Equal(t, []float64{0.9}, specScores)
		if i == 0 {
			first = merged
		} else {
			require.Equal(t, first.NodeID, merged.NodeID)
			require.Equal(t, first.NodeRef, merged.NodeRef)
			require.Equal(t, first.Evidence, merged.Evidence)
		}
	}
}

func TestCoalesceMarkdownHeadingCandidatesSupportsEmbeddedHeadingsBlockIDsAndItemHeading(t *testing.T) {
	t.Run("heading-backed EMBEDDED node with block ID merges with bare doc_section", func(t *testing.T) {
		path := "notes/spec.md"
		owner := knowledge.NoteHandle(path)
		authoredID := path + "#^story-1"
		bare := Candidate{
			SourceRef: SourceRef{
				Path:   path,
				Title:  "Story 1",
				NoteID: path,
				NodeID: authoredID,
				NodeRef: &ontology.NodeRef{
					NotePath:  path,
					Fragment:  "^story-1",
					NodeID:    authoredID,
					Kind:      ontology.NodeKindSection,
					StartByte: 40,
					EndByte:   120,
				},
			},
			Handle:   knowledge.Handle{Kind: knowledge.KindFile, ID: path, Fragments: []string{"doc", "sec-1"}},
			Owner:    owner,
			Type:     "doc_section",
			Evidence: []Evidence{{Type: "intel_doc_match", RawScore: 0.8}},
		}
		embedded := Candidate{
			SourceRef: SourceRef{
				Path:         path,
				Title:        "Story 1",
				Kind:         "ontology_node",
				Granularity:  "node_body",
				ChunkIndex:   0,
				NoteID:       path,
				NodeID:       "catalog-story-1",
				ParentNodeID: "catalog-spec",
				NodeRef: &ontology.NodeRef{
					NotePath:   path,
					Fragment:   "^story-1",
					NodeID:     authoredID,
					TypeName:   "UserStory",
					Kind:       ontology.NodeKindEmbedded,
					StartByte:  40,
					EndByte:    120,
					Structural: "fp-story-1",
				},
			},
			Handle:   knowledge.NodeChunkHandle("catalog-story-1", path, "node_body", 0),
			Owner:    owner,
			Type:     "note",
			Evidence: []Evidence{{Type: "note_vector_similarity", RawScore: 0.7}},
		}
		got := coalesceMarkdownHeadingCandidates([]Candidate{bare, embedded})
		require.Len(t, got, 1)
		require.Equal(t, ontology.NodeKindEmbedded, got[0].NodeRef.Kind)
		require.Equal(t, "UserStory", got[0].NodeRef.TypeName)
		require.Equal(t, "catalog-story-1", got[0].NodeID)
	})

	t.Run("heading literally titled Item merges while embedded list item stays excluded", func(t *testing.T) {
		path := "notes/fees#2026.md"
		owner := knowledge.NoteHandle(path)
		authoredID := path + "#item-42"
		bare := Candidate{
			SourceRef: SourceRef{
				Path:   path,
				Title:  "Item",
				NoteID: path,
				NodeID: authoredID,
				NodeRef: &ontology.NodeRef{
					NotePath:  path,
					Fragment:  "item-42",
					NodeID:    authoredID,
					Kind:      ontology.NodeKindSection,
					StartByte: 42,
					EndByte:   80,
				},
			},
			Handle:   knowledge.Handle{Kind: knowledge.KindFile, ID: path, Fragments: []string{"doc", "sec-item"}},
			Owner:    owner,
			Type:     "doc_section",
			Evidence: []Evidence{{Type: "intel_doc_match", RawScore: 0.7}},
		}
		ontoSection := Candidate{
			SourceRef: SourceRef{
				Path:        path,
				Title:       "Item",
				Kind:        "ontology_node",
				Granularity: "node_body",
				ChunkIndex:  0,
				NoteID:      path,
				NodeID:      "catalog-item-sec",
				NodeRef: &ontology.NodeRef{
					NotePath:   path,
					Fragment:   "item-42",
					NodeID:     authoredID,
					TypeName:   "_FallbackSection",
					Kind:       ontology.NodeKindSection,
					StartByte:  42,
					EndByte:    80,
					Structural: "fp-item-sec",
				},
			},
			Handle:   knowledge.NodeChunkHandle("catalog-item-sec", path, "node_body", 0),
			Owner:    owner,
			Type:     "note",
			Evidence: []Evidence{{Type: "note_vector_similarity", RawScore: 0.6}},
		}
		require.Len(t, coalesceMarkdownHeadingCandidates([]Candidate{bare, ontoSection}), 1)

		// An EMBEDDED heading titled "Item" at the same byte span must also merge.
		embeddedHeadingItem := ontoSection
		embeddedHeadingItem.NodeID = "catalog-embedded-item-heading"
		embeddedHeadingItem.Handle = knowledge.NodeChunkHandle("catalog-embedded-item-heading", path, "node_body", 0)
		embeddedHeadingItem.NodeRef = &ontology.NodeRef{
			NotePath:   path,
			Fragment:   "item-42",
			NodeID:     authoredID,
			TypeName:   "EmbeddedItem",
			Kind:       ontology.NodeKindEmbedded,
			StartByte:  42,
			EndByte:    80,
			Structural: "fp-embedded-item-heading",
		}
		mergedEmbedded := coalesceMarkdownHeadingCandidates([]Candidate{bare, embeddedHeadingItem})
		require.Len(t, mergedEmbedded, 1)
		require.Equal(t, "catalog-embedded-item-heading", mergedEmbedded[0].NodeID)
		require.Equal(t, "EmbeddedItem", mergedEmbedded[0].NodeRef.TypeName)

		// An unanchored list item without a matching span must stay excluded.
		listItemNoSpan := Candidate{
			SourceRef: SourceRef{
				Path:        path,
				Title:       "List item",
				Kind:        "ontology_node",
				Granularity: "node_body",
				ChunkIndex:  0,
				NoteID:      path,
				NodeID:      "catalog-list-item",
				NodeRef: &ontology.NodeRef{
					NotePath:   path,
					Fragment:   "item-42",
					NodeID:     authoredID,
					TypeName:   "ActionItem",
					Kind:       ontology.NodeKindEmbedded,
					Structural: "fp-list",
				},
			},
			Handle: knowledge.NodeChunkHandle("catalog-list-item", path, "node_body", 0),
			Owner:  owner,
			Type:   "note",
		}
		require.False(t, SameMarkdownHeading(bare, listItemNoSpan))

		// A list item at a different byte span must also stay excluded.
		listItemDiffSpan := listItemNoSpan
		listItemDiffSpan.NodeRef = &ontology.NodeRef{
			NotePath:   path,
			Fragment:   "item-42",
			NodeID:     authoredID,
			TypeName:   "ActionItem",
			Kind:       ontology.NodeKindEmbedded,
			StartByte:  42,
			EndByte:    60,
			Structural: "fp-list-span",
		}
		require.False(t, SameMarkdownHeading(bare, listItemDiffSpan))
		require.Empty(t, MarkdownHeadingLocator(ontology.NodeRef{NotePath: path, Kind: ontology.NodeKindSection}))
	})
}

func TestCoalesceMarkdownHeadingCandidatesPreservesDistinctByteLocationsAndTypedRecords(t *testing.T) {
	path := "notes/DoubleWick.md"
	owner := knowledge.NoteHandle(path)
	wick1Bare := Candidate{
		SourceRef: SourceRef{
			Path: path, Title: "Wick", NoteID: path, NodeID: path + "#wick-48",
			NodeRef: &ontology.NodeRef{NotePath: path, Fragment: "wick-48", NodeID: path + "#wick-48", Kind: ontology.NodeKindSection, StartByte: 48, EndByte: 85},
		},
		Handle: knowledge.Handle{Kind: knowledge.KindFile, ID: path, Fragments: []string{"doc", "sec-1"}},
		Owner:  owner, Type: "doc_section",
	}
	wick1Onto := Candidate{
		SourceRef: SourceRef{
			Path: path, Title: "Wick", Kind: "ontology_node", NoteID: path, NodeID: "cat-wick-1",
			NodeRef: &ontology.NodeRef{NotePath: path, Fragment: "wick-48", NodeID: path + "#wick-48", TypeName: "_FallbackSection", Kind: ontology.NodeKindSection, StartByte: 48, EndByte: 85, Structural: "fp-1"},
		},
		Handle: knowledge.NodeChunkHandle("cat-wick-1", path, "node_body", 0),
		Owner:  owner, Type: "note",
	}
	wick2Bare := Candidate{
		SourceRef: SourceRef{
			Path: path, Title: "Wick", NoteID: path, NodeID: path + "#wick-85",
			NodeRef: &ontology.NodeRef{NotePath: path, Fragment: "wick-85", NodeID: path + "#wick-85", Kind: ontology.NodeKindSection, StartByte: 85, EndByte: 120},
		},
		Handle: knowledge.Handle{Kind: knowledge.KindFile, ID: path, Fragments: []string{"doc", "sec-2"}},
		Owner:  owner, Type: "doc_section",
	}
	wick2Onto := Candidate{
		SourceRef: SourceRef{
			Path: path, Title: "Wick", Kind: "ontology_node", NoteID: path, NodeID: "cat-wick-2",
			NodeRef: &ontology.NodeRef{NotePath: path, Fragment: "wick-85", NodeID: path + "#wick-85", TypeName: "_FallbackSection", Kind: ontology.NodeKindSection, StartByte: 85, EndByte: 120, Structural: "fp-2"},
		},
		Handle: knowledge.NodeChunkHandle("cat-wick-2", path, "node_body", 0),
		Owner:  owner, Type: "note",
	}

	got := coalesceMarkdownHeadingCandidates([]Candidate{wick1Bare, wick2Bare, wick1Onto, wick2Onto})
	require.Len(t, got, 2, "two headings with the same label at different byte offsets must remain distinct")
	ids := map[string]struct{}{}
	for _, c := range got {
		ids[c.NodeID] = struct{}{}
	}
	require.Contains(t, ids, "cat-wick-1")
	require.Contains(t, ids, "cat-wick-2")

	// Typed embedded records must never be treated as Markdown headings.
	recordA := Candidate{
		SourceRef: SourceRef{
			Path: "data/records.yaml", Title: "Record A", Kind: "ontology_node", NoteID: "data/records.yaml", NodeID: "cat-rec-a",
			NodeRef: &ontology.NodeRef{NotePath: "data/records.yaml", Fragment: "record:a", NodeID: "record-v1-a", TypeName: "CatalogItem", Kind: ontology.NodeKindEmbedded, Structural: "fp-a"},
		},
		Handle: knowledge.NodeChunkHandle("cat-rec-a", "data/records.yaml", "node_body", 0),
		Owner:  knowledge.RecordOwnerHandle("cat-rec-a", "data/records.yaml"),
		Type:   "note",
	}
	recordB := Candidate{
		SourceRef: SourceRef{
			Path: "data/records.yaml", Title: "Record B", Kind: "ontology_node", NoteID: "data/records.yaml", NodeID: "cat-rec-b",
			NodeRef: &ontology.NodeRef{NotePath: "data/records.yaml", Fragment: "record:b", NodeID: "record-v1-b", TypeName: "CatalogItem", Kind: ontology.NodeKindEmbedded, Structural: "fp-b"},
		},
		Handle: knowledge.NodeChunkHandle("cat-rec-b", "data/records.yaml", "node_body", 0),
		Owner:  knowledge.RecordOwnerHandle("cat-rec-b", "data/records.yaml"),
		Type:   "note",
	}
	require.False(t, IsOntologyHeadingCandidate(recordA))
	require.False(t, IsOntologyHeadingCandidate(recordB))
	require.Len(t, coalesceMarkdownHeadingCandidates([]Candidate{recordA, recordB}), 2)

	// Root-level Markdown notes whose filenames start with "record-v1-" must still deduplicate.
	rootRecordNamed := "record-v1-notes.md"
	rootOwner := knowledge.NoteHandle(rootRecordNamed)
	rootBare := Candidate{
		SourceRef: SourceRef{
			Path: rootRecordNamed, Title: "Wick", NoteID: rootRecordNamed, NodeID: rootRecordNamed + "#wick-10",
			NodeRef: &ontology.NodeRef{NotePath: rootRecordNamed, Fragment: "wick-10", NodeID: rootRecordNamed + "#wick-10", Kind: ontology.NodeKindSection, StartByte: 10, EndByte: 40},
		},
		Handle: knowledge.Handle{Kind: knowledge.KindFile, ID: rootRecordNamed, Fragments: []string{"doc", "sec-r"}},
		Owner:  rootOwner, Type: "doc_section",
	}
	rootOnto := Candidate{
		SourceRef: SourceRef{
			Path: rootRecordNamed, Title: "Wick", Kind: "ontology_node", NoteID: rootRecordNamed, NodeID: "cat-root-rec-name",
			NodeRef: &ontology.NodeRef{NotePath: rootRecordNamed, Fragment: "wick-10", NodeID: rootRecordNamed + "#wick-10", TypeName: "_FallbackSection", Kind: ontology.NodeKindSection, StartByte: 10, EndByte: 40, Structural: "fp-r"},
		},
		Handle: knowledge.NodeChunkHandle("cat-root-rec-name", rootRecordNamed, "node_body", 0),
		Owner:  rootOwner, Type: "note",
	}
	require.Len(t, coalesceMarkdownHeadingCandidates([]Candidate{rootBare, rootOnto}), 1)
}

func TestServiceSearchCoalescesMarkdownHeadingBeforeLimits(t *testing.T) {
	lanternPath := "notes/Lantern.md"
	candlePath := "notes/Candle.md"
	lanternOwner := knowledge.NoteHandle(lanternPath)
	candleOwner := knowledge.NoteHandle(candlePath)

	lex := staticRetriever{
		name: "intel_lexical",
		results: []Candidate{
			{
				SourceRef: SourceRef{
					Path: lanternPath, Title: "Wick", NoteID: lanternPath, NodeID: lanternPath + "#wick-42", ChunkIndex: 1,
					NodeRef: &ontology.NodeRef{NotePath: lanternPath, Fragment: "wick-42", NodeID: lanternPath + "#wick-42", Kind: ontology.NodeKindSection, StartByte: 42, EndByte: 80},
				},
				Handle:   knowledge.Handle{Kind: knowledge.KindFile, ID: lanternPath, Fragments: []string{"doc", "sec-wick"}},
				Owner:    lanternOwner,
				Type:     "doc_section",
				Evidence: []Evidence{{Type: "intel_doc_match", RawScore: 0.9}},
			},
			{
				SourceRef: SourceRef{
					Path: candlePath, Title: "Candle Wick", NoteID: candlePath, NodeID: candlePath + "#candle-wick-20", ChunkIndex: 0,
					NodeRef: &ontology.NodeRef{NotePath: candlePath, Fragment: "candle-wick-20", NodeID: candlePath + "#candle-wick-20", Kind: ontology.NodeKindSection, StartByte: 20, EndByte: 60},
				},
				Handle:   knowledge.Handle{Kind: knowledge.KindFile, ID: candlePath, Fragments: []string{"doc", "sec-candle"}},
				Owner:    candleOwner,
				Type:     "doc_section",
				Evidence: []Evidence{{Type: "intel_doc_match", RawScore: 0.6}},
			},
		},
	}
	vec := staticRetriever{
		name: "vector",
		results: []Candidate{
			{
				SourceRef: SourceRef{
					Path: lanternPath, Title: "Wick", Heading: "Wick", Kind: "ontology_node", Granularity: "node_body", ChunkIndex: 0,
					NoteID: lanternPath, NodeID: "cat-lantern-wick", ParentNodeID: "cat-lantern-root",
					NodeRef: &ontology.NodeRef{NotePath: lanternPath, Fragment: "wick-42", NodeID: lanternPath + "#wick-42", TypeName: "_FallbackSection", Kind: ontology.NodeKindSection, StartByte: 42, EndByte: 80, Structural: "fp-wick"},
				},
				Handle:   knowledge.NodeChunkHandle("cat-lantern-wick", lanternPath, "node_body", 0),
				Owner:    lanternOwner,
				Type:     "note",
				Evidence: []Evidence{{Type: "note_vector_similarity", RawScore: 0.85}},
			},
		},
	}

	ranker := &WeightedRanker{Weights: DefaultWeights(), MaxPerOwner: 3}
	svc := &Service{Retrievers: []Retriever{lex, vec}, Ranker: ranker, Scorer: ranker}

	resp, err := svc.Search(context.Background(), QuerySpec{Text: "wick", Limits: Limits{Total: 2}})
	require.NoError(t, err)
	require.Len(t, resp.Results, 2, "coalescing before Limits.Total must let Candle.md fit in top 2")
	require.Equal(t, lanternPath, resp.Results[0].Path)
	require.Equal(t, "cat-lantern-wick", resp.Results[0].NodeID)
	require.Equal(t, "cat-lantern-root", resp.Results[0].ParentNodeID)
	require.True(t, HasEvidence(resp.Results[0].Evidence, "intel_doc_match"))
	require.True(t, HasEvidence(resp.Results[0].Evidence, "note_vector_similarity"))
	require.Equal(t, candlePath, resp.Results[1].Path)
}
