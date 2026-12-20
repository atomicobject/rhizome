package indexcore_test

import (
	"context"
	"errors"
	"testing"

	"github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

func TestInPlaceRefreshWithdrawsOldFactsAtOwnershipFence(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	const path = "notes/target.md"
	writeFixtureNote(t, f, path, "# Target\n\nstatus:: old\n\nSee [[source]].\n")
	f.publish(t, f.request)
	writeFixtureNote(t, f, path, "# Target\n\nstatus:: new\n\nSee [[source]].\n")
	request := f.request
	request.Paths = []paths.RelPath{path}
	discovery, err := indexcore.Discover(t.Context(), request, f.store)
	require.NoError(t, err)
	interrupted := errors.New("stop before destination work")
	_, err = indexcore.Publish(t.Context(), f.lease, request, discovery, f.service, f.store, f.writer,
		indexcore.PublishOptions{AfterPreparedOwnershipCommit: func(context.Context) error { return interrupted }})
	require.ErrorIs(t, err, interrupted)
	_, pending, err := f.store.PendingOwnershipReconciliation(t.Context())
	require.NoError(t, err)
	require.True(t, pending)
	facts, err := request.NoteMetadata.UsableNoteFactsByPaths(t.Context(), f.store, []string{path, "notes/untouched.md"})
	require.NoError(t, err)
	require.Contains(t, facts.MetadataRows, "notes/untouched.md")
	for _, property := range facts.PropertyValues {
		if property.NotePath == path && property.PropertyName == "status" {
			require.NotEqual(t, "old", property.ValueText, "an edited path must not authorize previous facts after the ownership fence")
		}
	}
}

func TestInPlaceRefreshWithdrawsOldVectorUntilEmbedding(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	const path = "notes/target.md"
	writeFixtureNote(t, f, path, "# Target\n\nOld evidence. See [[source]].\n")
	f.publish(t, f.request)
	nodes, err := f.store.OntologyNodesByPaths(t.Context(), []string{path})
	require.NoError(t, err)
	require.Len(t, nodes, 1)
	node := nodes[0]
	const id = "old-vector"
	require.NoError(t, f.store.ReplaceIntelChunks(t.Context(), []string{node.NodeID}, []codeanchor.IntelChunk{
		{ChunkID: id, OwnerID: node.NodeID, OwnerType: "ontology_node", Granularity: "node_body", ContentHash: "old-semantic-text"},
	}))
	vector := embeddings.Embedding{1, 0, 0, 0}
	require.NoError(t, f.store.UpsertEmbeddings(t.Context(), map[string]embeddings.Embedding{id: vector}))
	find := func() []store.ScoredChunk {
		rows, _, err := f.store.SearchEmbeddings(t.Context(), vector, 10, store.EmbeddingSearchFilters{OwnerTypes: []string{"ontology_node"}})
		require.NoError(t, err)
		return rows
	}
	require.Len(t, find(), 1)
	request := f.request
	request.Paths = []paths.RelPath{path}
	f.publish(t, request)
	require.Len(t, find(), 1, "an unchanged file notification preserves the current vector")
	writeFixtureNote(t, f, path, "# Target\n\nNew evidence. See [[source]].\n")
	f.publish(t, request)
	require.Empty(t, find(), "old vector must be withdrawn during structural publication")
}
