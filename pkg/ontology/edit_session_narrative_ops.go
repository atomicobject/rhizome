package ontology

import (
	"fmt"
	"strings"
)

func (op setNarrativeOp) apply(state *documentState) error {
	_, _, err := op.applyEdit(state)
	return err
}

func (op setNarrativeOp) applyEdit(state *documentState) (ByteRange, int, error) {
	snapshot, projection, err := projectState(state, op.Ref)
	if err != nil {
		return ByteRange{}, 0, err
	}
	blocks := BuildNodeBody(projection, state.schema)
	block, err := resolveNarrativeBlock(blocks, op)
	if err != nil {
		return ByteRange{}, 0, err
	}
	raw := snapshot.Content[block.Range.Start:block.Range.End]
	replacement := preserveNarrativeSuffix(raw, insertedDocumentText(state.content, op.Markdown))
	edited := ByteRange{
		Start: block.Range.Start,
		End:   block.Range.End,
	}
	state.setContent(replaceRange(state.content, edited, replacement))
	return edited, len(replacement), nil
}

func (op insertNarrativeOp) apply(state *documentState) error {
	_, _, err := op.applyEdit(state)
	return err
}

func (op insertNarrativeOp) applyEdit(state *documentState) (ByteRange, int, error) {
	snapshot, projection, err := projectState(state, op.Ref)
	if err != nil {
		return ByteRange{}, 0, err
	}
	for _, block := range BuildNodeBody(projection, state.schema) {
		if block.Kind == NodeBodyBlockKindNarrative || block.Kind == NodeBodyBlockKindChildSection || block.Kind == NodeBodyBlockKindCollection {
			return ByteRange{}, 0, fmt.Errorf("%w: %s already has body content", errUnsupportedTarget, op.Ref.String())
		}
	}
	bodyRange, _, ok := nodeBodyContentRange(projection)
	if !ok || bodyRange.Start < 0 || bodyRange.Start > len(snapshot.Content) {
		return ByteRange{}, 0, fmt.Errorf("%w: no safe narrative insertion point for %s", errUnsupportedTarget, op.Ref.String())
	}
	replacement := strings.TrimRight(insertedDocumentText(state.content, op.Markdown), " \t\r\n") + documentEOL(state.content) + documentEOL(state.content)
	edited := ByteRange{Start: bodyRange.Start, End: bodyRange.Start}
	state.setContent(snapshot.Content[:bodyRange.Start] + replacement + snapshot.Content[bodyRange.Start:])
	return edited, len(replacement), nil
}
