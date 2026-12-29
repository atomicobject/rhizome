package mcp

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/search"
)

func ontologyNodeSpanExcerpt(ctx context.Context, vaultPath string, h search.RankedResult) string {
	if h.Kind != embeddings.OntologyNodeOwnerType || h.NodeRef == nil || h.NodeRef.Kind == "" || h.NodeRef.Kind == ontology.NodeKindNote {
		return ""
	}
	start, end := h.NodeRef.StartByte, h.NodeRef.EndByte
	if start < 0 || end <= start {
		return ""
	}
	relPath := strings.TrimSpace(firstNonEmpty(h.Path, h.NodeRef.NotePath))
	full, ok := safeJoinVaultPath(vaultPath, relPath)
	if !ok {
		return ""
	}
	b, err := readSemanticQueryFile(ctx, semanticReadNote, full)
	if err != nil || end > len(b) {
		return ""
	}
	if (start > 0 && !utf8.RuneStart(b[start])) || (end < len(b) && !utf8.RuneStart(b[end])) {
		return ""
	}
	span := strings.TrimSpace(string(b[start:end]))
	firstLine, rest, hasRest := strings.Cut(span, "\n")
	if _, headingTitle, isHeading := markdownsyntax.ATXHeading(firstLine); isHeading {
		expectedTitle := strings.TrimSpace(firstNonEmpty(h.Heading, h.Title))
		if h.NodeRef.Kind == ontology.NodeKindSection && expectedTitle != "" && !strings.EqualFold(strings.TrimSpace(headingTitle), expectedTitle) {
			return ""
		}
		if !hasRest {
			return ""
		}
		return strings.TrimSpace(rest)
	}
	if h.NodeRef.Kind == ontology.NodeKindSection {
		// Stale byte offset after an unindexed edit no longer points at a heading.
		return ""
	}
	return span
}
