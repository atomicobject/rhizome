package ontology

import (
	"context"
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
	block, err := state.tracker.resolveNarrative(state.activeOpIndex, projection.Ref.StartByte, snapshot, blocks, op)
	if err != nil {
		return ByteRange{}, 0, err
	}
	raw := snapshot.Content[block.Range.Start:block.Range.End]
	replacement := preserveNarrativeSuffix(raw, insertedDocumentText(state.content, op.Markdown))
	edited := ByteRange{
		Start: block.Range.Start,
		End:   block.Range.End,
	}
	state.applyNarrativeRangeEdit(edited, replacement)
	state.tracker.recordRewrittenNarrative(projection.Ref.StartByte, block.Markdown, op.Markdown)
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
	state.applyRangeEdit(edited, replacement)
	return edited, len(replacement), nil
}

func (s *EditSession) replayBaseNarrativeBlocks(ctx context.Context, canonicalRef NodeRef) (*documentState, []ByteRange, []ByteRange, []trackedNarrative, bool) {
	if s == nil || s.schema == nil {
		return nil, nil, nil, nil, false
	}
	notePath := canonicalRef.NotePath
	noteOps := make([]editOp, 0, len(s.ops))
	for _, op := range s.ops {
		if op.notePath() == notePath {
			noteOps = append(noteOps, op)
		}
	}
	if len(noteOps) == 0 {
		return nil, nil, nil, nil, false
	}
	baseState := s.docs[notePath]
	if baseState == nil || baseState.baseSnapshot == nil {
		baseSnapshot, loadErr := s.loadEditDocumentSnapshot(ctx, notePath)
		if loadErr != nil {
			return nil, nil, nil, nil, false
		}
		baseState = &documentState{
			notePath:              notePath,
			content:               baseSnapshot.Content,
			baseContent:           baseSnapshot.Content,
			baseSnapshot:          baseSnapshot,
			schema:                s.schema,
			formats:               s.formats,
			allowSelectorRecovery: s.allowSelectorRecovery,
		}
	}
	baseProjection, err := projectSnapshot(baseState.baseSnapshot, s.schema, canonicalRef, s.allowSelectorRecovery)
	if err != nil || baseProjection == nil {
		return nil, nil, nil, nil, false
	}
	var baseRanges []ByteRange
	var baseContentRanges []ByteRange
	var extra []trackedNarrative
	for _, block := range BuildNodeBody(baseProjection, s.schema) {
		if block.Kind != NodeBodyBlockKindNarrative {
			continue
		}
		trimmed := narrativeContentRange(baseState.baseSnapshot.Content, block.Range)
		if trimmed.Len() == 0 {
			continue
		}
		baseRanges = append(baseRanges, block.Range)
		baseContentRanges = append(baseContentRanges, trimmed)
		extra = append(extra, trackedNarrative{tracked: true, expectsRewrite: true, contentRange: trimmed})
	}
	if len(baseRanges) == 0 {
		return nil, nil, nil, nil, false
	}
	state := &documentState{
		notePath:              notePath,
		content:               baseState.baseContent,
		baseContent:           baseState.baseContent,
		baseSnapshot:          baseState.baseSnapshot,
		schema:                s.schema,
		formats:               s.formats,
		allowSelectorRecovery: s.allowSelectorRecovery,
		extraNarratives:       extra,
	}
	if applyErr := applyEditOps(state, noteOps); applyErr != nil {
		return nil, nil, nil, nil, false
	}
	return state, baseRanges, baseContentRanges, extra, true
}

func previewNarrativeBlocksForTracked(state *documentState, snapshot *DocumentSnapshot, canonicalRef NodeRef, trackedRange ByteRange) []NodeBodyBlock {
	if snapshot == nil {
		return nil
	}
	if proj, err := projectSnapshot(snapshot, state.schema, canonicalRef, state.allowSelectorRecovery); err == nil && proj != nil {
		if bodyRange, _, ok := nodeBodyContentRange(proj); ok && trackedRange.Start >= bodyRange.Start && trackedRange.End <= bodyRange.End {
			return BuildNodeBody(proj, state.schema)
		}
	}
	var best *SectionNode
	for _, sec := range snapshot.SectionsByID {
		if sec == nil || trackedRange.Start < sec.StartByte || trackedRange.End > sec.EndByte {
			continue
		}
		if best == nil || (sec.EndByte-sec.StartByte) < (best.EndByte-best.StartByte) {
			best = sec
		}
	}
	if best == nil {
		return nil
	}
	resolver, err := newProjectionResolver(snapshot, state.schema)
	if err != nil {
		return nil
	}
	if proj, err := projectSnapshot(snapshot, state.schema, resolver.sectionNodeRef(best), state.allowSelectorRecovery); err == nil && proj != nil {
		return BuildNodeBody(proj, state.schema)
	}
	return nil
}

// MapPreviewNarrativeRangeToBase maps a narrative range expressed in the
// session's current preview coordinates back to the matching base narrative
// block's byte range (following earlier in-session narrative rewrites).
// Returns ok=false unless exactly one base block maps to the supplied range.
func (s *EditSession) MapPreviewNarrativeRangeToBase(ctx context.Context, ref NodeRef, rangeStart, rangeEnd int, previousMarkdown string) (int, int, bool) {
	if rangeEnd <= rangeStart {
		return 0, 0, false
	}
	previous := strings.TrimSpace(normalizeNarrativeMarkdown(previousMarkdown))
	if previous == "" {
		return 0, 0, false
	}
	canonicalRef, err := CanonicalEditRef(ref)
	if err != nil {
		return 0, 0, false
	}
	state, baseRanges, _, extra, ok := s.replayBaseNarrativeBlocks(ctx, canonicalRef)
	if !ok {
		return 0, 0, false
	}
	content := state.content
	previewTrimmed := trimmedRange(content, ByteRange{Start: rangeStart, End: rangeEnd})
	if previewTrimmed.Len() == 0 {
		return 0, 0, false
	}
	matchedIndex := -1
	for i, tn := range extra {
		if tn.invalidated || tn.opaque {
			continue
		}
		if tn.contentRange == previewTrimmed &&
			tn.contentRange.Valid(len(content)) &&
			strings.TrimSpace(normalizeNarrativeMarkdown(content[tn.contentRange.Start:tn.contentRange.End])) == previous {
			if matchedIndex >= 0 {
				return 0, 0, false
			}
			matchedIndex = i
		}
	}
	if matchedIndex < 0 {
		return 0, 0, false
	}
	return baseRanges[matchedIndex].Start, baseRanges[matchedIndex].End, true
}

// PreviewNarrativeMatch returns the current preview content byte range for the
// base narrative block matching [baseStart, baseEnd), and reports whether the
// incoming preview range [incomingStart, incomingEnd) matches a complete live
// narrative block that represents a different target (extending outside the
// tracked span, or matching live text on a split sub-block).
func (s *EditSession) PreviewNarrativeMatch(ctx context.Context, ref NodeRef, baseStart, baseEnd, incomingStart, incomingEnd int, previousMarkdown string) (previewStart, previewEnd int, differentLiveTarget, ok bool) {
	if baseEnd <= baseStart {
		return 0, 0, false, false
	}
	canonicalRef, err := CanonicalEditRef(ref)
	if err != nil {
		return 0, 0, false, false
	}
	state, _, baseContentRanges, extra, ok := s.replayBaseNarrativeBlocks(ctx, canonicalRef)
	if !ok {
		return 0, 0, false, false
	}
	matchedIndex := -1
	for i, baseContent := range baseContentRanges {
		if baseStart < baseContent.End && baseEnd > baseContent.Start {
			if matchedIndex >= 0 {
				return 0, 0, false, false
			}
			matchedIndex = i
		}
	}
	if matchedIndex < 0 {
		return 0, 0, false, false
	}
	tn := extra[matchedIndex]
	if tn.invalidated || tn.opaque || tn.contentRange.Len() == 0 {
		return 0, 0, false, false
	}
	if incomingEnd > incomingStart {
		trimmed := trimmedRange(state.content, ByteRange{Start: incomingStart, End: incomingEnd})
		if trimmed.Len() > 0 {
			if snapshot, snapErr := state.documentSnapshot(); snapErr == nil {
				want := strings.TrimSpace(normalizeNarrativeMarkdown(previousMarkdown))
				for _, block := range previewNarrativeBlocksForTracked(state, snapshot, canonicalRef, tn.contentRange) {
					if block.Kind != NodeBodyBlockKindNarrative {
						continue
					}
					blockTrimmed := narrativeContentRange(state.content, block.Range)
					if blockTrimmed != trimmed {
						continue
					}
					if blockTrimmed.Start < tn.contentRange.Start || blockTrimmed.End > tn.contentRange.End {
						differentLiveTarget = true
						break
					}
					if want != "" && strings.TrimSpace(normalizeNarrativeMarkdown(block.Markdown)) == want {
						differentLiveTarget = true
						break
					}
				}
			}
		}
	}
	return tn.contentRange.Start, tn.contentRange.End, differentLiveTarget, true
}
