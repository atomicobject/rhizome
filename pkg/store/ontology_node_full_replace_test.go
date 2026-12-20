//go:build fts5

package store

import (
	"fmt"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/stretchr/testify/require"
)

func ontologyRebuildStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(currentSchemaTestDBPath(t, "rebuild.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	return store
}

func TestApplyOntologyDeltaFullRebuildReconcilesCatalogAndSemanticOwners(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	store := ontologyRebuildStore(t)
	removed := readmodel.NodeRow{NodeID: "removed", NotePath: "removed.md", NodeRefJSON: "{}", NodeKind: "NOTE"}
	orphan := readmodel.NodeRow{NodeID: "orphan", NotePath: "orphan.md", NodeRefJSON: "{}", NodeKind: "NOTE"}
	require.NoError(t, store.ReplaceOntologyNodes(ctx, []string{removed.NotePath, orphan.NotePath}, []readmodel.NodeRow{removed, orphan}))
	kept := seedOntologyNodeSemanticRows(t, store)
	var ownerID, chunkID int64
	require.NoError(t, store.db.QueryRowContext(ctx, "SELECT owner_row_id, id FROM intel_chunks WHERE chunk_id = 'node-chunk'").Scan(&ownerID, &chunkID))
	for _, node := range []readmodel.NodeRow{removed, orphan} {
		require.NoError(t, store.ReplaceIntelChunks(ctx, []string{node.NodeID}, []codeanchor.IntelChunk{
			{ChunkID: node.NodeID, OwnerID: node.NodeID, OwnerType: "ontology_node", Granularity: "node_body", ContentHash: "old"},
			{ChunkID: node.NodeID + "-no-state", OwnerID: node.NodeID, OwnerType: "ontology_node", Ord: 1, Granularity: "node_body", ContentHash: "extra"},
		}))
		require.NoError(t, store.UpsertEmbeddings(ctx, map[string]embeddings.Embedding{node.NodeID: {0, 1, 0}}))
		require.NoError(t, store.UpsertOntologyNodeEmbeddingStates(ctx, []codeanchor.IntelOntologyNodeEmbeddingState{{
			ChunkID: node.NodeID, NodeID: node.NodeID, NotePath: node.NotePath, NodeKind: node.NodeKind, ChunkGranularity: "node_body", ChunkTextHash: "old",
		}}))
	}
	require.NoError(t, store.ReplaceOntologyNodeReadModelPreservingSemantic(ctx, readmodel.NodeReadModel{NotePaths: []string{orphan.NotePath}}))
	require.Equal(t, [3]int{5, 3, 3}, ontologyNodeSemanticRowCounts(t, store))

	publish := func(version string, full bool) {
		t.Helper()
		kept.Title = version
		require.NoError(t, store.ApplyOntologyDelta(ctx, OntologyDelta{
			FullRebuild: full,
			Assessments: []OntologyNoteAssessmentRow{{NotePath: version + ".md", AssessmentJSON: "{}"}},
			Edges:       []OntologyEdgeRow{{SrcPath: kept.NotePath, RelationName: "links", DstPath: version + ".md"}},
			ReadModels: []readmodel.NodeReadModel{{
				FullReplace: full, NotePaths: []string{kept.NotePath}, Nodes: []readmodel.NodeRow{kept},
				FieldValues:       []readmodel.FieldValueRow{{NodeID: kept.NodeID, NotePath: kept.NotePath, TypeName: kept.TypeName, FieldName: "status", ValueText: version, ValueNorm: version, ValueKind: "string"}},
				LinkDependencies:  []readmodel.LinkDependencyRow{{SourceNotePath: kept.NotePath, NodeID: kept.NodeID, FieldName: "links", TargetInputNorm: version}},
				RecordSearchTexts: []readmodel.RecordSearchText{{NodeID: kept.NodeID, NotePath: kept.NotePath, Body: version}},
			}},
		}))
	}
	publish("before", false)
	// Only the orphaned sidecar identifies this chunk as stale.
	_, err := store.db.ExecContext(ctx, `UPDATE intel_chunks SET owner_id = ?, owner_row_id = ?, ord = 2 WHERE chunk_id = ?`, kept.NodeID, ownerID, orphan.NodeID)
	require.NoError(t, err)
	publish("after", true)
	require.Equal(t, [3]int{1, 1, 1}, ontologyNodeSemanticRowCounts(t, store))
	var gotOwner, gotChunk, nodeID int64
	require.NoError(t, store.db.QueryRowContext(ctx, `SELECT c.owner_row_id, c.id, n.id FROM intel_chunks c
		JOIN ontology_nodes n ON n.node_id = c.owner_id WHERE c.chunk_id = 'node-chunk'`).Scan(&gotOwner, &gotChunk, &nodeID))
	require.Equal(t, ownerID, gotOwner)
	require.Equal(t, ownerID, nodeID)
	require.Equal(t, chunkID, gotChunk)
	vectors, err := store.EmbeddingsByChunkIDs(ctx, []string{"node-chunk", removed.NodeID, orphan.NodeID})
	require.NoError(t, err)
	require.Equal(t, map[string]embeddings.Embedding{"node-chunk": {1, 0, 0}}, vectors)
	for query, want := range map[string]string{
		"SELECT group_concat(title) FROM ontology_nodes":                                     "after",
		"SELECT group_concat(value_text) FROM ontology_node_field_values":                    "after",
		"SELECT group_concat(target_input_norm) FROM ontology_node_field_value_dependencies": "after",
		"SELECT group_concat(body) FROM intel_fts WHERE item_type = 'ontology_record'":       "after",
		"SELECT group_concat(note_path) FROM ontology_note_assessments":                      "after.md",
		"SELECT group_concat(dst_path) FROM ontology_edges":                                  "after.md",
		"SELECT group_concat(chunk_text_hash) FROM ontology_node_embedding_state":            "chunk-hash",
	} {
		var got string
		require.NoError(t, store.db.QueryRowContext(ctx, query).Scan(&got), query)
		require.Equal(t, want, got, query)
	}
}

func TestOntologyEmptyFullReplacement(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		apply    func(*Store) error
		preserve bool
	}{
		{"schema removed", func(s *Store) error { return s.ApplyOntologyDelta(t.Context(), OntologyDelta{FullRebuild: true}) }, false},
		{"empty model", func(s *Store) error {
			return s.ReplaceOntologyNodeReadModel(t.Context(), readmodel.NodeReadModel{FullReplace: true})
		}, false},
		{"validation schema removed", func(s *Store) error {
			return s.ApplyOntologyDeltaPreservingSemantic(t.Context(), OntologyDelta{FullRebuild: true})
		}, true},
		{"validation empty model", func(s *Store) error {
			return s.ReplaceOntologyNodeReadModelPreservingSemantic(t.Context(), readmodel.NodeReadModel{FullReplace: true})
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := ontologyRebuildStore(t)
			seedOntologyNodeSemanticRows(t, store)
			require.NoError(t, tc.apply(store))
			count, err := store.OntologyNodeCount(t.Context())
			require.NoError(t, err)
			require.Zero(t, count)
			want := [3]int{}
			if tc.preserve {
				want = [3]int{1, 1, 1}
			}
			require.Equal(t, want, ontologyNodeSemanticRowCounts(t, store))
		})
	}
}

func TestOntologyFullReplaceBatchesStaleNodes(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	store := ontologyRebuildStore(t)
	kept := seedOntologyNodeSemanticRows(t, store)
	nodes := []readmodel.NodeRow{kept}
	for i := range 1203 {
		id := fmt.Sprintf("node-%d", i)
		nodes = append(nodes, readmodel.NodeRow{NodeID: id, NotePath: id + ".md", NodeRefJSON: "{}", NodeKind: "NOTE"})
	}
	require.NoError(t, store.ReplaceOntologyNodeReadModel(ctx, readmodel.NodeReadModel{FullReplace: true, Nodes: nodes}))
	count, err := store.OntologyNodeCount(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(len(nodes)), count)
	require.NoError(t, store.ReplaceOntologyNodeReadModel(ctx, readmodel.NodeReadModel{FullReplace: true, Nodes: []readmodel.NodeRow{kept}}))
	got, err := store.AllOntologyNodes(ctx)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, kept.NodeID, got[0].NodeID)
	require.Equal(t, [3]int{1, 1, 1}, ontologyNodeSemanticRowCounts(t, store))
}

func TestOntologyFullRebuildPublishesReadModelsInOrder(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	store := ontologyRebuildStore(t)
	kept := seedOntologyNodeSemanticRows(t, store)
	partial := func(id string) readmodel.NodeReadModel {
		return readmodel.NodeReadModel{NotePaths: []string{id + ".md"}, Nodes: []readmodel.NodeRow{
			{NodeID: id, NotePath: id + ".md", NodeRefJSON: "{}", NodeKind: "NOTE"},
		}}
	}
	first := partial("superseded")
	first.FullReplace = true
	first.Nodes = append(first.Nodes, kept)
	require.NoError(t, store.ApplyOntologyDelta(ctx, OntologyDelta{
		FullRebuild: true,
		ReadModels: []readmodel.NodeReadModel{
			partial("early"), first, {FullReplace: true, Nodes: []readmodel.NodeRow{kept}}, partial("late"),
		},
	}))
	nodes, err := store.AllOntologyNodes(ctx)
	require.NoError(t, err)
	require.ElementsMatch(t, []readmodel.NodeRow{kept, partial("late").Nodes[0]}, nodes)
	require.Equal(t, [3]int{1, 1, 1}, ontologyNodeSemanticRowCounts(t, store))

	require.NoError(t, store.ApplyOntologyDelta(ctx, OntologyDelta{
		FullRebuild: true, ReadModels: []readmodel.NodeReadModel{partial("only")},
	}))
	nodes, err = store.AllOntologyNodes(ctx)
	require.NoError(t, err)
	require.Equal(t, partial("only").Nodes, nodes)
	require.Equal(t, [3]int{}, ontologyNodeSemanticRowCounts(t, store))
}

func TestOntologyValidationRebuildLeavesSemanticRowsUntilOwnerReturns(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	store := ontologyRebuildStore(t)
	node := seedOntologyNodeSemanticRows(t, store)
	replacement := readmodel.NodeRow{NodeID: "replacement", NotePath: "replacement.md", NodeRefJSON: "{}", NodeKind: "NOTE", TypeName: "Spec"}
	model := readmodel.NodeReadModel{
		FullReplace: true, Nodes: []readmodel.NodeRow{replacement},
		FieldValues: []readmodel.FieldValueRow{{NodeID: replacement.NodeID, NotePath: replacement.NotePath, TypeName: "Spec", FieldName: "status", ValueKind: "string", ValueText: "ready"}},
	}
	require.NoError(t, store.ApplyOntologyDeltaPreservingSemantic(ctx, OntologyDelta{
		FullRebuild: true, ReadModels: []readmodel.NodeReadModel{model},
		Assessments: []OntologyNoteAssessmentRow{{NotePath: replacement.NotePath, AssessmentJSON: "{}", ResolvedType: "Spec"}},
	}))
	nodes, err := store.AllOntologyNodes(ctx)
	require.NoError(t, err)
	require.Equal(t, model.Nodes, nodes)
	fields, err := store.OntologyNodeFieldValuesByNodeIDs(ctx, []string{replacement.NodeID}, nil)
	require.NoError(t, err)
	require.Len(t, fields, 1)
	require.Equal(t, "ready", fields[0].ValueText)
	assessments, err := store.OntologyAssessmentsByPaths(ctx, []string{replacement.NotePath})
	require.NoError(t, err)
	require.Equal(t, "Spec", assessments[replacement.NotePath].ResolvedType)
	require.Equal(t, [3]int{1, 1, 1}, ontologyNodeSemanticRowCounts(t, store))

	model.Nodes = append(model.Nodes, node)
	require.NoError(t, store.ReplaceOntologyNodeReadModelPreservingSemantic(ctx, model))
	var owner, returned int64
	readBinding := func() {
		t.Helper()
		require.NoError(t, store.db.QueryRowContext(ctx, `SELECT c.owner_row_id, n.id FROM intel_chunks c
			JOIN ontology_nodes n ON n.node_id = c.owner_id WHERE c.chunk_id = 'node-chunk'`).Scan(&owner, &returned))
	}
	readBinding()
	require.NotEqual(t, returned, owner, "validation must leave the previous owner_row_id alone")
	require.NoError(t, store.ReplaceOntologyNodeReadModel(ctx, model))
	readBinding()
	require.Equal(t, returned, owner)
	require.Equal(t, [3]int{1, 1, 1}, ontologyNodeSemanticRowCounts(t, store))
}
