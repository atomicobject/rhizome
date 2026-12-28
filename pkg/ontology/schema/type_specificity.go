package schema

import (
	"path/filepath"
	"strings"

	"github.com/atomicobject/rhizome/pkg/paths"
)

type selectorAtomKind string

const (
	selectorAtomPath     selectorAtomKind = "path"
	selectorAtomTag      selectorAtomKind = "tag"
	selectorAtomProperty selectorAtomKind = "property"
	selectorAtomFind     selectorAtomKind = "find"
)

type selectorAtom struct {
	Kind     selectorAtomKind
	Path     string
	Property string
	Value    string
}

type selectorClause struct {
	Atoms      []selectorAtom
	Comparable bool
}

// MostSpecificCandidate returns the one candidate whose matching selectors
// strictly refine every other candidate's, or "" when none dominates. Path
// comparisons follow the schema's filesystem case policy, so two selectors
// that differ only in case under a folding root are equal and never a winner.
func MostSpecificCandidate(doc *Subject, candidateNames []string, schema *Schema) string {
	if doc == nil || schema == nil || len(candidateNames) < 2 {
		return ""
	}
	pathCase := schema.PathCase

	clausesByCandidate := make(map[string][]selectorClause, len(candidateNames))
	for _, name := range candidateNames {
		noteType := schema.Types[name]
		if noteType == nil {
			continue
		}
		clausesByCandidate[name] = matchingSelectorClauses(noteType, doc, pathCase)
	}

	winners := make([]string, 0, len(candidateNames))
	for _, left := range candidateNames {
		dominatesAll := true
		for _, right := range candidateNames {
			if left == right {
				continue
			}
			if !candidateStrictlyRefines(clausesByCandidate[left], clausesByCandidate[right], pathCase) {
				dominatesAll = false
				break
			}
		}
		if dominatesAll {
			winners = append(winners, left)
		}
	}
	if len(winners) != 1 {
		return ""
	}
	return winners[0]
}

func matchingSelectorClauses(noteType *NoteType, doc *Subject, pathCase paths.CasePolicy) []selectorClause {
	if noteType == nil || doc == nil {
		return nil
	}
	out := make([]selectorClause, 0, len(noteType.Paths)+len(noteType.Matches))
	for _, pattern := range noteType.Paths {
		pattern = strings.TrimSpace(pattern)
		if pattern == "" {
			continue
		}
		if !pathCase.Match(pattern, filepath.ToSlash(doc.Path)) {
			continue
		}
		out = append(out, selectorClause{
			Comparable: true,
			Atoms: []selectorAtom{{
				Kind: selectorAtomPath,
				Path: pattern,
			}},
		})
	}
	for _, raw := range noteType.Matches {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		expr, err := parseMatchExpression(raw)
		if err != nil {
			continue
		}
		clauses, comparable := selectorClausesFromExpression(expr)
		if len(clauses) == 0 {
			continue
		}
		for _, clause := range clauses {
			if !selectorClauseMatchesDoc(clause, doc, pathCase) {
				continue
			}
			clause.Comparable = comparable && clause.Comparable
			out = append(out, clause)
		}
	}
	return out
}

func selectorClausesFromExpression(expr *matchExpression) ([]selectorClause, bool) {
	if expr == nil {
		return nil, false
	}
	switch expr.Type {
	case matchExprLeaf:
		atom, ok := selectorAtomFromInput(expr.Input)
		if !ok {
			return []selectorClause{{Comparable: false}}, false
		}
		return []selectorClause{{
			Comparable: true,
			Atoms:      []selectorAtom{atom},
		}}, true
	case matchExprOr:
		left, leftComparable := selectorClausesFromExpression(expr.Left)
		right, rightComparable := selectorClausesFromExpression(expr.Right)
		return append(left, right...), leftComparable && rightComparable
	case matchExprAnd:
		left, leftComparable := selectorClausesFromExpression(expr.Left)
		right, rightComparable := selectorClausesFromExpression(expr.Right)
		if len(left) == 0 || len(right) == 0 {
			return nil, leftComparable && rightComparable
		}
		out := make([]selectorClause, 0, len(left)*len(right))
		for _, l := range left {
			for _, r := range right {
				clause := selectorClause{
					Comparable: l.Comparable && r.Comparable,
					Atoms:      append(append([]selectorAtom{}, l.Atoms...), r.Atoms...),
				}
				out = append(out, clause)
			}
		}
		return out, leftComparable && rightComparable
	case matchExprNot:
		return []selectorClause{{Comparable: false}}, false
	default:
		return nil, false
	}
}

func selectorAtomFromInput(input *matchInput) (selectorAtom, bool) {
	if input == nil {
		return selectorAtom{}, false
	}
	switch input.Type {
	case matchInputFile:
		return selectorAtom{
			Kind: selectorAtomPath,
			Path: input.Value,
		}, true
	case matchInputTag:
		return selectorAtom{
			Kind:  selectorAtomTag,
			Value: strings.ToLower(strings.TrimSpace(strings.TrimPrefix(input.Value, "#"))),
		}, true
	case matchInputProperty:
		return selectorAtom{
			Kind:     selectorAtomProperty,
			Property: strings.ToLower(strings.TrimSpace(input.Property)),
			Value:    normalizeMatchPropertyValue(input.Value),
		}, true
	case matchInputFind:
		return selectorAtom{
			Kind:  selectorAtomFind,
			Value: strings.ToLower(strings.TrimSpace(input.Value)),
		}, true
	default:
		return selectorAtom{}, false
	}
}

func selectorClauseMatchesDoc(clause selectorClause, doc *Subject, pathCase paths.CasePolicy) bool {
	for _, atom := range clause.Atoms {
		if !selectorAtomMatchesDoc(atom, doc, pathCase) {
			return false
		}
	}
	return true
}

func selectorAtomMatchesDoc(atom selectorAtom, doc *Subject, pathCase paths.CasePolicy) bool {
	switch atom.Kind {
	case selectorAtomPath:
		return matchSelectorPath(pathCase, doc.Path, atom.Path)
	case selectorAtomTag:
		return evalMatchInput(&matchInput{Type: matchInputTag, Value: atom.Value}, doc, pathCase)
	case selectorAtomProperty:
		return docPropertyHasValue(doc, atom.Property, atom.Value)
	case selectorAtomFind:
		return evalMatchInput(&matchInput{Type: matchInputFind, Value: atom.Value}, doc, pathCase)
	default:
		return false
	}
}

func candidateStrictlyRefines(leftClauses, rightClauses []selectorClause, pathCase paths.CasePolicy) bool {
	if len(leftClauses) == 0 || len(rightClauses) == 0 {
		return false
	}
	for _, left := range leftClauses {
		if !left.Comparable {
			return false
		}
		leftStrict := false
		for _, right := range rightClauses {
			if selectorClauseStrictlyRefines(left, right, pathCase) {
				leftStrict = true
				break
			}
		}
		if !leftStrict {
			return false
		}
	}
	return true
}

func selectorClauseStrictlyRefines(left, right selectorClause, pathCase paths.CasePolicy) bool {
	if !left.Comparable || !right.Comparable {
		return false
	}
	used := make([]bool, len(left.Atoms))
	strict := false
	for _, rightAtom := range right.Atoms {
		matchIndex := -1
		matchStrict := false
		for i, leftAtom := range left.Atoms {
			if used[i] {
				continue
			}
			covered, isStrict := selectorAtomCovers(leftAtom, rightAtom, pathCase)
			if !covered {
				continue
			}
			matchIndex = i
			matchStrict = isStrict
			break
		}
		if matchIndex == -1 {
			return false
		}
		used[matchIndex] = true
		strict = strict || matchStrict
	}
	if strict {
		return true
	}
	return len(left.Atoms) > len(right.Atoms)
}

func selectorAtomCovers(left, right selectorAtom, pathCase paths.CasePolicy) (bool, bool) {
	if left.Kind != right.Kind {
		return false, false
	}
	switch left.Kind {
	case selectorAtomPath:
		if pathCase.Equal(left.Path, right.Path) {
			return true, false
		}
		if pathSelectorStrictlyRefines(left.Path, right.Path, pathCase) {
			return true, true
		}
		return false, false
	case selectorAtomTag:
		return left.Value == right.Value, false
	case selectorAtomProperty:
		if left.Property != right.Property {
			return false, false
		}
		return left.Value == right.Value, false
	case selectorAtomFind:
		return left.Value == right.Value, false
	default:
		return false, false
	}
}

func pathSelectorStrictlyRefines(left, right string, pathCase paths.CasePolicy) bool {
	left = pathCase.Key(filepath.ToSlash(strings.TrimSpace(left)))
	right = pathCase.Key(filepath.ToSlash(strings.TrimSpace(right)))
	if left == "" || right == "" || left == right {
		return false
	}

	leftPrefix := selectorFixedPrefix(left)
	rightPrefix := selectorFixedPrefix(right)
	if leftPrefix == "" || rightPrefix == "" || leftPrefix == rightPrefix {
		return false
	}

	if !strings.HasPrefix(leftPrefix, rightPrefix) {
		return false
	}
	if strings.HasSuffix(rightPrefix, "/") {
		return true
	}
	return strings.HasPrefix(leftPrefix, rightPrefix+"/")
}

const globMetacharacters = "*?[{"

func selectorFixedPrefix(raw string) string {
	raw = filepath.ToSlash(strings.TrimSpace(raw))
	if raw == "" {
		return ""
	}
	wildcard := strings.IndexAny(raw, globMetacharacters)
	if wildcard < 0 {
		if filepath.Ext(raw) != "" || strings.HasSuffix(raw, "/") {
			return raw
		}
		return raw + "/"
	}
	prefix := raw[:wildcard]
	if slash := strings.LastIndex(prefix, "/"); slash >= 0 {
		return prefix[:slash+1]
	}
	return prefix
}
