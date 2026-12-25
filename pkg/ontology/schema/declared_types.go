package schema

import (
	"slices"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/vektah/gqlparser/v2/ast"
)

// compileDeclaredTypes reads the aliases from def's first @node, whose arguments are args.
func compileDeclaredTypes(def *ast.Definition, args map[string]any, role TypeRole, isDefault bool) ([]string, error) {
	declared, err := verbatimListArg(args["declaredTypes"])
	if err != nil {
		return nil, compileError(def.Position, "invalid_node_declared_types", def.Name, "", "invalid @node declaredTypes: %v", err)
	}
	// Only the first @node is read, so aliases on an extension's @node would be lost.
	for _, extra := range def.Directives.ForNames("node")[1:] {
		if extra.Arguments.ForName("declaredTypes") != nil {
			return nil, compileError(extra.Position, "declared_types_extension", def.Name, "", "declare declaredTypes in the @node where type %q is defined; a second @node on an extension is not read", def.Name)
		}
	}
	if len(declared) > 0 && (role != TypeRoleNote || isDefault) {
		return nil, compileError(def.Position, "declared_type_alias_role", def.Name, "", "@node(declaredTypes:) on %q needs a file-backed type with paths or matches", def.Name)
	}
	return declared, nil
}

// validateDeclaredTypes rejects an alias that is another type's name. Sorted
// names keep the reported conflict the same on every compile.
func validateDeclaredTypes(doc *ast.Schema, schema *Schema, names []string) error {
	for _, name := range names {
		noteType := schema.Types[name]
		if noteType == nil {
			continue
		}
		for _, alias := range noteType.DeclaredTypes {
			for _, other := range names {
				if other != name && schema.Types[other] != nil && strings.EqualFold(alias, other) {
					return compileError(doc.Types[name].Position, "declared_type_alias_conflict", name, "", "@node(declaredTypes:) on %s lists %q, which is the name of type %s", name, alias, other)
				}
			}
		}
	}
	return nil
}

// TypesDeclaredAs lists, sorted, the types whose @node(declaredTypes:) accepts
// the authored type name, ignoring case.
func (s *Schema) TypesDeclaredAs(authored string) []string {
	var out []string
	for name, noteType := range s.Types {
		if noteType != nil && slices.ContainsFunc(noteType.DeclaredTypes, func(alias string) bool {
			return strings.EqualFold(alias, authored)
		}) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// AuthoredTypeName returns the `type:` value a new note should declare: the
// type's own name, or its first alias when the selectors and @admit together
// can only match a note that declares one.
func (t *NoteType) AuthoredTypeName() string {
	for _, name := range append([]string{t.Name}, t.DeclaredTypes...) {
		doc := &Subject{Frontmatter: map[string]any{"type": name}}
		admits := func(matcher *NoteMatcher) bool {
			return couldMatch(matcher.Expression, true, func(input *matchInput) (matches, known bool) {
				return evalMatchInput(input, doc, paths.CaseExact), strings.EqualFold(input.Property, "type")
			})
		}
		if slices.ContainsFunc(t.Matchers, admits) && (t.AdmissionMatchers == nil || slices.ContainsFunc(t.AdmissionMatchers, admits)) {
			return name
		}
	}
	return t.Name
}

// couldMatch reports whether expr can evaluate to want for some note. decide
// answers the terms the caller knows; a term it does not know can go either way.
func couldMatch(expr *matchExpression, want bool, decide func(*matchInput) (matches, known bool)) bool {
	if expr == nil {
		return want
	}
	switch expr.Type {
	case matchExprNot:
		return couldMatch(expr.Left, !want, decide)
	case matchExprAnd, matchExprOr:
		left, right := couldMatch(expr.Left, want, decide), couldMatch(expr.Right, want, decide)
		if (expr.Type == matchExprAnd) == want {
			return left && right
		}
		return left || right
	}
	matches, known := decide(expr.Input)
	return !known || matches == want
}
