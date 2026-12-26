package query

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
	"github.com/vektah/gqlparser/v2/parser"
	"github.com/vektah/gqlparser/v2/validator"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

// Prepare validates Rhizome's intentionally small query subset before
// execution.
// Docs: [[ontology-graphql-query-contract]] is the
// contract for rejected forms, root bounds, and semantic-use detection.
func Prepare(execSchema *ExecutableSchema, raw string) (*PreparedQuery, []Error) {
	return PrepareWithVariables(execSchema, raw, nil)
}

type PrepareOptions struct {
	Variables     map[string]any
	OperationName string
}

// PrepareWithVariables validates a read-only query plus its JSON-supplied
// variables before execution.
// Docs: [[ontology-graphql-query-contract#^spec-0042-variables]] requires
// variable coercion before root-bound validation so reusable recipes can bind
// inputs without rewriting query text.
func PrepareWithVariables(execSchema *ExecutableSchema, raw string, variables map[string]any) (*PreparedQuery, []Error) {
	return PrepareWithOptions(execSchema, raw, PrepareOptions{Variables: variables})
}

func PrepareWithOptions(execSchema *ExecutableSchema, raw string, opts PrepareOptions) (*PreparedQuery, []Error) {
	raw = strings.TrimSpace(raw)
	if execSchema == nil || execSchema.Schema == nil {
		return nil, []Error{{Message: "executable schema is required"}}
	}
	if raw == "" {
		return nil, []Error{{Message: "query is required"}}
	}

	doc, err := parser.ParseQuery(&ast.Source{Input: raw})
	if err != nil {
		gqlErr := &gqlerror.Error{}
		if errors.As(err, &gqlErr) {
			return nil, gqlErrors(gqlerror.List{gqlErr})
		}
		return nil, gqlErrors(gqlerror.List{gqlerror.Wrap(err)})
	}
	coerceInputValues(execSchema.Schema, doc)
	errs := validator.ValidateWithRules(execSchema.Schema, doc, nil)
	if len(errs) > 0 {
		return nil, describeInputs(execSchema, gqlErrors(errs))
	}
	if strings.TrimSpace(opts.OperationName) == "" && len(doc.Operations) != 1 {
		return nil, []Error{{Message: "exactly one query operation is required"}}
	}
	op := doc.Operations.ForName(opts.OperationName)
	if op == nil {
		if strings.TrimSpace(opts.OperationName) != "" {
			return nil, []Error{{Message: fmt.Sprintf("operation %q not found", opts.OperationName)}}
		}
		return nil, []Error{{Message: "exactly one query operation is required"}}
	}
	if op.Operation != ast.Query {
		return nil, []Error{{Message: "only query operations are supported"}}
	}
	if len(op.Directives) > 0 {
		return nil, []Error{{Message: "query directives are not supported"}}
	}
	coercedVariables, err := validator.VariableValues(execSchema.Schema, op, coerceVariables(execSchema.Schema, op, opts.Variables))
	if err != nil {
		return nil, []Error{{Message: err.Error()}}
	}

	if onlyIntrospectionRoots(op.SelectionSet, doc.Fragments) {
		mergeOperation(doc, op)
		return &PreparedQuery{
			Raw:           raw,
			Document:      doc,
			Operation:     op,
			Variables:     coercedVariables,
			Introspection: true,
			schema:        execSchema.Schema,
		}, nil
	}
	usesSemantic := false
	usesSearch := false
	usesLexical := false
	if errs := validateSelectionSet(execSchema, op.SelectionSet, doc.Fragments, true, &usesSemantic, &usesSearch, &usesLexical, coercedVariables); len(errs) > 0 {
		return nil, errs
	}
	mergeOperation(doc, op)

	return &PreparedQuery{
		Raw:          raw,
		Document:     doc,
		Operation:    op,
		Variables:    coercedVariables,
		UsesSemantic: usesSemantic,
		UsesSearch:   usesSearch,
		UsesLexical:  usesLexical,
		schema:       execSchema.Schema,
		rootTypes:    execSchema.RootTypes,
	}, nil
}

func validateSelectionSet(execSchema *ExecutableSchema, set ast.SelectionSet, fragments ast.FragmentDefinitionList, root bool, usesSemantic *bool, usesSearch *bool, usesLexical *bool, variables map[string]any) []Error {
	var errs []Error
	for _, selection := range set {
		switch current := selection.(type) {
		case *ast.Field:
			if len(current.Directives) > 0 {
				errs = append(errs, Error{Message: fmt.Sprintf("directives are not supported on field %q", current.Name)})
				continue
			}
			if root && !strings.HasPrefix(current.Name, "__") {
				if current.Name != "node" && current.Name != "nodes" && current.Name != "note" && current.Name != "notes" && current.Name != "search" && current.Name != "validation" && current.Name != "groupCounts" && current.Name != "similarNodes" && current.Name != "resolve" && execSchema.RootTypes[current.Name] == "" && execSchema.RuntimeRoots[current.Name] == "" {
					errs = append(errs, Error{Message: fmt.Sprintf("unsupported root field %q", current.Name)})
					continue
				}
				switch current.Name {
				case "node":
					args := current.ArgumentMap(variables)
					if args["ref"] == nil {
						errs = append(errs, Error{Message: "node(...) requires ref"})
					}
				case "nodes":
					args := current.ArgumentMap(variables)
					if args["refs"] == nil {
						errs = append(errs, Error{Message: "nodes(...) requires refs"})
					}
					errs = append(errs, validateFirstLimit("nodes", args, nestedFieldFirstMax)...)
				case "resolve":
					args := current.ArgumentMap(variables)
					if strings.TrimSpace(stringArg(args["ref"])) == "" {
						errs = append(errs, Error{Message: "resolve(...) requires ref"})
					}
				case "note":
					args := current.ArgumentMap(variables)
					pathArg := strings.TrimSpace(stringArg(args["path"]))
					refArg := args["ref"]
					modeCount := 0
					if pathArg != "" {
						modeCount++
					}
					if refArg != nil {
						modeCount++
					}
					if modeCount == 0 {
						errs = append(errs, Error{Message: "note(...) requires path or ref"})
					}
					if modeCount > 1 {
						errs = append(errs, Error{Message: "note(...) accepts at most one of path or ref"})
					}
				case "notes":
					args := current.ArgumentMap(variables)
					errs = append(errs, validateNotesRootArgs("notes", args, usesSemantic)...)
					errs = append(errs, validateFirstLimit("notes", args, publicRootFirstMax)...)
				case "search":
					args := current.ArgumentMap(variables)
					if len(semanticArgList(args["query"])) == 0 {
						errs = append(errs, Error{Message: "search(...) requires query"})
					}
					*usesSearch = true
					errs = append(errs, validateFirstLimit("search", args, nestedFieldFirstMax)...)
				case "validation":
					break
				case "groupCounts":
					errs = append(errs, validateFirstLimit("groupCounts", current.ArgumentMap(variables), groupCountsFirstMax)...)
				case "similarNodes":
					errs = append(errs, validateFirstLimit("similarNodes", current.ArgumentMap(variables), similarNodesFirstMax)...)
				default:
					if execSchema.RuntimeRoots[current.Name] != "" {
						break
					}
					args := current.ArgumentMap(variables)
					errs = append(errs, validateFirstLimit(current.Name, args, publicRootFirstMax)...)
					errs = append(errs, validateTypedRootOffset(current.Name, args)...)
					if !fieldAcceptsAnyArg(current, "path", "find", "property", "semantic", "text") {
						break
					}
					pathArg := strings.TrimSpace(stringArg(args["path"]))
					findArg := strings.TrimSpace(stringArg(args["find"]))
					semanticArgs := semanticArgList(args["semantic"])
					propertyArg := args["property"]
					modeCount := 0
					if pathArg != "" {
						modeCount++
					}
					if findArg != "" {
						modeCount++
					}
					if propertyArg != nil {
						modeCount++
					}
					if len(semanticArgs) > 0 {
						modeCount++
						*usesSemantic = true
					}
					if textArg, ok := args["text"]; ok && textArg != nil {
						modeCount++
						*usesLexical = true
						if strings.TrimSpace(stringArg(textArg)) == "" {
							errs = append(errs, Error{Message: fmt.Sprintf("%s(...) text must contain at least one word", current.Name)})
						}
					}
					if modeCount > 1 {
						errs = append(errs, Error{Message: fmt.Sprintf("%s(...) accepts at most one of path, find, property, semantic, or text", current.Name)})
					}
					if modeCount == 0 {
						if execSchema.RootTypes[current.Name] != "" {
							break
						}
						errs = append(errs, Error{Message: fmt.Sprintf("%s(...) requires at least one of path, find, property, or semantic", current.Name)})
					}
				}
			}
			if current.Definition != nil && current.ObjectDefinition != nil && current.ObjectDefinition.Name == "NodeWorkspaceProjection" && current.Name == "sourceLinks" {
				errs = append(errs, validateTypedRootOffset("sourceLinks", current.ArgumentMap(variables))...)
			}
			if childErrs := validateSelectionSet(execSchema, current.SelectionSet, fragments, false, usesSemantic, usesSearch, usesLexical, variables); len(childErrs) > 0 {
				errs = append(errs, childErrs...)
			}
		case *ast.InlineFragment:
			if len(current.Directives) > 0 {
				errs = append(errs, Error{Message: "inline fragment directives are not supported"})
				continue
			}
			if childErrs := validateSelectionSet(execSchema, current.SelectionSet, fragments, root, usesSemantic, usesSearch, usesLexical, variables); len(childErrs) > 0 {
				errs = append(errs, childErrs...)
			}
		case *ast.FragmentSpread:
			if len(current.Directives) > 0 {
				errs = append(errs, Error{Message: "fragment spread directives are not supported"})
				continue
			}
			fragment := fragments.ForName(current.Name)
			if fragment == nil {
				errs = append(errs, Error{Message: fmt.Sprintf("fragment %q not found", current.Name)})
				continue
			}
			if childErrs := validateSelectionSet(execSchema, fragment.SelectionSet, fragments, root, usesSemantic, usesSearch, usesLexical, variables); len(childErrs) > 0 {
				errs = append(errs, childErrs...)
			}
		default:
			errs = append(errs, Error{Message: "unsupported selection in query"})
		}
	}
	return errs
}

func fieldAcceptsAnyArg(field *ast.Field, names ...string) bool {
	if field == nil || field.Definition == nil {
		return false
	}
	for _, name := range names {
		if field.Definition.Arguments.ForName(name) != nil {
			return true
		}
	}
	return false
}

func validateNotesRootArgs(rootName string, args map[string]any, usesSemantic *bool) []Error {
	typeArg := strings.TrimSpace(stringArg(args["type"]))
	findArg := strings.TrimSpace(stringArg(args["find"]))
	semanticArgs := semanticArgList(args["semantic"])
	propertyArg := args["property"]
	modeCount := 0
	if findArg != "" {
		modeCount++
	}
	if propertyArg != nil {
		modeCount++
	}
	if len(semanticArgs) > 0 {
		modeCount++
		*usesSemantic = true
	}
	var errs []Error
	if modeCount > 1 {
		errs = append(errs, Error{Message: fmt.Sprintf("%s(...) accepts at most one of find, property, or semantic", rootName)})
	}
	if modeCount == 0 && typeArg == "" {
		errs = append(errs, Error{Message: fmt.Sprintf("%s(...) requires at least one of type, find, property, or semantic", rootName)})
	}
	return errs
}

func validateFirstLimit(rootName string, args map[string]any, max int) []Error {
	raw, ok := args["first"]
	if !ok || raw == nil {
		return nil
	}
	value, ok := intArg(raw)
	if !ok {
		return nil
	}
	if value > max {
		return []Error{{Message: fmt.Sprintf("%s(...) first must be <= %d", rootName, max)}}
	}
	if value <= 0 {
		return []Error{{Message: fmt.Sprintf("%s(...) first must be > 0", rootName)}}
	}
	return nil
}

func validateTypedRootOffset(rootName string, args map[string]any) []Error {
	raw, ok := args["offset"]
	if !ok || raw == nil {
		return nil
	}
	value, ok := intArg(raw)
	if !ok || value < 0 {
		return []Error{{Message: fmt.Sprintf("%s(...) offset must be >= 0", rootName)}}
	}
	return nil
}

func intArg(raw any) (int, bool) {
	switch value := raw.(type) {
	case int:
		return value, true
	case int64:
		return int(value), true
	case float64:
		return int(value), true
	default:
		return 0, false
	}
}

// onlyIntrospectionRoots reports an operation that needs no index: every root is
// __schema, __type, or __typename.
func onlyIntrospectionRoots(set ast.SelectionSet, fragments ast.FragmentDefinitionList) bool {
	for _, selection := range set {
		switch current := selection.(type) {
		case *ast.Field:
			if !strings.HasPrefix(current.Name, "__") {
				return false
			}
		case *ast.InlineFragment:
			if !onlyIntrospectionRoots(current.SelectionSet, fragments) {
				return false
			}
		case *ast.FragmentSpread:
			if fragment := fragments.ForName(current.Name); fragment == nil || !onlyIntrospectionRoots(fragment.SelectionSet, fragments) {
				return false
			}
		}
	}
	return true
}

func gqlErrors(errs gqlerror.List) []Error {
	out := make([]Error, 0, len(errs))
	for _, err := range errs {
		out = append(out, Error{Message: err.Error()})
	}
	return out
}

var (
	inputTypeInError    = regexp.MustCompile(`type "(\w+)`)
	unknownFieldName    = regexp.MustCompile(`Cannot query field "(\w+)" on type "(\w+)"`)
	unknownArgumentName = regexp.MustCompile(`^input:\d+:\d+: Unknown argument "\w+" on field "(\w+)\.(\w+)"`)
)

// describeInputs ends an error about an argument or an input object with what
// the schema takes there, once per input, so the next query need not guess. A
// field asked for by the key its note stores it under names the field to query.
func describeInputs(execSchema *ExecutableSchema, errs []Error) []Error {
	schema := execSchema.Schema
	seen := map[string]bool{}
	for i, err := range errs {
		if match := unknownFieldName.FindStringSubmatch(err.Message); match != nil {
			if name := fieldStoredAs(execSchema.sourceSchema, match[2], match[1]); name != "" {
				errs[i].Message += fmt.Sprintf(" Notes store it as %q; query it as %q.", match[1], name)
			}
			continue
		}
		var about, names string
		if match := unknownArgumentName.FindStringSubmatch(err.Message); match != nil {
			if field := schema.Types[match[1]].Fields.ForName(match[2]); field != nil {
				arguments := make([]string, len(field.Arguments))
				for i, argument := range field.Arguments {
					arguments[i] = argument.Name
				}
				about, names = match[2], strings.Join(arguments, ", ")
			}
		} else if match := inputTypeInError.FindStringSubmatch(err.Message); match != nil {
			if def := schema.Types[match[1]]; def != nil && def.Kind == ast.InputObject {
				fields := make([]string, len(def.Fields))
				for i, field := range def.Fields {
					fields[i] = field.Name + ": " + field.Type.String()
				}
				about, names = def.Name, "{"+strings.Join(fields, ", ")+"}"
			}
		}
		if names != "" && !seen[about] {
			seen[about] = true
			errs[i].Message += " " + about + " takes " + names + "."
		}
	}
	return errs
}

// fieldStoredAs names the field of a type whose value notes keep under key.
func fieldStoredAs(schema *ontoschema.Schema, typeName, key string) string {
	if schema == nil || schema.Types[typeName] == nil {
		return ""
	}
	for _, field := range schema.Types[typeName].Fields {
		if field.Source == key || slices.Contains(field.SourceAliases, key) {
			return field.Name
		}
	}
	return ""
}

func stringArg(v any) string {
	s, _ := v.(string)
	return s
}

func semanticArgList(v any) []string {
	switch value := v.(type) {
	case nil:
		return nil
	case string:
		value = strings.TrimSpace(value)
		if value == "" {
			return nil
		}
		return []string{value}
	case []any:
		out := make([]string, 0, len(value))
		for _, item := range value {
			if s := strings.TrimSpace(stringArg(item)); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		out := make([]string, 0, len(value))
		for _, item := range value {
			if s := strings.TrimSpace(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}
