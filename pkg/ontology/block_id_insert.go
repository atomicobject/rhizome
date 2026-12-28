package ontology

import (
	"fmt"
	"strings"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

func EnsureBlockIDInSnapshot(snapshot *DocumentSnapshot, projection *NodeProjection, preferred string) (string, string, error) {
	edit, blockID, changed, err := ensureBlockIDEditInSnapshot(snapshot, projection, preferred)
	if err != nil {
		return "", "", err
	}
	if !changed {
		return snapshot.Content, blockID, nil
	}
	return replaceRange(snapshot.Content, edit.r, edit.replacement), blockID, nil
}

func ensureBlockIDEditInSnapshot(snapshot *DocumentSnapshot, projection *NodeProjection, preferred string) (contentEdit, string, bool, error) {
	if snapshot == nil || projection == nil {
		return contentEdit{}, "", false, fmt.Errorf("%w: projection is required", errMissingNode)
	}
	if projection.Ref.Kind != NodeKindEmbedded {
		return contentEdit{}, projection.Ref.Fragment, false, nil
	}
	node := snapshot.SectionsByID[projection.Ref.NodeID]
	if node == nil {
		if span := snapshot.SourceSpansByID[projection.Ref.NodeID]; span != nil && span.Shape != ontoschema.EmbeddedSourceShapeSection {
			return ensureSourceSpanBlockIDEdit(snapshot, projection, span, preferred)
		}
	}
	if node == nil {
		return contentEdit{}, "", false, fmt.Errorf("%w: embedded node %s not found", errMissingNode, projection.Ref.String())
	}
	if fragment := sectionFragment(node); strings.HasPrefix(fragment, "^") {
		return contentEdit{}, strings.TrimPrefix(fragment, "^"), false, nil
	}
	blockID := strings.TrimSpace(strings.TrimPrefix(preferred, "^"))
	if blockID == "" {
		blockID = GenerateBlockIDForProjection(snapshot, projection)
	}
	if !ValidBlockID(blockID) {
		return contentEdit{}, "", false, fmt.Errorf("%w: invalid block ID %q", errUnsupportedTarget, blockID)
	}
	blockID = uniqueBlockID(blockID, existingBlockIDs(snapshot), projection)
	if node.RepeatedBlockID != "" {
		return replaceRepeatedBlockIDEdit(snapshot, projection, ByteRange{Start: node.StartByte, End: sectionOwnEnd(node)}, node.RepeatedBlockID, blockID)
	}
	insertAt := sectionOwnEnd(node)
	if insertAt < 0 || insertAt > len(snapshot.Content) {
		return contentEdit{}, "", false, fmt.Errorf("%w: invalid block ID insert offset for %s", errUnsupportedTarget, projection.Ref.String())
	}
	eol := documentEOL(snapshot.Content)
	text := eol + "^" + blockID + eol
	if insertAt > 0 && snapshot.Content[insertAt-1] == '\n' {
		text = "^" + blockID + eol
	}
	return contentEdit{r: ByteRange{Start: insertAt, End: insertAt}, replacement: text}, blockID, true, nil
}

func ensureSourceSpanBlockIDEdit(snapshot *DocumentSnapshot, projection *NodeProjection, span *MarkdownSourceSpan, preferred string) (contentEdit, string, bool, error) {
	if snapshot == nil || projection == nil || span == nil {
		return contentEdit{}, "", false, fmt.Errorf("%w: source span is required", errMissingNode)
	}
	if fragment := sourceSpanFragment(span); strings.HasPrefix(fragment, "^") {
		return contentEdit{}, strings.TrimPrefix(fragment, "^"), false, nil
	}
	blockID := strings.TrimSpace(strings.TrimPrefix(preferred, "^"))
	if blockID == "" {
		blockID = GenerateBlockIDForProjection(snapshot, projection)
	}
	if !ValidBlockID(blockID) {
		return contentEdit{}, "", false, fmt.Errorf("%w: invalid block ID %q", errUnsupportedTarget, blockID)
	}
	blockID = uniqueBlockID(blockID, existingBlockIDs(snapshot), projection)
	if span.RepeatedBlockID != "" {
		return replaceRepeatedBlockIDEdit(snapshot, projection, span.Range, span.RepeatedBlockID, blockID)
	}
	if listItemOpensFence(snapshot.Content, span) {
		return contentEdit{}, "", false, fmt.Errorf("%w: %s starts with a code block, so its first line cannot hold a block ID", errUnsupportedTarget, projection.Ref.String())
	}
	insertAt := sourceSpanBlockIDInsertOffset(snapshot.Content, span)
	if insertAt < 0 || insertAt > len(snapshot.Content) {
		return contentEdit{}, "", false, fmt.Errorf("%w: invalid block ID insert offset for %s", errUnsupportedTarget, projection.Ref.String())
	}
	return contentEdit{r: ByteRange{Start: insertAt, End: insertAt}, replacement: " ^" + blockID}, blockID, true, nil
}

// replaceRepeatedBlockIDEdit gives a copy its own block ID in place of the one that
// another node owns. The same text can also stand in prose or code, so it keeps
// only a replacement that the parser reads back as the node's block ID.
func replaceRepeatedBlockIDEdit(snapshot *DocumentSnapshot, projection *NodeProjection, own ByteRange, repeated, blockID string) (contentEdit, string, bool, error) {
	authored := "^" + repeated
	for from := own.Start; from < own.End; {
		at := strings.Index(snapshot.Content[from:own.End], authored)
		if at < 0 {
			break
		}
		from += at + len(authored)
		edit := contentEdit{r: ByteRange{Start: from - len(authored), End: from}, replacement: "^" + blockID}
		updated := replaceRange(snapshot.Content, edit.r, edit.replacement)
		if ok, err := blockIDNamesNodeAt(snapshot.NotePath, updated, blockID, own.Start); err != nil {
			return contentEdit{}, "", false, err
		} else if ok {
			return edit, blockID, true, nil
		}
	}
	return contentEdit{}, "", false, fmt.Errorf("%w: another node in the note already has block ID %s, and it could not be replaced on %s", errUnsupportedTarget, authored, projection.Ref.String())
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
