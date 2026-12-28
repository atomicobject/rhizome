package ontology

import (
	"fmt"
	mdstructure "github.com/atomicobject/rhizome/pkg/markdownsyntax/structure"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"slices"
	"sort"
	"strings"
)

func tryApplySetFieldOpsBatch(state *documentState, ops []setFieldOp) (string, []fieldReplayTarget, []contentEdit, bool, editOp, error) {
	snapshot, err := state.documentSnapshot()
	if err != nil {
		return "", nil, nil, false, ops[0], err
	}
	edits := make([]contentEdit, 0, len(ops))
	var targets []fieldReplayTarget
	if state.captureRefLineage {
		targets = make([]fieldReplayTarget, 0, len(ops))
	}
	for i, op := range ops {
		projection, err := projectSnapshot(snapshot, state.schema, op.Ref, state.allowSelectorRecovery)
		if err != nil {
			return "", nil, nil, false, op, err
		}
		field, err := validateSetFieldOperation(projection, op, state.schema, state.allowSelectorRecovery)
		if err != nil {
			return "", nil, nil, false, op, err
		}
		if op.Unset {
			return "", nil, nil, false, nil, nil
		}
		if state.captureRefLineage {
			targets = append(targets, fieldReplayTarget{Original: op.Ref, Before: projection.Ref})
		}
		opEdits, ok, err := setFieldBatchEdits(snapshot, projection, field, op)
		if err != nil {
			return "", nil, nil, false, op, err
		}
		if !ok {
			return "", nil, nil, false, nil, nil
		}
		for j := range opEdits {
			opEdits[j].order = i
			edits = append(edits, opEdits[j])
		}
	}
	if editsOverlap(edits) || editsNeedSequentialReplay(snapshot.Content, edits) {
		return "", nil, nil, false, nil, nil
	}
	sort.SliceStable(edits, func(i, j int) bool {
		if edits[i].r.Start == edits[j].r.Start {
			// A replacement goes first, or it would overwrite what is inserted before it.
			if inserts := edits[i].r.Len() == 0; inserts != (edits[j].r.Len() == 0) {
				return !inserts
			}
			return edits[i].order > edits[j].order
		}
		return edits[i].r.Start > edits[j].r.Start
	})
	content := snapshot.Content
	for _, edit := range edits {
		content = replaceRange(content, edit.r, edit.replacement)
	}
	return content, targets, edits, true, nil, nil
}

func captureFieldRefLineage(state *documentState, targets []fieldReplayTarget, edits []contentEdit) {
	if state == nil || !state.captureRefLineage || len(targets) == 0 {
		return
	}
	snapshot, err := state.documentSnapshot()
	if err != nil {
		return
	}
	resolver, err := newProjectionResolver(snapshot, state.schema)
	if err != nil {
		return
	}
	refsByStart := replayRefsByStart(resolver)
	starts := shiftedReplayTargetStarts(targets, edits)
	for i, target := range targets {
		if state.invalidRefStructural[strings.TrimSpace(target.Original.Structural)] {
			continue
		}
		preview, ok := replayRefAtStart(refsByStart[starts[i]], target.Before.Kind, target.Before.TypeName)
		if !ok || strings.TrimSpace(preview.Structural) == "" {
			continue
		}
		recordFieldRefLineage(state, target.Original, preview)
	}
}

func documentStructuralCounts(state *documentState) map[string]int {
	out := make(map[string]int)
	if state == nil {
		return out
	}
	snapshot, err := state.documentSnapshot()
	if err != nil {
		return out
	}
	resolver, err := newProjectionResolver(snapshot, state.schema)
	if err != nil {
		return out
	}
	for _, refs := range replayRefsByStart(resolver) {
		for _, ref := range refs {
			if structural := strings.TrimSpace(ref.Structural); structural != "" {
				out[structural]++
			}
		}
	}
	return out
}

func (state *documentState) recordStructuralInvalidations(before, after map[string]int, op editOp) {
	if state.invalidRefStructural == nil {
		state.invalidRefStructural = make(map[string]bool)
	}
	_, rewrite := op.(rewriteFileOp)
	_, transform := op.(transformFileOp)
	for structural, count := range before {
		afterCount := after[structural]
		if count > 0 && (count != 1 || afterCount != 1 || rewrite || transform) {
			state.invalidRefStructural[structural] = true
		}
	}
}

func replayRefsByStart(resolver *projectionResolver) map[int][]NodeRef {
	out := make(map[int][]NodeRef)
	for _, span := range resolver.snapshot.SourceSpans {
		if span == nil || span.Shape == ontoschema.EmbeddedSourceShapeSection {
			continue
		}
		out[span.Range.Start] = append(out[span.Range.Start], resolver.sourceSpanNodeRef(span))
	}
	var walk func([]*SectionNode)
	walk = func(nodes []*SectionNode) {
		for _, node := range nodes {
			if node == nil {
				continue
			}
			out[node.StartByte] = append(out[node.StartByte], resolver.sectionNodeRef(node))
			walk(node.Children)
		}
	}
	walk(resolver.snapshot.Sections)
	return out
}

func replayRefAtStart(refs []NodeRef, kind NodeKind, typeName string) (NodeRef, bool) {
	var found NodeRef
	for _, ref := range refs {
		if ref.Kind != kind || (strings.TrimSpace(typeName) != "" && ref.TypeName != typeName) {
			continue
		}
		if !found.IsZero() {
			return NodeRef{}, false
		}
		found = ref
	}
	return found, !found.IsZero()
}

func shiftedReplayTargetStarts(targets []fieldReplayTarget, edits []contentEdit) []int {
	type editDelta struct {
		end   int
		delta int
	}
	deltas := make([]editDelta, 0, len(edits))
	for _, edit := range edits {
		deltas = append(deltas, editDelta{end: edit.r.End, delta: len(edit.replacement) - edit.r.Len()})
	}
	sort.Slice(deltas, func(i, j int) bool { return deltas[i].end < deltas[j].end })
	order := make([]int, len(targets))
	for i := range targets {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool {
		return targets[order[i]].Before.StartByte < targets[order[j]].Before.StartByte
	})
	out := make([]int, len(targets))
	deltaIndex, cumulative := 0, 0
	for _, targetIndex := range order {
		start := targets[targetIndex].Before.StartByte
		for deltaIndex < len(deltas) && deltas[deltaIndex].end <= start {
			cumulative += deltas[deltaIndex].delta
			deltaIndex++
		}
		out[targetIndex] = start + cumulative
	}
	return out
}

func editsOverlap(edits []contentEdit) bool {
	nonEmpty := make([]contentEdit, 0, len(edits))
	for _, edit := range edits {
		if edit.r.Len() == 0 {
			continue
		}
		nonEmpty = append(nonEmpty, edit)
	}
	sort.Slice(nonEmpty, func(i, j int) bool {
		return nonEmpty[i].r.Start < nonEmpty[j].r.Start
	})
	for i := 1; i < len(nonEmpty); i++ {
		if nonEmpty[i].r.Start < nonEmpty[i-1].r.End {
			return true
		}
	}
	return false
}

func editsNeedSequentialReplay(content string, edits []contentEdit) bool {
	sorted := slices.Clone(edits)
	slices.SortFunc(sorted, func(a, b contentEdit) int { return a.r.Start - b.r.Start })
	for i := 1; i < len(sorted); i++ {
		before, after := sorted[i-1], sorted[i]
		if strings.Contains(content[before.r.Start:after.r.Start], "\n") {
			continue
		}
		if (before.order != after.order && (before.replacement == "" || after.replacement == "")) ||
			mdstructure.HasUnpairedMark(before.replacement) || mdstructure.HasUnpairedMark(after.replacement) {
			return true
		}
	}
	return false
}

func setFieldBatchEdits(snapshot *DocumentSnapshot, projection *NodeProjection, field *ontoschema.Field, op setFieldOp) ([]contentEdit, bool, error) {
	if strings.EqualFold(op.Field, "title") {
		return titleBatchEdits(snapshot, projection, op.Values)
	}
	if field.SourceKind == ontoschema.FieldSourceCheckbox {
		return checkboxBatchEdits(snapshot, projection, field, op.Values)
	}
	if projection.Ref.Kind == NodeKindEmbedded && embeddedNodeNeedsBlockID(snapshot, projection) {
		return nil, false, nil
	}
	if field.SourceKind == ontoschema.FieldSourceInline {
		edits, err := inlineFieldEdits(snapshot, projection, field, op.Values)
		return edits, err == nil, err
	}
	return nil, false, nil
}

func titleBatchEdits(snapshot *DocumentSnapshot, projection *NodeProjection, values []string) ([]contentEdit, bool, error) {
	if len(values) != 1 {
		return nil, false, fmt.Errorf("%w: title expects one value", errUnsupportedTarget)
	}
	value := oneLineTitleValue(values[0])
	switch projection.Ref.Kind {
	case NodeKindEmbedded:
		if span := snapshot.SourceSpansByID[projection.Ref.NodeID]; span != nil &&
			(span.Shape == ontoschema.EmbeddedSourceShapeCheckboxItem || span.Shape == ontoschema.EmbeddedSourceShapeListItem) {
			edit, err := sourceSpanTitleEdit(snapshot, span, value)
			if err != nil {
				return nil, false, err
			}
			return []contentEdit{edit}, true, nil
		}
		return nil, false, nil
	default:
		return nil, false, nil
	}
}

func sourceSpanTitleEdit(snapshot *DocumentSnapshot, span *MarkdownSourceSpan, value string) (contentEdit, error) {
	if !span.ContentRange.Valid(len(snapshot.Content)) || span.ContentRange.Len() == 0 {
		return contentEdit{}, fmt.Errorf("%w: invalid title range", errCollectionDrift)
	}
	if listItemOpensFence(snapshot.Content, span) {
		return contentEdit{}, fmt.Errorf("%w: the item starts with a code block, so it has no title line to edit", errUnsupportedTarget)
	}
	lineEnd := span.ContentRange.End
	if nextLine := strings.IndexByte(snapshot.Content[span.ContentRange.Start:span.ContentRange.End], '\n'); nextLine >= 0 {
		lineEnd = span.ContentRange.Start + nextLine
	}
	titleEnd := lineEnd
	for _, marker := range span.Markers {
		if marker.Range.Start >= span.ContentRange.Start && marker.Range.Start < titleEnd {
			titleEnd = marker.Range.Start
		}
	}
	fields := scanInlineFieldsInListSegment(snapshot.Content[span.ContentRange.Start:lineEnd], span.ContentRange.Start)
	for _, inline := range fields {
		titleEnd = min(titleEnd, mdstructure.ItemTextEnd(snapshot.Content, span.ContentRange.Start, mdstructure.ByteRange(inline.WholeRange), mdstructure.ByteRange(inline.Brackets)))
	}
	if tokenStart := trailingListMetadataTokenStart(snapshot.Content[span.ContentRange.Start:lineEnd], 0, lineEnd-span.ContentRange.Start); tokenStart >= 0 {
		absolute := span.ContentRange.Start + tokenStart
		if absolute < titleEnd {
			titleEnd = absolute
		}
	}
	titleEnd = trimSpaceLeftBounded(snapshot.Content, span.ContentRange.Start, titleEnd)
	if titleEnd < lineEnd && value != "" && snapshot.Content[titleEnd] != ' ' && snapshot.Content[titleEnd] != '\t' {
		value += " "
	}
	if len(fields) > 0 {
		line := value + snapshot.Content[titleEnd:lineEnd]
		ok := lineReadsAs(line, append(scanInlineFieldsInListSegment(value, 0), fields...))
		for _, inline := range scanInlineFieldsInListSegment(line, 0) {
			ok = ok && (inline.KeyRange.Start < len(value) ||
				mdstructure.ItemTextEnd(line, 0, mdstructure.ByteRange(inline.WholeRange), mdstructure.ByteRange(inline.Brackets)) >= len(strings.TrimSpace(value)))
		}
		if !ok {
			return contentEdit{}, fmt.Errorf("%w: this title has a bracket or backtick without its pair, which would pair with one in a field beside it", errUnsupportedTarget)
		}
	}
	return contentEdit{r: ByteRange{Start: span.ContentRange.Start, End: titleEnd}, replacement: value}, nil
}

func checkboxBatchEdits(snapshot *DocumentSnapshot, projection *NodeProjection, field *ontoschema.Field, values []string) ([]contentEdit, bool, error) {
	if field.TypeName != "Boolean" || field.List || len(values) != 1 {
		return nil, false, nil
	}
	desired, err := parseCheckboxEditValue(values[0])
	if err != nil {
		return nil, false, err
	}
	span := snapshot.SourceSpansByID[projection.Ref.NodeID]
	if span == nil || span.Shape != ontoschema.EmbeddedSourceShapeCheckboxItem || span.Checkbox == nil {
		return nil, false, nil
	}
	r := span.Checkbox.TokenRange
	if !r.Valid(len(snapshot.Content)) || r.Len() != len("[ ]") {
		return nil, false, fmt.Errorf("%w: invalid checkbox token range for %s", errCollectionDrift, projection.Ref.String())
	}
	if span.Checkbox.Checked == desired {
		return nil, true, nil
	}
	token := "[ ]"
	if desired {
		token = "[x]"
	}
	return []contentEdit{{r: r, replacement: token}}, true, nil
}

func inlineFieldEdits(snapshot *DocumentSnapshot, projection *NodeProjection, field *ontoschema.Field, values []string) ([]contentEdit, error) {
	spans := projection.Fields[field.Name].InlineSpans
	propertyName := ontoschema.DefaultPropertyName(field.Name, projection.PropertyCase)
	if !field.List && len(values) == 0 {
		values = []string{""}
	}
	if field.List {
		if len(spans) > 0 {
			propertyName = spans[0].Key
		} else if field.Source != "" {
			propertyName = field.Source
		}
	}

	item := snapshot.SourceSpansByID[projection.Ref.NodeID]
	if field.List {
		for _, value := range values {
			if value == "" || strings.ContainsAny(value, "\r\n") {
				return nil, fmt.Errorf("%w: each %s value must be nonempty and fit on one line", errUnsupportedTarget, field.Name)
			}
		}
	}
	edits := make([]contentEdit, len(spans), len(spans)+1)
	var insertion contentEdit
	var added []InlineFieldSpan
	spansBeforeInsert := -1
	if extra := len(values) - len(spans); extra > 0 {
		indent := ""
		insertAt, separator := inlineInsertOffset(snapshot, projection)
		if projection.Ref.Kind == NodeKindEmbedded && item != nil {
			if at, itemIndent, ok := listItemInlineInsert(snapshot.Content, item); ok {
				insertAt, indent, separator = at, itemIndent, ""
			}
		}
		if insertAt < 0 || insertAt > len(snapshot.Content) {
			return nil, fmt.Errorf("%w: invalid inline insert offset for %s", errUnsupportedTarget, field.Name)
		}
		spansBeforeInsert = 0
		for spansBeforeInsert < len(spans) && spans[spansBeforeInsert].WholeRange.Start < insertAt {
			spansBeforeInsert++
		}
		eol := documentEOL(snapshot.Content)
		var lines strings.Builder
		if insertAt > 0 && snapshot.Content[insertAt-1] != '\n' {
			lines.WriteString(eol)
		}
		for _, value := range values[spansBeforeInsert : spansBeforeInsert+extra] {
			lines.WriteString(indent + propertyName + ":: " + value + eol)
			if field.List {
				added = append(added, InlineFieldSpan{Key: propertyName, Value: value})
			}
		}
		lines.WriteString(separator)
		insertion = contentEdit{r: ByteRange{Start: insertAt, End: insertAt}, replacement: lines.String()}
		values = slices.Concat(values[:spansBeforeInsert], values[spansBeforeInsert+extra:])
	}
	for i, span := range spans {
		if i >= len(values) {
			edits[i] = contentEdit{r: inlineFieldRemovalRange(snapshot.Content, span)}
			continue
		}
		if field.List {
			edit := contentEdit{r: span.ValueRange, replacement: values[i]}
			if span.Key != propertyName {
				edit.r.Start = span.KeyRange.Start
				edit.replacement = propertyName + snapshot.Content[span.KeyRange.End:span.ValueRange.Start] + values[i]
			}
			edits[i] = edit
			continue
		}
		text := propertyName + ":: " + values[i]
		editRange := inlineFieldEditRange(snapshot.Content, span)
		replacement, err := inlineFieldReplacement(snapshot.Content, span, text)
		if err != nil {
			return nil, err
		}
		endsLine := editRange.End == len(snapshot.Content) || strings.HasSuffix(snapshot.Content[:editRange.End], "\n")
		if editRange == span.LineRange && endsLine && rangeStartsLine(snapshot.Content, span.LineRange.Start) {
			replacement += documentEOL(snapshot.Content)
		}
		edits[i] = contentEdit{r: editRange, replacement: replacement}
	}
	if spansBeforeInsert >= 0 {
		edits = slices.Insert(edits, spansBeforeInsert, insertion)
	}
	if field.List && len(edits) > 0 && !inlineListEditsReadBack(snapshot, projection.Ref, spans, edits, added, values) {
		return nil, fmt.Errorf("%w: editing %s would change an inline value or a neighboring field", errUnsupportedTarget, field.Name)
	}
	return edits, nil
}

func inlineListEditsReadBack(snapshot *DocumentSnapshot, ref NodeRef, spans []InlineFieldSpan, edits []contentEdit, added []InlineFieldSpan, values []string) bool {
	source := snapshot.Content
	scope := ByteRange{Start: snapshot.FrontmatterRange.End, End: len(source)}
	scan := scanInlineFields
	if item := snapshot.SourceSpansByID[ref.NodeID]; item != nil && item.Shape != ontoschema.EmbeddedSourceShapeSection {
		scope = item.Range
		scan = scanInlineFieldsInListOwnContent
	} else if section := snapshot.SectionsByID[ref.NodeID]; section != nil {
		scope = ByteRange{Start: section.StartByte, End: sectionOwnEnd(section)}
		scan = scanSectionInlineFields
	}
	var updated strings.Builder
	cursor := scope.Start
	var insertAt int
	for _, edit := range edits {
		if edit.r.Start < cursor || edit.r.End > scope.End {
			return false
		}
		updated.WriteString(source[cursor:edit.r.Start])
		updated.WriteString(edit.replacement)
		cursor = edit.r.End
		if edit.r.Len() == 0 {
			insertAt = edit.r.Start
		}
	}
	updated.WriteString(source[cursor:scope.End])
	var want []InlineFieldSpan
	i := 0
	for _, f := range scan(source, []ByteRange{scope}) {
		if len(added) > 0 && f.KeyRange.Start >= insertAt {
			want = append(want, added...)
			added = nil
		}
		if i < len(spans) && f.KeyRange.Start == spans[i].KeyRange.Start {
			if i >= len(values) {
				i++
				continue
			}
			f.Key = spans[0].Key
			f.Value = values[i]
			i++
		}
		want = append(want, f)
	}
	want = append(want, added...)
	got := scan(updated.String(), []ByteRange{{End: updated.Len()}})
	return i == len(spans) && slices.EqualFunc(got, want, func(a, b InlineFieldSpan) bool {
		return a.Key == b.Key && a.Value == b.Value
	})
}
