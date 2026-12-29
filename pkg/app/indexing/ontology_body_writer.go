package indexing

import (
	"context"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

type ontologyBodyWriteQueue interface {
	SubmitIntelChunks(context.Context, []string, []codeanchor.IntelChunk) error
	SubmitIntelEmbeddings(context.Context, map[string]embeddings.Embedding) error
	SubmitOntologyNodeEmbeddingStates(context.Context, []codeanchor.IntelOntologyNodeEmbeddingState) error
	SubmitEmbeddingCache(context.Context, []semdb.EmbeddingCacheEntry) error
}

type ontologyBodyReader interface {
	OntologyNodeEmbeddingStatesByChunkIDs(context.Context, []string) (map[string]codeanchor.IntelOntologyNodeEmbeddingState, error)
	OntologyNodesByPaths(context.Context, []string) ([]readmodel.NodeRow, error)
	IntelChunksByOwners(context.Context, []string) ([]codeanchor.IntelChunk, error)
	EmbeddingCacheVectors(context.Context, string, string, int, []string) (map[string]embeddings.Embedding, error)
}

type ontologyBodyQueuedStore struct {
	ontologyBodyReader
	queue ontologyBodyWriteQueue
}

func (s ontologyBodyQueuedStore) ReplaceIntelChunks(ctx context.Context, ownerIDs []string, chunks []codeanchor.IntelChunk) error {
	return s.queue.SubmitIntelChunks(ctx, ownerIDs, chunks)
}

func (s ontologyBodyQueuedStore) UpsertEmbeddings(ctx context.Context, rows map[string]embeddings.Embedding) error {
	return s.queue.SubmitIntelEmbeddings(ctx, rows)
}

func (s ontologyBodyQueuedStore) UpsertOntologyNodeEmbeddingStates(ctx context.Context, states []codeanchor.IntelOntologyNodeEmbeddingState) error {
	return s.queue.SubmitOntologyNodeEmbeddingStates(ctx, states)
}

func (s ontologyBodyQueuedStore) UpsertEmbeddingCache(ctx context.Context, entries []semdb.EmbeddingCacheEntry) error {
	return s.queue.SubmitEmbeddingCache(ctx, entries)
}
