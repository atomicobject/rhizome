package query

import (
	"context"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/vektah/gqlparser/v2/ast"
)

type prefetchedTargetResult struct {
	ref        ontology.NodeRef
	candidates []ontology.NodeRef
	ok         bool
}

func normalizeResolvedNoteRef(input string, ref ontology.NodeRef) ontology.NodeRef {
	if (ref.Kind == "" || ref.Kind == ontology.NodeKindNote) && ref.Fragment == "" && ref.NodeID == "" && !noderead.InputSpecifiesStructuralSelector(input) {
		ref.Structural = ""
	}
	return ref
}

func collectPrefetchedResolveResult(unique []string, result noderead.ResolveResult) (map[string]prefetchedTargetResult, []noderead.NodeRecord) {
	ambiguous := make(map[string][]ontology.NodeRef)
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Code == "target_ambiguous" && len(diagnostic.Candidates) > 1 {
			if _, exists := ambiguous[diagnostic.Input]; !exists {
				ambiguous[diagnostic.Input] = sortedUniqueNodeRefs(diagnostic.Candidates)
			}
		}
	}
	firstResolved := make(map[string]noderead.ResolvedNode, len(result.Resolved))
	noteViews := make([]noderead.NodeRecord, 0, len(result.Resolved))
	for _, resolved := range result.Resolved {
		if _, exists := firstResolved[resolved.Input]; !exists {
			firstResolved[resolved.Input] = resolved
		}
		if resolved.Record.Path != "" && (resolved.Ref.Kind == "" || resolved.Ref.Kind == ontology.NodeKindNote) {
			noteViews = append(noteViews, resolved.Record)
		}
	}
	targets := make(map[string]prefetchedTargetResult, len(unique))
	for _, target := range unique {
		if cands, isAmb := ambiguous[target]; isAmb {
			targets[target] = prefetchedTargetResult{candidates: cands, ok: false}
			continue
		}
		resolved, found := firstResolved[target]
		if !found {
			targets[target] = prefetchedTargetResult{ok: false}
			continue
		}
		if strings.TrimSpace(resolved.Record.Path) == "" && strings.TrimSpace(resolved.Ref.TypeName) == "" {
			targets[target] = prefetchedTargetResult{ok: false}
			continue
		}
		ref := normalizeResolvedNoteRef(target, resolved.Ref)
		targets[target] = prefetchedTargetResult{ref: ref, ok: !ref.IsZero()}
	}
	return targets, noteViews
}

func (e *executor) resolveNodeRefTarget(ctx context.Context, target string) (ontology.NodeRef, bool, error) {
	ref, _, ok, err := e.resolveNodeRefTargetCandidates(ctx, target)
	return ref, ok, err
}

func (e *executor) resolveNodeRefTargetCandidates(ctx context.Context, target string) (ontology.NodeRef, []ontology.NodeRef, bool, error) {
	return e.resolveNodeRefTargetCandidatesWithFields(ctx, target, nil)
}

func (e *executor) resolveNodeRefTargetCandidatesWithFields(ctx context.Context, target string, noteFields *noderead.NoteHydrateFields) (ontology.NodeRef, []ontology.NodeRef, bool, error) {
	target = strings.TrimSpace(target)
	if target == "" || e.loaders == nil || e.loaders.scope == nil {
		return ontology.NodeRef{}, nil, false, nil
	}
	if cached, hit := e.prefetchedTargets[target]; hit {
		return cached.ref, cached.candidates, cached.ok, nil
	}
	result, err := e.resolveTargetIdentityWithFields(ctx, target, noteFields)
	if err != nil {
		return ontology.NodeRef{}, nil, false, err
	}
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Code == "target_ambiguous" && len(diagnostic.Candidates) > 1 {
			return ontology.NodeRef{}, sortedUniqueNodeRefs(diagnostic.Candidates), false, nil
		}
	}
	if len(result.Resolved) == 0 {
		return ontology.NodeRef{}, nil, false, nil
	}
	resolved := result.Resolved[0]
	// A blank hydrated record has no catalog-backed note payload. Keep code
	// fallback available without inventing a note or repeating Scope resolution.
	if strings.TrimSpace(resolved.Record.Path) == "" && strings.TrimSpace(resolved.Ref.TypeName) == "" {
		return ontology.NodeRef{}, nil, false, nil
	}
	if resolved.Record.Path != "" && (resolved.Ref.Kind == "" || resolved.Ref.Kind == ontology.NodeKindNote) {
		e.loaders.rememberHydratedNoteRecords([]noderead.NodeRecord{resolved.Record}, noteFields)
	}
	ref := normalizeResolvedNoteRef(target, resolved.Ref)
	return ref, nil, !ref.IsZero(), nil
}

// prefetchResolveTargets batches Scope.Resolve across multiple target strings
// (such as non-explicit refs in nodes(refs:)) while preserving exact per-target
// ambiguity, code-fallback, and hydration semantics. Errors are not cached so
// individual reads surface them identically.
func (e *executor) prefetchResolveTargets(ctx context.Context, inputs []string, noteFields *noderead.NoteHydrateFields) {
	if e == nil || e.loaders == nil || e.loaders.scope == nil || len(inputs) == 0 {
		return
	}
	unique := make([]string, 0, len(inputs))
	seen := make(map[string]struct{}, len(inputs))
	for _, raw := range inputs {
		target := strings.TrimSpace(raw)
		if target == "" {
			continue
		}
		if _, already := e.prefetchedTargets[target]; already {
			continue
		}
		if _, dup := seen[target]; dup {
			continue
		}
		seen[target] = struct{}{}
		unique = append(unique, target)
	}
	if len(unique) == 0 {
		return
	}
	targets := make([]noderead.NodeTarget, len(unique))
	for i, target := range unique {
		targets[i] = noderead.NodeTarget{Input: target}
	}
	result, err := e.loaders.scope.Resolve(ctx, noderead.ResolveRequest{
		Targets: targets,
		Hydrate: noderead.HydrateOptions{Profile: noderead.HydrateSummary, NoteFields: noteFields},
	})
	if err != nil {
		return
	}
	resolvedTargets, noteViews := collectPrefetchedResolveResult(unique, result)
	if len(noteViews) > 0 {
		e.loaders.rememberHydratedNoteRecords(noteViews, noteFields)
	}
	if e.prefetchedTargets == nil {
		e.prefetchedTargets = make(map[string]prefetchedTargetResult, len(resolvedTargets))
	}
	for target, outcome := range resolvedTargets {
		e.prefetchedTargets[target] = outcome
	}
}

// Query consumers need canonical identity and records, not link spelling or fix
// plans. Keep catalog resolution and ambiguity handling inside the shared scope.
func (e *executor) resolveTargetIdentityWithFields(ctx context.Context, target string, noteFields *noderead.NoteHydrateFields) (noderead.ResolveResult, error) {
	return e.loaders.scope.Resolve(ctx, noderead.ResolveRequest{
		Targets: []noderead.NodeTarget{{Input: target}},
		Hydrate: noderead.HydrateOptions{Profile: noderead.HydrateSummary, NoteFields: noteFields},
	})
}

func (e *executor) resolveSelectionHydrateFields(set ast.SelectionSet) *noderead.NoteHydrateFields {
	mask := &noderead.NoteHydrateFields{
		NeedMetadata:   true,
		NeedTypes:      true,
		OnlyProperties: []string{ontoschema.TypeFieldName()},
	}
	var walk func(ast.SelectionSet, map[string]bool)
	walk = func(selSet ast.SelectionSet, seen map[string]bool) {
		for _, selection := range selSet {
			switch current := selection.(type) {
			case *ast.Field:
				if current.Name == "title" {
					mask.NeedTitleRole = true
				}
			case *ast.InlineFragment:
				walk(current.SelectionSet, seen)
			case *ast.FragmentSpread:
				if seen[current.Name] {
					continue
				}
				seen[current.Name] = true
				if fragment := e.fragments.ForName(current.Name); fragment != nil {
					walk(fragment.SelectionSet, seen)
				}
			}
		}
	}
	walk(set, make(map[string]bool))
	return mask
}

func (e *executor) compileNodeBatchHydrateFields(set ast.SelectionSet) (*noderead.NoteHydrateFields, noteAssessmentNeed) {
	var nodeSet ast.SelectionSet
	var walkItems func(ast.SelectionSet, map[string]bool)
	walkItems = func(selSet ast.SelectionSet, seen map[string]bool) {
		for _, sel := range selSet {
			switch current := sel.(type) {
			case *ast.Field:
				if current.Name == "node" {
					nodeSet = append(nodeSet, current.SelectionSet...)
				}
			case *ast.InlineFragment:
				walkItems(current.SelectionSet, seen)
			case *ast.FragmentSpread:
				if seen[current.Name] {
					continue
				}
				seen[current.Name] = true
				if frag := e.fragments.ForName(current.Name); frag != nil {
					walkItems(frag.SelectionSet, seen)
				}
			}
		}
	}
	var walkBatch func(ast.SelectionSet, map[string]bool)
	walkBatch = func(selSet ast.SelectionSet, seen map[string]bool) {
		for _, sel := range selSet {
			switch current := sel.(type) {
			case *ast.Field:
				if current.Name == "items" {
					walkItems(current.SelectionSet, make(map[string]bool))
				}
			case *ast.InlineFragment:
				walkBatch(current.SelectionSet, seen)
			case *ast.FragmentSpread:
				if seen[current.Name] {
					continue
				}
				seen[current.Name] = true
				if frag := e.fragments.ForName(current.Name); frag != nil {
					walkBatch(frag.SelectionSet, seen)
				}
			}
		}
	}
	walkBatch(set, make(map[string]bool))
	typeFieldKey := ontoschema.TypeFieldName()
	if len(nodeSet) == 0 {
		return &noderead.NoteHydrateFields{
			NeedMetadata:   true,
			NeedTypes:      true,
			OnlyProperties: []string{typeFieldKey},
		}, noteAssessmentNone
	}
	needs := e.compileNoteSelectionNeeds(nodeSet, nil, nil, nil)
	if needs != nil {
		needs.NeedMetadata = true
		needs.NeedTypes = true
		if !needs.AllProperties {
			hasType := false
			for _, prop := range needs.OnlyProperties {
				if strings.EqualFold(strings.TrimSpace(prop), typeFieldKey) {
					hasType = true
					break
				}
			}
			if !hasType {
				needs.OnlyProperties = append(needs.OnlyProperties, typeFieldKey)
			}
		}
	}
	var allNoteTypes []string
	if e != nil && e.schema != nil {
		allNoteTypes = make([]string, 0, len(e.schema.Types))
		for name, nt := range e.schema.Types {
			if nt != nil && nt.Role != ontoschema.TypeRoleEmbeddedNode {
				allNoteTypes = append(allNoteTypes, name)
			}
		}
	}
	assessmentNeed := e.selectionNoteAssessmentNeed(nodeSet, allNoteTypes)
	return needs, assessmentNeed
}

func newLoadersWithSharedPaths(deps Deps, schema *ontoschema.Schema, sharedPaths *noderead.SharedNotePathCache) (*loaders, error) {
	vaultPaths, err := paths.NewVaultPaths(deps.VaultDef.BasePath())
	if err != nil {
		return nil, err
	}
	return newLoadersWithVaultPaths(deps, schema, vaultPaths, sharedPaths), nil
}

func (l *loaders) noteByPath(ctx context.Context, notePath string) (*noteRecord, error) {
	return l.noteByPathWithFields(ctx, notePath, nil)
}

func (l *loaders) noteByPathWithFields(ctx context.Context, notePath string, fields *noderead.NoteHydrateFields) (*noteRecord, error) {
	records, err := l.recordsForPathsWithFields(ctx, []string{notePath}, fields)
	if err != nil || len(records) == 0 {
		return nil, err
	}
	return records[0], nil
}

func (l *loaders) seedResolvedType(notePath string, row semdb.OntologyNoteTypeRow, hasType bool) {
	if l == nil {
		return
	}
	notePath = strings.TrimSpace(notePath)
	if notePath == "" {
		return
	}
	l.typeKnown[notePath] = true
	if hasType {
		l.seedNoteTypes(map[string]semdb.OntologyNoteTypeRow{notePath: row})
	}
}

func (l *loaders) rememberHydratedNoteRecords(views []noderead.NodeRecord, fields *noderead.NoteHydrateFields) {
	if len(views) == 0 {
		return
	}
	records := noteRecordsFromNodeRecords(views)
	for _, record := range records {
		if record == nil || record.Path == "" {
			continue
		}
		l.recordKnown[record.Path] = true
		if existing := l.recordByPath[record.Path]; existing != nil {
			mergeNoteRecord(existing, record)
		} else {
			l.recordByPath[record.Path] = record
		}
		st := l.recordState[record.Path]
		if st == nil {
			st = &loadersHydrateState{}
			l.recordState[record.Path] = st
		}
		st.mark(fields)
	}
}
