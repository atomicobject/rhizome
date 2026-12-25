package query

import (
	"fmt"
	"slices"

	"github.com/vektah/gqlparser/v2/ast"
)

func mergeOperation(doc *ast.QueryDocument, op *ast.OperationDefinition) {
	for _, fragment := range doc.Fragments {
		fragment.SelectionSet = mergeSelections(fragment.SelectionSet, doc.Fragments)
	}
	op.SelectionSet = mergeSelections(op.SelectionSet, doc.Fragments)
}

// mergeSelections performs GraphQL field collection ahead of execution: a
// resolver sees each response key once, with every subfield the request asks
// for. Fragments on nodes and interfaces stay in place because only the
// resolved node decides which apply; collectSelectionItems merges those.
func mergeSelections(set ast.SelectionSet, fragments ast.FragmentDefinitionList) ast.SelectionSet {
	out := make(ast.SelectionSet, 0, len(set))
	indexes := make(map[string]int, len(set))
	var spreads []string
	var visit func(ast.SelectionSet)
	visit = func(set ast.SelectionSet) {
		for _, selection := range set {
			switch current := selection.(type) {
			case *ast.Field:
				key := responseKey(current)
				if index, ok := indexes[key]; ok {
					out[index] = joinFields(out[index].(*ast.Field), current)
					continue
				}
				indexes[key] = len(out)
				out = append(out, current)
			case *ast.InlineFragment:
				if fragmentsAlwaysApply(current.ObjectDefinition) {
					visit(current.SelectionSet)
					continue
				}
				fragment := *current
				fragment.SelectionSet = mergeSelections(current.SelectionSet, fragments)
				out = append(out, &fragment)
			case *ast.FragmentSpread:
				if slices.Contains(spreads, current.Name) {
					continue
				}
				spreads = append(spreads, current.Name)
				if fragmentsAlwaysApply(current.ObjectDefinition) {
					visit(fragments.ForName(current.Name).SelectionSet)
					continue
				}
				out = append(out, current)
			}
		}
	}
	visit(set)
	for i, selection := range out {
		if field, ok := selection.(*ast.Field); ok && len(field.SelectionSet) > 0 {
			merged := *field
			merged.SelectionSet = mergeSelections(field.SelectionSet, fragments)
			out[i] = &merged
		}
	}
	return out
}

// joinFields returns a copy because fragments share their fields between uses
// and callers replace the result's selection set. The validator lets arguments
// that differ inside a list or object through; those are different reads, so the
// last one wins.
func joinFields(first, second *ast.Field) *ast.Field {
	for _, argument := range first.Arguments {
		if other := second.Arguments.ForName(argument.Name); other == nil || !sameArgumentValue(argument.Value, other.Value) {
			last := *second
			return &last
		}
	}
	joined := *first
	joined.SelectionSet = slices.Concat(first.SelectionSet, second.SelectionSet)
	return &joined
}

func sameArgumentValue(first, second *ast.Value) bool {
	if first.Kind != second.Kind || first.Raw != second.Raw || len(first.Children) != len(second.Children) {
		return false
	}
	for i, child := range first.Children {
		other := second.Children[i].Value
		if first.Kind == ast.ObjectValue {
			other = second.Children.ForName(child.Name)
		}
		if other == nil || !sameArgumentValue(child.Value, other) {
			return false
		}
	}
	return true
}

// fragmentsAlwaysApply reports whether parent is a built-in result object, whose
// one concrete type satisfies every fragment validation accepts on it.
func fragmentsAlwaysApply(parent *ast.Definition) bool {
	return parent.Kind == ast.Object && !slices.Contains(parent.Interfaces, "Node")
}

// resolveSelections shares alias and fragment traversal while each node kind
// owns its fields and type conditions.
func (e *executor) resolveSelections(set ast.SelectionSet, path []string, unsupported string, matchesType func(string) bool, resolveField func(*ast.Field, []string) (any, bool)) map[string]any {
	out := make(map[string]any)
	for _, item := range e.collectSelectionItems(set, path, unsupported, matchesType) {
		if item.err != nil {
			e.appendErrorValue(*item.err)
			continue
		}
		key := responseKey(item.field)
		if value, ok := resolveField(item.field, append(path, key)); ok {
			out[key] = value
		}
	}
	return out
}

// resolveObject resolves a built-in object from its schema field names, so
// aliases and __typename keep the response keys the request gave them.
func (e *executor) resolveObject(set ast.SelectionSet, value func(*ast.Field) any) map[string]any {
	out := make(map[string]any, len(set))
	e.eachSelectionField(set, func(field *ast.Field) {
		if field.Name == "__typename" {
			out[responseKey(field)] = field.ObjectDefinition.Name
			return
		}
		out[responseKey(field)] = value(field)
	})
	return out
}

type rootSelectionItem struct {
	field *ast.Field
	err   *Error
}

// collectSelectionItems flattens a selection set (expanding inline fragments
// and named fragment spreads matching matchesType) in deterministic order,
// merging a field that applicable fragments repeat, while
// preserving missing-fragment and unsupported-selection diagnostics at their
// exact position.
func (e *executor) collectSelectionItems(set ast.SelectionSet, path []string, unsupported string, matchesType func(string) bool) []rootSelectionItem {
	items := make([]rootSelectionItem, 0, len(set))
	expanded := false
	var spreads []string
	var visit func(ast.SelectionSet)
	visit = func(set ast.SelectionSet) {
		for _, selection := range set {
			var condition string
			var nested ast.SelectionSet
			switch current := selection.(type) {
			case *ast.Field:
				// Prepare left no repeated key outside fragments.
				if expanded {
					key := responseKey(current)
					index := slices.IndexFunc(items, func(item rootSelectionItem) bool {
						return item.field != nil && responseKey(item.field) == key
					})
					if index >= 0 {
						joined := joinFields(items[index].field, current)
						joined.SelectionSet = mergeSelections(joined.SelectionSet, e.fragments)
						items[index].field = joined
						continue
					}
				}
				items = append(items, rootSelectionItem{field: current})
				continue
			case *ast.InlineFragment:
				condition, nested = current.TypeCondition, current.SelectionSet
			case *ast.FragmentSpread:
				fragment := e.fragments.ForName(current.Name)
				if fragment == nil {
					items = append(items, rootSelectionItem{
						err: &Error{Message: fmt.Sprintf("fragment %q not found", current.Name), Path: cloneStrings(path)},
					})
					continue
				}
				if slices.Contains(spreads, current.Name) {
					continue
				}
				spreads = append(spreads, current.Name)
				condition, nested = fragment.TypeCondition, fragment.SelectionSet
			default:
				items = append(items, rootSelectionItem{
					err: &Error{Message: unsupported, Path: cloneStrings(path)},
				})
				continue
			}
			if matchesType(condition) {
				expanded = true
				visit(nested)
			}
		}
	}
	visit(set)
	return items
}
