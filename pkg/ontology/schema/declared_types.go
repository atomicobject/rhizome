package schema

import (
	"cmp"
	"slices"
	"sort"
	"strings"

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

// RequiredDeclaredType returns the alias a new note must declare because every
// selector, or every @admit expression, tests `type:` for one. It returns ""
// when the type's own name can match.
func (t *NoteType) RequiredDeclaredType() string {
	return cmp.Or(requiredByAll(t.Matchers, t.DeclaredTypes), requiredByAll(t.AdmissionMatchers, t.DeclaredTypes))
}

func requiredByAll(matchers []*NoteMatcher, aliases []string) string {
	required := ""
	for _, matcher := range matchers {
		alias := requiredAlias(matcher.Expression, aliases)
		if alias == "" {
			return ""
		}
		if required == "" {
			required = alias
		}
	}
	return required
}

func requiredAlias(expr *matchExpression, aliases []string) string {
	if expr == nil {
		return ""
	}
	switch expr.Type {
	case matchExprLeaf:
		if expr.Input.Type == matchInputProperty && strings.EqualFold(expr.Input.Property, "type") {
			for _, alias := range aliases {
				if strings.EqualFold(alias, expr.Input.Value) {
					return expr.Input.Value
				}
			}
		}
	case matchExprAnd:
		if alias := requiredAlias(expr.Left, aliases); alias != "" {
			return alias
		}
		return requiredAlias(expr.Right, aliases)
	case matchExprOr:
		if requiredAlias(expr.Right, aliases) != "" {
			return requiredAlias(expr.Left, aliases)
		}
	}
	return ""
}
