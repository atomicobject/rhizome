package web

import (
	"github.com/atomicobject/rhizome/pkg/ontology"
	"slices"
	"sort"
	"strings"
)

func touchedPathsFromOps(ops []OntologyEditOp) []string {
	set := map[string]struct{}{}
	for _, op := range ops {
		path, _, _ := splitLinkFragment(strings.TrimSpace(op.Path))
		if path == "" {
			path = strings.TrimSpace(op.Path)
		}
		if path != "" {
			set[path] = struct{}{}
		}
	}
	return sortedStringSet(set)
}

func touchedNodesFromOps(ops []OntologyEditOp) []string {
	set := map[string]struct{}{}
	for _, op := range ops {
		if path := strings.TrimSpace(op.Path); path != "" {
			set[path] = struct{}{}
		}
	}
	return sortedStringSet(set)
}

func touchedNodeRefsFromOps(ops []OntologyEditOp) []ontology.NodeRef {
	if len(ops) == 0 {
		return nil
	}
	seen := map[string]struct{}{}
	out := make([]ontology.NodeRef, 0, len(ops))
	for _, op := range ops {
		ref, err := ontologyNodeRefFromOp(op)
		if err != nil {
			continue
		}
		key := canonicalNodeRefKey(ref)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, ref)
	}
	if len(out) == 0 {
		return nil
	}
	sort.Slice(out, func(i, j int) bool {
		return canonicalNodeRefKey(out[i]) < canonicalNodeRefKey(out[j])
	})
	return out
}

func canonicalNodeRefKey(ref ontology.NodeRef) string {
	return strings.Join([]string{
		strings.TrimSpace(ref.NotePath),
		strings.TrimSpace(ref.Fragment),
		strings.TrimSpace(ref.NodeID),
		string(ref.Kind),
		strings.TrimSpace(ref.Structural),
	}, "|")
}

func editsSameOntologyField(left, right OntologyEditOp) bool {
	// Kinds and names that differ can write different metadata keys.
	if !isOntologyFieldEdit(left) || strings.TrimSpace(left.Kind) != strings.TrimSpace(right.Kind) || strings.TrimSpace(left.Field) != strings.TrimSpace(right.Field) {
		return false
	}
	leftRef, leftErr := ontologyNodeRefFromOp(left)
	rightRef, rightErr := ontologyNodeRefFromOp(right)
	if leftErr != nil || rightErr != nil || leftRef.NotePath != rightRef.NotePath || leftRef.NodeID != rightRef.NodeID {
		return false
	}
	// A node ID names the item however each path spells it.
	return leftRef.NodeID != "" || leftRef.Fragment == rightRef.Fragment
}

// lastEditOfSameField returns the edit that op can take the place of, or -1. An operation
// between the two that may write the same field keeps them apart, so writes stay in order.
func lastEditOfSameField(ops []OntologyEditOp, op OntologyEditOp) int {
	for index := len(ops) - 1; index >= 0; index-- {
		if editsSameOntologyField(ops[index], op) {
			return index
		}
		if mayWriteSameField(ops[index], op) {
			return -1
		}
	}
	return -1
}

// mayWriteSameField reports whether other could write a source value that op writes, where
// op is a field or frontmatter edit. Raw edits can reach a field's value under another name.
func mayWriteSameField(other, op OntologyEditOp) bool {
	if modifiedOpNotePath(other) != modifiedOpNotePath(op) {
		return false
	}
	otherKind, kind := strings.TrimSpace(other.Kind), strings.TrimSpace(op.Kind)
	switch {
	case isOntologyFieldEdit(op) && isOntologyFieldEdit(other):
		otherRef, otherErr := ontologyNodeRefFromOp(other)
		ref, err := ontologyNodeRefFromOp(op)
		if otherErr == nil && err == nil && otherRef.NodeID != "" && ref.NodeID != "" && otherRef.NodeID != ref.NodeID {
			return false
		}
		return (otherKind == "setRootMetadataList") != (kind == "setRootMetadataList") || strings.EqualFold(strings.TrimSpace(other.Field), strings.TrimSpace(op.Field))
	case isOntologyFieldEdit(op):
		return slices.Contains([]string{"setFrontmatter", "setSource", "appendAlias", "rewriteBrokenLink"}, otherKind)
	case kind == "setFrontmatter":
		return isOntologyFieldEdit(other) || (otherKind == kind && strings.EqualFold(strings.TrimSpace(other.Property), strings.TrimSpace(op.Property)))
	default:
		return false
	}
}

// replaceOntologyEditOp puts op in place of ops[index], or right after the last operation
// that may write the same field. It corrects positions, which maps keys to indexes.
func replaceOntologyEditOp(ops []OntologyEditOp, positions map[string]int, index int, op OntologyEditOp) {
	last := len(ops) - 1
	for last > index && !mayWriteSameField(ops[last], op) {
		last--
	}
	copy(ops[index:last], ops[index+1:last+1])
	ops[last] = op
	for key, position := range positions {
		switch {
		case position == index:
			positions[key] = last
		case position > index && position <= last:
			positions[key]--
		}
	}
}

// expectedAfterReplacing returns what the source must still hold when op replaces previous.
// An expectation of previous's own value was met by previous, so it says nothing of the source.
// It reports false when one expectation cannot carry the evidence of both, so both are checked.
func expectedAfterReplacing(previous, op OntologyEditOp) (*OntologyEditExpected, bool) {
	var before, after OntologyEditExpected
	if previous.Expected != nil {
		before = *previous.Expected
	}
	if op.Expected != nil {
		after = *op.Expected
	}
	if after.Field != nil && sameOntologyFieldValue(previous, OntologyEditOp{FieldValue: after.Field}) {
		after.Field = nil
	}
	switch {
	case after == OntologyEditExpected{}:
		return previous.Expected, true
	case before == OntologyEditExpected{}:
		return &after, true
	case before.SourceHash != after.SourceHash || before.SourceContent != after.SourceContent:
		return nil, false
	case after.Field == nil:
		return &before, true
	case before.Field == nil:
		return &after, true
	default:
		return &before, sameOntologyFieldValue(OntologyEditOp{FieldValue: before.Field}, OntologyEditOp{FieldValue: after.Field})
	}
}

func sameOntologyFieldValue(left, right OntologyEditOp) bool {
	leftValues, leftKind, leftErr := ontologyEditFieldValues(left)
	rightValues, rightKind, rightErr := ontologyEditFieldValues(right)
	return leftErr == nil && rightErr == nil && leftKind == rightKind && stringSlicesEqual(leftValues, rightValues)
}

func changedFieldsByNode(ops []OntologyEditOp) map[string][]string {
	return changedFieldsByKey(ops, func(op OntologyEditOp) string {
		return strings.TrimSpace(op.Path)
	})
}

func changedFieldsByNodeRef(ops []OntologyEditOp) map[string][]string {
	return changedFieldsByKey(ops, func(op OntologyEditOp) string {
		ref, err := ontologyNodeRefFromOp(op)
		if err != nil {
			return ""
		}
		return canonicalNodeRefKey(ref)
	})
}

func changedFieldsByKey(ops []OntologyEditOp, keyForOp func(OntologyEditOp) string) map[string][]string {
	out := map[string][]string{}
	seen := map[string]map[string]struct{}{}
	for _, op := range ops {
		key := keyForOp(op)
		if key == "" {
			continue
		}
		field := strings.TrimSpace(op.Field)
		if field == "" {
			continue
		}
		if seen[key] == nil {
			seen[key] = map[string]struct{}{}
		}
		if _, ok := seen[key][field]; ok {
			continue
		}
		seen[key][field] = struct{}{}
		out[key] = append(out[key], field)
	}
	for key := range out {
		sort.Strings(out[key])
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func collectionChangesFromOps(ops []OntologyEditOp) []OntologyCollectionChange {
	out := make([]OntologyCollectionChange, 0)
	for _, op := range ops {
		switch strings.TrimSpace(op.Kind) {
		case "addEmbeddedNode", "reorderCollection", "deleteNode":
			collection := strings.TrimSpace(op.Collection)
			if collection == "" && strings.TrimSpace(op.Kind) == "deleteNode" {
				continue
			}
			ref, _ := ontologyNodeRefFromOp(op)
			var refPtr *ontology.NodeRef
			if !ref.IsZero() {
				refCopy := ref
				refPtr = &refCopy
			}
			out = append(out, OntologyCollectionChange{
				Path:             strings.TrimSpace(op.Path),
				Ref:              refPtr,
				Collection:       collection,
				OrderedFragments: append([]string(nil), op.OrderedFragments...),
			})
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func baseFingerprintsFromPlan(plan ontology.CommitPlan) map[string]string {
	if len(plan.Files) == 0 {
		return nil
	}
	out := make(map[string]string, len(plan.Files))
	for _, file := range plan.Files {
		out[file.NotePath] = file.BaseFingerprint
	}
	return out
}

func stalePathsFromPlan(plan ontology.CommitPlan) []string {
	set := map[string]struct{}{}
	for _, file := range plan.Files {
		if file.Rebased {
			set[file.NotePath] = struct{}{}
		}
	}
	return sortedStringSet(set)
}

func planHasRebased(plan ontology.CommitPlan) bool {
	for _, file := range plan.Files {
		if file.Rebased {
			return true
		}
	}
	return false
}

func sortedStringSet(set map[string]struct{}) []string {
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for value := range set {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func mergeStringSets(values ...[]string) []string {
	set := map[string]struct{}{}
	for _, group := range values {
		for _, value := range group {
			if strings.TrimSpace(value) == "" {
				continue
			}
			set[value] = struct{}{}
		}
	}
	return sortedStringSet(set)
}
