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
	frag := strings.TrimSpace(h.NodeRef.Fragment)
	hasBlockFrag := strings.HasPrefix(frag, "^") && len(frag) > 1
	if hasBlockFrag && !containsBlockID(span, frag) {
		return ""
	}
	firstLine, rest, hasRest := strings.Cut(span, "\n")
	expectedTitle := strings.TrimSpace(firstNonEmpty(h.Heading, h.Title))
	if _, headingTitle, isHeading := markdownsyntax.ATXHeading(firstLine); isHeading {
		if expectedTitle != "" && !strings.EqualFold(strings.TrimSpace(headingTitle), expectedTitle) {
			return ""
		}
		if h.NodeRef.Kind == ontology.NodeKindEmbedded && expectedTitle == "" && !hasBlockFrag {
			return ""
		}
		if !hasRest {
			return ""
		}
		return strings.TrimSpace(rest)
	}
	if h.NodeRef.Kind == ontology.NodeKindSection {
		return ""
	}
	if hasBlockFrag {
		return span
	}
	// Unanchored non-heading EMBEDDED offsets cannot be verified against live
	// edits; fall back instead of showing potentially shifted text.
	return ""
}

func containsBlockID(text, blockFrag string) bool {
	offset := 0
	for offset < len(text) {
		idx := strings.Index(text[offset:], blockFrag)
		if idx < 0 {
			return false
		}
		pos := offset + idx
		after := pos + len(blockFrag)
		if after == len(text) || !isBlockIDChar(text[after]) {
			return true
		}
		offset = after
	}
	return false
}

func isBlockIDChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '-' || b == '_'
}
