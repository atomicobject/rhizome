package web

import (
	"context"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/atomicobject/rhizome/pkg/app/agentapi"
	mcpapi "github.com/atomicobject/rhizome/pkg/app/mcp"
	searchapplication "github.com/atomicobject/rhizome/pkg/app/unifiedsearch/application"
	"github.com/atomicobject/rhizome/pkg/noteformat"
)

const (
	displaySnippetMaxBytes = 240
	displaySnippetEllipsis = "…"
)

func (s *Server) mapSearchResponse(ctx context.Context, resp agentapi.SemanticQueryResponse) (SearchResponse, error) {
	if err := ctx.Err(); err != nil {
		return SearchResponse{}, err
	}
	matches := make([]SearchMatch, 0, len(resp.Matches))
	for _, m := range resp.Matches {
		if err := ctx.Err(); err != nil {
			return SearchResponse{}, err
		}
		snippet := strings.TrimSpace(m.Preview)
		snippetTruncated := m.ContentTruncated
		projected := false
		handled, projectedSnippet, projectedTruncated, err := s.activeContentDisplaySnippet(ctx, m)
		if err != nil {
			return SearchResponse{}, err
		}
		if handled {
			projected = true
			snippet = strings.TrimSpace(projectedSnippet)
			snippetTruncated = projectedTruncated
		}
		snippetStatus := "unavailable"
		if snippet != "" &&
			!strings.EqualFold(snippet, strings.TrimSpace(m.Heading)) &&
			!strings.EqualFold(snippet, strings.TrimSpace(m.Title)) &&
			m.ContentKind != "stub" {
			snippetStatus = "available"
		} else {
			snippet = ""
			if projected {
				snippetTruncated = false
			}
		}
		matches = append(matches, SearchMatch{
			Type:             m.Type,
			Path:             m.Path,
			Title:            m.Title,
			Symbol:           m.Symbol,
			FQN:              m.FQN,
			AnchorID:         m.AnchorID,
			NodeID:           m.NodeID,
			NodeRefJSON:      m.NodeRefJSON,
			SourceLocator:    m.SourceLocator,
			NodeKind:         m.NodeKind,
			ParentNodeID:     m.ParentNodeID,
			NodeRef:          m.NodeRef,
			LinkTarget:       m.LinkTarget,
			Kind:             m.Kind,
			ChunkIndex:       m.ChunkIndex,
			StartLine:        m.StartLine,
			EndLine:          m.EndLine,
			Score:            m.Score,
			Heading:          m.Heading,
			Snippet:          snippet,
			SnippetKind:      m.ContentKind,
			SnippetStatus:    snippetStatus,
			SnippetTruncated: snippetTruncated,
			NoteType:         m.NoteType,
		})
	}

	return SearchResponse{
		Profile:           resp.Profile,
		Policy:            semanticResponsePolicy(resp.Policy),
		Query:             resp.Query,
		Returned:          resp.Returned,
		Total:             resp.Total,
		Count:             resp.Count,
		ContinuationToken: resp.ContinuationToken,
		Text:              resp.Text,
		Matches:           matches,
		Warnings:          resp.Warnings,
		Lanes:             resp.Lanes,
		TargetStatus:      resp.TargetStatus,
		Confidence:        resp.Confidence,
		Coverage:          resp.Coverage,
	}, nil
}

func (s *Server) activeContentDisplaySnippet(ctx context.Context, match mcpapi.SemanticMatchPayload) (handled bool, snippet string, truncated bool, err error) {
	if s == nil || s.catalog == nil || match.Type != "note" || strings.TrimSpace(match.Path) == "" {
		return false, "", false, nil
	}
	if !s.catalog.hasActiveContentCapability(match.Path) {
		return false, "", false, nil
	}
	if match.ContentKind == "stub" {
		return true, "", false, nil
	}
	regions, ok, err := s.projectVisibleSearchRegions(ctx, match.Path)
	if err != nil {
		return true, "", false, err
	}
	if !ok {
		return true, "", false, nil
	}
	snippet, truncated = visibleDisplaySnippet(regions, match.Title, match.Heading, displaySnippetMaxBytes)
	return true, snippet, truncated, nil
}

func (s *Server) projectVisibleSearchRegions(ctx context.Context, rel string) ([]noteformat.SearchRegionFact, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	readPath, err := resolveVaultReadPath(s.cfg.VaultPath, rel)
	if err != nil || readPath.rel == "" {
		return nil, false, nil
	}
	info, err := os.Stat(readPath.abs)
	if err != nil || info.IsDir() {
		return nil, false, nil
	}
	if s.runtime != nil {
		if ignoreMatcher := s.runtime.IgnoreMatcher(); ignoreMatcher != nil {
			if ignoreMatcher.IsIgnored(readPath.rel, false) || ignoreMatcher.IsIgnored(readPath.resolvedRel, false) {
				return nil, false, nil
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	content, err := os.ReadFile(readPath.abs)
	if err != nil {
		return nil, false, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	projection, isNote, err := s.catalog.projectNote(readPath.rel, content, info.ModTime().Unix())
	if err != nil || !isNote || projection.Status != noteformat.ProjectionStatusCurrent {
		return nil, false, nil
	}
	return projection.Facts.SearchRegions, true, nil
}

func visibleDisplaySnippet(regions []noteformat.SearchRegionFact, title, heading string, maxBytes int) (string, bool) {
	normTitle := normalizeInlineWhitespace(title)
	normHeading := normalizeInlineWhitespace(heading)
	visible := make([]string, 0, len(regions))
	for _, region := range regions {
		if region.Kind != noteformat.SearchRegionVisible {
			continue
		}
		text := normalizeInlineWhitespace(region.Text)
		if text == "" {
			continue
		}
		visible = append(visible, text)
	}
	for len(visible) > 0 && matchesTitleOrHeading(visible[0], normTitle, normHeading) {
		visible = visible[1:]
	}
	if len(visible) == 0 {
		return "", false
	}
	return trimVisibleSnippet(strings.Join(visible, " "), maxBytes)
}

func matchesTitleOrHeading(text, normTitle, normHeading string) bool {
	return (normTitle != "" && strings.EqualFold(text, normTitle)) ||
		(normHeading != "" && strings.EqualFold(text, normHeading))
}

func normalizeInlineWhitespace(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

func trimVisibleSnippet(text string, maxBytes int) (string, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", false
	}
	if len(text) <= maxBytes {
		return text, false
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	prefix := text[:cut]
	for _, sep := range []string{". ", "; "} {
		if idx := strings.LastIndex(prefix, sep); idx > 40 {
			return strings.TrimSpace(prefix[:idx+1]), true
		}
	}
	limit := maxBytes - len(displaySnippetEllipsis)
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	wordPrefix := text[:limit]
	trimmed := strings.TrimSpace(wordPrefix)
	if limit >= len(text) || text[limit] != ' ' {
		if idx := strings.LastIndexByte(wordPrefix, ' '); idx > 40 {
			trimmed = strings.TrimSpace(wordPrefix[:idx])
		}
	}
	if strings.HasSuffix(trimmed, displaySnippetEllipsis) {
		return trimmed, true
	}
	return trimmed + displaySnippetEllipsis, true
}

func semanticResponsePolicy(policy *searchapplication.EffectivePolicy) searchapplication.EffectivePolicy {
	if policy == nil {
		return searchapplication.EffectivePolicy{}
	}
	return *policy
}
