package noderead

import (
	"context"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"strings"
)

func graphNodeRowsByID(rows []readmodel.GraphNodeRow) map[string]readmodel.GraphNodeRow {
	out := make(map[string]readmodel.GraphNodeRow, len(rows))
	for _, row := range rows {
		id := strings.TrimSpace(row.NodeID)
		if id == "" {
			continue
		}
		out[id] = row
		if ref := nodeRefFromGraphNodeRow(row); strings.TrimSpace(ref.NodeID) != "" {
			out[ref.NodeID] = row
		}
	}
	return out
}

func graphEmbedsSourceID(row readmodel.GraphNodeRow, visibleRows map[string]readmodel.GraphNodeRow, allRows map[string]readmodel.GraphNodeRow) string {
	for parentID := strings.TrimSpace(row.ParentNodeID); parentID != ""; {
		if parent, ok := visibleRows[parentID]; ok && ontology.NodeKind(parent.NodeKind) == ontology.NodeKindEmbedded {
			return graphEndpointID(GraphEndpointEmbedded, parent.NodeID)
		}
		parent, ok := allRows[parentID]
		if !ok {
			break
		}
		if ontology.NodeKind(parent.NodeKind) == ontology.NodeKindNote {
			return graphEndpointID(GraphEndpointNote, parent.NotePath)
		}
		parentID = strings.TrimSpace(parent.ParentNodeID)
	}
	return graphEndpointID(GraphEndpointNote, row.NotePath)
}

func graphSourceEndpointIDs(refs []ontology.NodeRef, rows []readmodel.GraphNodeRow) map[string]struct{} {
	out := map[string]struct{}{}
	for _, ref := range refs {
		ref = NormalizeRef(ref)
		if ref.IsZero() {
			continue
		}
		if ref.Kind != ontology.NodeKindEmbedded && ref.Kind != ontology.NodeKindSection && strings.TrimSpace(ref.NodeID) == "" && strings.TrimSpace(ref.Fragment) == "" && strings.TrimSpace(ref.Structural) == "" {
			out[graphEndpointID(GraphEndpointNote, ref.NotePath)] = struct{}{}
			continue
		}
		for _, row := range rows {
			if !graphSourceRefMatchesRow(ref, row) {
				continue
			}
			id := graphEndpointID(graphEndpointKindForOntologyNodeKind(row.NodeKind), row.NodeID)
			if id != "" {
				out[id] = struct{}{}
			}
		}
	}
	return out
}

func graphSourceRefMatchesRow(ref ontology.NodeRef, row readmodel.GraphNodeRow) bool {
	if strings.TrimSpace(ref.NotePath) != "" && strings.TrimSpace(ref.NotePath) != strings.TrimSpace(row.NotePath) {
		return false
	}
	if strings.TrimSpace(ref.NodeID) != "" {
		rowRef := nodeRefFromGraphNodeRow(row)
		if strings.TrimSpace(ref.NodeID) != strings.TrimSpace(row.NodeID) &&
			strings.TrimSpace(ref.NodeID) != strings.TrimSpace(row.BlockID) &&
			strings.TrimSpace(ref.NodeID) != strings.TrimSpace(row.Fragment) &&
			strings.TrimSpace(ref.NodeID) != strings.TrimSpace(rowRef.NodeID) {
			return false
		}
	}
	if ref.Kind != "" && row.NodeKind != "" && string(ref.Kind) != row.NodeKind {
		return false
	}
	fragment := strings.TrimPrefix(strings.TrimSpace(ref.Fragment), "#")
	if fragment != "" {
		rowFragment := strings.TrimPrefix(strings.TrimSpace(row.Fragment), "#")
		rowBlock := "^" + strings.TrimPrefix(strings.TrimSpace(row.BlockID), "^")
		if fragment != rowFragment && fragment != rowBlock && "#"+fragment != strings.TrimPrefix(strings.TrimSpace(row.SourceLocator), row.NotePath) {
			return false
		}
	}
	if strings.TrimSpace(ref.Structural) != "" {
		rowRef := nodeRefFromGraphNodeRow(row)
		if strings.TrimSpace(ref.Structural) != strings.TrimSpace(rowRef.Structural) &&
			strings.TrimSpace(ref.Structural) != strings.TrimSpace(row.Fragment) &&
			strings.TrimSpace(ref.Structural) != strings.TrimSpace(row.BlockID) {
			return false
		}
	}
	return true
}

func graphEndpointInScope(sourceIDs map[string]struct{}, a, b string, endpointScoped bool) bool {
	if len(sourceIDs) == 0 {
		return !endpointScoped
	}
	_, aOK := sourceIDs[a]
	_, bOK := sourceIDs[b]
	return aOK || bOK
}

func graphOntologyNodeVisible(row readmodel.GraphNodeRow, options graphOptions, sourceIDs map[string]struct{}) bool {
	kind := ontology.NodeKind(row.NodeKind)
	switch kind {
	case ontology.NodeKindEmbedded:
		return options.includeEmbedded || graphEndpointInSourceSet(sourceIDs, GraphEndpointEmbedded, row.NodeID)
	case ontology.NodeKindSection:
		return graphEndpointInSourceSet(sourceIDs, GraphEndpointSection, row.NodeID)
	default:
		return false
	}
}

func graphEndpointInSourceSet(sourceIDs map[string]struct{}, kind GraphEndpointKind, nodeID string) bool {
	if len(sourceIDs) == 0 || strings.TrimSpace(nodeID) == "" {
		return false
	}
	_, ok := sourceIDs[graphEndpointID(kind, nodeID)]
	return ok
}

func graphDocEdges(ctx context.Context, store ReadStore, paths []string, prefixes []string, limit int, includeCode bool, includeCodeEdges bool) ([]readmodel.GraphDocEdgeRow, error) {
	return store.GraphDocEdges(ctx, readmodel.GraphDocEdgeQuery{
		Paths:            paths,
		PathPrefixes:     prefixes,
		IncludeCode:      includeCode,
		IncludeCodeEdges: includeCodeEdges,
		Limit:            limit,
	})
}

const graphEndpointSelectorHydrationBatchSize = 200

func hydrateReferencedOntologyEdgeNodes(
	ctx context.Context,
	store ReadStore,
	edges []readmodel.GraphTypedEdgeRow,
	visible map[string]readmodel.GraphNodeRow,
	known map[string]readmodel.GraphNodeRow,
) (map[string]readmodel.GraphNodeRow, error) {
	seen := make(map[string]struct{})
	selectors := make([]readmodel.GraphEndpointSelector, 0)
	collect := func(path, nodeID string) {
		path = strings.TrimSpace(path)
		nodeID = strings.TrimSpace(nodeID)
		if nodeID == "" {
			return
		}
		if _, ok := lookupGraphNodeRow(visible, path, nodeID); ok {
			return
		}
		if _, ok := lookupGraphNodeRow(known, path, nodeID); ok {
			return
		}
		key := path + "\x00" + nodeID
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		selectors = append(selectors, readmodel.GraphEndpointSelector{
			Path:   path,
			NodeID: nodeID,
		})
	}
	for _, row := range edges {
		collect(row.SrcPath, row.SrcNodeID)
		collect(row.DstPath, row.DstNodeID)
	}
	if len(selectors) == 0 {
		return nil, nil
	}
	out := make(map[string]readmodel.GraphNodeRow, len(selectors)*2)
	for start := 0; start < len(selectors); start += graphEndpointSelectorHydrationBatchSize {
		end := start + graphEndpointSelectorHydrationBatchSize
		if end > len(selectors) {
			end = len(selectors)
		}
		rows, err := store.GraphOntologyNodes(ctx, readmodel.GraphNodeQuery{
			EndpointSelectors: selectors[start:end],
		})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if strings.TrimSpace(row.NotePath) == "" || row.NodeKind == string(ontology.NodeKindNote) {
				continue
			}
			if id := strings.TrimSpace(row.NodeID); id != "" {
				out[id] = row
				out[row.NotePath+"\x00"+id] = row
			}
			if ref := nodeRefFromGraphNodeRow(row); strings.TrimSpace(ref.NodeID) != "" {
				id := strings.TrimSpace(ref.NodeID)
				out[id] = row
				out[row.NotePath+"\x00"+id] = row
			}
			if blockID := strings.TrimSpace(row.BlockID); blockID != "" {
				out[row.NotePath+"\x00"+blockID] = row
			}
		}
	}
	return out, nil
}

func lookupGraphNodeRow(rows map[string]readmodel.GraphNodeRow, path, nodeID string) (readmodel.GraphNodeRow, bool) {
	if len(rows) == 0 {
		return readmodel.GraphNodeRow{}, false
	}
	path = strings.TrimSpace(path)
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return readmodel.GraphNodeRow{}, false
	}
	if path != "" {
		if row, ok := rows[path+"\x00"+nodeID]; ok {
			return row, true
		}
	}
	row, ok := rows[nodeID]
	return row, ok
}
