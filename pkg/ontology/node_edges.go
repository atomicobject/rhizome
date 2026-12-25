package ontology

import (
	"encoding/json"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

func buildNodeScopedEdges(resolver *projectionResolver, root *NodeProjection, schema *ontoschema.Schema, cache *obsidian.NotePathCache, resolveType func(string) string, updatedAt int64) ([]semdb.OntologyEdgeRow, error) {
	if root != nil && root.Prepared != nil {
		nodes, err := root.Prepared.Nodes()
		if err != nil {
			return nil, err
		}
		var out []semdb.OntologyEdgeRow
		for _, node := range nodes {
			out = append(out, recordEdges(node, schema, updatedAt)...)
			if node.Record == nil && cache != nil && node.Ref.Kind != NodeKindNote {
				out = append(out, nodeScopedLinkEdges(schema, cache, node, resolveType, updatedAt)...)
				out = append(out, nodeScopedNeighborEdges(schema, cache, node, resolveType, updatedAt)...)
			}
		}
		return dedupeEdges(out), nil
	}
	if resolver == nil || root == nil || cache == nil {
		return nil, nil
	}
	out := make([]semdb.OntologyEdgeRow, 0)
	seen := make(map[string]struct{})
	var walk func(*NodeProjection) error
	walk = func(projection *NodeProjection) error {
		if projection == nil {
			return nil
		}
		if projection.Ref.Kind != "" && projection.Ref.Kind != NodeKindNote {
			out = append(out, nodeScopedLinkEdges(schema, cache, projection, resolveType, updatedAt)...)
			out = append(out, nodeScopedNeighborEdges(schema, cache, projection, resolveType, updatedAt)...)
		}
		for _, binding := range projection.Fields {
			for _, childRef := range binding.ChildRefs {
				key := childRef.String()
				if _, ok := seen[key]; ok {
					continue
				}
				seen[key] = struct{}{}
				child, err := resolver.projectCurrent(childRef)
				if err != nil {
					return err
				}
				if err := walk(child); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(root); err != nil {
		return nil, err
	}
	globalRefs := resolver.globalSourceNodeRefs()
	for _, ref := range globalRefs {
		key := ref.String()
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		child, err := resolver.projectCurrent(ref)
		if err != nil {
			return nil, err
		}
		if err := walk(child); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func nodeScopedNeighborEdges(schema *ontoschema.Schema, cache *obsidian.NotePathCache, projection *NodeProjection, resolveType func(string) string, updatedAt int64) []semdb.OntologyEdgeRow {
	if projection == nil || projection.Type == nil || projection.Snapshot == nil || strings.TrimSpace(projection.Ref.NodeID) == "" {
		return nil
	}
	section := projection.Snapshot.SectionsByID[projection.Ref.NodeID]
	content := SectionBody(section)
	if span := projection.Snapshot.SourceSpansByID[projection.Ref.NodeID]; section == nil && span != nil {
		content = span.Content
	}
	if content == "" {
		return nil
	}
	out := make([]semdb.OntologyEdgeRow, 0)
	seen := make(map[string]struct{})
	for _, field := range projection.Type.Fields {
		if field == nil || field.Kind != ontoschema.FieldKindNeighbor || field.Scope != ontoschema.NeighborScopeSubtree {
			continue
		}
		if field.Direction == ontoschema.NeighborDirectionInbound {
			continue
		}
		ordinal := 0
		for _, scanned := range ScanMarkdownBodyLinks(content, markdownsyntax.DefaultWikilinkOptions, markdownsyntax.DefaultMdLinkOptions) {
			target := scanned.Detail
			candidates := BodyLinkCandidates(cache, target.LinkType, target.Target, projection.Ref.NotePath)
			targetPath, ok := TypedBodyLinkTarget(schema, candidates, field.TypeName, resolveType)
			if !ok {
				continue
			}
			dstType := resolveType(targetPath)
			key := projection.Ref.NodeID + "\x00" + field.Name + "\x00" + targetPath
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			occJSON, _ := json.Marshal([]readmodel.RelationOccurrence{{
				Ordinal: ordinal,
				Node:    projection.Ref.NodeID,
				Field:   field.Name,
			}})
			ordinal++
			out = append(out, semdb.OntologyEdgeRow{
				SrcPath:         projection.Ref.NotePath,
				SrcNodeID:       projection.Ref.NodeID,
				RelationName:    field.Name,
				DstPath:         targetPath,
				DstType:         firstNonEmpty(dstType, field.TypeName),
				Provenance:      "section_neighbor",
				Structural:      true,
				SchemaHash:      schema.Hash,
				UpdatedAt:       updatedAt,
				OccurrencesJSON: string(occJSON),
			})
		}
	}
	return out
}

func nodeScopedLinkEdges(schema *ontoschema.Schema, cache *obsidian.NotePathCache, projection *NodeProjection, resolveType func(string) string, updatedAt int64) []semdb.OntologyEdgeRow {
	if projection == nil || projection.Type == nil || strings.TrimSpace(projection.Ref.NodeID) == "" {
		return nil
	}
	out := make([]semdb.OntologyEdgeRow, 0)
	for _, field := range projection.Type.Fields {
		if field == nil || field.Kind != ontoschema.FieldKindLink {
			continue
		}
		binding := projection.Fields[field.Name]
		for _, raw := range binding.Values {
			target, ok := ResolveLinkValue(cache, raw, projection.Ref.NotePath)
			if !ok {
				continue
			}
			targetPath := target.Path
			dstType := ""
			if resolveType != nil {
				dstType = resolveType(targetPath)
			}
			if !ontoschema.TypeMatchesOrImplements(schema, dstType, field.TypeName) {
				continue
			}
			out = append(out, semdb.OntologyEdgeRow{
				SrcPath:      projection.Ref.NotePath,
				SrcNodeID:    projection.Ref.NodeID,
				RelationName: field.Name,
				DstPath:      targetPath,
				DstType:      firstNonEmpty(dstType, field.TypeName),
				Provenance:   "field",
				Structural:   true,
				SchemaHash:   schema.Hash,
				UpdatedAt:    updatedAt,
			})
		}
	}
	return out
}

// ontologyEdgeKey is the ontology_edges primary key.
func ontologyEdgeKey(edge semdb.OntologyEdgeRow) string {
	return edge.SrcPath + "\x00" + edge.SrcNodeID + "\x00" + edge.RelationName + "\x00" + edge.DstPath + "\x00" + edge.DstNodeID + "\x00" + edge.Provenance
}

// mergeEdge combines two rows sharing a key: a structural row keeps every
// occurrence in emission order; a later non-structural row replaces it.
func mergeEdge(existing, edge semdb.OntologyEdgeRow) semdb.OntologyEdgeRow {
	if !existing.Structural {
		return edge
	}
	if edge.OccurrencesJSON != "" {
		var left, right []readmodel.RelationOccurrence
		_ = json.Unmarshal([]byte(existing.OccurrencesJSON), &left)
		_ = json.Unmarshal([]byte(edge.OccurrencesJSON), &right)
		encoded, _ := json.Marshal(append(left, right...))
		existing.OccurrencesJSON = string(encoded)
	}
	return existing
}

func dedupeEdges(edges []semdb.OntologyEdgeRow) []semdb.OntologyEdgeRow {
	seen := make(map[string]semdb.OntologyEdgeRow, len(edges))
	for _, edge := range edges {
		key := ontologyEdgeKey(edge)
		if existing, ok := seen[key]; ok {
			edge = mergeEdge(existing, edge)
		}
		seen[key] = edge
	}
	out := make([]semdb.OntologyEdgeRow, 0, len(seen))
	for _, edge := range seen {
		out = append(out, edge)
	}
	sort.Slice(out, func(i, j int) bool {
		a := out[i]
		b := out[j]
		switch {
		case a.SrcPath != b.SrcPath:
			return a.SrcPath < b.SrcPath
		case a.SrcNodeID != b.SrcNodeID:
			return a.SrcNodeID < b.SrcNodeID
		case a.RelationName != b.RelationName:
			return a.RelationName < b.RelationName
		case a.DstPath != b.DstPath:
			return a.DstPath < b.DstPath
		case a.DstNodeID != b.DstNodeID:
			return a.DstNodeID < b.DstNodeID
		default:
			return a.Provenance < b.Provenance
		}
	})
	return out
}
