package ontology

import (
	"errors"
	"fmt"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"strings"
)

func (op ensureBlockIDOp) apply(state *documentState) error {
	snapshot, projection, err := projectState(state, op.Ref)
	if err != nil {
		return err
	}
	if edits, ok, err := ensureIdentifierBackedBlockIDEdits(snapshot, projection, op.BlockID); err != nil {
		return err
	} else if ok {
		state.applyEditsReverse(edits)
		return nil
	}
	edit, _, changed, err := ensureBlockIDEditInSnapshot(snapshot, projection, op.BlockID)
	if err != nil {
		return err
	}
	if changed {
		state.applyRangeEdit(edit.r, edit.replacement)
	}
	return nil
}

func ensureIdentifierBackedBlockIDEdits(snapshot *DocumentSnapshot, projection *NodeProjection, preferred string) ([]contentEdit, bool, error) {
	if projection == nil || projection.Ref.Kind != NodeKindEmbedded || projection.Type == nil {
		return nil, false, nil
	}
	field := preferredBlockIdentifierField(projection.Type)
	if field == nil || field.SourceKind != ontoschema.FieldSourceInline {
		return nil, false, nil
	}
	blockID := strings.TrimSpace(strings.TrimPrefix(preferred, "^"))
	if blockID == "" {
		blockID = GenerateBlockIDForProjection(snapshot, projection)
	}
	blockID = BlockSafeIdentifier(blockID)
	if !ValidBlockID(blockID) {
		return nil, false, fmt.Errorf("%w: invalid block ID %q", errUnsupportedTarget, blockID)
	}
	if owner, ok := existingBlockIDs(snapshot)[blockID]; ok && owner != projection.Ref.NodeID {
		return nil, false, fmt.Errorf("%w: duplicate block ID %q", errUnsupportedTarget, blockID)
	}
	edits, err := inlineFieldEdits(snapshot, projection, field, []string{"^" + blockID})
	if err != nil {
		return nil, false, err
	}
	if node := snapshot.SectionsByID[projection.Ref.NodeID]; node != nil && node.RepeatedBlockID != "" {
		updated := snapshot.Content
		for i := len(edits) - 1; i >= 0; i-- {
			updated = replaceRange(updated, edits[i].r, edits[i].replacement)
		}
		// A copied anchor above the field still decides the ID. Replace that instead.
		if ok, err := blockIDNamesNodeAt(snapshot.NotePath, updated, blockID, node.StartByte); err != nil || !ok {
			return nil, false, err
		}
	}
	return edits, true, nil
}

func preferredBlockIdentifierField(noteType *ontoschema.NoteType) *ontoschema.Field {
	if noteType == nil {
		return nil
	}
	for _, field := range noteType.Fields {
		if field == nil || field.Kind != ontoschema.FieldKindScalar || field.List {
			continue
		}
		if field.IsPreferredIdentifier {
			return field
		}
	}
	for _, field := range noteType.Fields {
		if field == nil || field.Kind != ontoschema.FieldKindScalar || field.List {
			continue
		}
		if field.IsIdentifier {
			return field
		}
	}
	return nil
}

func (op setBlockIDOp) apply(state *documentState) error {
	snapshot, projection, err := projectState(state, op.Ref)
	if err != nil {
		return err
	}
	if projection.Ref.Kind != NodeKindEmbedded {
		return nil
	}
	blockID := strings.TrimSpace(strings.TrimPrefix(op.BlockID, "^"))
	if !ValidBlockID(blockID) {
		return fmt.Errorf("%w: invalid block ID %q", errUnsupportedTarget, blockID)
	}
	node := snapshot.SectionsByID[projection.Ref.NodeID]
	if node == nil {
		return fmt.Errorf("%w: embedded node %s not found", errMissingNode, projection.Ref.String())
	}
	if strings.TrimPrefix(strings.TrimSpace(node.BlockID), "^") == blockID {
		return nil
	}
	if owner, ok := existingBlockIDs(snapshot)[blockID]; ok && owner != node.ID {
		return fmt.Errorf("%w: duplicate block ID %q", errUnsupportedTarget, blockID)
	}
	blockRange, ok := sectionBlockIDRange(snapshot.Content, node)
	if !ok {
		edit, _, changed, err := ensureBlockIDEditInSnapshot(snapshot, projection, blockID)
		if err != nil {
			return err
		}
		if changed {
			state.applyRangeEdit(edit.r, edit.replacement)
		}
		return nil
	}
	state.applyRangeEdit(blockRange, "^"+blockID)
	return nil
}

func (op removeBlockIDOp) apply(state *documentState) error {
	snapshot, projection, err := projectState(state, op.Ref)
	if err != nil {
		return err
	}
	if projection.Ref.Kind != NodeKindEmbedded && projection.Ref.Kind != NodeKindSection {
		return nil
	}
	node := snapshot.SectionsByID[projection.Ref.NodeID]
	if node == nil {
		return fmt.Errorf("%w: node %s not found", errMissingNode, projection.Ref.String())
	}
	if authoredBlockID(node) == "" {
		return nil
	}
	// WHY: per SPEC-0023.US8, identifier-backed lines on derivable-identity
	// fields with populate: ON_LINK become opt-in linkability — when
	// the orphan-cleanup pass strips an unreferenced anchor, the source line
	// to delete is the whole `id:: ^...` line, not just the standalone
	// `^block-id` byte range that sectionBlockIDRange finds.
	if removal, ok, err := tryRemoveDerivableIdentifierLineRange(snapshot, projection); err != nil {
		return err
	} else if ok {
		state.applyRangeEdit(removal, "")
		return nil
	}
	blockRange, ok := sectionBlockIDRange(snapshot.Content, node)
	if !ok {
		return nil
	}
	// Extend the range to consume the surrounding line so removing the anchor
	// does not leave a blank `^id`-shaped hole behind. Eat the leading newline
	// when the line is anchor-only and the trailing newline likewise. This
	// keeps source markdown clean across iterated cleanup runs.
	start, end := blockRange.Start, blockRange.End
	for end < len(snapshot.Content) && snapshot.Content[end] == ' ' {
		end++
	}
	if end < len(snapshot.Content) && snapshot.Content[end] == '\n' {
		end++
	}
	if start > 0 && snapshot.Content[start-1] == '\n' {
		// Only eat the preceding newline when the anchor sat on its own line;
		// otherwise we would join two unrelated content lines.
		preceding := snapshot.Content[:start-1]
		if idx := strings.LastIndexByte(preceding, '\n'); idx == -1 || strings.TrimSpace(preceding[idx+1:]) == "" {
			start--
		}
	}
	state.applyRangeEdit(ByteRange{Start: start, End: end}, "")
	return nil
}

// tryRemoveDerivableIdentifierLineRange finds the byte range of the authored
// `id:: ^...` line on a derivable-identity embedded node when the orphan-cleanup
// pass targets the node's preferred-identifier field.
func tryRemoveDerivableIdentifierLineRange(snapshot *DocumentSnapshot, projection *NodeProjection) (ByteRange, bool, error) {
	if projection == nil || projection.Type == nil {
		return ByteRange{}, false, nil
	}
	field := projection.Type.PreferredIdentifierField()
	if field == nil || !field.IsDerivableIdentifier || field.SourceKind != ontoschema.FieldSourceInline {
		return ByteRange{}, false, nil
	}
	binding, ok := projection.Fields[field.Name]
	if !ok || binding.Derived || len(binding.InlineSpans) == 0 {
		// Either the field is purely derived (no authored line to remove) or
		// the projection didn't surface a span to delete; either way nothing
		// to do via this path.
		return ByteRange{}, false, nil
	}
	span := binding.InlineSpans[0]
	start, end := span.LineRange.Start, span.LineRange.End
	if start < 0 || end <= start {
		return ByteRange{}, false, nil
	}
	// Walk back to consume the leading newline so the line removal does not
	// leave a blank line behind.
	if start > 0 && snapshot.Content[start-1] == '\n' {
		preceding := snapshot.Content[:start-1]
		if idx := strings.LastIndexByte(preceding, '\n'); idx == -1 || strings.TrimSpace(preceding[idx+1:]) == "" {
			start--
		}
	}
	// Walk forward through the line terminator.
	if end < len(snapshot.Content) && snapshot.Content[end] == '\n' {
		end++
	}
	return ByteRange{Start: start, End: end}, true, nil
}

func sameCollectionMembers(left, right []CollectionItem) bool {
	if len(left) != len(right) {
		return false
	}
	counts := make(map[string]int, len(left))
	for _, item := range left {
		counts[strings.TrimSpace(strings.TrimPrefix(item.Ref.Fragment, "#"))]++
	}
	for _, item := range right {
		key := strings.TrimSpace(strings.TrimPrefix(item.Ref.Fragment, "#"))
		counts[key]--
		if counts[key] < 0 {
			return false
		}
	}
	for _, count := range counts {
		if count != 0 {
			return false
		}
	}
	return true
}

var (
	errMissingNode       = errors.New("missing node")
	errMissingField      = errors.New("missing field")
	errCollectionDrift   = errors.New("collection drift")
	errUnsupportedTarget = errors.New("unsupported target")
)
