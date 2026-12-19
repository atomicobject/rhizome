package pushdown

import (
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

const keyedRecordFragmentPrefix = "record:v1:"

// CandidateNarrowing derives conservative SQL narrowing hints from residual
// root filters. Every hint is a necessary condition for a candidate row to
// pass the residual filters; callers must still evaluate all residual filters
// in memory.
func CandidateNarrowing(schema *ontoschema.Schema, typeNames []string, residual []FilterInput) readmodel.NodeCandidateNarrowing {
	if len(residual) == 0 {
		return readmodel.NodeCandidateNarrowing{}
	}
	var out readmodel.NodeCandidateNarrowing
	keyedRecordsOnly := allKeyedRecordTypes(schema, typeNames)
	seenContains := map[string]struct{}{}
	var fragmentSets [][]string
	for _, filter := range residual {
		field := strings.TrimSpace(filter.Field)
		op := normalizeOp(filter.Op)
		switch {
		case IsBuiltinFieldKey(field) && op == "contains":
			needle := strings.ToLower(strings.TrimSpace(filter.Value))
			if needle == "" || strings.ContainsRune(needle, 0) {
				continue
			}
			if _, ok := seenContains[needle]; ok {
				continue
			}
			seenContains[needle] = struct{}{}
			out.NotePathContains = append(out.NotePathContains, needle)
		case keyedRecordsOnly && field == "ref" && (op == readmodel.FieldOpEq || op == readmodel.FieldOpIn):
			if frags, ok := keyedRecordRefFragments(op, filter); ok {
				fragmentSets = append(fragmentSets, frags)
			}
		}
	}
	if len(fragmentSets) > 0 {
		if intersected := intersectFragmentSets(fragmentSets); len(intersected) > 0 {
			out.Fragments = intersected
		} else {
			// Conflicting ref filters cannot both match; narrowing to the
			// smallest fragment set bounds hydration while preserving full
			// residual rejection in Go.
			out.Fragments = smallestFragmentSet(fragmentSets)
		}
	}
	return out
}

func allKeyedRecordTypes(schema *ontoschema.Schema, typeNames []string) bool {
	if schema == nil || len(typeNames) == 0 {
		return false
	}
	seen := 0
	for _, raw := range typeNames {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		noteType := schema.Types[name]
		if noteType == nil || noteType.Role != ontoschema.TypeRoleEmbeddedNode || noteType.Record == nil || noteType.Record.Key.Positional {
			return false
		}
		if noteType.ByName["ref"] != nil {
			return false
		}
		seen++
	}
	return seen > 0
}

func keyedRecordRefFragments(op readmodel.FieldOperator, filter FilterInput) ([]string, bool) {
	values := []string{filter.Value}
	if op == readmodel.FieldOpIn {
		values = filter.Values
	}
	if len(values) == 0 {
		return nil, false
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, raw := range values {
		frag, ok := keyedRecordFragmentFromRef(raw)
		if !ok {
			return nil, false
		}
		if _, dup := seen[frag]; dup {
			continue
		}
		seen[frag] = struct{}{}
		out = append(out, frag)
	}
	slices.Sort(out)
	return out, len(out) > 0
}

func keyedRecordFragmentFromRef(raw string) (string, bool) {
	norm := strings.ToLower(strings.TrimSpace(raw))
	idx := strings.LastIndexByte(norm, '#')
	if idx < 0 {
		return "", false
	}
	frag := norm[idx+1:]
	if !strings.HasPrefix(frag, keyedRecordFragmentPrefix) || len(frag) <= len(keyedRecordFragmentPrefix) {
		return "", false
	}
	// Keyed RECORD fragments are canonical lowercase ASCII ("record:v1:" + hex).
	// Rejecting NUL or non-ASCII keeps exact SQL fragment matching conservative.
	for i := 0; i < len(frag); i++ {
		if frag[i] == 0 || frag[i] >= 0x80 {
			return "", false
		}
	}
	return frag, true
}

func intersectFragmentSets(sets [][]string) []string {
	cur := append([]string(nil), sets[0]...)
	for _, next := range sets[1:] {
		allowed := make(map[string]struct{}, len(next))
		for _, item := range next {
			allowed[item] = struct{}{}
		}
		filtered := cur[:0]
		for _, item := range cur {
			if _, ok := allowed[item]; ok {
				filtered = append(filtered, item)
			}
		}
		cur = filtered
		if len(cur) == 0 {
			return nil
		}
	}
	return cur
}

func smallestFragmentSet(sets [][]string) []string {
	best := sets[0]
	for _, set := range sets[1:] {
		if len(set) < len(best) {
			best = set
		}
	}
	return append([]string(nil), best...)
}
