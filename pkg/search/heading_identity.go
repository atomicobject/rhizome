package search

import (
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/search/knowledge"
)

// MarkdownHeadingLocator returns the canonical path#fragment source locator for
// a Markdown heading NodeRef, or "" for whole-note refs and typed records.
func MarkdownHeadingLocator(ref ontology.NodeRef) string {
	if ref.IsZero() || isRecordNodeRef(ref) {
		return ""
	}
	if ref.Kind != ontology.NodeKindSection && ref.Kind != ontology.NodeKindEmbedded {
		return ""
	}
	notePath := strings.TrimSpace(ref.NotePath)
	locator := ontology.NodeSourceLocator(ref)
	if !strings.HasPrefix(locator, notePath+"#") || len(locator) <= len(notePath)+1 {
		return ""
	}
	return locator
}

func isRecordNodeRef(ref ontology.NodeRef) bool {
	if ontology.IsRecordSelector(ref.Fragment) {
		return true
	}
	nodeID := strings.TrimSpace(ref.NodeID)
	notePath := strings.TrimSpace(ref.NotePath)
	if notePath != "" && strings.HasPrefix(nodeID, notePath+"#") {
		return false
	}
	return strings.HasPrefix(nodeID, "record-v1-") || strings.HasPrefix(nodeID, "record-pos-v1-")
}

// IsBareDocSectionCandidate reports whether c is an untyped lexical
// doc_section candidate backed by a Markdown heading NodeRef without catalog
// type or structural fingerprint metadata.
func IsBareDocSectionCandidate(c Candidate) bool {
	if c.Type != "doc_section" || c.NodeRef == nil {
		return false
	}
	if c.NodeRef.Kind != ontology.NodeKindSection {
		return false
	}
	if strings.TrimSpace(c.NodeRef.TypeName) != "" || strings.TrimSpace(c.NodeRef.Structural) != "" {
		return false
	}
	return MarkdownHeadingLocator(*c.NodeRef) != ""
}

// IsOntologyHeadingCandidate reports whether c is a catalog/ontology-backed
// Markdown heading candidate (either a fallback/typed SECTION or a
// heading-backed EMBEDDED node), excluding typed embedded records.
func IsOntologyHeadingCandidate(c Candidate) bool {
	if c.NodeRef == nil || (c.Type != "note" && c.Kind != "ontology_node") {
		return false
	}
	if c.Owner.Kind == knowledge.KindNodeChunk {
		return false
	}
	if MarkdownHeadingLocator(*c.NodeRef) == "" {
		return false
	}
	return c.Kind == "ontology_node" ||
		strings.TrimSpace(c.NodeRef.Structural) != "" ||
		strings.TrimSpace(c.NodeRef.TypeName) != ""
}

// SameMarkdownHeading reports whether a bare lexical doc_section candidate and
// an ontology-backed heading candidate refer to the exact same Markdown heading
// at the same authored location.
func SameMarkdownHeading(bareDoc, onto Candidate) bool {
	if !IsBareDocSectionCandidate(bareDoc) || !IsOntologyHeadingCandidate(onto) {
		return false
	}
	if strings.TrimSpace(bareDoc.NodeRef.NotePath) != strings.TrimSpace(onto.NodeRef.NotePath) {
		return false
	}
	locator := MarkdownHeadingLocator(*bareDoc.NodeRef)
	if locator == "" || locator != MarkdownHeadingLocator(*onto.NodeRef) {
		return false
	}
	docNodeID := strings.TrimSpace(bareDoc.NodeRef.NodeID)
	ontoNodeID := strings.TrimSpace(onto.NodeRef.NodeID)
	if docNodeID != "" && ontoNodeID != "" && docNodeID != ontoNodeID {
		return false
	}
	docHasSpan := bareDoc.NodeRef.EndByte > bareDoc.NodeRef.StartByte
	ontoHasSpan := onto.NodeRef.EndByte > onto.NodeRef.StartByte
	if docHasSpan && ontoHasSpan {
		if bareDoc.NodeRef.StartByte != onto.NodeRef.StartByte || bareDoc.NodeRef.EndByte != onto.NodeRef.EndByte {
			return false
		}
	} else {
		// Unanchored list items and headings titled "Item" share the `item-<offset>`
		// fragment spelling. For EMBEDDED nodes with that spelling, require matching
		// authored byte spans on both sides so a list item cannot collide with a heading.
		notePath := strings.TrimSpace(onto.NodeRef.NotePath)
		fragment := locator[len(notePath)+1:]
		if onto.NodeRef.Kind == ontology.NodeKindEmbedded && ontology.NamesListItem(fragment) {
			return false
		}
		if bareDoc.NodeRef.StartByte > 0 && onto.NodeRef.StartByte > 0 && bareDoc.NodeRef.StartByte != onto.NodeRef.StartByte {
			return false
		}
	}
	return true
}

// MergeMarkdownHeadingCandidate merges two candidates representing the same
// Markdown heading, always keeping the catalog/ontology heading's typed
// metadata as the base while merging evidence from both lanes.
func MergeMarkdownHeadingCandidate(a, b Candidate) Candidate {
	primary, secondary := a, b
	if IsBareDocSectionCandidate(a) && IsOntologyHeadingCandidate(b) {
		primary, secondary = b, a
	}
	keepChunkIndex := primary.ChunkIndex
	isOnto := primary.Kind == "ontology_node"
	merged := MergeCandidate(primary, secondary)
	if isOnto && keepChunkIndex < 0 {
		// Never copy a doc_section's file-level section ordinal onto an
		// ontology_node candidate whose chunk index is a per-node ordinal.
		merged.ChunkIndex = keepChunkIndex
	}
	return merged
}

func ontologyHeadingKey(c Candidate) string {
	if c.NodeRef == nil {
		return ""
	}
	return strings.Join([]string{
		strings.TrimSpace(c.NodeRef.NotePath),
		strings.TrimSpace(c.NodeRef.NodeID),
		strings.TrimSpace(c.NodeRef.Fragment),
		strings.TrimSpace(c.NodeRef.Structural),
	}, "\x00")
}

// coalesceMarkdownHeadingCandidates merges lexical doc_section hits with their
// matching ontology-backed heading candidates (and multiple chunks of the same
// heading) before ranking and limits, so one authored heading takes one slot
// against MaxPerOwner and Limits.Total while preserving catalog/typed metadata
// and evidence from both lanes.
func coalesceMarkdownHeadingCandidates(candidates []Candidate) []Candidate {
	if len(candidates) < 2 {
		return candidates
	}
	type ontoTarget struct {
		key       string
		candidate Candidate
		ambiguous bool
	}
	byLocator := make(map[string]*ontoTarget)
	for _, c := range candidates {
		if !IsOntologyHeadingCandidate(c) {
			continue
		}
		locator := MarkdownHeadingLocator(*c.NodeRef)
		key := ontologyHeadingKey(c)
		if existing, ok := byLocator[locator]; !ok {
			byLocator[locator] = &ontoTarget{key: key, candidate: c}
		} else if existing.key != key {
			existing.ambiguous = true
		}
	}
	if len(byLocator) == 0 {
		return candidates
	}

	groupKeyFor := func(c Candidate) string {
		if IsOntologyHeadingCandidate(c) {
			return ontologyHeadingKey(c)
		}
		if IsBareDocSectionCandidate(c) {
			locator := MarkdownHeadingLocator(*c.NodeRef)
			if target, ok := byLocator[locator]; ok && !target.ambiguous && SameMarkdownHeading(c, target.candidate) {
				return target.key
			}
		}
		return ""
	}

	groups := make(map[string][]Candidate)
	for _, c := range candidates {
		if key := groupKeyFor(c); key != "" {
			groups[key] = append(groups[key], c)
		}
	}

	out := make([]Candidate, 0, len(candidates))
	emitted := make(map[string]bool, len(groups))
	for _, c := range candidates {
		key := groupKeyFor(c)
		members := groups[key]
		if key == "" || len(members) < 2 {
			out = append(out, c)
			continue
		}
		if emitted[key] {
			continue
		}
		emitted[key] = true
		out = append(out, mergeMarkdownHeadingGroup(members))
	}
	return out
}

func mergeMarkdownHeadingGroup(members []Candidate) Candidate {
	type rankedMember struct {
		candidate Candidate
		isOnto    bool
		score     float64
	}
	ordered := make([]rankedMember, len(members))
	for i, member := range members {
		ordered[i] = rankedMember{
			candidate: member,
			isOnto:    IsOntologyHeadingCandidate(member),
			score:     AggregateEvidenceScoresForRanking(member.Evidence)[EvidenceChannelSemantic],
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].isOnto != ordered[j].isOnto {
			return ordered[i].isOnto
		}
		if ordered[i].score != ordered[j].score {
			return ordered[i].score > ordered[j].score
		}
		return ordered[i].candidate.Handle.String() < ordered[j].candidate.Handle.String()
	})

	var specificity *Evidence
	for _, item := range ordered {
		for _, ev := range item.candidate.Evidence {
			if ev.Type == "query_specificity" && (specificity == nil || ev.RawScore > specificity.RawScore) {
				evCopy := ev
				specificity = &evCopy
			}
		}
	}
	merged := ordered[0].candidate
	merged.Evidence = withoutEvidenceType(merged.Evidence, "query_specificity")
	for _, item := range ordered[1:] {
		other := item.candidate
		other.Evidence = withoutEvidenceType(other.Evidence, "query_specificity")
		merged = MergeMarkdownHeadingCandidate(merged, other)
	}
	if specificity != nil {
		merged.Evidence = mergeEvidenceBounded(merged.Evidence, []Evidence{*specificity})
	}
	return merged
}
