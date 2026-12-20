package query

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/vektah/gqlparser/v2/ast"
)

// orderedTruncated binds a truncation event to its AST traversal order so
// deferred neighborhood fills preserve declaration-order deduplication.
type orderedTruncated struct {
	tr    truncatedRead
	order []int
}

type pendingNeighborhood struct {
	target          map[string]any
	source          ontology.NodeRef
	canonicalSource bool
	field           *ast.Field
	path            []string
	order           []int
	direction       noderead.TraversalDirection
	relation        string
	targetType      string
	first           int
	wantsNodes      bool
}

func rootFieldName(field *ast.Field) string {
	if field == nil {
		return ""
	}
	if field.Definition != nil && strings.TrimSpace(field.Definition.Name) != "" {
		return strings.TrimSpace(field.Definition.Name)
	}
	return strings.TrimSpace(field.Name)
}

func (e *executor) nextExecOrder() []int {
	e.nextSeq++
	if len(e.activeOrigin) > 0 {
		out := make([]int, len(e.activeOrigin)+1)
		copy(out, e.activeOrigin)
		out[len(e.activeOrigin)] = e.nextSeq
		return out
	}
	return []int{e.currentRootSlot, e.nextSeq}
}

func (e *executor) withExecOrigin(order []int, fn func()) {
	prev := e.activeOrigin
	e.activeOrigin = order
	defer func() { e.activeOrigin = prev }()
	fn()
}

func (e *executor) appendErrorValue(err Error) {
	e.errors = append(e.errors, err)
	if e.deferNodeRootReads {
		e.errorOrders = append(e.errorOrders, e.nextExecOrder())
	}
}

func (e *executor) appendWarningValue(warn Warning) {
	e.warnings = append(e.warnings, warn)
	if e.deferNodeRootReads {
		e.warningOrders = append(e.warningOrders, e.nextExecOrder())
	}
}

func sortByExecOrder[T any](items []T, orders [][]int) {
	if len(items) <= 1 || len(items) != len(orders) {
		return
	}
	indices := make([]int, len(items))
	for i := range indices {
		indices[i] = i
	}
	slices.SortStableFunc(indices, func(a, b int) int {
		return slices.Compare(orders[a], orders[b])
	})
	sortedItems := make([]T, len(items))
	sortedOrders := make([][]int, len(orders))
	for i, idx := range indices {
		sortedItems[i] = items[idx]
		sortedOrders[i] = orders[idx]
	}
	copy(items, sortedItems)
	copy(orders, sortedOrders)
}

func (e *executor) sortDeferredDiagnostics() {
	sortByExecOrder(e.errors, e.errorOrders)
	sortByExecOrder(e.warnings, e.warningOrders)
	if len(e.truncatedEvents) > 1 {
		slices.SortStableFunc(e.truncatedEvents, func(a, b orderedTruncated) int {
			return slices.Compare(a.order, b.order)
		})
	}
}

func (e *executor) finalizeDeferredOrders() {
	e.sortDeferredDiagnostics()
	for _, ev := range e.truncatedEvents {
		e.appendTruncationUnique(ev.tr.Path, ev.tr.Returned, ev.tr.Limit)
	}
	e.truncatedEvents = nil
}

// prewarmNodeRoots batches host path canonicalization, host type lookup,
// live-deletion statting, and parallel cold host projections for repeated
// aliased node(ref:) roots sharing one Scope.
func (e *executor) prewarmNodeRoots(ctx context.Context, fields []*ast.Field) {
	if ctx.Err() != nil || len(fields) < 2 || e.loaders == nil || e.loaders.scope == nil {
		return
	}
	hostPaths := make([]string, 0, len(fields))
	seenHost := make(map[string]struct{}, len(fields))
	type rawProjRef struct {
		rawHost string
		ref     ontology.NodeRef
	}
	rawProj := make([]rawProjRef, 0, len(fields))
	for _, field := range fields {
		args := e.fieldArgs(field)
		raw := strings.TrimSpace(stringValue(args["ref"]))
		if raw == "" {
			continue
		}
		ref, ok := explicitNodePathRefFromString(raw)
		if !ok || isCodeNodeKind(ref.Kind) {
			continue
		}
		if _, dup := seenHost[ref.NotePath]; !dup {
			seenHost[ref.NotePath] = struct{}{}
			hostPaths = append(hostPaths, ref.NotePath)
		}
		if ref.Fragment != "" || ref.NodeID != "" || ref.Structural != "" || e.selectionHasField(field.SelectionSet, "workspace") || e.selectionHasField(field.SelectionSet, "content") {
			rawProj = append(rawProj, rawProjRef{rawHost: ref.NotePath, ref: ref})
		}
	}
	if len(hostPaths) == 0 {
		return
	}
	canonical, err := e.loaders.scope.StoredNotePaths(ctx, hostPaths)
	if err != nil {
		return
	}
	canonicalByRaw := make(map[string]string, len(hostPaths))
	for i, rawHost := range hostPaths {
		if i < len(canonical) {
			canonicalByRaw[rawHost] = canonical[i]
		}
	}
	_, _ = e.loaders.ontologyTypesByPaths(ctx, canonical)

	if len(rawProj) == 0 {
		return
	}
	projRefs := make([]ontology.NodeRef, 0, len(rawProj))
	seenProj := make(map[string]struct{}, len(rawProj))
	for _, item := range rawProj {
		ref := item.ref
		if mapped, ok := canonicalByRaw[item.rawHost]; ok && mapped != "" {
			ref.NotePath = mapped
		}
		if e.noteSourceDeleted(ref.NotePath) {
			continue
		}
		key := noderead.RefIdentityKey(noderead.NormalizeRef(ref))
		if _, dup := seenProj[key]; dup {
			continue
		}
		seenProj[key] = struct{}{}
		projRefs = append(projRefs, ref)
	}
	if len(projRefs) > 1 {
		_, _ = e.loaders.scope.Projections(ctx, projRefs)
	}
}

func (e *executor) fillDeferredNodeRootReads(ctx context.Context) {
	for {
		changed := false
		if e.fillNeighborhoodsOnce(ctx) {
			changed = true
		}
		if e.fillWorkspaceFieldLinksOnce(ctx) {
			changed = true
		}
		if !changed {
			break
		}
	}
}

func (e *executor) fillNeighborhoodsOnce(ctx context.Context) bool {
	if len(e.pendingNeighborhoods) == 0 {
		return false
	}
	pending := e.pendingNeighborhoods
	e.pendingNeighborhoods = nil
	e.resolveNeighborhoodBatch(ctx, pending)
	return true
}

func (e *executor) resolveNeighborhoodBatch(ctx context.Context, pending []*pendingNeighborhood) {
	type batchKey struct {
		direction       noderead.TraversalDirection
		relation        string
		targetType      string
		first           int
		wantsNodes      bool
		canonicalSource bool
	}
	type batchGroup struct {
		key   batchKey
		items []*pendingNeighborhood
	}
	groups := make(map[batchKey]*batchGroup)
	var groupOrder []batchKey
	for _, item := range pending {
		k := batchKey{
			direction:       item.direction,
			relation:        item.relation,
			targetType:      item.targetType,
			first:           item.first,
			wantsNodes:      item.wantsNodes,
			canonicalSource: item.canonicalSource,
		}
		g, ok := groups[k]
		if !ok {
			g = &batchGroup{key: k}
			groups[k] = g
			groupOrder = append(groupOrder, k)
		}
		g.items = append(g.items, item)
	}

	for _, k := range groupOrder {
		g := groups[k]
		sources := make([]ontology.NodeRef, 0, len(g.items))
		sourceIndexByKey := make(map[string]int, len(g.items))
		for _, item := range g.items {
			norm := noderead.NormalizeRef(item.source)
			if norm.IsZero() || strings.TrimSpace(norm.NotePath) == "" {
				continue
			}
			sKey := noderead.RefIdentityKey(norm)
			if _, dup := sourceIndexByKey[sKey]; !dup {
				sourceIndexByKey[sKey] = len(sources)
				sources = append(sources, item.source)
			}
		}

		var hydrateOpts noderead.HydrateOptions
		if k.wantsNodes {
			hydrateOpts = noderead.HydrateOptions{Profile: noderead.HydrateSummary}
		}
		firstTotal := 0
		if len(sources) == 1 {
			firstTotal = k.first
		}
		req := noderead.NeighborhoodRequest{
			Sources:           sources,
			CanonicalSources:  k.canonicalSource,
			Direction:         k.direction,
			RelationNames:     optionalSingle(k.relation),
			IncludeStructural: true,
			IncludeAmbient:    true,
			TargetTypes:       optionalSingle(k.targetType),
			FirstPerSource:    k.first,
			FirstTotal:        firstTotal,
			Hydrate:           hydrateOpts,
		}
		result := noderead.NeighborhoodResult{}
		var reqErr error
		if e.loaders != nil && e.loaders.scope != nil && len(sources) > 0 {
			result, reqErr = e.loaders.scope.Neighborhood(ctx, req)
		}
		if reqErr != nil {
			if ctx.Err() == nil && len(sources) > 1 {
				e.resolveNeighborhoodItemsIndividually(ctx, g.items)
				continue
			}
			for _, item := range g.items {
				e.withExecOrigin(item.order, func() {
					e.addError(item.path, reqErr.Error())
					e.populateNeighborhoodTarget(ctx, item.target, item.field.SelectionSet, item.path, noderead.NeighborhoodSourceResult{}, nil)
				})
			}
			continue
		}

		sourceResultByKey := make(map[string]noderead.NeighborhoodSourceResult, len(result.Sources))
		for _, src := range result.Sources {
			sourceResultByKey[noderead.RefIdentityKey(noderead.NormalizeRef(src.Source))] = src
		}
		lookupSourceResult := func(source ontology.NodeRef) noderead.NeighborhoodSourceResult {
			norm := noderead.NormalizeRef(source)
			key := noderead.RefIdentityKey(norm)
			if src, ok := sourceResultByKey[key]; ok {
				return src
			}
			if alias := norm.String(); alias != "" {
				if src, ok := result.BySource[alias]; ok {
					return src
				}
			}
			if len(result.Sources) == len(sources) {
				if idx, ok := sourceIndexByKey[key]; ok && idx < len(result.Sources) {
					return result.Sources[idx]
				}
			}
			for _, src := range result.Sources {
				cand := noderead.NormalizeRef(src.Source)
				if cand.NotePath != norm.NotePath || cand.Kind != norm.Kind {
					continue
				}
				if (norm.Fragment != "" && cand.Fragment == norm.Fragment) || (norm.NodeID != "" && cand.NodeID == norm.NodeID) {
					return src
				}
			}
			return noderead.NeighborhoodSourceResult{}
		}

		var hydratedByRefKey map[string]noderead.NodeRecord
		if k.wantsNodes && len(result.Nodes) > 0 {
			hydratedByRefKey = make(map[string]noderead.NodeRecord, len(result.Nodes)*2)
			noteViews := make([]noderead.NodeView, 0, len(result.Nodes))
			for _, rec := range result.Nodes {
				norm := noderead.NormalizeRef(rec.Ref)
				hydratedByRefKey[noderead.RefIdentityKey(norm)] = rec
				if norm.Kind == "" || norm.Kind == ontology.NodeKindNote {
					noteViews = append(noteViews, rec)
					hydratedByRefKey[noderead.RefIdentityKey(ontology.NodeRef{NotePath: rec.Path, Kind: ontology.NodeKindNote})] = rec
				}
			}
			if len(noteViews) > 0 {
				e.loaders.rememberNodeViews(noteViews)
			}
		}

		for _, item := range g.items {
			srcRes := lookupSourceResult(item.source)
			e.withExecOrigin(item.order, func() {
				if srcRes.Truncated {
					e.addTruncation(item.path, len(srcRes.Edges), item.first)
				}
				e.populateNeighborhoodTarget(ctx, item.target, item.field.SelectionSet, item.path, srcRes, hydratedByRefKey)
			})
		}
	}
}

func (e *executor) resolveNeighborhoodItemsIndividually(ctx context.Context, items []*pendingNeighborhood) {
	for _, item := range items {
		e.withExecOrigin(item.order, func() {
			var hydrateOpts noderead.HydrateOptions
			if item.wantsNodes {
				hydrateOpts = noderead.HydrateOptions{Profile: noderead.HydrateSummary}
			}
			req := noderead.NeighborhoodRequest{
				Sources:           []ontology.NodeRef{item.source},
				CanonicalSources:  item.canonicalSource,
				Direction:         item.direction,
				RelationNames:     optionalSingle(item.relation),
				IncludeStructural: true,
				IncludeAmbient:    true,
				TargetTypes:       optionalSingle(item.targetType),
				FirstPerSource:    item.first,
				FirstTotal:        item.first,
				Hydrate:           hydrateOpts,
			}
			result := noderead.NeighborhoodResult{}
			if e.loaders != nil && e.loaders.scope != nil {
				var err error
				result, err = e.loaders.scope.Neighborhood(ctx, req)
				if err != nil {
					e.addError(item.path, err.Error())
					e.populateNeighborhoodTarget(ctx, item.target, item.field.SelectionSet, item.path, noderead.NeighborhoodSourceResult{}, nil)
					return
				}
			}
			srcRes := noderead.NeighborhoodSourceResult{Edges: result.Edges}
			if len(result.Sources) > 0 {
				srcRes = result.Sources[0]
			}
			if srcRes.Truncated {
				e.addTruncation(item.path, len(srcRes.Edges), item.first)
			}
			var hydratedByRefKey map[string]noderead.NodeRecord
			if item.wantsNodes && len(result.Nodes) > 0 {
				hydratedByRefKey = make(map[string]noderead.NodeRecord, len(result.Nodes)*2)
				noteViews := make([]noderead.NodeView, 0, len(result.Nodes))
				for _, rec := range result.Nodes {
					norm := noderead.NormalizeRef(rec.Ref)
					hydratedByRefKey[noderead.RefIdentityKey(norm)] = rec
					if norm.Kind == "" || norm.Kind == ontology.NodeKindNote {
						noteViews = append(noteViews, rec)
						hydratedByRefKey[noderead.RefIdentityKey(ontology.NodeRef{NotePath: rec.Path, Kind: ontology.NodeKindNote})] = rec
					}
				}
				if len(noteViews) > 0 {
					e.loaders.rememberNodeViews(noteViews)
				}
			}
			e.populateNeighborhoodTarget(ctx, item.target, item.field.SelectionSet, item.path, srcRes, hydratedByRefKey)
		})
	}
}

func (e *executor) populateNeighborhoodTarget(ctx context.Context, out map[string]any, set ast.SelectionSet, path []string, srcRes noderead.NeighborhoodSourceResult, hydratedByRefKey map[string]noderead.NodeRecord) {
	for _, selection := range set {
		current, ok := selection.(*ast.Field)
		if !ok {
			continue
		}
		key := responseKey(current)
		switch current.Name {
		case "edges":
			edges := make([]any, 0, len(srcRes.Edges))
			for _, edge := range srcRes.Edges {
				edges = append(edges, e.resolveRelationEdgeSelectionSet(edge, current.SelectionSet, append(path, key)))
			}
			out[key] = edges
		case "nodes":
			seenTarget := make(map[string]struct{}, len(srcRes.Edges))
			nodes := make([]any, 0, len(srcRes.Edges))
			for _, edge := range srcRes.Edges {
				normTarget := noderead.NormalizeRef(edge.Target)
				tKey := noderead.RefIdentityKey(normTarget)
				if _, dup := seenTarget[tKey]; dup {
					continue
				}
				seenTarget[tKey] = struct{}{}
				rec, ok := hydratedByRefKey[tKey]
				if !ok && (normTarget.Kind == "" || normTarget.Kind == ontology.NodeKindNote) {
					rec, ok = hydratedByRefKey[noderead.RefIdentityKey(ontology.NodeRef{NotePath: normTarget.NotePath, Kind: ontology.NodeKindNote})]
				}
				if !ok {
					continue
				}
				if node, err := e.rootNodeFromRef(ctx, rec.Ref); err == nil && node != nil {
					nodes = append(nodes, e.resolveAnyNodeSelectionSet(ctx, node, current.SelectionSet, append(path, key)))
				}
			}
			out[key] = nodes
		case "truncated":
			out[key] = srcRes.Truncated
		default:
			e.addError(append(path, key), fmt.Sprintf("field %q does not exist on NodeNeighborhood", current.Name))
		}
	}
}
