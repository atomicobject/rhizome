package ontology

import (
	"fmt"
	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"maps"
	"slices"
	"strings"
)

func setInlineField(snapshot *DocumentSnapshot, projection *NodeProjection, field *ontoschema.Field, values []string) (string, error) {
	edits, err := inlineFieldEdits(snapshot, projection, field, values)
	if err != nil {
		return "", err
	}
	content := snapshot.Content
	for i := len(edits) - 1; i >= 0; i-- {
		content = replaceRange(content, edits[i].r, edits[i].replacement)
	}
	return content, nil
}

func unsetInlineField(snapshot *DocumentSnapshot, projection *NodeProjection, field *ontoschema.Field) (string, error) {
	if snapshot == nil || projection == nil || field == nil {
		return "", fmt.Errorf("%w: inline field projection is required", errMissingNode)
	}
	if field.List {
		return setInlineField(snapshot, projection, field, nil)
	}
	binding := projection.Fields[field.Name]
	if len(binding.InlineSpans) == 0 {
		return snapshot.Content, nil
	}
	content := snapshot.Content
	for index := len(binding.InlineSpans) - 1; index >= 0; index-- {
		span := binding.InlineSpans[index]
		rangeToRemove := inlineFieldRemovalRange(snapshot.Content, span)
		if !rangeToRemove.Valid(len(content)) {
			return "", fmt.Errorf("%w: invalid inline field range for %s", errCollectionDrift, field.Name)
		}
		content = replaceRange(content, rangeToRemove, "")
	}
	return content, nil
}

func inlineFieldEditRange(content string, span InlineFieldSpan) ByteRange {
	line, whole := span.LineRange, span.WholeRange
	if !line.Valid(len(content)) || !whole.Valid(len(content)) || whole.Start < line.Start || whole.End > line.End {
		return line
	}
	// Preserve surrounding prose and properties even when the schema does not declare them.
	if strings.TrimSpace(content[line.Start:whole.Start]) != "" || strings.TrimSpace(content[whole.End:line.End]) != "" {
		return whole
	}
	return line
}

// inlineFieldRemovalRange widens a removal to the whole line, newline included, when the
// property is alone on an indented line, so removing it leaves no blank line behind.
func inlineFieldRemovalRange(content string, span InlineFieldSpan) ByteRange {
	r := inlineFieldEditRange(content, span)
	if !r.Valid(len(content)) || (r.End > 0 && content[r.End-1] == '\n') {
		return r
	}
	start := strings.LastIndexByte(content[:r.Start], '\n') + 1
	end := len(content)
	if nl := strings.IndexByte(content[r.End:], '\n'); nl >= 0 {
		end = r.End + nl + 1
	}
	if strings.TrimSpace(content[start:r.Start]) != "" || strings.TrimSpace(content[r.End:end]) != "" {
		return r
	}
	return ByteRange{Start: start, End: end}
}

// listItemInlineInsert finds where a new inline property goes on a list or checkbox item:
// on its own line after the item's last line before any child item or any paragraph that a
// blank line has moved out of the item, indented like the item's last property line that
// reaches its content column without becoming indented code, or to that column otherwise.
// A fence that never closes would swallow the property, so it goes before that fence, and
// the offset is -1 when the item starts with that fence.
func listItemInlineInsert(content string, span *MarkdownSourceSpan) (int, string, bool) {
	if span.Shape != ontoschema.EmbeddedSourceShapeListItem && span.Shape != ontoschema.EmbeddedSourceShapeCheckboxItem {
		return 0, "", false
	}
	start, end := span.Range.Start, span.Range.End
	if len(span.OwnContentRanges) > 0 {
		end = span.OwnContentRanges[0].End
	}
	contentStart := span.ContentRange.Start
	if span.Checkbox != nil {
		contentStart = span.Checkbox.TokenRange.Start
	}
	if !(ByteRange{Start: start, End: end}).Valid(len(content)) || contentStart < start || contentStart > end {
		return 0, "", false
	}
	column := contentStart - start
	itemLine := content[start:end]
	itemLead := len(itemLine) - len(strings.TrimLeft(itemLine, " \t"))
	indent := itemLine[:min(itemLead, column)] + strings.Repeat(" ", max(column-itemLead, 0))
	insertAt, afterBlank := end, false
	protected := markdownsyntax.CodeMask(content[start:end])
	fence, fenceStart := "", start
	for lineStart := start; lineStart < end; {
		lineEnd, next := end, end
		if nl := strings.IndexByte(content[lineStart:end], '\n'); nl >= 0 {
			lineEnd, next = lineStart+nl, lineStart+nl+1
		}
		line := strings.TrimRight(content[lineStart:lineEnd], "\r")
		trimmed := strings.TrimSpace(line)
		lead := len(line) - len(strings.TrimLeft(line, " \t"))
		inFence := fence != ""
		if fence, _ = markdownsyntax.FenceDelimiter(line, fence); !inFence {
			fenceStart = lineStart
		}
		switch {
		case trimmed == "":
			afterBlank = true
		case lineStart > start && afterBlank && lead < column && !inFence:
			return insertAt, indent, true
		default:
			afterBlank = false
			insertAt = next
			if fields := scanInlineFieldsInListSegment(trimmed, 0); lineStart > start && lead >= column && lead < column+4 && !protected(lineStart-start+lead) && len(fields) > 0 && fields[0].KeyRange.Start == 0 {
				indent = line[:lead]
			}
		}
		lineStart = next
	}
	if fence != "" {
		insertAt = fenceStart
		if fenceStart == start {
			insertAt = -1
		}
	}
	return insertAt, indent, true
}

// listItemOpensFence reports whether an item's first line opens a code fence, which leaves
// that line no room for a title or a block ID.
func listItemOpensFence(content string, span *MarkdownSourceSpan) bool {
	if !span.ContentRange.Valid(len(content)) {
		return false
	}
	line, _, _ := strings.Cut(content[span.ContentRange.Start:span.ContentRange.End], "\n")
	_, opens := markdownsyntax.FenceDelimiter(line, "")
	return opens
}

// inlineFieldReplacement writes text over the key and value and keeps what encloses them:
// the bullet of `- key:: value` or the brackets of `(key:: value)`. It refuses a value that
// would not be read back, or that would change another field on the line.
func inlineFieldReplacement(content string, span InlineFieldSpan, text string) (string, error) {
	line := ByteRange{Start: strings.LastIndexByte(content[:span.KeyRange.Start], '\n') + 1, End: len(content)}
	if nl := strings.IndexByte(content[span.ValueRange.End:], '\n'); nl >= 0 {
		line.End = span.ValueRange.End + nl
	}
	before, after := content[line.Start:span.KeyRange.Start], content[span.ValueRange.End:line.End]
	var want []InlineFieldSpan
	for _, field := range scanInlineFieldsInListSegment(content[line.Start:line.End], 0) {
		if field.KeyRange.Start == len(before) {
			want = append(want, scanInlineFields(text, []ByteRange{{End: len(text)}})...)
		} else {
			want = append(want, field)
		}
	}
	splits := span.Brackets.Len() > 0 && strings.Contains(text, "\n")
	// The value of a bullet is the rest of its line, whatever that holds.
	bullet := span.AuthoringStyle == ontoschema.FieldAuthoringStyleListMetadata
	if splits || !bullet && !lineReadsAs(before+text+after, want) {
		return "", fmt.Errorf("%w: %s stands in brackets or beside other fields, so its value cannot have a line break or a bracket or backtick without its pair", errUnsupportedTarget, span.Key)
	}
	return content[span.WholeRange.Start:span.KeyRange.Start] + text + content[span.ValueRange.End:span.WholeRange.End], nil
}

func lineReadsAs(line string, want []InlineFieldSpan) bool {
	return slices.Equal(readableFields(scanInlineFieldsInListSegment(line, 0)), readableFields(want))
}

// readableFields lists the fields that hold a value. It leaves out the tags and block ID
// after a value, which belong to the item unless the value stands in brackets.
func readableFields(fields []InlineFieldSpan) []string {
	var out []string
	for _, field := range fields {
		value := field.Value
		for end := trailingListMetadataTokenStart(value, 0, len(value)); end >= 0; end = trailingListMetadataTokenStart(value, 0, len(value)) {
			value = strings.TrimSpace(value[:end])
		}
		if value != "" {
			out = append(out, field.Key+":: "+value)
		}
	}
	return out
}

func rangeStartsLine(content string, start int) bool {
	return start <= 0 || start > len(content) || content[start-1] == '\n'
}

func collectionInsertOffset(snapshot *DocumentSnapshot, parentProjection *NodeProjection, fieldName string) int {
	if collection, ok := parentProjection.Collections[fieldName]; ok && len(collection.Items) > 0 {
		return collection.Items[len(collection.Items)-1].Range.End
	}
	if parentProjection.Ref.Kind == NodeKindNote {
		return len(snapshot.Content)
	}
	return parentProjection.Ref.EndByte
}

// inlineInsertOffset finds where a new inline property goes in a note or section, and the
// text that separates it from a subsection heading that follows. In a section it goes before
// the section's own `^id` line, or at the end of the section's own text, next to a property
// that already ends that text.
func inlineInsertOffset(snapshot *DocumentSnapshot, projection *NodeProjection) (int, string) {
	if projection.Ref.Kind == NodeKindNote {
		return len(snapshot.Content), ""
	}
	node := snapshot.SectionsByID[projection.Ref.NodeID]
	if node == nil {
		return projection.Ref.EndByte, ""
	}
	if r, ok := sectionBlockIDRange(snapshot.Content, node); ok {
		return len(strings.TrimSuffix(snapshot.Content[:r.Start-1], "\r")), ""
	}
	end := sectionOwnEnd(node)
	if end == node.EndByte {
		return end, ""
	}
	text := strings.TrimRight(snapshot.Content[node.StartByte:end], " \t\r\n")
	lastLine := ByteRange{Start: node.StartByte + strings.LastIndexByte(text, '\n') + 1, End: end}
	if fields := scanInlineFields(snapshot.Content, []ByteRange{lastLine}); len(fields) > 0 && fields[0].WholeRange.Start == lastLine.Start {
		return fields[0].LineRange.End, ""
	}
	return end, documentEOL(snapshot.Content)
}

func embeddedNodeNeedsBlockID(snapshot *DocumentSnapshot, projection *NodeProjection) bool {
	if projection == nil || projection.Ref.Kind != NodeKindEmbedded {
		return false
	}
	node := snapshot.SectionsByID[projection.Ref.NodeID]
	if node == nil {
		return false
	}
	return authoredBlockID(node) == ""
}

func replaceRange(content string, r ByteRange, replacement string) string {
	if !r.Valid(len(content)) {
		return content
	}
	return content[:r.Start] + replacement + content[r.End:]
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
	if field.List && len(edits) > 0 && !inlineListEditsReadBack(snapshot, projection.Ref, spans, edits, added, values, propertyName) {
		return nil, fmt.Errorf("%w: editing %s would change an inline value or a neighboring field", errUnsupportedTarget, field.Name)
	}
	return edits, nil
}

func inlineListEditsReadBack(snapshot *DocumentSnapshot, ref NodeRef, spans []InlineFieldSpan, edits []contentEdit, added []InlineFieldSpan, values []string, propertyName string) bool {
	source := snapshot.Content
	scope := ByteRange{Start: snapshot.FrontmatterRange.End, End: len(source)}
	scan := scanInlineFields
	var section *SectionNode
	if item := snapshot.SourceSpansByID[ref.NodeID]; item != nil && item.Shape != ontoschema.EmbeddedSourceShapeSection {
		scope = item.Range
		scan = scanInlineFieldsInListOwnContent
	} else if sec := snapshot.SectionsByID[ref.NodeID]; sec != nil {
		section = sec
		scope = ByteRange{Start: sec.StartByte, End: sectionOwnEnd(sec)}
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
	var targetSpans []int
	i := 0
	for _, f := range scan(source, []ByteRange{scope}) {
		if len(added) > 0 && f.KeyRange.Start >= insertAt {
			for _, a := range added {
				targetSpans = append(targetSpans, len(want))
				want = append(want, a)
			}
			added = nil
		}
		if i < len(spans) && f.KeyRange.Start == spans[i].KeyRange.Start {
			if i >= len(values) {
				i++
				continue
			}
			f.Key = propertyName
			f.Value = values[i]
			targetSpans = append(targetSpans, len(want))
			i++
		}
		want = append(want, f)
	}
	for _, a := range added {
		targetSpans = append(targetSpans, len(want))
		want = append(want, a)
	}
	updatedScope := updated.String()
	got := scan(updatedScope, []ByteRange{{End: len(updatedScope)}})
	if i != len(spans) || !slices.EqualFunc(got, want, func(a, b InlineFieldSpan) bool {
		return a.Key == b.Key && a.Value == b.Value
	}) {
		return false
	}
	if section != nil {
		before := SectionInlineProperties(SectionOwnContent(&SectionNode{Content: source[scope.Start:scope.End]}))
		after := SectionInlineProperties(SectionOwnContent(&SectionNode{Content: updatedScope}))
		if len(targetSpans) > 0 {
			isolated := isolateTargetSpanLines(updatedScope, 0, got, targetSpans)
			isolatedProps := SectionInlineProperties(SectionOwnContent(&SectionNode{Content: isolated}))
			if !slices.Equal(after[propertyName], isolatedProps[propertyName]) {
				return false
			}
		}
		return wrappedInlineNeighborsMatch(before, after, spans, propertyName, len(targetSpans) > 0, false)
	}
	fmEnd := snapshot.FrontmatterRange.End
	beforeBody := source[fmEnd:]
	afterBody := source[fmEnd:scope.Start] + updatedScope + source[scope.End:]
	bodyOffset := scope.Start - fmEnd
	before := proseInlineProperties(beforeBody)
	after := proseInlineProperties(afterBody)
	if ref.Kind != NodeKindNote {
		return wrappedInlineNeighborsMatch(before, after, spans, propertyName, true, true)
	}
	if len(targetSpans) > 0 {
		isolated := isolateTargetSpanLines(afterBody, bodyOffset, got, targetSpans)
		if !slices.Equal(after[propertyName], proseInlineProperties(isolated)[propertyName]) {
			return false
		}
	}
	return wrappedInlineNeighborsMatch(before, after, spans, propertyName, len(targetSpans) > 0, false)
}

func wrappedInlineNeighborsMatch(before, after map[string][]string, spans []InlineFieldSpan, propertyName string, keepTarget, ignoreTargetAliasesAfter bool) bool {
	for _, span := range spans {
		delete(before, span.Key)
		if ignoreTargetAliasesAfter {
			delete(after, span.Key)
		}
	}
	delete(before, propertyName)
	if keepTarget || ignoreTargetAliasesAfter {
		delete(after, propertyName)
	}
	return maps.EqualFunc(before, after, slices.Equal)
}

func isolateTargetSpanLines(full string, scopeStart int, got []InlineFieldSpan, targetSpans []int) string {
	var breaks []int
	for _, idx := range targetSpans {
		if got[idx].AuthoringStyle == ontoschema.FieldAuthoringStyleListMetadata {
			continue
		}
		lineEnd := scopeStart + got[idx].LineRange.End
		if len(breaks) == 0 || breaks[len(breaks)-1] != lineEnd {
			breaks = append(breaks, lineEnd)
		}
	}
	var b strings.Builder
	cursor := 0
	for _, at := range breaks {
		b.WriteString(full[cursor:at])
		if at == len(full) && (at == 0 || full[at-1] != '\n') {
			b.WriteByte('\n')
		}
		b.WriteString(">\n")
		cursor = at
	}
	b.WriteString(full[cursor:])
	return b.String()
}
