package application

import (
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/search"
	"github.com/atomicobject/rhizome/pkg/search/knowledge"
	"github.com/stretchr/testify/require"
)

func TestDedupeCanonicalSourcesMergesSameAnchorDespiteDifferingFQN(t *testing.T) {
	lexicalModule := search.RankedResult{
		Candidate: search.Candidate{
			SourceRef: search.SourceRef{
				Path:     "scripts/worker.py",
				Title:    "worker.py",
				Symbol:   "worker.py",
				Kind:     "module",
				AnchorID: "4ed44f583a9a",
			},
			Handle:   knowledge.AnchorHandle("4ed44f583a9a"),
			Owner:    knowledge.AnchorHandle("4ed44f583a9a"),
			Type:     "anchor",
			Evidence: []search.Evidence{{Type: "intel_fts_match", RawScore: 0.92, Source: "pkg/store"}},
		},
		FinalScore: 0.765,
	}
	rolledUpModule := search.RankedResult{
		Candidate: search.Candidate{
			SourceRef: search.SourceRef{
				Path:        "scripts/worker.py",
				Title:       "run_sync",
				Symbol:      "run_sync",
				FQN:         "worker.run_sync",
				Kind:        "module",
				Granularity: "module",
				ChunkIndex:  0,
				AnchorID:    "4ed44f583a9a",
			},
			Handle:   knowledge.CodeChunkHandle("4ed44f583a9a", "module", 0),
			Owner:    knowledge.AnchorHandle("4ed44f583a9a"),
			Type:     "code",
			Evidence: []search.Evidence{{Type: "code_vector_similarity", RawScore: 0.474, Source: "pkg/semantic"}},
		},
		FinalScore: 0.474,
	}

	got := DedupeCanonicalSources([]search.RankedResult{lexicalModule, rolledUpModule})
	require.Len(t, got, 1, "same module anchor must not appear twice even if one carries a rolled-up FQN")
	require.Equal(t, "4ed44f583a9a", got[0].AnchorID)
	require.Equal(t, 0.765, got[0].FinalScore)
	require.Equal(t, "worker.py", got[0].Symbol)
	require.Equal(t, "worker.py", got[0].Title)
	require.Empty(t, got[0].FQN, "merging a rolled-up module into a real module must keep empty FQN")
	require.True(t, hasEvidence(got[0].Evidence, "intel_fts_match"))
	require.True(t, hasEvidence(got[0].Evidence, "code_vector_similarity"))

	// Even when the rolled-up module ranks first, the real module's identity
	// metadata (Symbol, Title, empty FQN) wins when merging the same module anchor.
	reversed := DedupeCanonicalSources([]search.RankedResult{rolledUpModule, lexicalModule})
	require.Len(t, reversed, 1)
	require.Equal(t, "worker.py", reversed[0].Symbol)
	require.Equal(t, "worker.py", reversed[0].Title)
	require.Empty(t, reversed[0].FQN)

	aggregated := AggregateFacets([]search.Response{
		{Query: search.QuerySpec{Text: "anchor", Intent: search.IntentSearch}, Results: []search.RankedResult{lexicalModule}},
		{Query: search.QuerySpec{Text: "sync worker", Intent: search.IntentSearch}, Results: []search.RankedResult{rolledUpModule}},
	}, 10)
	require.Len(t, aggregated, 1, "multi-query facet aggregation must merge the same module anchor across lanes")
	require.Equal(t, "worker.py", aggregated[0].Symbol)
	require.Empty(t, aggregated[0].FQN)
}

func TestAggregateFacetsMergesRolledUpModuleWithItsUniqueSymbol(t *testing.T) {
	rolledModule := search.RankedResult{
		Candidate: search.Candidate{
			SourceRef: search.SourceRef{
				Path:        "scripts/worker.py",
				Title:       "run_sync",
				Symbol:      "run_sync",
				FQN:         "worker.run_sync",
				Kind:        "module",
				Granularity: "module",
				ChunkIndex:  0,
				AnchorID:    "mod-worker",
			},
			Handle:   knowledge.CodeChunkHandle("mod-worker", "module", 0),
			Owner:    knowledge.AnchorHandle("mod-worker"),
			Type:     "code",
			Evidence: []search.Evidence{{Type: "code_vector_similarity", RawScore: 0.72, Source: "pkg/semantic"}},
		},
		FinalScore: 0.72,
	}
	fnAnchor := search.RankedResult{
		Candidate: search.Candidate{
			SourceRef: search.SourceRef{
				Path:     "scripts/worker.py",
				Title:    "run_sync",
				Symbol:   "run_sync",
				FQN:      "worker.run_sync",
				Kind:     "function",
				AnchorID: "fn-run-sync",
			},
			Handle:   knowledge.AnchorHandle("fn-run-sync"),
			Owner:    knowledge.AnchorHandle("fn-run-sync"),
			Type:     "anchor",
			Evidence: []search.Evidence{{Type: "intel_fts_match", RawScore: 0.85, Source: "pkg/store"}},
		},
		FinalScore: 0.85,
	}

	forward := AggregateFacets([]search.Response{
		{Query: search.QuerySpec{Text: "sync worker", Intent: search.IntentSearch}, Results: []search.RankedResult{rolledModule}},
		{Query: search.QuerySpec{Text: "run_sync", Intent: search.IntentSearch}, Results: []search.RankedResult{fnAnchor}},
	}, 10)
	require.Len(t, forward, 1, "rolled-up module proxy and its concrete symbol must merge across facets")
	require.Equal(t, "fn-run-sync", forward[0].AnchorID)
	require.Equal(t, 0.85, forward[0].FinalScore)
	require.True(t, hasEvidence(forward[0].Evidence, "intel_fts_match"))
	require.True(t, hasEvidence(forward[0].Evidence, "code_vector_similarity"))
	queries := map[string]struct{}{}
	for _, ev := range forward[0].Evidence {
		if ev.Type == "query_match" {
			queries[ev.Details["query"]] = struct{}{}
		}
	}
	require.Len(t, queries, 2, "merged symbol must keep multi-query facet credit from both queries")

	reverse := AggregateFacets([]search.Response{
		{Query: search.QuerySpec{Text: "run_sync", Intent: search.IntentSearch}, Results: []search.RankedResult{fnAnchor}},
		{Query: search.QuerySpec{Text: "sync worker", Intent: search.IntentSearch}, Results: []search.RankedResult{rolledModule}},
	}, 10)
	require.Len(t, reverse, 1)
	require.Equal(t, forward[0].AnchorID, reverse[0].AnchorID)

	// When a real empty-FQN module hit also claims mod-worker, the rolled-up
	// module folds into the real module and stays separate from the function.
	realModule := search.RankedResult{
		Candidate: search.Candidate{
			SourceRef: search.SourceRef{Path: "scripts/worker.py", Title: "worker.py", Symbol: "worker.py", Kind: "module", AnchorID: "mod-worker"},
			Handle:    knowledge.AnchorHandle("mod-worker"),
			Owner:     knowledge.AnchorHandle("mod-worker"),
			Type:      "anchor",
			Evidence:  []search.Evidence{{Type: "intel_fts_match", RawScore: 0.76, Source: "pkg/store"}},
		},
		FinalScore: 0.76,
	}
	withRealModule := AggregateFacets([]search.Response{
		{Query: search.QuerySpec{Text: "anchor", Intent: search.IntentSearch}, Results: []search.RankedResult{realModule}},
		{Query: search.QuerySpec{Text: "sync worker", Intent: search.IntentSearch}, Results: []search.RankedResult{rolledModule}},
		{Query: search.QuerySpec{Text: "run_sync", Intent: search.IntentSearch}, Results: []search.RankedResult{fnAnchor}},
	}, 10)
	require.Len(t, withRealModule, 2)

	// When two facets roll different symbols onto the same module anchor, both
	// rolled-up hits stay on the module anchor key instead of emitting duplicate
	// rows for mod-worker.
	rolledOther := rolledModule
	rolledOther.Symbol = "helper"
	rolledOther.Title = "helper"
	rolledOther.FQN = "worker.helper"
	rolledOther.FinalScore = 0.60
	weakFn := fnAnchor
	weakFn.FinalScore = 0.50
	mixedRolled := AggregateFacets([]search.Response{
		{Query: search.QuerySpec{Text: "sync worker", Intent: search.IntentSearch}, Results: []search.RankedResult{rolledModule}},
		{Query: search.QuerySpec{Text: "helper", Intent: search.IntentSearch}, Results: []search.RankedResult{rolledOther, weakFn}},
	}, 10)
	require.Len(t, mixedRolled, 2)
	modCount := 0
	for _, r := range mixedRolled {
		if r.AnchorID == "mod-worker" {
			modCount++
			require.Empty(t, r.FQN, "multi-symbol merged module must clear single-symbol FQN")
			require.Equal(t, "worker.py", r.Symbol)
		}
	}
	require.Equal(t, 1, modCount, "same module anchor must not appear twice across facets with different rolled-up FQNs")

	canonicalized := CanonicalizeSources(mixedRolled)
	require.Len(t, canonicalized, 2, "downstream CanonicalizeSources must keep the multi-symbol module and concrete function separate")
}

func TestDedupeCanonicalSourcesPreservesDistinctSymbolsOwnersAndDocFileCitations(t *testing.T) {
	t.Run("distinct non-module anchors sharing an FQN stay distinct", func(t *testing.T) {
		overloadA := search.RankedResult{
			Candidate: search.Candidate{
				SourceRef: search.SourceRef{Path: "csharp/TaskService.cs", Symbol: "AddTask", FQN: "Demo.TaskService.AddTask", Kind: "method", AnchorID: "fn-add-a"},
				Handle:    knowledge.AnchorHandle("fn-add-a"),
				Owner:     knowledge.AnchorHandle("fn-add-a"),
				Type:      "anchor",
			},
			FinalScore: 0.75,
		}
		overloadB := search.RankedResult{
			Candidate: search.Candidate{
				SourceRef: search.SourceRef{Path: "csharp/TaskService.cs", Symbol: "AddTask", FQN: "Demo.TaskService.AddTask", Kind: "method", AnchorID: "fn-add-b"},
				Handle:    knowledge.AnchorHandle("fn-add-b"),
				Owner:     knowledge.AnchorHandle("fn-add-b"),
				Type:      "anchor",
			},
			FinalScore: 0.65,
		}
		got := DedupeCanonicalSources([]search.RankedResult{overloadA, overloadB})
		require.Len(t, got, 2, "FQN alone must not collapse distinct symbol anchors")
		require.NotEqual(t, CanonicalSourceIdentity(overloadA), CanonicalSourceIdentity(overloadB))
	})

	t.Run("distinct anchors without FQNs stay distinct", func(t *testing.T) {
		first := search.RankedResult{
			Candidate: search.Candidate{
				SourceRef: search.SourceRef{Path: "scripts/worker.py", Symbol: "worker.py", Kind: "module", AnchorID: "mod-worker"},
				Handle:    knowledge.AnchorHandle("mod-worker"),
				Owner:     knowledge.AnchorHandle("mod-worker"),
				Type:      "anchor",
			},
			FinalScore: 0.8,
		}
		second := search.RankedResult{
			Candidate: search.Candidate{
				SourceRef: search.SourceRef{Path: "scripts/worker.py", Symbol: "anon_helper", Kind: "function", AnchorID: "fn-anon"},
				Handle:    knowledge.AnchorHandle("fn-anon"),
				Owner:     knowledge.AnchorHandle("fn-anon"),
				Type:      "anchor",
			},
			FinalScore: 0.7,
		}
		got := DedupeCanonicalSources([]search.RankedResult{first, second})
		require.Len(t, got, 2)
		require.NotEqual(t, CanonicalSourceIdentity(first), CanonicalSourceIdentity(second))
	})

	t.Run("anchor hit and doc-only file citation stay distinct", func(t *testing.T) {
		moduleAnchor := search.RankedResult{
			Candidate: search.Candidate{
				SourceRef: search.SourceRef{Path: "scripts/worker.py", Symbol: "worker.py", Kind: "module", AnchorID: "mod-worker"},
				Handle:    knowledge.AnchorHandle("mod-worker"),
				Owner:     knowledge.AnchorHandle("mod-worker"),
				Type:      "anchor",
			},
			FinalScore: 0.8,
		}
		docFileCitation := search.RankedResult{
			Candidate: search.Candidate{
				SourceRef: search.SourceRef{Path: "scripts/worker.py", Title: "scripts/worker.py"},
				Handle:    knowledge.FileHandle("scripts/worker.py"),
				Owner:     knowledge.FileHandle("scripts/worker.py"),
				Type:      "file",
				Evidence:  []search.Evidence{{Type: "code_ref", RawScore: 1, Source: "doc_links"}},
			},
			FinalScore: 0.6,
		}
		got := DedupeCanonicalSources([]search.RankedResult{moduleAnchor, docFileCitation})
		require.Len(t, got, 2, "doc-only file citation has its own file owner distinct from an anchor hit")
		require.NotEqual(t, CanonicalSourceIdentity(moduleAnchor), CanonicalSourceIdentity(docFileCitation))
	})

	t.Run("handle and owner anchor identities merge when matching and stay distinct when different", func(t *testing.T) {
		byAnchorHandle := search.RankedResult{
			Candidate: search.Candidate{
				SourceRef: search.SourceRef{Path: "pkg/service.go", Kind: "function"},
				Handle:    knowledge.AnchorHandle("anchor-1"),
				Owner:     knowledge.AnchorHandle("anchor-1"),
				Type:      "anchor",
				Evidence:  []search.Evidence{{Type: "intel_fts_match", RawScore: 0.8}},
			},
			FinalScore: 0.8,
		}
		byCodeChunkHandle := search.RankedResult{
			Candidate: search.Candidate{
				SourceRef: search.SourceRef{Path: "pkg/service.go", FQN: "pkg.Run", Kind: "function"},
				Handle:    knowledge.CodeChunkHandle("anchor-1", "symbol", 0),
				Owner:     knowledge.AnchorHandle("anchor-1"),
				Type:      "code",
				Evidence:  []search.Evidence{{Type: "code_vector_similarity", RawScore: 0.6}},
			},
			FinalScore: 0.6,
		}
		differentOwner := search.RankedResult{
			Candidate: search.Candidate{
				SourceRef: search.SourceRef{Path: "pkg/service.go", FQN: "pkg.Run", Kind: "function"},
				Handle:    knowledge.AnchorHandle("anchor-2"),
				Owner:     knowledge.AnchorHandle("anchor-2"),
				Type:      "anchor",
			},
			FinalScore: 0.5,
		}

		got := DedupeCanonicalSources([]search.RankedResult{byAnchorHandle, byCodeChunkHandle, differentOwner})
		require.Len(t, got, 2)
		require.True(t, hasEvidence(got[0].Evidence, "intel_fts_match"))
		require.True(t, hasEvidence(got[0].Evidence, "code_vector_similarity"))
		require.Equal(t, knowledge.AnchorHandle("anchor-2"), got[1].Handle)
	})
}

func TestBuildAssessedAnswerKeepsDistinctAnchorIdentitiesSharingFQN(t *testing.T) {
	firstOverload := search.RankedResult{
		Candidate: search.Candidate{
			SourceRef: search.SourceRef{Path: "csharp/TaskService.cs", Symbol: "AddTask", FQN: "Demo.TaskService.AddTask", Kind: "method", AnchorID: "fn-add-a"},
			Handle:    knowledge.AnchorHandle("fn-add-a"),
			Owner:     knowledge.AnchorHandle("fn-add-a"),
			Type:      "anchor",
			Evidence: []search.Evidence{
				{Type: "intel_fts_match", RawScore: 0.9, Source: "pkg/store", Details: map[string]string{"snippet": "add task overload"}},
				{Type: "code_vector_similarity", RawScore: 0.8, Source: "pkg/semantic"},
				{Type: "query_specificity", RawScore: 0.9, Source: "queryframe", Details: map[string]string{"matched": "add,task", "support_score": "0.9"}},
			},
		},
		FinalScore: 0.95,
	}
	secondOverload := search.RankedResult{
		Candidate: search.Candidate{
			SourceRef: search.SourceRef{Path: "csharp/TaskService.cs", Symbol: "AddTask", FQN: "Demo.TaskService.AddTask", Kind: "method", AnchorID: "fn-add-b"},
			Handle:    knowledge.AnchorHandle("fn-add-b"),
			Owner:     knowledge.AnchorHandle("fn-add-b"),
			Type:      "anchor",
			Evidence:  []search.Evidence{{Type: "code_vector_similarity", RawScore: 0.5, Source: "pkg/semantic"}},
		},
		FinalScore: 0.55,
	}

	assessed := AssessQuery("add task", search.IntentSearch, []search.RankedResult{firstOverload, secondOverload})
	require.Len(t, assessed, 2)
	packet := BuildAssessedAnswerForFacets(search.IntentSearch, "add task", nil, TargetResolution{}, nil, AvailabilityComplete, assessed)
	require.Len(t, packet.MustRead, 1)
	require.Equal(t, resultIdentity(firstOverload), itemIdentity(packet.MustRead[0]))
	require.NotEqual(t, resultIdentity(firstOverload), resultIdentity(secondOverload))
	require.Equal(t, "high", packet.Confidence.Level)
}

func TestDedupeAndCanonicalizeMarkdownHeadingsPreserveBestScoreAndTypedMetadata(t *testing.T) {
	path := "notes/guides/Lamp.md"
	owner := knowledge.NoteHandle(path)
	authoredID := path + "#burner-39"
	catalogID := "cat-burner-39"
	parentID := "cat-lamp-root"

	bareLexical := search.RankedResult{
		Candidate: search.Candidate{
			SourceRef: search.SourceRef{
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
			Handle:   knowledge.Handle{Kind: knowledge.KindFile, ID: path, Fragments: []string{"doc", "sec-burner"}},
			Owner:    owner,
			Type:     "doc_section",
			Evidence: []search.Evidence{{Type: "intel_doc_match", RawScore: 0.92, Source: "pkg/store"}},
		},
		FinalScore: 1.40,
	}
	typedOnto := search.RankedResult{
		Candidate: search.Candidate{
			SourceRef: search.SourceRef{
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
			Handle:   knowledge.NodeChunkHandle(catalogID, path, "node_body", 0),
			Owner:    owner,
			Type:     "note",
			Evidence: []search.Evidence{{Type: "note_vector_similarity", RawScore: 0.72, Source: "pkg/semantic"}},
		},
		FinalScore: 0.95,
	}

	// Lexical first (higher score) + ontology second (richer metadata).
	forward := CanonicalizeSources([]search.RankedResult{bareLexical, typedOnto})
	require.Len(t, forward, 1)
	require.Equal(t, 1.40, forward[0].FinalScore, "must preserve strongest score")
	require.Equal(t, catalogID, forward[0].NodeID, "must upgrade to catalog NodeID")
	require.Equal(t, parentID, forward[0].ParentNodeID, "must preserve catalog ParentNodeID")
	require.Equal(t, "GuideSection", forward[0].NodeRef.TypeName, "must preserve typed section metadata")
	require.Equal(t, 0, forward[0].ChunkIndex, "must keep ontology chunk ordinal")
	require.True(t, hasEvidence(forward[0].Evidence, "intel_doc_match"))
	require.True(t, hasEvidence(forward[0].Evidence, "note_vector_similarity"))

	// Ontology first (lower score) + lexical second (higher score).
	reverse := CanonicalizeSources([]search.RankedResult{typedOnto, bareLexical})
	require.Len(t, reverse, 1)
	require.Equal(t, 1.40, reverse[0].FinalScore, "must preserve strongest score even when second hit scored higher")
	require.Equal(t, catalogID, reverse[0].NodeID)
	require.Equal(t, "GuideSection", reverse[0].NodeRef.TypeName)
	require.True(t, hasEvidence(reverse[0].Evidence, "intel_doc_match"))
	require.True(t, hasEvidence(reverse[0].Evidence, "note_vector_similarity"))

	// Cross-facet aggregation merges bare lexical in facet 1 with ontology heading in facet 2.
	aggregated := AggregateFacets([]search.Response{
		{Query: search.QuerySpec{Text: "burner", Intent: search.IntentSearch}, Results: []search.RankedResult{bareLexical}},
		{Query: search.QuerySpec{Text: "flame height", Intent: search.IntentSearch}, Results: []search.RankedResult{typedOnto}},
	}, 10)
	require.Len(t, aggregated, 1)
	require.Equal(t, 1.40, aggregated[0].FinalScore)
	require.Equal(t, catalogID, aggregated[0].NodeID)
	require.Equal(t, "GuideSection", aggregated[0].NodeRef.TypeName)
	require.True(t, hasEvidence(aggregated[0].Evidence, "intel_doc_match"))
	require.True(t, hasEvidence(aggregated[0].Evidence, "note_vector_similarity"))
}

func TestCanonicalizeSourcesPreservesDistinctHeadingOffsetsAndTypedRecords(t *testing.T) {
	path := "notes/DoubleWick.md"
	owner := knowledge.NoteHandle(path)
	firstWick := search.RankedResult{
		Candidate: search.Candidate{
			SourceRef: search.SourceRef{
				Path: path, Title: "Wick", Kind: "ontology_node", Granularity: "node_body", ChunkIndex: 0,
				NoteID: path, NodeID: "cat-wick-48", ParentNodeID: "cat-root",
				NodeRef: &ontology.NodeRef{NotePath: path, Fragment: "wick-48", NodeID: path + "#wick-48", TypeName: "_FallbackSection", Kind: ontology.NodeKindSection, StartByte: 48, EndByte: 85, Structural: "fp-48"},
			},
			Handle: knowledge.NodeChunkHandle("cat-wick-48", path, "node_body", 0),
			Owner:  owner,
			Type:   "note",
		},
		FinalScore: 1.2,
	}
	secondWick := search.RankedResult{
		Candidate: search.Candidate{
			SourceRef: search.SourceRef{
				Path: path, Title: "Wick", Kind: "ontology_node", Granularity: "node_body", ChunkIndex: 0,
				NoteID: path, NodeID: "cat-wick-85", ParentNodeID: "cat-root",
				NodeRef: &ontology.NodeRef{NotePath: path, Fragment: "wick-85", NodeID: path + "#wick-85", TypeName: "_FallbackSection", Kind: ontology.NodeKindSection, StartByte: 85, EndByte: 120, Structural: "fp-85"},
			},
			Handle: knowledge.NodeChunkHandle("cat-wick-85", path, "node_body", 0),
			Owner:  owner,
			Type:   "note",
		},
		FinalScore: 1.1,
	}

	got := CanonicalizeSources([]search.RankedResult{firstWick, secondWick})
	require.Len(t, got, 2, "same heading label at different byte locations must remain distinct")
	require.Equal(t, "cat-wick-48", got[0].NodeID)
	require.Equal(t, "cat-wick-85", got[1].NodeID)

	recA := search.RankedResult{
		Candidate: search.Candidate{
			SourceRef: search.SourceRef{
				Path: "data/items.yaml", Title: "Item A", Kind: "ontology_node", NoteID: "data/items.yaml", NodeID: "cat-rec-a",
				NodeRef: &ontology.NodeRef{NotePath: "data/items.yaml", Fragment: "record:a", NodeID: "record-v1-a", TypeName: "CatalogItem", Kind: ontology.NodeKindEmbedded, Structural: "fp-a"},
			},
			Handle: knowledge.NodeChunkHandle("cat-rec-a", "data/items.yaml", "node_body", 0),
			Owner:  knowledge.RecordOwnerHandle("cat-rec-a", "data/items.yaml"),
			Type:   "note",
		},
		FinalScore: 0.9,
	}
	recB := search.RankedResult{
		Candidate: search.Candidate{
			SourceRef: search.SourceRef{
				Path: "data/items.yaml", Title: "Item B", Kind: "ontology_node", NoteID: "data/items.yaml", NodeID: "cat-rec-b",
				NodeRef: &ontology.NodeRef{NotePath: "data/items.yaml", Fragment: "record:b", NodeID: "record-v1-b", TypeName: "CatalogItem", Kind: ontology.NodeKindEmbedded, Structural: "fp-b"},
			},
			Handle: knowledge.NodeChunkHandle("cat-rec-b", "data/items.yaml", "node_body", 0),
			Owner:  knowledge.RecordOwnerHandle("cat-rec-b", "data/items.yaml"),
			Type:   "note",
		},
		FinalScore: 0.8,
	}
	gotRecords := CanonicalizeSources([]search.RankedResult{recA, recB})
	require.Len(t, gotRecords, 2, "typed records in one host file must remain distinct")
}
