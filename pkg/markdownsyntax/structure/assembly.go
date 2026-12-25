package structure

import "strings"

func linkListSourceSpansToSections(spans []*SourceSpan) {
	if len(spans) == 0 {
		return
	}
	var sections []*SourceSpan
	for _, span := range spans {
		if span != nil && span.Shape == Section {
			sections = append(sections, span)
		}
	}
	for _, span := range spans {
		if span == nil || span.Shape == Section || strings.TrimSpace(span.ParentID) != "" {
			continue
		}
		parent := nearestContainingSection(sections, span.Range)
		if parent == nil {
			continue
		}
		span.ParentID = parent.ID
		parent.Children = append(parent.Children, span)
	}
}

func nearestContainingSection(sections []*SourceSpan, child ByteRange) *SourceSpan {
	var best *SourceSpan
	for _, section := range sections {
		if section == nil || section.Shape != Section {
			continue
		}
		if section.Range.Start > child.Start || section.Range.End < child.End {
			continue
		}
		if best == nil || section.Range.Len() < best.Range.Len() {
			best = section
		}
	}
	return best
}
