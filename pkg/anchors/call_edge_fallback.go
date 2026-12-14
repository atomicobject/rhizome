package codeanchor

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/paths"
)

func (s *Service) buildCallEdgesFromSourceFallback(ctx context.Context, item callEdgeRebuildItem, sources callEdgeRebuildSources) ([]IntelEdge, bool, error) {
	indexingperf.AddCount(ctx, indexingperf.CalledgeSourceFallbackCount, 1)
	idx := s.indexers[item.lang]
	if idx == nil || sources.anchorLookup == nil {
		return nil, false, nil
	}
	absPath, err := s.absCodePath(item.path)
	if err != nil || strings.TrimSpace(absPath) == "" {
		return nil, false, nil
	}
	content, err := os.ReadFile(absPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read %s for call-edge fallback rebuild: %w", item.path, err)
	}
	ref, err := s.codePathRef(item.path)
	if err != nil {
		return nil, false, err
	}
	summary, err := s.indexFileWithTimeout(ctx, idx, content, ref)
	if err != nil {
		return nil, false, err
	}
	if !summary.ParseStatus.TrustedForIndexing() {
		// Targeted rebuilds should mirror normal indexing semantics: parse-bad
		// fallback is best-effort, never destructive. Keep prior call edges until
		// a clean parse or durable reverse-index rows can replace them exactly.
		return nil, true, nil
	}
	normalizeSummaryPaths(&summary, item.path)
	intelPath := string(paths.NormalizeCode(item.path))
	anchors, err := sources.anchorLookup.IntelAnchorsByPath(ctx, intelPath)
	if err != nil {
		return nil, false, fmt.Errorf("load anchors for %s: %w", intelPath, err)
	}
	buildStarted := time.Now()
	var edges []IntelEdge
	edges = append(edges, s.buildIntelCallEdges(ctx, item.lang, intelPath, summary, anchors)...)
	edges = append(edges, s.buildIntelImportEdges(ctx, item.lang, intelPath, summary, anchors)...)
	edges = append(edges, s.buildIntelTypeRefEdges(ctx, item.lang, intelPath, summary, anchors)...)
	edges = append(edges, s.buildIntelMemberRefEdges(ctx, item.lang, intelPath, summary, anchors)...)
	indexingperf.ObserveLatency(ctx, indexingperf.CalledgeEdgeBuild, time.Since(buildStarted))
	return edges, false, nil
}
