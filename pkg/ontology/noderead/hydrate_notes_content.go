package noderead

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
)

func boundedParallelWorkers(items int) int {
	limit := min(runtime.GOMAXPROCS(0), 8)
	if limit < 1 {
		limit = 1
	}
	if items < limit {
		return items
	}
	return limit
}

func (s *Scope) ensureContentForPaths(ctx context.Context, pathsList []string) (map[string]string, bool, error) {
	if s == nil || s.service == nil || (s.service.NoteReader == nil && !s.hasOverlay()) {
		return nil, false, nil
	}
	missing := make([]string, 0, len(pathsList))
	seen := make(map[string]struct{}, len(pathsList))
	for _, path := range pathsList {
		if s.contentKnown[path] {
			s.diagnostics.ContentHits++
			continue
		}
		if _, dup := seen[path]; dup {
			continue
		}
		seen[path] = struct{}{}
		missing = append(missing, path)
	}
	if len(missing) == 0 {
		return nil, false, nil
	}

	diskPaths := make([]string, 0, len(missing))
	overlayApplied := false
	for _, path := range missing {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		content, ok := s.overlayContent(path)
		if !ok && s.overlayHasPath(path) {
			s.contentKnown[path] = true
			overlayApplied = true
			continue
		}
		if _, exists := s.recordByPath[path]; !exists {
			s.contentKnown[path] = true
			overlayApplied = true
			continue
		}
		if ok {
			record := s.recordByPath[path]
			record.Content = content
			s.recordByPath[path] = record
			s.contentKnown[path] = true
			overlayApplied = true
			continue
		}
		if s.service.NoteReader == nil {
			continue
		}
		diskPaths = append(diskPaths, path)
	}

	if len(diskPaths) == 0 {
		if overlayApplied {
			s.diagnostics.ContentLoads++
		}
		return nil, false, nil
	}

	if len(diskPaths) == 1 {
		path := diskPaths[0]
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		content, err := s.service.NoteReader.GetContents(s.service.VaultDef, path)
		if canceled := readCancellation(ctx, err); canceled != nil {
			return nil, false, canceled
		}
		if err != nil {
			return nil, false, err
		}
		record := s.recordByPath[path]
		record.Content = content
		s.recordByPath[path] = record
		s.contentKnown[path] = true
		s.diagnostics.ContentLoads++
		return nil, false, nil
	}

	// Parallel bounded cold content reads with s.mu released and cacheGeneration fencing.
	type contentReadResult struct {
		content string
		err     error
	}
	generation := s.cacheGeneration
	reader := s.service.NoteReader
	vaultDef := s.service.VaultDef
	results := make([]contentReadResult, len(diskPaths))

	func() {
		s.mu.Unlock()
		defer s.mu.Lock()

		workCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		workers := boundedParallelWorkers(len(diskPaths))
		var nextIdx atomic.Int64
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for {
					if workCtx.Err() != nil {
						return
					}
					idx := int(nextIdx.Add(1) - 1)
					if idx >= len(diskPaths) {
						return
					}
					content, err := reader.GetContents(vaultDef, diskPaths[idx])
					results[idx] = contentReadResult{content: content, err: err}
					if err != nil {
						cancel()
						return
					}
				}
			}()
		}
		wg.Wait()
	}()

	var firstErr error
	for _, res := range results {
		if res.err != nil {
			firstErr = res.err
			break
		}
	}
	if canceled := readCancellation(ctx, firstErr); canceled != nil {
		return nil, false, canceled
	}
	if firstErr != nil {
		return nil, false, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}

	if s.cacheGeneration != generation {
		loaded := make(map[string]string, len(diskPaths))
		for i, path := range diskPaths {
			loaded[path] = results[i].content
		}
		return loaded, true, nil
	}

	for i, path := range diskPaths {
		record, exists := s.recordByPath[path]
		if !exists {
			continue
		}
		record.Content = results[i].content
		s.recordByPath[path] = record
		s.contentKnown[path] = true
	}
	s.diagnostics.ContentLoads++
	return nil, false, nil
}

func profileNeedsContent(profile HydrateProfile) bool {
	return profile == HydrateContent
}
