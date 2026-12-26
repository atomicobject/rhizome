package query

import (
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/validator"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

const fieldFilterInputName = "FieldFilterInput"

// coerceInputValues rewrites the query's argument values into the one shape the
// executor reads. GraphQL lets a single value stand for a list of one, but the
// executor would drop it and return every record. A filter's op: in takes its
// list in values, and one written in value would match nothing. A field asked
// for by the key its notes store it under reads that field, under the name asked
// for, and an enum value matches in any case.
func coerceInputValues(execSchema *ExecutableSchema, doc *ast.QueryDocument) {
	events := &validator.Events{}
	events.OnField(func(_ *validator.Walker, field *ast.Field) {
		if parent := field.ObjectDefinition; parent != nil && parent.Fields.ForName(field.Name) == nil {
			if name := fieldStoredAs(execSchema.sourceSchema, parent.Name, field.Name); name != "" {
				field.Name = name
			}
		}
	})
	events.OnValue(func(_ *validator.Walker, value *ast.Value) {
		if value.Kind == ast.EnumValue && value.Definition != nil && value.Definition.Kind == ast.Enum && value.Definition.EnumValues.ForName(value.Raw) == nil {
			if i := slices.IndexFunc(value.Definition.EnumValues, func(v *ast.EnumValueDefinition) bool { return strings.EqualFold(v.Name, value.Raw) }); i >= 0 {
				value.Raw = value.Definition.EnumValues[i].Name
			}
		}
		if value.Kind == ast.ObjectValue && value.Definition != nil && value.Definition.Name == fieldFilterInputName {
			moveInListToValues(value)
		}
		if value.ExpectedType != nil && value.ExpectedType.Elem != nil {
			wrapSingleValue(value)
		}
	})
	validator.Walk(execSchema.Schema, doc, events)
}

// fieldStoredAs names the one field of a type whose value notes keep under key.
func fieldStoredAs(schema *ontoschema.Schema, typeName, key string) string {
	if schema == nil || schema.Types[typeName] == nil {
		return ""
	}
	name := ""
	for _, field := range schema.Types[typeName].Fields {
		if field.Source == key || field.SourcePath == key || slices.Contains(field.SourceAliases, key) {
			if name != "" {
				return ""
			}
			name = field.Name
		}
	}
	return name
}

func moveInListToValues(filter *ast.Value) {
	op := filter.Children.ForName("op")
	if op == nil || op.Kind == ast.Variable || op.Raw != "in" {
		return
	}
	if values := filter.Children.ForName("values"); values != nil && values.Kind != ast.NullValue {
		return
	}
	filter.Children = slices.DeleteFunc(filter.Children, func(child *ast.ChildValue) bool { return child.Name == "values" })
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
	if def.Name == fieldFilterInputName && object["op"] == "in" && object["values"] == nil && object["value"] != nil {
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
