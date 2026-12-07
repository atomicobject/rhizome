package query

import (
	"context"
	"fmt"
	"slices"
	"strings"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/vektah/gqlparser/v2/ast"
)

// Bounds of one similarNodes call. Exceeding one is an error, never a partial
// evaluation.
const (
	similarNodesMaxNodes      = 5_000
	similarNodesMaxSeeds      = 2_000
	similarNodesMaxGroups     = 500
	similarNodesMaxMemberRefs = 20_000
	similarNodesFirstDefault  = 2_000
	similarNodesFirstMax      = 50_000
	similarNodesTopKDefault   = 10
	similarNodesTopKMax       = 5_000
	similarNodesUnembeddedMax = 100
	// similarNodesUnavailable is the error code when stored vectors cannot be read.
	similarNodesUnavailable = "SEMANTIC_UNAVAILABLE"
)

var similarNodesMaxDots = 2_000_000

func similarNodesSDL() string {
	return `"""An on-read centroid: the unit mean of the members' stored vectors. With anchorNodeId and anchorWeight in (0, 1], the centroid is norm(anchorWeight * anchor + (1 - anchorWeight) * memberCentroid), or the anchor alone when no member is embedded."""
input SimilarityGroupInput {
  label: String!
  memberNodeIds: [String!]!
  anchorNodeId: String
  anchorWeight: Float = 0.0
}

"""One scored row. Pair mode sets targetNodeId and targetPath; group mode sets groupLabel and margin (the seed's best group score minus its second best, null with fewer than two scorable groups)."""
type SimilarNodeMatch {
  seedNodeId: String!
  seedPath: String
  targetNodeId: String
  targetPath: String
  groupLabel: String
  score: Float!
  margin: Float
}

"""matches order by score descending, then seedNodeId, targetNodeId, and groupLabel; truncated says more than first matched. Nodes without a stored node_body vector are left out and counted in unembeddedCount (unembeddedNodeIds lists the first 100, sorted). seedCount and candidateCount (group count in group mode) count the distinct nodes selected, embedded or not. provider, model, and dimensions name the one embedding model every vector came from, or are null when none was embedded."""
type SimilarNodesResult {
  matches: [SimilarNodeMatch!]!
  unembeddedCount: Int!
  unembeddedNodeIds: [String!]!
  truncated: Boolean!
  provider: String
  model: String
  dimensions: Int
  seedCount: Int!
  candidateCount: Int!
}

`
}

const similarNodesRootSDL = `"Exact cosine similarity over stored ontology node_body vectors (no embedding calls), by native node ID. Pair mode scores seeds against candidateNodeIds, the type and filters selection, or each other; group mode scores seeds against on-read group centroids. type and filters select seeds when seedNodeIds is omitted, otherwise candidates when candidateNodeIds and groups are omitted. Bounded: 5,000 distinct nodes, 2,000 seeds, 500 groups, 20,000 group member references, 2,000,000 dot products." similarNodes(type: String, filters: [FieldFilterInput!], seedNodeIds: [String!], candidateNodeIds: [String!], groups: [SimilarityGroupInput!], topK: Int = 10, minScore: Float = -1.0, first: Int = 2000): SimilarNodesResult!`

// similarityStore reads stored ontology node vectors and their model metadata.
type similarityStore interface {
	EmbeddingsByChunkIDs(context.Context, []string) (map[string]embeddings.Embedding, error)
	OntologyNodeEmbeddingStatesByChunkIDs(context.Context, []string) (map[string]codeanchor.IntelOntologyNodeEmbeddingState, error)
}

type notePathNodeStore interface {
	OntologyNodesByPaths(context.Context, []string) ([]readmodel.NodeRow, error)
}

type similarNodesResult struct {
	matches           []similarMatch
	paths             map[string]string
	display           map[string]string
	unembedded        []string
	truncated         bool
	provider, model   string
	dimensions        int
	seeds, candidates int
}

func (r similarNodesResult) displayID(id string) string {
	if out, ok := r.display[id]; ok {
		return out
	}
	return id
}

// similarNodesError carries an error code into GraphQL extensions.
type similarNodesError struct {
	code    string
	message string
}

func (e similarNodesError) Error() string { return e.message }

func (e *executor) resolveSimilarNodes(ctx context.Context, field *ast.Field, path []string) (any, bool) {
	result, err := e.similarNodes(ctx, e.fieldArgs(field))
	if err != nil {
		if coded, ok := err.(similarNodesError); ok {
			e.addErrorWithExtensions(path, "similarNodes: "+coded.message, map[string]any{"code": coded.code})
		} else {
			e.addError(path, "similarNodes: "+err.Error())
		}
		return nil, false
	}
	matchType := func(want string) func(string) bool {
		return func(condition string) bool { return condition == "" || condition == want }
	}
	optional := func(value string) any {
		if value == "" {
			return nil
		}
		return value
	}
	return e.resolveSelections(field.SelectionSet, path, "unsupported selection on SimilarNodesResult", matchType("SimilarNodesResult"), func(current *ast.Field, fieldPath []string) (any, bool) {
		switch current.Name {
		case "__typename":
			return "SimilarNodesResult", true
		case "unembeddedCount":
			return len(result.unembedded), true
		case "unembeddedNodeIds":
			limit := min(len(result.unembedded), similarNodesUnembeddedMax)
			out := make([]string, limit)
			for i := range limit {
				out[i] = result.displayID(result.unembedded[i])
			}
			return out, true
		case "truncated":
			return result.truncated, true
		case "provider":
			return optional(result.provider), true
		case "model":
			return optional(result.model), true
		case "dimensions":
			if result.dimensions == 0 {
				return nil, true
			}
			return result.dimensions, true
		case "seedCount":
			return result.seeds, true
		case "candidateCount":
			return result.candidates, true
		case "matches":
			rows := make([]any, 0, len(result.matches))
			for _, match := range result.matches {
				rows = append(rows, e.resolveSelections(current.SelectionSet, fieldPath, "unsupported selection on SimilarNodeMatch", matchType("SimilarNodeMatch"), func(sub *ast.Field, _ []string) (any, bool) {
					switch sub.Name {
					case "__typename":
						return "SimilarNodeMatch", true
					case "seedNodeId":
						return result.displayID(match.seed), true
					case "seedPath":
						return optional(result.paths[match.seed]), true
					case "targetNodeId":
						if match.target == "" {
							return nil, true
						}
						return optional(result.displayID(match.target)), true
					case "targetPath":
						return optional(result.paths[match.target]), true
					case "groupLabel":
						return optional(match.group), true
					case "score":
						return match.score, true
					case "margin":
						if match.margin == nil {
							return nil, true
						}
						return *match.margin, true
					default:
						return nil, false
					}
				}))
			}
			return rows, true
		default:
			return nil, false
		}
	}), true
}

func (e *executor) similarNodes(ctx context.Context, args map[string]any) (similarNodesResult, error) {
	if e.deps.ReadOverlay != nil && !e.deps.ReadOverlay.Empty() {
		return similarNodesResult{}, fmt.Errorf("this root reads the index and cannot include staged edits")
	}
	topK := intValue(args["topK"], similarNodesTopKDefault)
	if topK < 1 || topK > similarNodesTopKMax {
		return similarNodesResult{}, fmt.Errorf("topK must be between 1 and %d", similarNodesTopKMax)
	}
	minScore := floatValue(args["minScore"], -1)
	if minScore < -1 || minScore > 1 {
		return similarNodesResult{}, fmt.Errorf("minScore must be between -1 and 1")
	}
	first := min(max(intValue(args["first"], similarNodesFirstDefault), 1), similarNodesFirstMax)
	typeName := stringValue(args["type"])
	filtered := typeName != "" || args["filters"] != nil
	groupMode := args["groups"] != nil
	if groupMode && args["candidateNodeIds"] != nil {
		return similarNodesResult{}, fmt.Errorf("pass groups or candidateNodeIds, not both")
	}
	explicitSeeds := args["seedNodeIds"] != nil
	explicitTargets := groupMode || args["candidateNodeIds"] != nil
	if !explicitSeeds && typeName == "" {
		return similarNodesResult{}, fmt.Errorf("type is required to select seeds when seedNodeIds is omitted")
	}
	if explicitSeeds && explicitTargets && filtered {
		return similarNodesResult{}, fmt.Errorf("type and filters select seeds or candidates; with seedNodeIds and candidateNodeIds or groups they select nothing")
	}
	var selected []string
	paths := map[string]string{}
	display := map[string]string{}
	if filtered {
		if err := e.requireIndexedTypedRoot(typeName); err != nil {
			return similarNodesResult{}, err
		}
		nodes, _, err := e.indexedRootNodes(ctx, typeName, args["filters"])
		if err != nil {
			return similarNodesResult{}, err
		}
		typeDef := e.schema.Types[typeName]
		isNoteType := typeDef != nil && typeDef.Role == ontoschema.TypeRoleNote && typeDef.Record == nil
		for _, node := range nodes {
			selected = append(selected, node.NodeID)
			paths[node.NodeID] = node.NotePath
			if isNoteType && node.NotePath != "" {
				display[node.NodeID] = "note:" + node.NotePath
			}
		}
	}
	seeds := distinctSorted(stringListValue(args["seedNodeIds"]))
	if !explicitSeeds {
		seeds = distinctSorted(selected)
	}
	var candidates []string
	switch {
	case args["candidateNodeIds"] != nil:
		candidates = distinctSorted(stringListValue(args["candidateNodeIds"]))
	case explicitSeeds && filtered:
		candidates = distinctSorted(selected)
	case !groupMode:
		candidates = seeds
	}
	groups, err := similarityGroups(anyList(args["groups"]))
	if err != nil {
		return similarNodesResult{}, err
	}
	if err := e.resolveNoteNodeIDs(ctx, &seeds, &candidates, groups, paths, display); err != nil {
		return similarNodesResult{}, err
	}
	if len(seeds) > similarNodesMaxSeeds {
		return similarNodesResult{}, fmt.Errorf("%d seeds exceed the limit of %d; narrow the filters or batch seedNodeIds", len(seeds), similarNodesMaxSeeds)
	}
	loaded := slices.Concat(seeds, candidates)
	for _, group := range groups {
		loaded = append(append(loaded, group.members...), group.anchor)
	}
	loaded = distinctSorted(loaded)
	if len(loaded) > similarNodesMaxNodes {
		return similarNodesResult{}, fmt.Errorf("%d distinct nodes exceed the limit of %d; narrow the filters or batch seeds and groups", len(loaded), similarNodesMaxNodes)
	}
	dots := len(seeds) * len(groups)
	if !groupMode {
		dots = pairDotCount(seeds, candidates)
	}
	if dots > similarNodesMaxDots {
		return similarNodesResult{}, fmt.Errorf("%d dot products exceed the limit of %d; batch seeds or narrow candidates", dots, similarNodesMaxDots)
	}

	result := similarNodesResult{paths: paths, display: display, seeds: len(seeds), candidates: len(candidates)}
	if groupMode {
		result.candidates = len(groups)
	}
	vecs, err := e.storedNodeVectors(ctx, loaded, &result)
	if err != nil {
		return similarNodesResult{}, err
	}
	canonical := result.displayID
	canonVecs := make(map[string][]float32, len(vecs))
	for id, v := range vecs {
		canonVecs[canonical(id)] = v
	}
	canonPaths := make(map[string]string, len(result.paths))
	for id, p := range result.paths {
		canonPaths[canonical(id)] = p
	}
	result.paths = canonPaths
	for i, id := range result.unembedded {
		result.unembedded[i] = canonical(id)
	}
	result.unembedded = distinctSorted(result.unembedded)
	embedded := func(ids []string) []string {
		out := make([]string, 0, len(ids))
		for _, id := range ids {
			if vecs[id] != nil {
				out = append(out, canonical(id))
			}
		}
		return distinctSorted(out)
	}
	if groupMode {
		canonGroups := make([]similarityGroup, len(groups))
		for i, g := range groups {
			members := make([]string, len(g.members))
			for j, m := range g.members {
				members[j] = canonical(m)
			}
			canonGroups[i] = similarityGroup{
				label:        g.label,
				members:      distinctSorted(members),
				anchor:       canonical(g.anchor),
				anchorWeight: g.anchorWeight,
			}
		}
		result.matches, err = similarGroups(ctx, canonVecs, embedded(seeds), canonGroups, result.dimensions, topK, minScore)
	} else {
		result.matches, err = similarPairs(ctx, canonVecs, embedded(seeds), embedded(candidates), topK, minScore)
	}
	if err != nil {
		return similarNodesResult{}, err
	}
	// Matches and unembedded IDs are already canonicalized.
	result.display = nil
	if len(result.matches) > first {
		result.matches, result.truncated = result.matches[:first], true
	}
	return result, nil
}

// storedNodeVectors reads each node's ordinal-0 node_body vector and its
// model metadata, returning unit vectors by node ID. It records note paths,
// the one (provider, model, dimensions) every vector shares, and the nodes
// with no usable vector. A vector without model metadata counts as missing.
func (e *executor) storedNodeVectors(ctx context.Context, nodeIDs []string, result *similarNodesResult) (map[string][]float32, error) {
	store, ok := e.deps.Store.(similarityStore)
	if !ok {
		return nil, similarNodesError{similarNodesUnavailable, similarNodesUnavailable + ": stored vectors are unavailable"}
	}
	chunkIDs := make([]string, len(nodeIDs))
	for i, id := range nodeIDs {
		chunkIDs[i] = codeanchor.IntelChunkID(id, 0, embeddings.GranularityOntologyNodeBody)
	}
	states, err := store.OntologyNodeEmbeddingStatesByChunkIDs(ctx, chunkIDs)
	if err != nil {
		return nil, similarNodesError{similarNodesUnavailable, similarNodesUnavailable + ": " + err.Error()}
	}
	stored, err := store.EmbeddingsByChunkIDs(ctx, chunkIDs)
	if err != nil {
		return nil, similarNodesError{similarNodesUnavailable, similarNodesUnavailable + ": " + err.Error()}
	}
	vecs := make(map[string][]float32, len(stored))
	models := map[string]int{}
	for i, id := range nodeIDs {
		state, ok := states[chunkIDs[i]]
		vec := unitVector(stored[chunkIDs[i]])
		if !ok || vec == nil {
			result.unembedded = append(result.unembedded, id)
			continue
		}
		vecs[id] = vec
		if state.NotePath != "" {
			result.paths[id] = state.NotePath
			if strings.EqualFold(state.NodeKind, "note") {
				result.display[id] = "note:" + state.NotePath
			}
		}
		result.provider, result.model, result.dimensions = state.Provider, state.Model, len(vec)
		models[fmt.Sprintf("%s/%s/%d", state.Provider, state.Model, len(vec))]++
	}
	if len(models) > 1 {
		names := make([]string, 0, len(models))
		for name, count := range models {
			names = append(names, fmt.Sprintf("%s (%d nodes)", name, count))
		}
		slices.Sort(names)
		return nil, fmt.Errorf("stored vectors mix embedding models [%s]; every node must share one provider, model, and dimensions, so re-embed or narrow the nodes", strings.Join(names, ", "))
	}
	return vecs, nil
}

// resolveNoteNodeIDs maps GraphQL note nodeIds ("note:<path>") to internal
// ontology_nodes.node_id values while recording canonical GraphQL IDs in display.
func (e *executor) resolveNoteNodeIDs(ctx context.Context, seeds, candidates *[]string, groups []similarityGroup, paths, display map[string]string) error {
	var notePaths []string
	collect := func(ids []string) {
		for _, id := range ids {
			if p, ok := strings.CutPrefix(id, "note:"); ok && p != "" {
				notePaths = append(notePaths, p)
			}
		}
	}
	collect(*seeds)
	collect(*candidates)
	for _, g := range groups {
		collect(g.members)
		if p, ok := strings.CutPrefix(g.anchor, "note:"); ok && p != "" {
			notePaths = append(notePaths, p)
		}
	}
	notePaths = distinctSorted(notePaths)
	if len(notePaths) == 0 {
		return nil
	}
	pathStore, ok := e.deps.Store.(notePathNodeStore)
	if !ok {
		return nil
	}
	rows, err := pathStore.OntologyNodesByPaths(ctx, notePaths)
	if err != nil {
		return err
	}
	byGraphQLID := make(map[string]string, len(notePaths))
	for _, row := range rows {
		if !strings.EqualFold(row.NodeKind, "note") || row.NotePath == "" || row.NodeID == "" {
			continue
		}
		gqlID := "note:" + row.NotePath
		byGraphQLID[gqlID] = row.NodeID
		display[row.NodeID] = gqlID
		paths[row.NodeID] = row.NotePath
	}
	if len(byGraphQLID) == 0 {
		return nil
	}
	rewrite := func(ids []string) []string {
		out := make([]string, len(ids))
		for i, id := range ids {
			if resolved, ok := byGraphQLID[id]; ok {
				out[i] = resolved
			} else {
				out[i] = id
			}
		}
		return distinctSorted(out)
	}
	*seeds = rewrite(*seeds)
	if len(*candidates) > 0 {
		*candidates = rewrite(*candidates)
	}
	for i := range groups {
		groups[i].members = rewrite(groups[i].members)
		if resolved, ok := byGraphQLID[groups[i].anchor]; ok {
			groups[i].anchor = resolved
		}
	}
	return nil
}
