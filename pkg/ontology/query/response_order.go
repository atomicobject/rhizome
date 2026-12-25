package query

import (
	"slices"

	"github.com/vektah/gqlparser/v2/ast"
)

func orderResponseValue(value any, set ast.SelectionSet, fragments ast.FragmentDefinitionList) any {
	switch current := value.(type) {
	case map[string]any:
		return orderResponseObject(current, set, fragments)
	case []any:
		out := make([]any, 0, len(current))
		for _, item := range current {
			out = append(out, orderResponseValue(item, set, fragments))
		}
		return out
	default:
		return value
	}
}

func orderResponseObject(data map[string]any, set ast.SelectionSet, fragments ast.FragmentDefinitionList) orderedObject {
	out := make(orderedObject, 0, len(data))
	// Type conditions are already settled in data, so a key takes the subfields
	// of every fragment that names it.
	nested := make([]ast.SelectionSet, 0, len(data))
	indexes := make(map[string]int, len(data))
	var spreads []string
	var appendSelections func(ast.SelectionSet)
	appendSelections = func(currentSet ast.SelectionSet) {
		for _, selection := range currentSet {
			switch current := selection.(type) {
			case *ast.Field:
				key := responseKey(current)
				if index, ok := indexes[key]; ok {
					nested[index] = slices.Concat(nested[index], current.SelectionSet)
					continue
				}
				value, ok := data[key]
				if !ok {
					continue
				}
				indexes[key] = len(out)
				out = append(out, orderedField{key: key, value: value})
				nested = append(nested, current.SelectionSet)
			case *ast.InlineFragment:
				appendSelections(current.SelectionSet)
			case *ast.FragmentSpread:
				fragment := fragments.ForName(current.Name)
				if fragment != nil && !slices.Contains(spreads, current.Name) {
					spreads = append(spreads, current.Name)
					appendSelections(fragment.SelectionSet)
				}
			}
		}
	}
	appendSelections(set)
	for index, set := range nested {
		if len(set) > 0 {
			out[index].value = orderResponseValue(out[index].value, set, fragments)
		}
	}
	return out
}
