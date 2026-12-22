package semantic

import (
	"crypto/sha256"
	"slices"
	"sync"

	"github.com/atomicobject/rhizome/pkg/embeddings"
)

// recentQueryLimit bounds the memory at a few megabytes for the largest models.
const recentQueryLimit = 128

// RecentQueries is a provider that keeps the vectors of the last query texts it
// embedded, so changing a search's scope or filters, or running it again after
// the index changes, does not send the same text again.
//
// A vector depends only on the exact text and on the provider's fixed model and
// dimensions, so an entry never goes stale. It lives as long as this value: a
// changed embedding configuration builds a new provider, and so an empty memory.
// Errors and unusable vectors are not kept. Indexing uses the provider
// underneath, which keeps document vectors out.
type RecentQueries struct {
	embeddings.Provider
	mu      sync.Mutex
	vectors map[[sha256.Size]byte]embeddings.Embedding // by the text's digest, so its length does not count
	oldest  [][sha256.Size]byte                        // the keys of vectors, oldest first
}

// NewRecentQueries wraps the provider a long-lived runtime embeds queries with.
func NewRecentQueries(provider embeddings.Provider) *RecentQueries {
	return &RecentQueries{Provider: provider, vectors: make(map[[sha256.Size]byte]embeddings.Embedding)}
}

func (r *RecentQueries) get(text string) (embeddings.Embedding, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	vector, ok := r.vectors[sha256.Sum256([]byte(text))]
	return slices.Clone(vector), ok
}

func (r *RecentQueries) put(text string, vector embeddings.Embedding) {
	// Search rejects such a vector, and a later try may do better.
	if len(vector) != r.Dimensions() || !slices.ContainsFunc(vector, func(v float32) bool { return v != 0 }) {
		return
	}
	key := sha256.Sum256([]byte(text))
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.vectors[key]; ok {
		return
	}
	if len(r.oldest) == recentQueryLimit {
		delete(r.vectors, r.oldest[0])
		r.oldest = append(r.oldest[:0], r.oldest[1:]...)
	}
	r.oldest = append(r.oldest, key)
	r.vectors[key] = slices.Clone(vector)
}
