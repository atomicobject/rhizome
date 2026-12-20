package query

import (
	"context"
	"strings"
	"sync"

	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/vektah/gqlparser/v2/ast"
)

// sharedResolvePrefetch batches index-only plain resolve(...) roots once per
// GraphQL execution while keeping every resolve root in parallelSlots.
// Fragment, structural, JSON, URL, and code targets skip this batch and run
// directly on their own concurrent workers.
type sharedResolvePrefetch struct {
	inputs     []string
	inputSet   map[string]struct{}
	noteFields *noderead.NoteHydrateFields

	mu             sync.Mutex
	ready          bool
	failed         bool
	inflight       chan struct{}
	targets        map[string]prefetchedTargetResult
	recordsByPath  map[string]noderead.NodeRecord
	storedByPath   map[string]string
	typesByPath    map[string]semdb.OntologyNoteTypeRow
	typeKnownPaths map[string]bool
}

func (p *sharedResolvePrefetch) hasInput(input string) bool {
	if p == nil {
		return false
	}
	_, ok := p.inputSet[input]
	return ok
}

func isIndexBatchableResolveInput(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, "code:") || strings.HasPrefix(trimmed, "{") {
		return false
	}
	if strings.Contains(trimmed, "#") || strings.Contains(trimmed, "://") {
		return false
	}
	return !strings.Contains(strings.ToLower(trimmed), "%23")
}

func (e *executor) newSharedResolvePrefetch(fields []*ast.Field) *sharedResolvePrefetch {
	if len(fields) < 2 {
		return nil
	}
	inputs := make([]string, 0, len(fields))
	inputSet := make(map[string]struct{}, len(fields))
	mask := &noderead.NoteHydrateFields{
		NeedMetadata:   true,
		NeedTypes:      true,
		OnlyProperties: []string{ontoschema.TypeFieldName()},
	}
	for _, field := range fields {
		if field == nil {
			continue
		}
		name := strings.TrimSpace(field.Name)
		if field.Definition != nil && strings.TrimSpace(field.Definition.Name) != "" {
			name = strings.TrimSpace(field.Definition.Name)
		}
		if name != "resolve" {
			continue
		}
		args := e.fieldArgs(field)
		input := strings.TrimSpace(stringValue(args["ref"]))
		if !isIndexBatchableResolveInput(input) {
			continue
		}
		if _, dup := inputSet[input]; !dup {
			inputSet[input] = struct{}{}
			inputs = append(inputs, input)
		}
		if e.resolveSelectionHydrateFields(field.SelectionSet).NeedTitleRole {
			mask.NeedTitleRole = true
		}
	}
	if len(inputs) < 2 {
		return nil
	}
	return &sharedResolvePrefetch{
		inputs:     inputs,
		inputSet:   inputSet,
		noteFields: mask,
	}
}

func (p *sharedResolvePrefetch) ensure(ctx context.Context, e *executor) bool {
	if p == nil || e == nil || e.loaders == nil {
		return false
	}
	for {
		if ctx.Err() != nil {
			return false
		}
		p.mu.Lock()
		if p.ready {
			p.mu.Unlock()
			return true
		}
		if p.failed {
			p.mu.Unlock()
			return false
		}
		if wait := p.inflight; wait != nil {
			p.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return false
			}
		}
		wait := make(chan struct{})
		p.inflight = wait
		p.mu.Unlock()

		return p.run(ctx, e, wait)
	}
}

func (p *sharedResolvePrefetch) run(ctx context.Context, e *executor, wait chan struct{}) bool {
	published := false
	defer func() {
		if !published {
			p.mu.Lock()
			p.inflight = nil
			close(wait)
			p.mu.Unlock()
		}
	}()
	tmpLoaders := newLoadersWithVaultPaths(e.deps, e.schema, e.loaders.vaultPaths, e.sharedNotePathCache)
	targetsReq := make([]noderead.NodeTarget, len(p.inputs))
	for i, input := range p.inputs {
		targetsReq[i] = noderead.NodeTarget{Input: input}
	}
	result, err := tmpLoaders.scope.Resolve(ctx, noderead.ResolveRequest{
		Targets: targetsReq,
		Hydrate: noderead.HydrateOptions{Profile: noderead.HydrateSummary, NoteFields: p.noteFields},
	})
	if err != nil {
		p.mu.Lock()
		if ctx.Err() == nil {
			p.failed = true
		}
		p.inflight = nil
		close(wait)
		published = true
		p.mu.Unlock()
		return false
	}
	targets, noteViews := collectPrefetchedResolveResult(p.inputs, result)
	recordsByPath := make(map[string]noderead.NodeRecord, len(noteViews))
	for _, rec := range noteViews {
		if rec.Path != "" {
			recordsByPath[rec.Path] = rec
		}
	}
	notePaths := make([]string, 0, len(p.inputs))
	seenPaths := make(map[string]struct{}, len(p.inputs))
	for _, input := range p.inputs {
		outcome, ok := targets[input]
		if !ok || !outcome.ok || isCodeNodeKind(outcome.ref.Kind) || outcome.ref.NotePath == "" {
			continue
		}
		if _, dup := seenPaths[outcome.ref.NotePath]; dup {
			continue
		}
		seenPaths[outcome.ref.NotePath] = struct{}{}
		notePaths = append(notePaths, outcome.ref.NotePath)
	}
	storedByPath := make(map[string]string, len(notePaths)*2)
	typesByPath := make(map[string]semdb.OntologyNoteTypeRow)
	typeKnownPaths := make(map[string]bool, len(notePaths))
	if len(notePaths) > 0 {
		if canonical, err := tmpLoaders.scope.StoredNotePaths(ctx, notePaths); err == nil {
			for i, rawPath := range notePaths {
				storedByPath[rawPath] = canonical[i]
				storedByPath[canonical[i]] = canonical[i]
			}
			if rows, err := tmpLoaders.scope.TypesByPaths(ctx, canonical); err == nil {
				for _, canon := range canonical {
					typeKnownPaths[canon] = true
				}
				for path, row := range rows {
					typesByPath[path] = row
				}
			}
		}
	}
	p.mu.Lock()
	if ctx.Err() == nil {
		p.targets = targets
		p.recordsByPath = recordsByPath
		p.storedByPath = storedByPath
		p.typesByPath = typesByPath
		p.typeKnownPaths = typeKnownPaths
		p.ready = true
	}
	ready := p.ready
	p.inflight = nil
	close(wait)
	published = true
	p.mu.Unlock()
	return ready
}

func (e *executor) applySharedResolvePrefetch(ctx context.Context, input string) {
	p := e.sharedResolvePrefetch
	if !p.hasInput(input) || !p.ensure(ctx, e) {
		return
	}
	outcome, ok := p.targets[input]
	if !ok {
		return
	}
	if e.prefetchedTargets == nil {
		e.prefetchedTargets = make(map[string]prefetchedTargetResult, 1)
	}
	e.prefetchedTargets[input] = outcome
	if !outcome.ok || isCodeNodeKind(outcome.ref.Kind) || outcome.ref.NotePath == "" {
		return
	}
	canon := outcome.ref.NotePath
	if stored, hasStored := p.storedByPath[outcome.ref.NotePath]; hasStored {
		canon = stored
		if e.prefetchedStoredPaths == nil {
			e.prefetchedStoredPaths = make(map[string]string, 2)
		}
		e.prefetchedStoredPaths[outcome.ref.NotePath] = canon
		e.prefetchedStoredPaths[canon] = canon
	}
	if p.typeKnownPaths[canon] {
		row, hasType := p.typesByPath[canon]
		e.loaders.seedResolvedType(canon, row, hasType)
	}
	if rec, hasRec := p.recordsByPath[canon]; hasRec {
		e.loaders.rememberHydratedNoteRecords([]noderead.NodeRecord{rec}, p.noteFields)
	}
}
