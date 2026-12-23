package web

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"

	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
)

// GlobalEvent is a vault-wide event sent over the /api/v1/events SSE channel.
type GlobalEvent struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Data carries event-specific payload (optional).
	Data any `json:"data,omitempty"`
	// Generation is the index generation read when the event was published,
	// so it includes every write that preceded it (SPEC-0136 R4).
	Generation string `json:"generation,omitempty"`
	// ValidationGeneration is the validation generation read when the event
	// was published, so validation-dependent readers can refresh without
	// advancing the content index generation (SPEC-0136 R4).
	ValidationGeneration string `json:"validationGeneration,omitempty"`
}

// NodeChangedEventData identifies the committed paths and read domains that
// are ready for reads. Semantic indexing completes separately via index.changed.
type NodeChangedEventData struct {
	Paths   []string `json:"paths"`
	Domains []string `json:"domains"`
}

// GlobalEventReason extracts the `reason` string from an event payload.
func GlobalEventReason(data any) string {
	fields, ok := data.(map[string]any)
	if !ok {
		return ""
	}
	reason, _ := fields["reason"].(string)
	return reason
}

// globalEventBroker fans out vault-wide events to SSE subscribers.
type globalEventBroker struct {
	mu     sync.RWMutex
	subs   map[uint64]globalEventSubscriber
	seq    atomic.Uint64
	nextID atomic.Uint64
	closed bool
}

type globalEventSubscriber struct {
	events chan GlobalEvent
	// progress holds only the latest index.progress event. A slow subscriber
	// loses older progress, never a place in events.
	progress chan GlobalEvent
}

func newGlobalEventBroker() *globalEventBroker {
	return &globalEventBroker{
		subs: make(map[uint64]globalEventSubscriber),
	}
}

func (b *globalEventBroker) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	for id, sub := range b.subs {
		delete(b.subs, id)
		close(sub.events)
	}
}

func (b *globalEventBroker) Subscribe() (<-chan GlobalEvent, func()) {
	events, _, unsubscribe := b.subscribeWithProgress()
	return events, unsubscribe
}

func (b *globalEventBroker) subscribeWithProgress() (events, progress <-chan GlobalEvent, unsubscribe func()) {
	ch := make(chan GlobalEvent, 8)
	latest := make(chan GlobalEvent, 1)
	id := b.seq.Add(1)
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		close(ch)
		return ch, latest, func() {}
	}
	b.subs[id] = globalEventSubscriber{events: ch, progress: latest}
	b.mu.Unlock()
	return ch, latest, func() {
		b.mu.Lock()
		if _, ok := b.subs[id]; ok {
			delete(b.subs, id)
			close(ch)
		}
		b.mu.Unlock()
	}
}

// Publish sends an event to all subscribers.
func (b *globalEventBroker) Publish(kind string, data any, generation, validationGeneration string) {
	if b == nil {
		return
	}
	event := GlobalEvent{
		ID:                   fmt.Sprintf("g-%d", b.nextID.Add(1)),
		Kind:                 kind,
		Data:                 data,
		Generation:           generation,
		ValidationGeneration: validationGeneration,
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		return
	}
	for _, sub := range b.subs {
		select {
		case sub.events <- event:
		default:
			// Drop if subscriber is slow.
		}
	}
}

// PublishProgress replaces the progress event each subscriber has yet to read.
func (b *globalEventBroker) PublishProgress(data any) {
	if b == nil {
		return
	}
	event := GlobalEvent{ID: fmt.Sprintf("g-%d", b.nextID.Add(1)), Kind: appruntime.GlobalEventIndexProgress, Data: data}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, sub := range b.subs {
		select {
		case <-sub.progress:
		default:
		}
		sub.progress <- event
	}
}

// NotifyGlobalEvent publishes a global event to all SSE subscribers.
func (s *Server) NotifyGlobalEvent(kind string, data any) {
	if s != nil && kind == appruntime.GlobalEventIndexProgress {
		// Progress changes no data, so it needs no generation.
		s.globalEvents.PublishProgress(data)
		return
	}
	if s != nil {
		s.invalidateFinderOnEvent(kind)
	}
	if s != nil && s.globalEvents != nil {
		ctx := context.Background()
		s.globalEvents.Publish(kind, data, s.IndexGeneration(ctx), s.ValidationGeneration(ctx))
	}
}

func (s *Server) handleGlobalEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writePublicError(w, http.StatusMethodNotAllowed, PublicErrorMethodNotAllowed, fmt.Errorf("method not allowed"))
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writePublicError(w, http.StatusInternalServerError, PublicErrorStreamingUnsupported, fmt.Errorf("streaming unsupported"))
		return
	}

	events, progress, unsubscribe := s.globalEvents.subscribeWithProgress()
	defer unsubscribe()
	defer s.watchViewFolders()()

	defer s.holdRuntime()()
	streamJSONEvents(w, r, flusher, events, progress, func(event GlobalEvent) (string, string) {
		return event.ID, event.Kind
	})
}
