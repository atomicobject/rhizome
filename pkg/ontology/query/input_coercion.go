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
func coerceInputValues(execSchema *ExecutableSchema, doc *ast.QueryDocument, variables map[string]any) {
	for _, op := range doc.Operations {
		renameStoredFields(execSchema, execSchema.Schema.Query, op.SelectionSet)
	}
	for _, fragment := range doc.Fragments {
		renameStoredFields(execSchema, execSchema.Schema.Types[fragment.TypeCondition], fragment.SelectionSet)
	}
	events := &validator.Events{}
	events.OnValue(func(_ *validator.Walker, value *ast.Value) {
		if value.Kind == ast.EnumValue {
			value.Raw = enumName(value.Definition, value.Raw)
		}
		if value.Kind == ast.ObjectValue && value.Definition != nil && value.Definition.Name == fieldFilterInputName {
			moveInListToValues(value, variables)
		}
		if value.ExpectedType != nil && value.ExpectedType.Elem != nil {
			wrapSingleValue(value)
		}
	})
	validator.Walk(execSchema.Schema, doc, events)
}

// renameStoredFields renames a field before the fields under it, because its
// real name is what says their type.
func renameStoredFields(execSchema *ExecutableSchema, parent *ast.Definition, selections ast.SelectionSet) {
	if parent == nil {
		return
	}
	for _, selection := range selections {
		switch selection := selection.(type) {
		case *ast.Field:
			field := parent.Fields.ForName(selection.Name)
			if field == nil {
				if name := fieldStoredAs(execSchema.sourceSchema, parent.Name, selection.Name); name != "" {
					selection.Name = name
					field = parent.Fields.ForName(name)
				}
			}
			if field != nil {
				renameStoredFields(execSchema, execSchema.Schema.Types[field.Type.Name()], selection.SelectionSet)
			}
		case *ast.InlineFragment:
			on := parent
			if selection.TypeCondition != "" {
				on = execSchema.Schema.Types[selection.TypeCondition]
			}
			renameStoredFields(execSchema, on, selection.SelectionSet)
		}
	}
}

// enumName spells an enum value as its type declares it.
func enumName(def *ast.Definition, raw string) string {
	if def == nil || def.Kind != ast.Enum || def.EnumValues.ForName(raw) != nil {
		return raw
	}
	for _, value := range def.EnumValues {
		if strings.EqualFold(value.Name, raw) {
			return value.Name
		}
	}
	return raw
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

func moveInListToValues(filter *ast.Value, variables map[string]any) {
	op := filter.Children.ForName("op")
	if op == nil {
		return
	}
	name := op.Raw
	if op.Kind == ast.Variable {
		given, ok := variables[op.Raw]
		if !ok && op.VariableDefinition != nil && op.VariableDefinition.DefaultValue != nil {
			given = op.VariableDefinition.DefaultValue.Raw
		}
		name, _ = given.(string)
	}
	if !strings.EqualFold(name, "in") {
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
	def := schema.Types[typ.NamedType]
	if text, ok := value.(string); ok {
		return enumName(def, text)
	}
	object, ok := value.(map[string]any)
	if !ok || def == nil || def.Kind != ast.InputObject {
		return value
	}
	object = maps.Clone(object)
	if op, _ := object["op"].(string); def.Name == fieldFilterInputName && strings.EqualFold(op, "in") && object["values"] == nil && object["value"] != nil {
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
