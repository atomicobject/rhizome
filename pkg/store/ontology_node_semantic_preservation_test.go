//go:build fts5

package store

import (
	"context"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/stretchr/testify/require"
)

func TestReplaceOntologyNodeReadModelPreservingSemantic_FullReplaceKeepsSemanticRows(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "ontology-node-preserve-full.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	node := seedOntologyNodeSemanticRows(t, store)
	before := ontologyNodeSemanticRowCounts(t, store)
	node.Title = "Updated catalog title"
	node.UpdatedAt++

	require.NoError(t, store.ReplaceOntologyNodeReadModelPreservingSemantic(ctx, readmodel.NodeReadModel{
		FullReplace: true,
		NotePaths:   []string{node.NotePath},
		Nodes:       []readmodel.NodeRow{node},
	}))

	require.Equal(t, before, ontologyNodeSemanticRowCounts(t, store))
	nodes, err := store.OntologyNodesByIDs(ctx, []string{node.NodeID})
	require.NoError(t, err)
	require.Equal(t, "Updated catalog title", nodes[node.NodeID].Title)
}

func TestReplaceOntologyNodeReadModelPreservingSemantic_IncrementalDeleteKeepsSemanticRows(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "ontology-node-preserve-incremental.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	node := seedOntologyNodeSemanticRows(t, store)
	before := ontologyNodeSemanticRowCounts(t, store)

	require.NoError(t, store.ReplaceOntologyNodeReadModelPreservingSemantic(ctx, readmodel.NodeReadModel{
		NotePaths: []string{node.NotePath},
	}))

	require.Equal(t, before, ontologyNodeSemanticRowCounts(t, store))
	nodes, err := store.OntologyNodesByIDs(ctx, []string{node.NodeID})
	require.NoError(t, err)
	require.Empty(t, nodes, "catalog deletion must still land while semantic prerequisites remain untouched")
}

func TestReplaceOntologyNodeReadModel_DefaultFullReplaceStillCleansSemanticRows(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "ontology-node-clean-full.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	seedOntologyNodeSemanticRows(t, store)
	require.NoError(t, store.ReplaceOntologyNodeReadModel(ctx, readmodel.NodeReadModel{FullReplace: true}))

	require.Equal(t, [3]int{}, ontologyNodeSemanticRowCounts(t, store))
}

func TestReplaceOntologyNodeReadModelPreservingSemantic_ReboundRowIDKeepsCanonicalOwnerBinding(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "ontology-node-preserve-binding.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	decoy := readmodel.NodeRow{
		NodeID:                "node:decoy",
		NotePath:              "docs/decoy.md",
		NodeRefJSON:           `{"notePath":"docs/decoy.md","nodeId":"decoy","typeName":"Decision","kind":"NOTE"}`,
		NodeKind:              "NOTE",
		TypeName:              "Decision",
		Title:                 "Decoy",
		StructuralFingerprint: "decoy-structure",
		SchemaHash:            "schema-hash",
		UpdatedAt:             9,
	}
	require.NoError(t, store.ReplaceOntologyNodeReadModel(ctx, readmodel.NodeReadModel{
		NotePaths: []string{decoy.NotePath},
		Nodes:     []readmodel.NodeRow{decoy},
	}))
	target := seedOntologyNodeSemanticRows(t, store)
	replacement := decoy
	replacement.NodeID = "node:replacement"
	replacement.NotePath = "docs/replacement.md"
	replacement.NodeRefJSON = `{"notePath":"docs/replacement.md","nodeId":"replacement","typeName":"Decision","kind":"NOTE"}`
	replacement.Title = "Replacement"

	require.NoError(t, store.ReplaceOntologyNodeReadModelPreservingSemantic(ctx, readmodel.NodeReadModel{
		FullReplace: true,
		NotePaths:   []string{target.NotePath, replacement.NotePath},
		Nodes:       []readmodel.NodeRow{target, replacement},
	}))

	results, skipped, err := store.SearchEmbeddings(ctx, embeddings.Embedding{1, 0, 0}, 1, EmbeddingSearchFilters{
		OwnerTypes: []string{"ontology_node"},
	})
	require.NoError(t, err)
	require.Zero(t, skipped)
	require.Len(t, results, 1)
	require.Equal(t, target.NodeID, results[0].OwnerID)
	require.Equal(t, target.NotePath, results[0].Path, "semantic binding must follow canonical node_id, not a recycled integer row id")
}

func TestOwnershipTransitionAndReadModelRetireOrphanedSemanticRowsAfterPreservingDelete(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "ontology-node-orphan-retire.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	// Seed a removed note and a kept note, each with ontology nodes + chunks + embeddings + embedding state.
	removed := seedOntologyNodeSemanticRows(t, store)
	kept := readmodel.NodeRow{
		NodeID:                "node:kept",
		NotePath:              "docs/kept.md",
		NodeRefJSON:           `{"notePath":"docs/kept.md","nodeId":"kept","typeName":"Decision","kind":"NOTE"}`,
		NodeKind:              "NOTE",
		TypeName:              "Decision",
		Title:                 "Kept",
		StructuralFingerprint: "kept-structure",
		SchemaHash:            "schema-hash",
		UpdatedAt:             10,
	}
	require.NoError(t, store.ReplaceOntologyNodeReadModel(ctx, readmodel.NodeReadModel{
		NotePaths: []string{kept.NotePath},
		Nodes:     []readmodel.NodeRow{kept},
	}))
	require.NoError(t, store.ReplaceIntelChunks(ctx, []string{kept.NodeID}, []codeanchor.IntelChunk{{
		ChunkID:     "kept-chunk",
		OwnerID:     kept.NodeID,
		OwnerType:   "ontology_node",
		Ord:         0,
		Granularity: "node_body",
		ContentHash: "kept-hash",
		StartByte:   0,
		EndByte:     8,
		UpdatedAt:   11,
	}}))
	require.NoError(t, store.UpsertEmbeddings(ctx, map[string]embeddings.Embedding{
		"kept-chunk": {0, 1, 0},
	}))
	require.NoError(t, store.UpsertOntologyNodeEmbeddingStates(ctx, []codeanchor.IntelOntologyNodeEmbeddingState{{
		ChunkID:                  "kept-chunk",
		NodeID:                   kept.NodeID,
		NotePath:                 kept.NotePath,
		TypeName:                 kept.TypeName,
		NodeKind:                 kept.NodeKind,
		EmbeddingSchemaSignature: "schema-signature",
		NodeStructureFingerprint: kept.StructuralFingerprint,
		SourceContentHash:        "kept-source-hash",
		ChunkTextHash:            "kept-hash",
		ChunkGranularity:         "node_body",
		Provider:                 "test",
		Model:                    "deterministic",
		UpdatedAt:                12,
	}}))

	// Simulate a semantic-preserving direct save deleting removed's ontology_nodes
	// while leaving ontology_node_embedding_state, intel_chunks, and intel_embeddings behind.
	require.NoError(t, store.ReplaceOntologyNodeReadModelPreservingSemantic(ctx, readmodel.NodeReadModel{
		NotePaths: []string{removed.NotePath},
	}))
	nodes, err := store.OntologyNodesByPaths(ctx, []string{removed.NotePath})
	require.NoError(t, err)
	require.Empty(t, nodes)
	require.Equal(t, [3]int{2, 2, 2}, ontologyNodeSemanticRowCounts(t, store))

	// Retiring the note via OwnershipTargetUnowned must delete the orphaned
	// embedding state, chunks, and embeddings even though ontology_nodes is already gone.
	_, err = store.ApplyOwnershipTransitions(ctx, []OwnershipTransition{{
		Path:   removed.NotePath,
		Target: OwnershipTargetUnowned,
	}})
	require.NoError(t, err)
	require.Equal(t, [3]int{1, 1, 1}, ontologyNodeSemanticRowCounts(t, store), "ownership retirement must remove orphaned semantic rows without touching kept notes")

	var removedStates int
	require.NoError(t, store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ontology_node_embedding_state WHERE note_path = ?`, removed.NotePath).Scan(&removedStates))
	require.Zero(t, removedStates)

	// Incremental non-preserving ReplaceOntologyNodeReadModel must also clean up
	// an orphaned semantic row for a path whose node_id was removed earlier by a preserving write.
	require.NoError(t, store.ReplaceOntologyNodeReadModelPreservingSemantic(ctx, readmodel.NodeReadModel{
		NotePaths: []string{kept.NotePath},
	}))
	require.Equal(t, [3]int{1, 1, 1}, ontologyNodeSemanticRowCounts(t, store))
	require.NoError(t, store.ReplaceOntologyNodeReadModel(ctx, readmodel.NodeReadModel{
		NotePaths: []string{kept.NotePath},
	}))
	require.Equal(t, [3]int{0, 0, 0}, ontologyNodeSemanticRowCounts(t, store))
}

func seedOntologyNodeSemanticRows(t *testing.T, store *Store) readmodel.NodeRow {
	t.Helper()
	ctx := context.Background()
	node := readmodel.NodeRow{
		NodeID:                "node:decision",
		NotePath:              "docs/decision.md",
		NodeRefJSON:           `{"notePath":"docs/decision.md","nodeId":"decision","typeName":"Decision","kind":"NOTE"}`,
		NodeKind:              "NOTE",
		TypeName:              "Decision",
		Title:                 "Decision",
		StructuralFingerprint: "node-structure",
		SchemaHash:            "schema-hash",
		UpdatedAt:             10,
	}
	require.NoError(t, store.ReplaceOntologyNodeReadModel(ctx, readmodel.NodeReadModel{
		NotePaths: []string{node.NotePath},
		Nodes:     []readmodel.NodeRow{node},
	}))
	require.NoError(t, store.ReplaceIntelChunks(ctx, []string{node.NodeID}, []codeanchor.IntelChunk{{
		ChunkID:     "node-chunk",
		OwnerID:     node.NodeID,
		OwnerType:   "ontology_node",
		Ord:         0,
		Granularity: "node_body",
		ContentHash: "chunk-hash",
		StartByte:   0,
		EndByte:     8,
		UpdatedAt:   11,
	}}))
	require.NoError(t, store.UpsertEmbeddings(ctx, map[string]embeddings.Embedding{
		"node-chunk": {1, 0, 0},
	}))
	require.NoError(t, store.UpsertOntologyNodeEmbeddingStates(ctx, []codeanchor.IntelOntologyNodeEmbeddingState{{
		ChunkID:                  "node-chunk",
		NodeID:                   node.NodeID,
		NotePath:                 node.NotePath,
		TypeName:                 node.TypeName,
		NodeKind:                 node.NodeKind,
		EmbeddingSchemaSignature: "schema-signature",
		NodeStructureFingerprint: node.StructuralFingerprint,
		SourceContentHash:        "source-hash",
		ChunkTextHash:            "chunk-hash",
		ChunkGranularity:         "node_body",
		Provider:                 "test",
		Model:                    "deterministic",
		UpdatedAt:                12,
	}}))
	return node
}

func ontologyNodeSemanticRowCounts(t *testing.T, store *Store) [3]int {
	t.Helper()
	ctx := context.Background()
	var counts [3]int
	for i, table := range []string{"intel_chunks", "intel_embeddings", "ontology_node_embedding_state"} {
		require.NoError(t, store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&counts[i]))
	}
	return counts
}
