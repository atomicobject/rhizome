package ontology

import (
	"fmt"
	"strings"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

func EnsureBlockIDInSnapshot(snapshot *DocumentSnapshot, projection *NodeProjection, preferred string) (string, string, error) {
	if snapshot == nil || projection == nil {
		return "", "", fmt.Errorf("%w: projection is required", errMissingNode)
	}
	if projection.Ref.Kind != NodeKindEmbedded {
		return snapshot.Content, projection.Ref.Fragment, nil
	}
	node := snapshot.SectionsByID[projection.Ref.NodeID]
	if node == nil {
		if span := snapshot.SourceSpansByID[projection.Ref.NodeID]; span != nil && span.Shape != ontoschema.EmbeddedSourceShapeSection {
			return ensureSourceSpanBlockID(snapshot, projection, span, preferred)
		}
	}
	if node == nil {
		return "", "", fmt.Errorf("%w: embedded node %s not found", errMissingNode, projection.Ref.String())
	}
	if fragment := sectionFragment(node); strings.HasPrefix(fragment, "^") {
		return snapshot.Content, strings.TrimPrefix(fragment, "^"), nil
	}
	blockID := strings.TrimSpace(strings.TrimPrefix(preferred, "^"))
	if blockID == "" {
		blockID = GenerateBlockIDForProjection(snapshot, projection)
	}
	if !ValidBlockID(blockID) {
		return "", "", fmt.Errorf("%w: invalid block ID %q", errUnsupportedTarget, blockID)
	}
	blockID = uniqueBlockID(blockID, existingBlockIDs(snapshot), projection)
	if node.RepeatedBlockID != "" {
		return replaceRepeatedBlockID(snapshot, projection, ByteRange{Start: node.StartByte, End: sectionOwnEnd(node)}, node.RepeatedBlockID, blockID)
	}
	insertAt := sectionOwnEnd(node)
	if insertAt < 0 || insertAt > len(snapshot.Content) {
		return "", "", fmt.Errorf("%w: invalid block ID insert offset for %s", errUnsupportedTarget, projection.Ref.String())
	}
	eol := documentEOL(snapshot.Content)
	text := eol + "^" + blockID + eol
	if insertAt > 0 && snapshot.Content[insertAt-1] == '\n' {
		text = "^" + blockID + eol
	}
	updated := snapshot.Content[:insertAt] + text + snapshot.Content[insertAt:]
	return updated, blockID, nil
}

func ensureSourceSpanBlockID(snapshot *DocumentSnapshot, projection *NodeProjection, span *MarkdownSourceSpan, preferred string) (string, string, error) {
	if snapshot == nil || projection == nil || span == nil {
		return "", "", fmt.Errorf("%w: source span is required", errMissingNode)
	}
	if fragment := sourceSpanFragment(span); strings.HasPrefix(fragment, "^") {
		return snapshot.Content, strings.TrimPrefix(fragment, "^"), nil
	}
	blockID := strings.TrimSpace(strings.TrimPrefix(preferred, "^"))
	if blockID == "" {
		blockID = GenerateBlockIDForProjection(snapshot, projection)
	}
	if !ValidBlockID(blockID) {
		return "", "", fmt.Errorf("%w: invalid block ID %q", errUnsupportedTarget, blockID)
	}
	blockID = uniqueBlockID(blockID, existingBlockIDs(snapshot), projection)
	if span.RepeatedBlockID != "" {
		return replaceRepeatedBlockID(snapshot, projection, span.Range, span.RepeatedBlockID, blockID)
	}
	if listItemOpensFence(snapshot.Content, span) {
		return "", "", fmt.Errorf("%w: %s starts with a code block, so its first line cannot hold a block ID", errUnsupportedTarget, projection.Ref.String())
	}
	insertAt := sourceSpanBlockIDInsertOffset(snapshot.Content, span)
	if insertAt < 0 || insertAt > len(snapshot.Content) {
		return "", "", fmt.Errorf("%w: invalid block ID insert offset for %s", errUnsupportedTarget, projection.Ref.String())
	}
	updated := snapshot.Content[:insertAt] + " ^" + blockID + snapshot.Content[insertAt:]
	return updated, blockID, nil
}

// replaceRepeatedBlockID gives a copy its own block ID in place of the one that
// another node owns. The same text can also stand in prose or code, so it keeps
// only a replacement that the parser reads back as the node's block ID.
func replaceRepeatedBlockID(snapshot *DocumentSnapshot, projection *NodeProjection, own ByteRange, repeated, blockID string) (string, string, error) {
	authored := "^" + repeated
	for from := own.Start; from < own.End; {
		at := strings.Index(snapshot.Content[from:own.End], authored)
		if at < 0 {
			break
		}
		from += at + len(authored)
		updated := replaceRange(snapshot.Content, ByteRange{Start: from - len(authored), End: from}, "^"+blockID)
		if ok, err := blockIDNamesNodeAt(snapshot.NotePath, updated, blockID, own.Start); err != nil {
			return "", "", err
		} else if ok {
			return updated, blockID, nil
		}
	}
	return "", "", fmt.Errorf("%w: another node in the note already has block ID %s, and it could not be replaced on %s", errUnsupportedTarget, authored, projection.Ref.String())
}

func blockIDNamesNodeAt(notePath, content, blockID string, start int) (bool, error) {
	snapshot, err := (&documentState{notePath: notePath, content: content}).documentSnapshot()
	if err != nil {
		return false, err
	}
	span := snapshot.SourceSpansByID[notePath+"#^"+blockID]
	return span != nil && span.Range.Start == start, nil
}

func sourceSpanBlockIDInsertOffset(content string, span *MarkdownSourceSpan) int {
	if span == nil || !span.Range.Valid(len(content)) {
		return -1
	}
	line, _, _ := strings.Cut(content[span.Range.Start:span.Range.End], "\n")
	return span.Range.Start + len(strings.TrimRight(line, " \t\r"))
}
