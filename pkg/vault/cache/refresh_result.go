package cache

import "context"

// RefreshResult separates raw filesystem work from cache content changes.
// Drained retains every dirty event consumed by this attempt, including paths
// rejected by the current selection policy. Changed contains only paths that
// changed cache-owned content or cache freshness state.
type RefreshResult struct {
	Drained map[string]DirtyKind
	Changed map[string]DirtyKind
	// Resynced reports that this call ran the initial crawl.
	Resynced bool
	// Recrawls counts stale-triggered recrawls completed over the service's
	// life. A caller compares it with the value it last saw.
	Recrawls uint64
	// RecrawlInFlight numbers the recrawl still running when this call
	// returned, or is 0. A later value means the earlier recrawl finished.
	RecrawlInFlight uint64
}

// RefreshWithResult reconciles cache state and reports both raw watcher input
// and cache content changes. On a batch-level failure, raw paths are requeued
// automatically so a later call can retry them.
func (s *Service) RefreshWithResult(ctx context.Context) (RefreshResult, error) {
	return s.refresh(ctx)
}

// HasPendingWork reports whether a Refresh could find work: the cache is not
// ready (and not already running its initial crawl), is stale, has a recrawl in
// flight, holds dirty paths, or has completed more recrawls than seenRecrawls
// (the caller's last RefreshResult.Recrawls).
func (s *Service) HasPendingWork(seenRecrawls uint64) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return (!s.ready && !s.crawling) || s.stale || s.recrawling || len(s.dirty) > 0 || s.recrawls > seenRecrawls
}

// recrawlStateLocked reports recrawl progress into result. Callers hold s.mu.
func (s *Service) recrawlStateLocked(result *RefreshResult) {
	result.Recrawls = s.recrawls
	if s.recrawling {
		result.RecrawlInFlight = s.attempts
	}
}

func cloneDirty(dirty map[string]DirtyKind) map[string]DirtyKind {
	if len(dirty) == 0 {
		return nil
	}
	clone := make(map[string]DirtyKind, len(dirty))
	for path, kind := range dirty {
		clone[path] = kind
	}
	return clone
}

// requeueDirty restores a drained batch beneath events that arrived while it
// was in flight: the drained kinds are older, so newer pending kinds are merged
// on top of them rather than the reverse.
func (s *Service) requeueDirty(dirty map[string]DirtyKind) {
	s.mu.Lock()
	defer s.mu.Unlock()
	newer := s.dirty
	s.dirty = make(map[string]DirtyKind, len(dirty)+len(newer))
	for rel, kind := range dirty {
		s.dirty[rel] = kind
	}
	for rel, kind := range newer {
		s.mergeDirtyLocked(rel, kind)
	}
}

// MarkStaleForResync marks the cache stale like MarkStale and returns the
// recrawl attempt that will cover the mark: the in-flight recrawl started
// before it, so only a later attempt counts.
func (s *Service) MarkStaleForResync() uint64 {
	s.mu.Lock()
	s.stale = true
	attempt := s.attempts + 1
	s.mu.Unlock()
	s.metrics.staleFlips.Add(1)
	return attempt
}

// ResyncCovered reports whether recrawl attempt (from MarkStaleForResync) or a
// later one has completed successfully. A failed recrawl re-arms stale, so
// the next attempt still covers the mark.
func (s *Service) ResyncCovered(attempt uint64) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.attempts >= attempt && !s.recrawling && !s.stale
}
