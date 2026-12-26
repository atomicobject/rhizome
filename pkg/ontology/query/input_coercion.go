package query

import (
	"maps"
	"reflect"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/validator"
)

const fieldFilterInputName = "FieldFilterInput"

// coerceInputValues rewrites the query's argument values into the one shape the
// executor reads. GraphQL lets a single value stand for a list of one, but the
// executor would drop it and return every record. A filter's op: in takes its
// list in values, and one written in value would match nothing.
func coerceInputValues(schema *ast.Schema, doc *ast.QueryDocument) {
	events := &validator.Events{}
	events.OnValue(func(_ *validator.Walker, value *ast.Value) {
		if value.Kind == ast.ObjectValue && value.Definition != nil && value.Definition.Name == fieldFilterInputName {
			moveInListToValues(value)
		}
		if value.ExpectedType != nil && value.ExpectedType.Elem != nil {
			wrapSingleValue(value)
		}
	})
	validator.Walk(schema, doc, events)
}

func moveInListToValues(filter *ast.Value) {
	op := filter.Children.ForName("op")
	if op == nil || op.Kind == ast.Variable || op.Raw != "in" || filter.Children.ForName("values") != nil {
		return
	}
	for _, child := range filter.Children {
		if child.Name == "value" {
			child.Name = "values"
			wrapSingleValue(child.Value)
		}
	}
}

// wrapSingleValue leaves a nullable variable alone: the validator then says it
// needs the list type, where wrapping it would send a null item.
func wrapSingleValue(value *ast.Value) {
	switch value.Kind {
	case ast.ListValue, ast.NullValue:
		return
	case ast.Variable:
		if def := value.VariableDefinition; def == nil || def.Type.Elem != nil || !def.Type.NonNull {
			return
		}
	}
	item := *value
	*value = ast.Value{
		Kind:         ast.ListValue,
		Children:     ast.ChildValueList{{Value: &item, Position: value.Position}},
		Position:     value.Position,
		Definition:   value.Definition,
		ExpectedType: value.ExpectedType,
	}
}

// coerceVariables gives JSON variables the same shapes without changing the
// caller's map.
func coerceVariables(schema *ast.Schema, op *ast.OperationDefinition, variables map[string]any) map[string]any {
	out := maps.Clone(variables)
	for _, def := range op.VariableDefinitions {
		if value, ok := variables[def.Variable]; ok {
			out[def.Variable] = coerceVariable(schema, def.Type, value)
		}
	}
	return out
}

func coerceVariable(schema *ast.Schema, typ *ast.Type, value any) any {
	if value == nil || typ == nil {
		return value
	}
	if typ.Elem != nil {
		items, ok := value.([]any)
		if !ok {
			if reflect.TypeOf(value).Kind() == reflect.Slice {
				return value
			}
			items = []any{value}
		}
		out := make([]any, len(items))
		for i, item := range items {
			out[i] = coerceVariable(schema, typ.Elem, item)
		}
		return out
	}
	object, ok := value.(map[string]any)
	def := schema.Types[typ.NamedType]
	if !ok || def == nil || def.Kind != ast.InputObject {
		return value
	}
	object = maps.Clone(object)
	if _, hasValues := object["values"]; def.Name == fieldFilterInputName && object["op"] == "in" && !hasValues && object["value"] != nil {
		object["values"] = object["value"]
		delete(object, "value")
	}
	for _, field := range def.Fields {
		if child, ok := object[field.Name]; ok {
			object[field.Name] = coerceVariable(schema, field.Type, child)
		}
	}
	return object
}
