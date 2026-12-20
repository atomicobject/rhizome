package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/app/graphpresentation"
	"github.com/atomicobject/rhizome/pkg/graph/algorithms"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/mark3labs/mcp-go/mcp"
)

const (
	graphPathNodeLimit = 1_000_000
	graphPathEdgeLimit = 1_000_000
)

var errGraphPathFallback = errors.New("graph_path: full-graph fallback required")

// GraphPathTool finds the shortest path between two notes or code files in the knowledge graph.
func GraphPathTool(config Config) func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if managedIndexUnavailable(config) {
			return managedIndexUnavailableResult(config, "graph_path"), nil
		}
		args := request.GetArguments()

		fromInput, _ := args["from"].(string)
		toInput, _ := args["to"].(string)
		if fromInput == "" || toInput == "" {
			return mcp.NewToolResultError("graph_path: 'from' and 'to' are required"), nil
		}

		maxHops := 8
		if v, ok := args["maxHops"].(float64); ok && int(v) > 0 {
			maxHops = int(v)
		}

		store := config.GetIntelStore()
		if store == nil {
			return mcp.NewToolResultError("graph_path: code index not available"), nil
		}

		vaultDef := config.VaultDef
		if vaultDef.Path == "" && config.Vault != nil {
			if def, defErr := config.Vault.Definition(); defErr == nil {
				vaultDef = def
			}
		}

		result, err := runGraphPath(ctx, store, vaultDef, fromInput, toInput, maxHops, graphPathNodeLimit, graphPathEdgeLimit)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("graph_path: %s", err)), nil
		}

		encoded, err := json.Marshal(result)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("graph_path: marshal error: %s", err)), nil
		}
		return mcp.NewToolResultText(string(encoded)), nil
	}
}

func runGraphPath(ctx context.Context, store *semdb.Store, vaultDef obsidian.VaultDefinition, fromInput, toInput string, maxHops, nodeLimit, edgeLimit int) (*algorithms.PathResult, error) {
	snap, err := store.BeginGraphPathSnapshot(ctx)
	if err != nil {
		return nil, fmt.Errorf("opening graph snapshot: %w", err)
	}
	defer func() { _ = snap.Close() }()

	scope := noderead.NewService(vaultDef, &obsidian.Note{}, snap, nil).NewScope(noderead.ScopeOptions{})

	withinLimits, err := snap.WithinGraphLimits(ctx, nodeLimit, edgeLimit)
	if err != nil {
		return nil, fmt.Errorf("checking graph limits: %w", err)
	}
	if !withinLimits {
		return runGraphPathFull(ctx, scope, fromInput, toInput, maxHops, nodeLimit, edgeLimit)
	}

	fromPath, toPath, needsFallback, err := resolveGraphPathEndpoints(ctx, snap, fromInput, toInput)
	if err != nil {
		return nil, err
	}
	if needsFallback {
		return runGraphPathFull(ctx, scope, fromInput, toInput, maxHops, nodeLimit, edgeLimit)
	}

	hasAnyEdge, err := snap.HasAnyGraphPathEdge(ctx)
	if err != nil {
		return nil, fmt.Errorf("checking graph edges: %w", err)
	}

	result, err := algorithms.ShortestPathLazy(ctx, fromPath, toPath, maxHops, hasAnyEdge, func(ctx context.Context, endpoints []string) (map[string][]algorithms.AdjEntry, error) {
		return expandGraphPathEndpoints(ctx, snap, scope, endpoints)
	})
	if errors.Is(err, errGraphPathFallback) {
		return runGraphPathFull(ctx, scope, fromInput, toInput, maxHops, nodeLimit, edgeLimit)
	}
	return result, err
}

func runGraphPathFull(ctx context.Context, scope *noderead.Scope, fromInput, toInput string, maxHops, nodeLimit, edgeLimit int) (*algorithms.PathResult, error) {
	facts, err := scope.GraphFacts(ctx, noderead.GraphFactsRequest{
		NodeLimit:       nodeLimit,
		EdgeLimit:       edgeLimit,
		IncludeOntology: true,
		IncludeDocLinks: true,
		IncludeCode:     true,
		IncludeEmbedded: true,
	})
	if err != nil {
		return nil, fmt.Errorf("loading graph facts: %w", err)
	}
	minEdges, allPaths, canonicalPath := graphpresentation.PathInputsFromFacts(facts)

	fromPath, err := algorithms.ResolvePathFuzzy(allPaths, fromInput)
	if err != nil {
		return nil, err
	}
	toPath, err := algorithms.ResolvePathFuzzy(allPaths, toInput)
	if err != nil {
		return nil, err
	}

	fromPath = graphpresentation.CanonicalPath(canonicalPath, fromPath)
	toPath = graphpresentation.CanonicalPath(canonicalPath, toPath)

	return algorithms.ShortestPath(minEdges, fromPath, toPath, maxHops)
}

func resolveGraphPathEndpoints(ctx context.Context, snap *semdb.GraphPathSnapshot, fromInput, toInput string) (string, string, bool, error) {
	fromEP, fromOK, err := snap.ResolveGraphPathEndpointExact(ctx, fromInput)
	if err != nil {
		return "", "", false, fmt.Errorf("resolving %q: %w", fromInput, err)
	}
	toEP, toOK, err := snap.ResolveGraphPathEndpointExact(ctx, toInput)
	if err != nil {
		return "", "", false, fmt.Errorf("resolving %q: %w", toInput, err)
	}
	if fromOK && toOK {
		return fromEP, toEP, false, nil
	}

	allPaths, canonical, needsFallback, err := snap.GraphPathEndpointAliases(ctx)
	if err != nil {
		return "", "", false, fmt.Errorf("loading graph path aliases: %w", err)
	}
	if needsFallback {
		return "", "", true, nil
	}
	if !fromOK {
		resolved, err := algorithms.ResolvePathFuzzy(allPaths, fromInput)
		if err != nil {
			return "", "", false, err
		}
		fromEP = graphpresentation.CanonicalPath(canonical, resolved)
	}
	if !toOK {
		resolved, err := algorithms.ResolvePathFuzzy(allPaths, toInput)
		if err != nil {
			return "", "", false, err
		}
		toEP = graphpresentation.CanonicalPath(canonical, resolved)
	}
	return fromEP, toEP, false, nil
}

func expandGraphPathEndpoints(ctx context.Context, snap *semdb.GraphPathSnapshot, scope *noderead.Scope, endpoints []string) (map[string][]algorithms.AdjEntry, error) {
	out := make(map[string][]algorithms.AdjEntry, len(endpoints))
	if len(endpoints) == 0 {
		return out, nil
	}
	wanted := make(map[string]struct{}, len(endpoints))
	pathSet := make(map[string]struct{}, len(endpoints))
	var nodeIDs []string
	for _, ep := range endpoints {
		wanted[ep] = struct{}{}
		switch {
		case strings.HasPrefix(ep, "note:"):
			pathSet[strings.TrimPrefix(ep, "note:")] = struct{}{}
		case strings.HasPrefix(ep, "code:"):
			pathSet[strings.TrimPrefix(ep, "code:")] = struct{}{}
		case strings.HasPrefix(ep, "embedded:"):
			nodeIDs = append(nodeIDs, strings.TrimPrefix(ep, "embedded:"))
		case strings.HasPrefix(ep, "section:"):
			return nil, errGraphPathFallback
		default:
			if ep != "" {
				pathSet[ep] = struct{}{}
			}
		}
	}
	if len(nodeIDs) > 0 {
		byID, err := snap.OntologyNodeNotePathsByIDs(ctx, nodeIDs)
		if err != nil {
			return nil, err
		}
		for _, notePath := range byID {
			if notePath != "" {
				pathSet[notePath] = struct{}{}
			}
		}
	}
	paths := make([]string, 0, len(pathSet))
	for p := range pathSet {
		paths = append(paths, p)
	}
	if len(paths) == 0 {
		return out, nil
	}

	facts, err := scope.GraphFacts(ctx, noderead.GraphFactsRequest{
		Paths:           paths,
		NodeLimit:       -1,
		EdgeLimit:       -1,
		IncludeOntology: true,
		IncludeDocLinks: true,
		IncludeCode:     true,
		IncludeEmbedded: true,
	})
	if err != nil {
		return nil, err
	}
	for _, edge := range facts.Edges {
		src := edge.Source
		dst := edge.Target
		if strings.HasPrefix(src, "section:") || strings.HasPrefix(dst, "section:") {
			return nil, errGraphPathFallback
		}
		if src == "" || dst == "" || src == dst {
			continue
		}
		kind := graphpresentation.FactEdgeKind(edge)
		conf := graphpresentation.FactConfidenceLabel(edge)
		if _, ok := wanted[src]; ok {
			out[src] = append(out[src], algorithms.AdjEntry{
				Path:            dst,
				EdgeKind:        kind,
				Confidence:      conf,
				ConfidenceScore: edge.Confidence,
			})
		}
		if _, ok := wanted[dst]; ok {
			out[dst] = append(out[dst], algorithms.AdjEntry{
				Path:            src,
				EdgeKind:        kind,
				Confidence:      conf,
				ConfidenceScore: edge.Confidence,
			})
		}
	}
	return out, nil
}
