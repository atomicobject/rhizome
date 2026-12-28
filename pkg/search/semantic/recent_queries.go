package semantic

import (
	"context"
	"crypto/sha256"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/pkg/embeddings"
)

// recentQueryLimit bounds the memory at a few megabytes for the largest models.
const recentQueryLimit = 128

type queryKey [sha256.Size]byte

// RecentQueries is a provider that keeps the vectors of the last query texts it
// embedded, so changing a search's scope or filters, or running it again after
// the index changes, does not send the same text again.
//
// A vector depends only on the exact text and on the provider's fixed model and
// dimensions, so an entry never goes stale. It lives as long as this value: a
// changed embedding configuration builds a new provider, and so an empty memory.
// Errors and unusable vectors are not kept. Indexing uses the provider
// underneath, which keeps document vectors out.
//
// Overlapping searches share the provider call until the last caller leaves.
type RecentQueries struct {
	embeddings.Provider
	mu      sync.Mutex
	vectors map[queryKey]embeddings.Embedding
	oldest  []queryKey
	pending map[queryKey]*pendingQuery
}

type pendingQuery struct {
	deadlines map[<-chan struct{}]time.Time
	cancel    context.CancelFunc
	done      chan struct{}
	vector    embeddings.Embedding
	err       error
}

// NewRecentQueries wraps the provider a long-lived runtime embeds queries with.
func NewRecentQueries(provider embeddings.Provider) *RecentQueries {
	return &RecentQueries{
		Provider: provider,
		vectors:  make(map[queryKey]embeddings.Embedding),
		pending:  make(map[queryKey]*pendingQuery),
	}
}

func (r *RecentQueries) embed(ctx context.Context, text string) (embeddings.Embedding, error) {
	key := sha256.Sum256([]byte(text))
	ended := ctx.Done()
	deadline, _ := ctx.Deadline()
	r.mu.Lock()
	if err := ctx.Err(); err != nil {
		r.mu.Unlock()
		return nil, err
	}
	if vector, ok := r.vectors[key]; ok {
		r.mu.Unlock()
		return slices.Clone(vector), nil
	}
	call := r.dropAbandonedLocked(key)
	if call == nil {
		shared, cancel := context.WithCancel(context.WithoutCancel(ctx))
		call = &pendingQuery{
			deadlines: make(map[<-chan struct{}]time.Time),
			cancel:    cancel,
			done:      make(chan struct{}),
		}
		r.pending[key] = call
		go r.run(shared, key, text, call)
	}
	call.deadlines[ended] = deadline
	r.mu.Unlock()

	select {
	case <-ended:
		r.mu.Lock()
		delete(call.deadlines, ended)
		r.dropAbandonedLocked(key)
		r.mu.Unlock()
		return nil, ctx.Err()
	case <-call.done:
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return slices.Clone(call.vector), call.err
	}
}

// A caller's Done can close before its goroutine resumes. Check the signals
// directly so an abandoned call can neither gain a new waiter nor publish.
func (r *RecentQueries) dropAbandonedLocked(key queryKey) *pendingQuery {
	call := r.pending[key]
	if call == nil || call.canWaitUntil(time.Time{}) {
		return call
	}
	delete(r.pending, key)
	call.cancel()
	return nil
}

func (call *pendingQuery) canWaitUntil(at time.Time) bool {
	for ended, deadline := range call.deadlines {
		select {
		case <-ended:
			delete(call.deadlines, ended)
		default:
			if deadline.IsZero() || !deadline.Before(at) {
				return true
			}
		}
	}
	return false
}

func (r *RecentQueries) run(ctx context.Context, key queryKey, text string, call *pendingQuery) {
	defer call.cancel()
	ctx = embeddings.WithQueryRetryBudget(ctx, func(at time.Time) bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return call.canWaitUntil(at)
	})
	vector, err := sendQuery(ctx, r.Provider, text)
	call.vector, call.err = slices.Clone(vector), err
	usable := err == nil && r.usable(call.vector)

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.dropAbandonedLocked(key) == call {
		delete(r.pending, key)
		if usable {
			r.putLocked(key, call.vector)
		}
	}
	close(call.done)
}

func (r *RecentQueries) usable(vector embeddings.Embedding) bool {
	// Search rejects a vector of another size, or whose norm is zero or not a
	// number, and a later try may do better.
	var norm float64
	for _, v := range vector {
		norm += float64(v) * float64(v)
	}
	return len(vector) == r.Dimensions() && norm > 0 && !math.IsInf(norm, 0)
}

func (r *RecentQueries) putLocked(key queryKey, vector embeddings.Embedding) {
	if len(r.oldest) == recentQueryLimit {
		delete(r.vectors, r.oldest[0])
		r.oldest = append(r.oldest[:0], r.oldest[1:]...)
	}
	r.oldest = append(r.oldest, key)
	r.vectors[key] = vector
}
