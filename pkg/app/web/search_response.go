package web

import (
	"strings"

	"github.com/atomicobject/rhizome/pkg/app/agentapi"
	searchapplication "github.com/atomicobject/rhizome/pkg/app/unifiedsearch/application"
)

func mapSearchResponse(resp agentapi.SemanticQueryResponse) SearchResponse {
	matches := make([]SearchMatch, 0, len(resp.Matches))
	for _, m := range resp.Matches {
		snippet := strings.TrimSpace(m.Preview)
		snippetStatus := "unavailable"
		if snippet != "" &&
			!strings.EqualFold(snippet, strings.TrimSpace(m.Heading)) &&
			!strings.EqualFold(snippet, strings.TrimSpace(m.Title)) &&
			m.ContentKind != "stub" {
			snippetStatus = "available"
		} else {
			snippet = ""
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
			SnippetTruncated: m.ContentTruncated,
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
	}
}

func semanticResponsePolicy(policy *searchapplication.EffectivePolicy) searchapplication.EffectivePolicy {
	if policy == nil {
		return searchapplication.EffectivePolicy{}
	}
	return *policy
}
