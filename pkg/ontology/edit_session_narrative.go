package ontology

import (
	"fmt"
	"strings"
)

func resolveNarrativeBlock(blocks []NodeBodyBlock, op setNarrativeOp) (*NodeBodyBlock, error) {
	previous := normalizeNarrativeMarkdown(op.PreviousMarkdown)
	if strings.TrimSpace(previous) == "" {
		return nil, fmt.Errorf("%w: narrative replacement requires its previous markdown", errUnsupportedTarget)
	}
	var matching *NodeBodyBlock
	count := 0
	for index := range blocks {
		block := &blocks[index]
		if block.Kind != NodeBodyBlockKindNarrative || normalizeNarrativeMarkdown(block.Markdown) != previous {
			continue
		}
		if block.Range.Start == op.Range.Start && block.Range.End == op.Range.End {
			return block, nil
		}
		matching = block
		count++
	}
	if count == 1 {
		return matching, nil
	}
	if count > 1 {
		return nil, fmt.Errorf("%w: narrative content is ambiguous for %s", errCollectionDrift, op.Ref.String())
	}
	return nil, fmt.Errorf("%w: narrative content changed for %s", errCollectionDrift, op.Ref.String())
}

func normalizeNarrativeMarkdown(markdown string) string {
	return strings.TrimRight(strings.ReplaceAll(markdown, "\r\n", "\n"), " \t\r\n")
}

func preserveNarrativeSuffix(raw, markdown string) string {
	trimmedRaw := strings.TrimRight(raw, " \t\r\n")
	suffix := raw[len(trimmedRaw):]
	prefix := raw[:len(raw)-len(strings.TrimLeft(raw, " \t\r\n"))]
	replacement := strings.TrimRight(markdown, " \t\r\n")
	if !strings.HasPrefix(replacement, "\n") && !strings.HasPrefix(replacement, "\r\n") {
		replacement = strings.TrimRight(prefix, " \t") + replacement
	}
	return replacement + suffix
}

type trackedNarrative struct {
	tracked                bool
	matchedByRange         bool
	expectsRewrite         bool
	rebased                bool
	contentRange           ByteRange
	baseMatchCount         int
	invalidated            bool
	opaque                 bool
	ambiguousExternalDrift bool
}

func captureTrackedNarrative(state *documentState, initialSnapshot *DocumentSnapshot, initialProjection *NodeProjection, op setNarrativeOp, rebased bool) trackedNarrative {
	previous := normalizeNarrativeMarkdown(op.PreviousMarkdown)
	if strings.TrimSpace(previous) == "" {
		return trackedNarrative{}
	}
	blocks := BuildNodeBody(initialProjection, state.schema)
	baseMatchCount := 0
	baseOwnerStart := initialProjection.Ref.StartByte
	var baseProj *NodeProjection
	var baseBlocks []NodeBodyBlock
	if rebased && state.baseSnapshot != nil {
		if bp, err := projectSnapshot(state.baseSnapshot, state.schema, op.Ref, state.allowSelectorRecovery); err == nil && bp != nil {
			baseProj = bp
			baseOwnerStart = bp.Ref.StartByte
			baseBlocks = BuildNodeBody(bp, state.schema)
			for _, block := range baseBlocks {
				if block.Kind == NodeBodyBlockKindNarrative && normalizeNarrativeMarkdown(block.Markdown) == previous {
					baseMatchCount++
				}
			}
		}
	}

	var exactMatch *NodeBodyBlock
	var singleMatch *NodeBodyBlock
	var rangeOnlyBaseBlock *NodeBodyBlock
	initialMatchCount := 0
	for index := range blocks {
		block := &blocks[index]
		if block.Kind != NodeBodyBlockKindNarrative {
			continue
		}
		if normalizeNarrativeMarkdown(block.Markdown) != previous {
			if !rebased && rangeOnlyBaseBlock == nil && rangeMatchesNarrativeBlock(initialSnapshot.Content, block, op.Range) {
				rangeOnlyBaseBlock = block
			}
			continue
		}
		initialMatchCount++
		singleMatch = block
		if rangeMatchesNarrativeBlock(initialSnapshot.Content, block, op.Range) {
			// On a disk rebase with repeated identical paragraphs, require the
			// block's offset relative to its owner to match as well so a later
			// identical paragraph shifted onto the old byte offset cannot match.
			if rebased && baseMatchCount > 1 && block.Range.Start-initialProjection.Ref.StartByte != op.Range.Start-baseOwnerStart {
				continue
			}
			exactMatch = block
		}
	}

	if rebased && baseMatchCount > 0 && initialMatchCount != baseMatchCount {
		return trackedNarrative{
			tracked:                true,
			rebased:                rebased,
			baseMatchCount:         baseMatchCount,
			ambiguousExternalDrift: true,
		}
	}
	if rebased && baseMatchCount > 1 && exactMatch == nil {
		return trackedNarrative{
			tracked:                true,
			rebased:                rebased,
			baseMatchCount:         baseMatchCount,
			ambiguousExternalDrift: true,
		}
	}

	effectiveBaseCount := initialMatchCount
	if rebased && baseMatchCount > 0 {
		effectiveBaseCount = baseMatchCount
	}

	if exactMatch != nil {
		return trackedNarrative{
			tracked:        true,
			matchedByRange: true,
			rebased:        rebased,
			contentRange:   narrativeContentRange(initialSnapshot.Content, exactMatch.Range),
			baseMatchCount: effectiveBaseCount,
		}
	}
	if rangeOnlyBaseBlock != nil {
		return trackedNarrative{
			tracked:        true,
			matchedByRange: true,
			expectsRewrite: true,
			rebased:        rebased,
			contentRange:   narrativeContentRange(initialSnapshot.Content, rangeOnlyBaseBlock.Range),
			baseMatchCount: effectiveBaseCount,
		}
	}
	if rebased && baseProj != nil && initialMatchCount == 0 {
		if rebasedBlock := mapRebasedFollowupBlock(state.baseSnapshot.Content, baseBlocks, blocks, op.Range); rebasedBlock != nil {
			return trackedNarrative{
				tracked:        true,
				matchedByRange: false,
				expectsRewrite: true,
				rebased:        true,
				contentRange:   narrativeContentRange(initialSnapshot.Content, rebasedBlock.Range),
				baseMatchCount: effectiveBaseCount,
			}
		}
	}
	if initialMatchCount == 1 && singleMatch != nil {
		return trackedNarrative{
			tracked:        true,
			matchedByRange: false,
			rebased:        rebased,
			contentRange:   narrativeContentRange(initialSnapshot.Content, singleMatch.Range),
			baseMatchCount: effectiveBaseCount,
		}
	}
	return trackedNarrative{
		rebased:        rebased,
		baseMatchCount: effectiveBaseCount,
	}
}

func mapRebasedFollowupBlock(baseContent string, baseBlocks []NodeBodyBlock, currentBlocks []NodeBodyBlock, opRange ByteRange) *NodeBodyBlock {
	var baseBlock *NodeBodyBlock
	for i := range baseBlocks {
		block := &baseBlocks[i]
		if block.Kind == NodeBodyBlockKindNarrative && rangeMatchesNarrativeBlock(baseContent, block, opRange) {
			baseBlock = block
			break
		}
	}
	if baseBlock == nil {
		return nil
	}
	baseText := normalizeNarrativeMarkdown(baseBlock.Markdown)
	if strings.TrimSpace(baseText) == "" {
		return nil
	}
	origBaseCount := 0
	for _, block := range baseBlocks {
		if block.Kind == NodeBodyBlockKindNarrative && normalizeNarrativeMarkdown(block.Markdown) == baseText {
			origBaseCount++
		}
	}
	if origBaseCount != 1 {
		return nil
	}
	var currentMatch *NodeBodyBlock
	origCurrCount := 0
	for i := range currentBlocks {
		block := &currentBlocks[i]
		if block.Kind == NodeBodyBlockKindNarrative && normalizeNarrativeMarkdown(block.Markdown) == baseText {
			origCurrCount++
			currentMatch = block
		}
	}
	if origCurrCount != 1 {
		return nil
	}
	return currentMatch
}

func (t *replayTracker) recordRewrittenNarrative(ownerStart int, prevText, newText string) {
	if t == nil {
		return
	}
	t.rewritten = append(t.rewritten, rewrittenNarrative{
		ownerStart: ownerStart,
		prevText:   strings.TrimSpace(normalizeNarrativeMarkdown(prevText)),
		newText:    strings.TrimSpace(normalizeNarrativeMarkdown(newText)),
	})
}

func (t *replayTracker) earlierNarrativeTouchedText(ownerStart int, text string) bool {
	if t == nil {
		return false
	}
	want := strings.TrimSpace(text)
	if want == "" {
		return false
	}
	for _, rw := range t.rewritten {
		if rw.ownerStart == ownerStart && (rw.prevText == want || rw.newText == want) {
			return true
		}
	}
	return false
}

func (t *replayTracker) resolveNarrative(opIndex int, ownerStart int, snapshot *DocumentSnapshot, blocks []NodeBodyBlock, op setNarrativeOp) (*NodeBodyBlock, error) {
	if t == nil || opIndex < 0 || opIndex >= len(t.narratives) {
		return resolveNarrativeBlock(blocks, op)
	}
	tn := t.narratives[opIndex]
	if tn.ambiguousExternalDrift || tn.invalidated {
		return nil, fmt.Errorf("%w: narrative content changed for %s", errCollectionDrift, op.Ref.String())
	}
	previous := normalizeNarrativeMarkdown(op.PreviousMarkdown)
	if strings.TrimSpace(previous) == "" {
		return nil, fmt.Errorf("%w: narrative replacement requires its previous markdown", errUnsupportedTarget)
	}
	matchByOpRange := func(block *NodeBodyBlock) bool {
		return rangeMatchesNarrativeBlock(snapshot.Content, block, op.Range)
	}
	if !tn.tracked || tn.opaque {
		var rangeMatch *NodeBodyBlock
		var sameStart *NodeBodyBlock
		sameStartCount := 0
		currentMatchCount := 0
		for index := range blocks {
			block := &blocks[index]
			if block.Kind != NodeBodyBlockKindNarrative || normalizeNarrativeMarkdown(block.Markdown) != previous {
				continue
			}
			currentMatchCount++
			if !tn.opaque && op.Range.Len() > 0 {
				if matchByOpRange(block) {
					rangeMatch = block
				} else if block.Range.Start == op.Range.Start {
					sameStart = block
					sameStartCount++
				}
			}
		}
		if tn.opaque {
			if tn.baseMatchCount > 1 || currentMatchCount > 1 {
				return nil, fmt.Errorf("%w: narrative content is ambiguous for %s", errCollectionDrift, op.Ref.String())
			}
			return resolveNarrativeBlock(blocks, op)
		}
		if currentMatchCount > 1 {
			return nil, fmt.Errorf("%w: narrative content is ambiguous for %s", errCollectionDrift, op.Ref.String())
		}
		if op.Range.Len() > 0 {
			if rangeMatch != nil {
				return rangeMatch, nil
			}
			if sameStartCount == 1 {
				return sameStart, nil
			}
			return nil, fmt.Errorf("%w: narrative content changed for %s", errCollectionDrift, op.Ref.String())
		}
		if tn.baseMatchCount > 1 {
			return nil, fmt.Errorf("%w: narrative content is ambiguous for %s", errCollectionDrift, op.Ref.String())
		}
		return resolveNarrativeBlock(blocks, op)
	}
	var trackedBlock *NodeBodyBlock
	var rangeBlock *NodeBodyBlock
	currentMatchCount := 0
	for index := range blocks {
		block := &blocks[index]
		if block.Kind != NodeBodyBlockKindNarrative || normalizeNarrativeMarkdown(block.Markdown) != previous {
			continue
		}
		currentMatchCount++
		if narrativeContentRange(snapshot.Content, block.Range) == tn.contentRange {
			trackedBlock = block
			continue
		}
		if matchByOpRange(block) {
			rangeBlock = block
		}
	}
	if tn.expectsRewrite {
		if trackedBlock == nil {
			return nil, fmt.Errorf("%w: narrative content changed for %s", errCollectionDrift, op.Ref.String())
		}
		return trackedBlock, nil
	}
	if !tn.matchedByRange {
		if rangeBlock != nil {
			if tn.rebased && trackedBlock != nil {
				return nil, fmt.Errorf("%w: narrative content is ambiguous for %s", errCollectionDrift, op.Ref.String())
			}
			return rangeBlock, nil
		}
		if t.earlierNarrativeTouchedText(ownerStart, previous) {
			return nil, fmt.Errorf("%w: narrative content changed for %s", errCollectionDrift, op.Ref.String())
		}
		if trackedBlock == nil {
			return nil, fmt.Errorf("%w: narrative content changed for %s", errCollectionDrift, op.Ref.String())
		}
		if currentMatchCount != 1 {
			return nil, fmt.Errorf("%w: narrative content is ambiguous for %s", errCollectionDrift, op.Ref.String())
		}
		return trackedBlock, nil
	}
	if rangeBlock != nil {
		return nil, fmt.Errorf("%w: narrative content is ambiguous for %s", errCollectionDrift, op.Ref.String())
	}
	if trackedBlock == nil {
		return nil, fmt.Errorf("%w: narrative content changed for %s", errCollectionDrift, op.Ref.String())
	}
	return trackedBlock, nil
}

func shiftTrackedRange(span ByteRange, r ByteRange, delta int) (ByteRange, bool) {
	if r.Len() == 0 {
		if r.Start <= span.Start {
			return ByteRange{Start: span.Start + delta, End: span.End + delta}, false
		}
		if r.Start >= span.End {
			return span, false
		}
		return ByteRange{}, true
	}
	if r.End <= span.Start {
		return ByteRange{Start: span.Start + delta, End: span.End + delta}, false
	}
	if r.Start >= span.End {
		return span, false
	}
	return ByteRange{}, true
}

func rangeMatchesNarrativeBlock(content string, block *NodeBodyBlock, opRange ByteRange) bool {
	if block == nil || opRange.Len() == 0 {
		return false
	}
	if block.Range.Start == opRange.Start && block.Range.End == opRange.End {
		return true
	}
	blockTrimmed := narrativeContentRange(content, block.Range)
	return blockTrimmed.Len() > 0 &&
		opRange.Start == blockTrimmed.Start &&
		opRange.End >= blockTrimmed.End &&
		opRange.End <= block.Range.End
}

func narrativeContentRange(content string, r ByteRange) ByteRange {
	return trimmedRange(content, r)
}

func trimmedRange(content string, r ByteRange) ByteRange {
	if !r.Valid(len(content)) || r.Len() == 0 {
		return ByteRange{}
	}
	start, end := r.Start, r.End
	for start < end && isTrimmedSpace(content[start]) {
		start++
	}
	for end > start && isTrimmedSpace(content[end-1]) {
		end--
	}
	return ByteRange{Start: start, End: end}
}

func isTrimmedSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}
