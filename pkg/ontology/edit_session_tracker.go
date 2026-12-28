package ontology

import (
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

type movedSpan struct {
	oldRange ByteRange
	newStart int
}

type trackedNode struct {
	tracked               bool
	hasBlockID            bool
	startByte             int
	parentTracked         bool
	parentStartByte       int
	parentDeleted         bool
	level                 ontoschema.SectionLevel
	kind                  NodeKind
	typeName              string
	siblingKey            string
	initialSiblingCount   int
	originalRef           NodeRef
	deleted               bool
	opaque                bool
	externalDriftConflict bool
}

type rewrittenNarrative struct {
	ownerStart int
	prevText   string
	newText    string
}

type sectionStartEntry struct {
	section *SectionNode
	parent  *SectionNode
}

type replayTracker struct {
	nodes           []trackedNode
	narratives      []trackedNarrative
	extraNarratives []trackedNarrative
	rewritten       []rewrittenNarrative
	cachedSnapshot  *DocumentSnapshot
	cachedResolver  *projectionResolver
	cachedByStart   map[int]sectionStartEntry
}

func newReplayTracker(state *documentState, ops []editOp) *replayTracker {
	if state == nil || state.schema == nil || len(ops) == 0 {
		return nil
	}
	initialSnapshot, err := state.documentSnapshot()
	if err != nil || initialSnapshot == nil {
		return nil
	}
	initialResolver, err := newProjectionResolver(initialSnapshot, state.schema)
	if err != nil || initialResolver == nil {
		return nil
	}
	rebased := state.baseSnapshot != nil && state.baseSnapshot.ContentFingerprint != initialSnapshot.ContentFingerprint
	var baseResolver *projectionResolver
	if rebased {
		baseResolver, _ = newProjectionResolver(state.baseSnapshot, state.schema)
	}

	tracker := &replayTracker{
		nodes:          make([]trackedNode, len(ops)),
		narratives:     make([]trackedNarrative, len(ops)),
		cachedSnapshot: initialSnapshot,
		cachedResolver: initialResolver,
		cachedByStart:  indexSectionsByStart(initialSnapshot.Sections),
	}

	for i, op := range ops {
		ref := targetRef(op)
		if ref.NotePath == "" {
			continue
		}
		switch op.(type) {
		case rewriteFileOp, transformFileOp:
			continue
		}

		projection, projErr := projectSnapshot(initialSnapshot, state.schema, ref, state.allowSelectorRecovery)
		if projErr != nil || projection == nil {
			continue
		}

		if narOp, isNarrative := op.(setNarrativeOp); isNarrative {
			tracker.narratives[i] = captureTrackedNarrative(state, initialSnapshot, projection, narOp, rebased)
		}

		if ref.Kind == NodeKindNote {
			continue
		}

		if section := initialSnapshot.SectionsByID[projection.Ref.NodeID]; section != nil {
			parentSection := findSectionParent(initialSnapshot.Sections, section.ID)
			tn := trackedNode{
				tracked:     true,
				hasBlockID:  strings.TrimSpace(section.BlockID) != "",
				startByte:   section.StartByte,
				level:       section.Level,
				kind:        projection.Ref.Kind,
				typeName:    projection.Ref.TypeName,
				originalRef: ref,
			}
			if parentSection != nil {
				tn.parentTracked = true
				tn.parentStartByte = parentSection.StartByte
			}
			if !tn.hasBlockID {
				tn.siblingKey = sectionSiblingKey(initialResolver, section)
				tn.initialSiblingCount = countSectionSiblings(initialResolver, tn.siblingKey)
				if rebased && baseResolver != nil {
					tn.externalDriftConflict = unanchoredSectionDriftedExternally(state, baseResolver, initialResolver, ref, section)
				}
			}
			tracker.nodes[i] = tn
		}
	}

	return tracker
}

func (t *replayTracker) hasTrackedNode(opIndex int) bool {
	return t != nil && opIndex >= 0 && opIndex < len(t.nodes) && t.nodes[opIndex].tracked
}

func (t *replayTracker) originalRef(opIndex int, fallback NodeRef) NodeRef {
	if t != nil && opIndex >= 0 && opIndex < len(t.nodes) && t.nodes[opIndex].tracked {
		return t.nodes[opIndex].originalRef
	}
	return fallback
}

func (t *replayTracker) resolveOp(state *documentState, opIndex int, op editOp) (editOp, error) {
	if t == nil || opIndex < 0 || opIndex >= len(t.nodes) {
		return op, nil
	}
	tn := t.nodes[opIndex]
	if !tn.tracked {
		return op, nil
	}
	if tn.externalDriftConflict {
		return op, fmt.Errorf("%w: section identity changed for %s", errMissingNode, tn.originalRef.String())
	}
	if tn.deleted {
		return op, fmt.Errorf("%w: node %s was removed by an earlier edit", errMissingNode, tn.originalRef.String())
	}
	snapshot, err := state.documentSnapshot()
	if err != nil {
		return op, err
	}
	resolver, byStart, err := t.resolverForSnapshot(snapshot, state.schema)
	if err != nil {
		return op, err
	}
	if tn.opaque {
		if !tn.hasBlockID && tn.siblingKey != "" {
			if countSectionSiblings(resolver, tn.siblingKey) != tn.initialSiblingCount {
				return op, fmt.Errorf("%w: section identity changed for %s", errMissingNode, tn.originalRef.String())
			}
		}
		return op, nil
	}
	entry := byStart[tn.startByte]
	section, parent := entry.section, entry.parent
	if section == nil || section.Level != tn.level {
		return op, fmt.Errorf("%w: section %s no longer exists at its tracked location", errMissingNode, tn.originalRef.String())
	}
	if tn.parentTracked {
		if tn.parentDeleted || parent == nil || parent.StartByte != tn.parentStartByte {
			return op, fmt.Errorf("%w: section %s changed parent during replay", errMissingNode, tn.originalRef.String())
		}
	} else if parent != nil {
		return op, fmt.Errorf("%w: section %s changed parent during replay", errMissingNode, tn.originalRef.String())
	}
	currentRef := resolver.sectionNodeRef(section)
	if tn.typeName != "" && currentRef.TypeName != tn.typeName {
		return op, fmt.Errorf("%w: section %s changed type during replay", errMissingNode, tn.originalRef.String())
	}
	return op.withCanonicalRef(currentRef), nil
}

func (t *replayTracker) applyRangeEdit(r ByteRange, replacement string) {
	t.applyRangeEditWithNarrative(r, replacement, "", false)
}

func (t *replayTracker) applyNarrativeRangeEdit(r ByteRange, replacement, updated string) {
	t.applyRangeEditWithNarrative(r, replacement, updated, true)
}

func (t *replayTracker) applyRangeEditWithNarrative(r ByteRange, replacement, updated string, isNarrative bool) {
	if t == nil {
		return
	}
	delta := len(replacement) - r.Len()
	for i := range t.nodes {
		tn := &t.nodes[i]
		if !tn.tracked || tn.deleted || tn.opaque {
			continue
		}
		nextStart, removed := shiftTrackedStart(tn.startByte, r, delta)
		if removed {
			tn.deleted = true
		} else {
			tn.startByte = nextStart
		}
		if tn.parentTracked && !tn.parentDeleted {
			nextParent, parentRemoved := shiftTrackedStart(tn.parentStartByte, r, delta)
			if parentRemoved {
				tn.parentDeleted = true
			} else {
				tn.parentStartByte = nextParent
			}
		}
	}
	var writtenSpan ByteRange
	if isNarrative {
		writtenSpan = narrativeContentRange(updated, ByteRange{Start: r.Start, End: r.Start + len(replacement)})
	}
	shiftNarrativeSlice := func(list []trackedNarrative) {
		for i := range list {
			tn := &list[i]
			if !tn.tracked || tn.invalidated || tn.opaque || tn.ambiguousExternalDrift {
				continue
			}
			if isNarrative && (tn.matchedByRange || tn.expectsRewrite) && r.Start <= tn.contentRange.Start && r.End >= tn.contentRange.End {
				if writtenSpan.Len() == 0 {
					tn.invalidated = true
				} else {
					tn.contentRange = writtenSpan
				}
				continue
			}
			nextRange, invalidated := shiftTrackedRange(tn.contentRange, r, delta)
			if invalidated {
				tn.invalidated = true
			} else {
				tn.contentRange = nextRange
			}
		}
	}
	shiftNarrativeSlice(t.narratives)
	shiftNarrativeSlice(t.extraNarratives)
	for i := range t.rewritten {
		rw := &t.rewritten[i]
		if nextOwner, removed := shiftTrackedStart(rw.ownerStart, r, delta); !removed {
			rw.ownerStart = nextOwner
		}
	}
}

func (t *replayTracker) applyReorder(collectionRange ByteRange, moved []movedSpan) {
	if t == nil {
		return
	}
	mapOffset := func(pos int) (int, bool) {
		if pos < collectionRange.Start || pos >= collectionRange.End {
			return pos, true
		}
		for _, m := range moved {
			if pos >= m.oldRange.Start && pos < m.oldRange.End {
				return m.newStart + (pos - m.oldRange.Start), true
			}
		}
		return 0, false
	}
	for i := range t.nodes {
		tn := &t.nodes[i]
		if !tn.tracked || tn.deleted || tn.opaque {
			continue
		}
		if nextStart, ok := mapOffset(tn.startByte); ok {
			tn.startByte = nextStart
		} else {
			tn.deleted = true
		}
		if tn.parentTracked && !tn.parentDeleted {
			if nextParent, ok := mapOffset(tn.parentStartByte); ok {
				tn.parentStartByte = nextParent
			} else {
				tn.parentDeleted = true
			}
		}
	}
	reorderNarrativeSlice := func(list []trackedNarrative) {
		for i := range list {
			tn := &list[i]
			if !tn.tracked || tn.invalidated || tn.opaque || tn.ambiguousExternalDrift {
				continue
			}
			if tn.contentRange.End <= collectionRange.Start || tn.contentRange.Start >= collectionRange.End {
				continue
			}
			remapped := false
			for _, m := range moved {
				if tn.contentRange.Start >= m.oldRange.Start && tn.contentRange.End <= m.oldRange.End {
					offset := m.newStart - m.oldRange.Start
					tn.contentRange = ByteRange{
						Start: tn.contentRange.Start + offset,
						End:   tn.contentRange.End + offset,
					}
					remapped = true
					break
				}
			}
			if !remapped {
				tn.invalidated = true
			}
		}
	}
	reorderNarrativeSlice(t.narratives)
	reorderNarrativeSlice(t.extraNarratives)
	for i := range t.rewritten {
		rw := &t.rewritten[i]
		if nextOwner, ok := mapOffset(rw.ownerStart); ok {
			rw.ownerStart = nextOwner
		}
	}
}

func (t *replayTracker) markOpaque() {
	if t == nil {
		return
	}
	for i := range t.nodes {
		if t.nodes[i].tracked {
			t.nodes[i].opaque = true
		}
	}
	for i := range t.narratives {
		t.narratives[i].opaque = true
	}
	for i := range t.extraNarratives {
		if t.extraNarratives[i].tracked {
			t.extraNarratives[i].opaque = true
		}
	}
}

func shiftTrackedStart(pos int, r ByteRange, delta int) (int, bool) {
	if r.Len() == 0 {
		if r.Start <= pos {
			return pos + delta, false
		}
		return pos, false
	}
	if r.End <= pos {
		return pos + delta, false
	}
	if r.Start > pos {
		return pos, false
	}
	return 0, true
}

func (t *replayTracker) resolverForSnapshot(snapshot *DocumentSnapshot, schema *ontoschema.Schema) (*projectionResolver, map[int]sectionStartEntry, error) {
	if t.cachedSnapshot == snapshot && t.cachedResolver != nil && t.cachedByStart != nil {
		return t.cachedResolver, t.cachedByStart, nil
	}
	resolver, err := newProjectionResolver(snapshot, schema)
	if err != nil {
		return nil, nil, err
	}
	byStart := indexSectionsByStart(snapshot.Sections)
	t.cachedSnapshot = snapshot
	t.cachedResolver = resolver
	t.cachedByStart = byStart
	return resolver, byStart, nil
}

func indexSectionsByStart(nodes []*SectionNode) map[int]sectionStartEntry {
	byStart := make(map[int]sectionStartEntry)
	var walk func(parent *SectionNode, list []*SectionNode)
	walk = func(parent *SectionNode, list []*SectionNode) {
		for _, node := range list {
			if node == nil {
				continue
			}
			if _, exists := byStart[node.StartByte]; !exists {
				byStart[node.StartByte] = sectionStartEntry{section: node, parent: parent}
			}
			walk(node, node.Children)
		}
	}
	walk(nil, nodes)
	return byStart
}

func findSectionParent(nodes []*SectionNode, targetID string) *SectionNode {
	var walk func(parent *SectionNode, list []*SectionNode) *SectionNode
	walk = func(parent *SectionNode, list []*SectionNode) *SectionNode {
		for _, node := range list {
			if node == nil {
				continue
			}
			if node.ID == targetID {
				return parent
			}
			if found := walk(node, node.Children); found != nil {
				return found
			}
		}
		return nil
	}
	return walk(nil, nodes)
}

func sectionSiblingKey(r *projectionResolver, node *SectionNode) string {
	if r == nil || node == nil {
		return ""
	}
	parentID := strings.TrimSpace(r.parentIDByID[node.ID])
	parentPath := "root"
	if parentID != "" {
		if parent := r.snapshot.SectionsByID[parentID]; parent != nil {
			parentPath = r.stableSectionFingerprint(parent)
		}
	}
	return fmt.Sprintf("%s|%s|%s", parentPath, node.Level, markdownsyntax.HeadingSlug(node.Title))
}

func countSectionSiblings(r *projectionResolver, key string) int {
	if r == nil || key == "" {
		return 0
	}
	count := 0
	var walk func([]*SectionNode)
	walk = func(nodes []*SectionNode) {
		for _, node := range nodes {
			if node == nil {
				continue
			}
			if sectionSiblingKey(r, node) == key {
				count++
			}
			walk(node.Children)
		}
	}
	walk(r.snapshot.Sections)
	return count
}

func unanchoredSectionDriftedExternally(state *documentState, baseResolver, currentResolver *projectionResolver, ref NodeRef, currentSection *SectionNode) bool {
	baseProjection, err := projectSnapshot(state.baseSnapshot, state.schema, ref, state.allowSelectorRecovery)
	if err != nil || baseProjection == nil {
		return true
	}
	baseSection := state.baseSnapshot.SectionsByID[baseProjection.Ref.NodeID]
	if baseSection == nil {
		return true
	}
	for baseNode, currNode := baseSection, currentSection; baseNode != nil || currNode != nil; {
		if baseNode == nil || currNode == nil {
			return true
		}
		baseAnchored := strings.TrimSpace(baseNode.BlockID) != ""
		currAnchored := strings.TrimSpace(currNode.BlockID) != ""
		if baseAnchored || currAnchored {
			return !baseAnchored || !currAnchored ||
				strings.TrimSpace(baseNode.BlockID) != strings.TrimSpace(currNode.BlockID)
		}
		baseKey := sectionSiblingKey(baseResolver, baseNode)
		currKey := sectionSiblingKey(currentResolver, currNode)
		if baseKey != currKey {
			return true
		}
		baseCount := countSectionSiblings(baseResolver, baseKey)
		currCount := countSectionSiblings(currentResolver, currKey)
		if baseCount != currCount {
			return true
		}
		if baseCount > 1 {
			baseRange := ByteRange{Start: baseNode.StartByte, End: baseNode.EndByte}
			currRange := ByteRange{Start: currNode.StartByte, End: currNode.EndByte}
			if !baseRange.Valid(len(state.baseSnapshot.Content)) || !currRange.Valid(len(currentResolver.snapshot.Content)) {
				return true
			}
			if state.baseSnapshot.Content[baseRange.Start:baseRange.End] != currentResolver.snapshot.Content[currRange.Start:currRange.End] {
				return true
			}
		}
		baseNode = findSectionParent(state.baseSnapshot.Sections, baseNode.ID)
		currNode = findSectionParent(currentResolver.snapshot.Sections, currNode.ID)
	}
	return false
}
