package query

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/vektah/gqlparser/v2/ast"
)

type neighborhoodGroupKey struct {
	direction  noderead.TraversalDirection
	relation   string
	targetType string
	structural bool
}

type neighborhoodGroup struct {
	neighborhoodGroupKey
	count  int
	sample ontology.NodeRef
}

func summarizeNeighborhoodGroups(edges []noderead.NeighborhoodEdge) []neighborhoodGroup {
	if len(edges) == 0 {
		return nil
	}
	groups := make([]neighborhoodGroup, 0)
	indexByKey := make(map[neighborhoodGroupKey]int)
	for _, edge := range edges {
		dir := edge.Direction
		if dir != noderead.TraversalDirectionInbound {
			dir = noderead.TraversalDirectionOutbound
		}
		relation := strings.TrimSpace(edge.RelationName)
		targetType := strings.TrimSpace(firstNonEmpty(edge.TargetType, edge.Target.TypeName))
		key := neighborhoodGroupKey{
			direction:  dir,
			relation:   relation,
			targetType: targetType,
			structural: edge.Structural,
		}
		if idx, exists := indexByKey[key]; exists {
			groups[idx].count++
			continue
		}
		indexByKey[key] = len(groups)
		groups = append(groups, neighborhoodGroup{
			neighborhoodGroupKey: key,
			count:                1,
			sample:               edge.Target,
		})
	}
	slices.SortFunc(groups, func(a, b neighborhoodGroup) int {
		if a.count != b.count {
			return b.count - a.count
		}
		if a.direction != b.direction {
			return strings.Compare(traversalDirectionGraphQLValue(a.direction), traversalDirectionGraphQLValue(b.direction))
		}
		if a.relation != b.relation {
			return strings.Compare(a.relation, b.relation)
		}
		if a.structural != b.structural {
			if a.structural {
				return -1
			}
			return 1
		}
		return strings.Compare(a.targetType, b.targetType)
	})
	return groups
}

func (e *executor) resolveNeighborhoodSelectionSet(ctx context.Context, source ontology.NodeRef, canonicalSource bool, field *ast.Field, path []string) map[string]any {
	args := e.fieldArgs(field)
	first := intValue(args["first"], 20)
	if first <= 0 {
		first = 20
	}
	if first > nestedFieldFirstMax {
		first = nestedFieldFirstMax
	}
	wantsNodes := e.selectionHasField(field.SelectionSet, "nodes")
	if e.deferNodeRootReads {
		target := make(map[string]any)
		e.pendingNeighborhoods = append(e.pendingNeighborhoods, &pendingNeighborhood{
			target:          target,
			source:          source,
			canonicalSource: canonicalSource,
			field:           field,
			path:            cloneStrings(path),
			order:           e.nextExecOrder(),
			direction:       traversalDirectionValue(args["direction"]),
			relation:        strings.TrimSpace(stringValue(args["relation"])),
			targetType:      strings.TrimSpace(stringValue(args["type"])),
			first:           first,
			wantsNodes:      wantsNodes,
		})
		return target
	}
	var hydrateOpts noderead.HydrateOptions
	if wantsNodes {
		hydrateOpts = noderead.HydrateOptions{Profile: noderead.HydrateSummary}
	}
	req := noderead.NeighborhoodRequest{
		Sources:           []ontology.NodeRef{source},
		CanonicalSources:  canonicalSource,
		Direction:         traversalDirectionValue(args["direction"]),
		RelationNames:     optionalSingle(stringValue(args["relation"])),
		IncludeStructural: true,
		IncludeAmbient:    true,
		TargetTypes:       optionalSingle(stringValue(args["type"])),
		FirstPerSource:    first,
		FirstTotal:        first,
		Hydrate:           hydrateOpts,
	}
	result := noderead.NeighborhoodResult{}
	if e.loaders != nil && e.loaders.scope != nil {
		var err error
		result, err = e.loaders.scope.Neighborhood(ctx, req)
		if err != nil {
			e.addError(path, err.Error())
			result = noderead.NeighborhoodResult{}
		}
	}
	truncated := false
	if len(result.Sources) > 0 {
		truncated = result.Sources[0].Truncated
	}
	if truncated {
		e.addTruncation(path, len(result.Edges), first)
	}
	out := make(map[string]any)
	e.populateNeighborhoodSelectionSet(out, field.SelectionSet, path, result.Edges, truncated, func(set ast.SelectionSet, fieldPath []string) []any {
		nodes := make([]any, 0, len(result.Nodes))
		for _, record := range result.Nodes {
			if node, err := e.rootNodeFromRef(ctx, record.Ref); err == nil && node != nil {
				nodes = append(nodes, e.resolveAnyNodeSelectionSet(ctx, node, set, fieldPath))
			}
		}
		return nodes
	})
	return out
}

func (e *executor) populateNeighborhoodSelectionSet(out map[string]any, set ast.SelectionSet, path []string, edges []noderead.NeighborhoodEdge, truncated bool, resolveNodes func(ast.SelectionSet, []string) []any) {
	var grouped []neighborhoodGroup
	var groupedReady bool
	resolved := e.resolveSelections(set, path, "unsupported selection on NodeNeighborhood", func(condition string) bool {
		return condition == "" || condition == "NodeNeighborhood"
	}, func(current *ast.Field, fieldPath []string) (any, bool) {
		switch current.Name {
		case "__typename":
			return "NodeNeighborhood", true
		case "edges":
			rows := make([]any, 0, len(edges))
			for _, edge := range edges {
				rows = append(rows, e.resolveRelationEdgeSelectionSet(edge, current.SelectionSet, fieldPath))
			}
			return rows, true
		case "groups":
			if !groupedReady {
				grouped = summarizeNeighborhoodGroups(edges)
				groupedReady = true
			}
			rows := make([]any, 0, len(grouped))
			for _, group := range grouped {
				rows = append(rows, e.resolveNeighborhoodGroupSelectionSet(group, current.SelectionSet, fieldPath))
			}
			return rows, true
		case "nodes":
			if resolveNodes == nil {
				return []any{}, true
			}
			return resolveNodes(current.SelectionSet, fieldPath), true
		case "truncated":
			return truncated, true
		default:
			e.addError(fieldPath, fmt.Sprintf("field %q does not exist on NodeNeighborhood", current.Name))
			return nil, false
		}
	})
	maps.Copy(out, resolved)
}

func (e *executor) emptyNeighborhoodSelectionSet(set ast.SelectionSet, path []string) map[string]any {
	out := make(map[string]any)
	e.populateNeighborhoodSelectionSet(out, set, path, nil, false, nil)
	return out
}

func (e *executor) resolveNeighborhoodGroupSelectionSet(group neighborhoodGroup, set ast.SelectionSet, path []string) map[string]any {
	return e.resolveSelections(set, path, "unsupported selection on NodeNeighborhoodGroup", func(condition string) bool {
		return condition == "" || condition == "NodeNeighborhoodGroup"
	}, func(field *ast.Field, fieldPath []string) (any, bool) {
		switch field.Name {
		case "__typename":
			return "NodeNeighborhoodGroup", true
		case "direction":
			return traversalDirectionGraphQLValue(group.direction), true
		case "relation":
			return emptyNil(group.relation), true
		case "targetType":
			return emptyNil(group.targetType), true
		case "structural":
			return group.structural, true
		case "count":
			return group.count, true
		case "sample":
			return e.nodeRefGraphQLValue(group.sample, field.SelectionSet), true
		default:
			e.addError(fieldPath, fmt.Sprintf("field %q does not exist on NodeNeighborhoodGroup", field.Name))
			return nil, false
		}
	})
}

func (e *executor) resolveRelationEdgeSelectionSet(edge noderead.NeighborhoodEdge, set ast.SelectionSet, path []string) map[string]any {
	return e.resolveSelections(set, path, "unsupported selection on NodeRelationEdge", func(condition string) bool {
		return condition == "" || condition == "NodeRelationEdge"
	}, func(field *ast.Field, fieldPath []string) (any, bool) {
		switch field.Name {
		case "__typename":
			return "NodeRelationEdge", true
		case "source":
			return e.nodeRefGraphQLValue(edge.Source, field.SelectionSet), true
		case "target":
			return e.nodeRefGraphQLValue(edge.Target, field.SelectionSet), true
		case "direction":
			return traversalDirectionGraphQLValue(edge.Direction), true
		case "relation":
			return emptyNil(edge.RelationName), true
		case "provenance":
			return emptyNil(edge.Provenance), true
		case "structural":
			return edge.Structural, true
		case "targetType":
			return emptyNil(edge.TargetType), true
		case "depth":
			return edge.Depth, true
		default:
			e.addError(fieldPath, fmt.Sprintf("field %q does not exist on NodeRelationEdge", field.Name))
			return nil, false
		}
	})
}

func (e *executor) resolveLocalGraphSelectionSet(ctx context.Context, source ontology.NodeRef, field *ast.Field, path []string) map[string]any {
	args := e.fieldArgs(field)
	nodeLimit := boundedInt(args["nodeLimit"], 50, 500)
	edgeLimit := boundedInt(args["edgeLimit"], 100, 1000)
	result := noderead.GraphResult{}
	if e.loaders != nil && e.loaders.scope != nil {
		var err error
		req := noderead.GraphRequest{
			Sources:          []ontology.NodeRef{source},
			Profile:          graphProfileValue(args["profile"]),
			NodeLimit:        nodeLimit,
			EdgeLimit:        edgeLimit,
			IncludeCodeEdges: boolValue(args["includeCodeEdges"]),
			Diagnostics:      false,
		}
		result, err = e.loaders.scope.Graph(ctx, req)
		if err == nil && len(result.Nodes) == 0 && len(result.Edges) == 0 && (source.Kind == ontology.NodeKindEmbedded || source.Kind == ontology.NodeKindSection) {
			req.Sources = []ontology.NodeRef{{NotePath: source.NotePath, Kind: ontology.NodeKindNote, TypeName: source.TypeName}}
			result, err = e.loaders.scope.Graph(ctx, req)
		}
		if err != nil {
			e.addError(path, err.Error())
			result = noderead.GraphResult{}
		}
	}
	truncated := len(result.Nodes) >= nodeLimit || len(result.Edges) >= edgeLimit
	out := make(map[string]any)
	for _, selection := range field.SelectionSet {
		current, ok := selection.(*ast.Field)
		if !ok {
			continue
		}
		key := responseKey(current)
		switch current.Name {
		case "__typename":
			out[key] = current.ObjectDefinition.Name
		case "nodes":
			nodes := make([]any, 0, len(result.Nodes))
			for _, node := range result.Nodes {
				nodes = append(nodes, e.resolveLocalGraphNodeSelectionSet(node, current.SelectionSet, append(path, key)))
			}
			out[key] = nodes
		case "edges":
			edges := make([]any, 0, len(result.Edges))
			for _, edge := range result.Edges {
				edges = append(edges, e.resolveLocalGraphEdgeSelectionSet(edge, current.SelectionSet, append(path, key)))
			}
			out[key] = edges
		case "truncated":
			out[key] = truncated
		case "diagnostics":
			out[key] = result.Diagnostics
		default:
			e.addError(append(path, key), fmt.Sprintf("field %q does not exist on LocalGraph", current.Name))
		}
	}
	return out
}

func (e *executor) emptyLocalGraphSelectionSet(set ast.SelectionSet, path []string) map[string]any {
	out := make(map[string]any)
	for _, selection := range set {
		field, ok := selection.(*ast.Field)
		if !ok {
			continue
		}
		key := responseKey(field)
		switch field.Name {
		case "__typename":
			out[key] = field.ObjectDefinition.Name
		case "nodes", "edges":
			out[key] = []any{}
		case "truncated":
			out[key] = false
		case "diagnostics":
			out[key] = nil
		default:
			e.addError(append(path, key), fmt.Sprintf("field %q does not exist on LocalGraph", field.Name))
		}
	}
	return out
}

func (e *executor) resolveLocalGraphNodeSelectionSet(node noderead.GraphEndpoint, set ast.SelectionSet, path []string) map[string]any {
	out := make(map[string]any)
	for _, selection := range set {
		field, ok := selection.(*ast.Field)
		if !ok {
			continue
		}
		key := responseKey(field)
		switch field.Name {
		case "__typename":
			out[key] = field.ObjectDefinition.Name
		case "id":
			out[key] = node.ID
		case "ref":
			if strings.TrimSpace(queryLocatorKey(node.Ref)) == "" {
				out[key] = nil
			} else {
				out[key] = e.nodeRefGraphQLValue(node.Ref, field.SelectionSet)
			}
		case "nodeKind":
			out[key] = strings.ToUpper(string(node.Kind))
		case "path":
			out[key] = emptyNil(node.Path)
		case "notePath":
			out[key] = emptyNil(node.NotePath)
		case "nodeId":
			out[key] = emptyNil(node.NodeID)
		case "typeName":
			out[key] = emptyNil(node.TypeName)
		case "title":
			out[key] = firstNonEmpty(node.Label, node.Path, node.ID)
		case "sourceLocator":
			out[key] = emptyNil(node.SourceLocator)
		case "parentId":
			out[key] = emptyNil(node.ParentID)
		default:
			e.addError(append(path, key), fmt.Sprintf("field %q does not exist on LocalGraphNode", field.Name))
		}
	}
	return out
}

func (e *executor) resolveLocalGraphEdgeSelectionSet(edge noderead.GraphReadEdge, set ast.SelectionSet, path []string) map[string]any {
	out := make(map[string]any)
	for _, selection := range set {
		field, ok := selection.(*ast.Field)
		if !ok {
			continue
		}
		key := responseKey(field)
		switch field.Name {
		case "__typename":
			out[key] = field.ObjectDefinition.Name
		case "source":
			out[key] = edge.Source
		case "target":
			out[key] = edge.Target
		case "kind":
			out[key] = edge.Kind
		case "relation":
			out[key] = emptyNil(edge.RelationName)
		case "relationLabel":
			out[key] = emptyNil(edge.RelationLabel)
		case "occurrences":
			if edge.OccurrencesJSON == "" {
				out[key] = []any{}
			} else {
				out[key] = json.RawMessage(edge.OccurrencesJSON)
			}
		case "provenance":
			out[key] = emptyNil(edge.Provenance)
		case "structural":
			out[key] = edge.Structural
		case "weight":
			out[key] = edge.Weight
		case "confidence":
			out[key] = edge.Confidence
		default:
			e.addError(append(path, key), fmt.Sprintf("field %q does not exist on LocalGraphEdge", field.Name))
		}
	}
	return out
}
