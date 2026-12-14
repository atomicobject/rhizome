package embedindex

import (
	"context"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
)

func (s *Syncer) prepareEarlyTasks(ctx context.Context, prepared *PreparedCodePaths) {
	if prepared == nil || len(prepared.paths) == 0 {
		return
	}
	if s.Calls == nil {
		prepared.deferredPaths = nil
		tasks, _ := s.buildTasksForPreparedPaths(ctx, *prepared)
		prepared.earlyTasks = tasks
		return
	}
	policy, ok := s.Policy.(CallSensitiveSynthesisPolicy)
	if !ok {
		prepared.deferredPaths = append([]string(nil), prepared.paths...)
		return
	}
	prepared.moduleByPath = attachRelatedDocsByPath(prepared.moduleByPath, relatedDocLabelsForAnchors(ctx, s.Intel, flattenPathAnchors(prepared.moduleByPath), defaultRelatedDocLimit))
	callsByFile := prefetchFileCallees(ctx, s.Calls, prepared.paths)
	callsByOwnerByLang := prefetchOwnerCallees(ctx, s.Calls, prepared.moduleByPath)

	type earlyPathResult struct {
		tasks    []codeTask
		deferred bool
	}

	buildPath := func(path string) earlyPathResult {
		pathAnchors := append([]codeanchor.IntelAnchor(nil), prepared.moduleByPath[path]...)
		if len(pathAnchors) == 0 {
			return earlyPathResult{}
		}
		// Loaded at most once per file, on first use.
		pathRationale := s.rationaleFor(ctx, path)
		moduleDoc := ModuleDocSummary(pathAnchors)
		moduleAnchorID, moduleFingerprint, moduleLang := pickModuleAnchor(pathAnchors)
		if moduleLang == "" && len(pathAnchors) > 0 {
			moduleLang = pathAnchors[0].Lang
		}
		fileContent := prepared.fileContentByPath[path]
		pathTasks := make([]codeTask, 0, len(pathAnchors)+1)
		deferred := false
		if moduleAnchorID != "" && moduleFingerprint != "" {
			if len(callsByFile[path]) > 0 {
				for i := range pathAnchors {
					if strings.EqualFold(pathAnchors[i].Kind, "module") {
						pathAnchors[i].Calls = callsByFile[path]
						break
					}
				}
			}
			if policy.ModuleChunkUsesCalls(path, moduleLang, pathAnchors, fileContent) {
				deferred = true
			} else {
				pathTasks = append(pathTasks, s.buildModuleTask(moduleAnchorID, moduleFingerprint, path, moduleLang, pathAnchors, fileContent))
			}
		}
		for _, anchor := range pathAnchors {
			if strings.EqualFold(anchor.Kind, "module") {
				continue
			}
			lang := strings.TrimSpace(string(anchor.Lang))
			if lang == "" {
				lang = strings.TrimSpace(string(moduleLang))
			}
			if callsByOwnerByLang != nil && strings.TrimSpace(anchor.FQN) != "" {
				if callees := callsByOwnerByLang[lang][anchor.FQN]; len(callees) > 0 {
					anchor.Calls = callees
				}
			}
			if !s.shouldIndexAnchor(anchor) {
				indexingperf.AddCount(ctx, indexingperf.SuppressedAnchor.Select(sanitizeMetricPart(anchor.Kind)), 1)
				pathTasks = append(pathTasks, s.pruneOnlyAnchorTask(anchor))
				continue
			}
			if policy.AnchorChunkUsesCalls(anchor, fileContent, anchor.RelatedDocs) {
				deferred = true
				continue
			}
			pathTasks = append(pathTasks, s.buildAnchorTask(anchor, fileContent, moduleDoc, &pathRationale))
		}
		return earlyPathResult{tasks: pathTasks, deferred: deferred}
	}

	results := make([]earlyPathResult, len(prepared.paths))
	workerCount := s.planConcurrent()
	if workerCount > len(prepared.paths) {
		workerCount = len(prepared.paths)
	}
	if workerCount <= 1 {
		for i, path := range prepared.paths {
			if ctx.Err() != nil {
				break
			}
			results[i] = buildPath(path)
		}
	} else {
		var next atomic.Int64
		var wg sync.WaitGroup
		for i := 0; i < workerCount; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					if ctx.Err() != nil {
						return
					}
					idx := int(next.Add(1) - 1)
					if idx >= len(prepared.paths) {
						return
					}
					results[idx] = buildPath(prepared.paths[idx])
				}
			}()
		}
		wg.Wait()
	}

	early := make([]codeTask, 0)
	deferredPaths := make([]string, 0)
	for i, path := range prepared.paths {
		early = append(early, results[i].tasks...)
		if results[i].deferred {
			deferredPaths = append(deferredPaths, path)
		}
	}
	prepared.earlyTasks = early
	sort.Strings(deferredPaths)
	prepared.deferredPaths = deferredPaths
}
