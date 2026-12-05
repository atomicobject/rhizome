package query

import (
	"strings"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/vektah/gqlparser/v2/ast"
)

// SectionSelectionReadsIndexOnly reports whether a GraphQL FieldKindSection
// selection on parent can be resolved purely from the SQLite catalog and
// ontology edge index without opening or projecting the source note from disk.
func SectionSelectionReadsIndexOnly(schema *ontoschema.Schema, doc *ast.QueryDocument, parent *ast.Definition, field *ast.Field) bool {
	if schema == nil || field == nil {
		return false
	}
	var fragments ast.FragmentDefinitionList
	if doc != nil {
		fragments = doc.Fragments
	}
	parentName := ""
	if parent != nil {
		parentName = strings.TrimSpace(parent.Name)
	}
	if parentName == "" && field.ObjectDefinition != nil {
		parentName = strings.TrimSpace(field.ObjectDefinition.Name)
	}
	if parentName == "" {
		return false
	}
	return sectionFieldReadsIndexOnlyForType(schema, fragments, parentName, field, map[string]bool{})
}

func (e *executor) sectionFieldReadsIndexOnly(parentTypeName string, field *ast.Field) bool {
	if e == nil || e.schema == nil || field == nil {
		return false
	}
	return sectionFieldReadsIndexOnlyForType(e.schema, e.fragments, parentTypeName, field, map[string]bool{})
}

func sectionFieldReadsIndexOnlyForType(schema *ontoschema.Schema, fragments ast.FragmentDefinitionList, parentTypeName string, field *ast.Field, visitedTypes map[string]bool) bool {
	if schema == nil || field == nil {
		return false
	}
	parentTypes := concreteTypesForParent(schema, parentTypeName)
	if len(parentTypes) == 0 {
		return false
	}
	matchedAny := false
	for _, parentType := range parentTypes {
		schemaField := parentType.ByName[field.Name]
		if schemaField == nil {
			continue
		}
		matchedAny = true
		if !sectionSchemaFieldIndexEligible(schema, parentType, schemaField) {
			return false
		}
		sectionType := schema.Types[schemaField.TypeName]
		if sectionType == nil || sectionType.Record != nil {
			return false
		}
		key := parentType.Name + "." + schemaField.Name
		if visitedTypes[key] {
			return false
		}
		visitedTypes[key] = true
		ok := sectionSelectionSetReadsIndexOnly(schema, fragments, sectionType, field.SelectionSet, map[string]bool{}, visitedTypes)
		delete(visitedTypes, key)
		if !ok {
			return false
		}
	}
	return matchedAny
}

func concreteTypesForParent(schema *ontoschema.Schema, parentTypeName string) []*ontoschema.NoteType {
	parentTypeName = strings.TrimSpace(parentTypeName)
	if schema == nil || parentTypeName == "" {
		return nil
	}
	if typ := schema.Types[parentTypeName]; typ != nil {
		return []*ontoschema.NoteType{typ}
	}
	if schema.Interfaces[parentTypeName] != nil {
		var out []*ontoschema.NoteType
		for _, typ := range schema.Types {
			if typ != nil && ontoschema.TypeMatchesOrImplements(schema, typ.Name, parentTypeName) {
				out = append(out, typ)
			}
		}
		return out
	}
	return nil
}

func sectionSchemaFieldIndexEligible(schema *ontoschema.Schema, parentType *ontoschema.NoteType, field *ontoschema.Field) bool {
	if schema == nil || parentType == nil || field == nil {
		return false
	}
	if field.Kind != ontoschema.FieldKindSection || field.Record != nil {
		return false
	}
	if field.EmbeddedSourceShape != "" && field.EmbeddedSourceShape != ontoschema.EmbeddedSourceShapeSection {
		return false
	}
	sectionType := schema.Types[field.TypeName]
	if sectionType == nil || sectionType.Record != nil {
		return false
	}
	// Check sibling ambiguity:
	// 1. Two FieldKindSection fields on the same parent sharing TypeName without
	//    distinct non-empty headings cannot be separated in ontology_nodes alone.
	// 2. Two FieldKindSection fields on the same parent whose level/heading
	//    selectors overlap can bind the same heading to different types, while
	//    ontology_nodes stores only one binding per heading.
	fieldHeading := strings.TrimSpace(field.SectionHeading)
	for _, sibling := range parentType.Fields {
		if sibling == nil || sibling == field || sibling.Kind != ontoschema.FieldKindSection {
			continue
		}
		sibHeading := strings.TrimSpace(sibling.SectionHeading)
		if sibling.TypeName == field.TypeName {
			if fieldHeading == "" || sibHeading == "" || strings.EqualFold(fieldHeading, sibHeading) {
				return false
			}
			continue
		}
		if (field.SectionLevel == "" || sibling.SectionLevel == "" || field.SectionLevel == sibling.SectionLevel) &&
			(fieldHeading == "" || sibHeading == "" || strings.EqualFold(fieldHeading, sibHeading)) {
			return false
		}
	}
	// Check descendant ambiguity: if another section field reachable under this
	// parent or section type produces the same TypeName without a distinct heading,
	// byte-range/note-path matching could conflate nested levels.
	if hasAmbiguousDescendantSectionType(schema, parentType, field, map[string]bool{}) {
		return false
	}
	return true
}

func hasAmbiguousDescendantSectionType(schema *ontoschema.Schema, rootParent *ontoschema.NoteType, targetField *ontoschema.Field, seen map[string]bool) bool {
	targetHeading := strings.TrimSpace(targetField.SectionHeading)
	var walk func(typ *ontoschema.NoteType, depth int) bool
	walk = func(typ *ontoschema.NoteType, depth int) bool {
		if typ == nil || seen[typ.Name] {
			return false
		}
		seen[typ.Name] = true
		for _, f := range typ.Fields {
			if f == nil || f.Kind != ontoschema.FieldKindSection {
				continue
			}
			if depth > 0 && f.TypeName == targetField.TypeName {
				h := strings.TrimSpace(f.SectionHeading)
				if targetHeading == "" || h == "" || targetHeading == h {
					return true
				}
			}
			if child := schema.Types[f.TypeName]; child != nil {
				if walk(child, depth+1) {
					return true
				}
			}
		}
		return false
	}
	return walk(rootParent, 0)
}

func sectionSelectionSetReadsIndexOnly(schema *ontoschema.Schema, fragments ast.FragmentDefinitionList, sectionType *ontoschema.NoteType, set ast.SelectionSet, seenFragments map[string]bool, visitedTypes map[string]bool) bool {
	for _, selection := range set {
		switch current := selection.(type) {
		case *ast.Field:
			if !sectionChildFieldReadsIndexOnly(schema, fragments, sectionType, current, visitedTypes) {
				return false
			}
		case *ast.InlineFragment:
			cond := strings.TrimSpace(current.TypeCondition)
			if cond != "" && !sectionTypeMatchesCondition(schema, sectionType, cond) {
				continue
			}
			if !sectionSelectionSetReadsIndexOnly(schema, fragments, sectionType, current.SelectionSet, seenFragments, visitedTypes) {
				return false
			}
		case *ast.FragmentSpread:
			if seenFragments[current.Name] {
				continue
			}
			fragment := fragments.ForName(current.Name)
			if fragment == nil {
				return false
			}
			cond := strings.TrimSpace(fragment.TypeCondition)
			if cond != "" && !sectionTypeMatchesCondition(schema, sectionType, cond) {
				continue
			}
			seenFragments[current.Name] = true
			ok := sectionSelectionSetReadsIndexOnly(schema, fragments, sectionType, fragment.SelectionSet, seenFragments, visitedTypes)
			delete(seenFragments, current.Name)
			if !ok {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func sectionTypeMatchesCondition(schema *ontoschema.Schema, sectionType *ontoschema.NoteType, cond string) bool {
	if sectionType == nil {
		return false
	}
	switch cond {
	case "", "Node":
		return true
	case "Section":
		return sectionType.Record == nil
	case "EmbeddedNode":
		return sectionType.Role == ontoschema.TypeRoleEmbeddedNode
	case "UntypedSection":
		return false
	default:
		return ontoschema.TypeMatchesOrImplements(schema, sectionType.Name, cond)
	}
}

func sectionChildFieldReadsIndexOnly(schema *ontoschema.Schema, fragments ast.FragmentDefinitionList, sectionType *ontoschema.NoteType, field *ast.Field, visitedTypes map[string]bool) bool {
	if sectionType == nil || field == nil {
		return false
	}
	// On section nodes, authored fields precede built-in fields.
	if sf := sectionType.ByName[field.Name]; sf != nil {
		switch sf.Kind {
		case ontoschema.FieldKindScalar, ontoschema.FieldKindEnum, ontoschema.FieldKindLink:
			if sf.Record != nil {
				return false
			}
			_, ok := ontoschema.FieldQueryCapabilityForField(schema, sf)
			return ok
		case ontoschema.FieldKindNeighbor:
			return sf.Scope != ontoschema.NeighborScopeSubtree || sf.Direction == ontoschema.NeighborDirectionOutbound
		case ontoschema.FieldKindSection:
			return sectionFieldReadsIndexOnlyForType(schema, fragments, sectionType.Name, field, visitedTypes)
		default:
			return false
		}
	}
	switch field.Name {
	case "__typename", "id", "nodeId", "nodeKind", "notePath", "path", "ref", "resolvedType", "title", recordFieldUpdatedAt, recordFieldIssueCount:
		return true
	default:
		return false
	}
}

// OperationUsesValidation reports whether a prepared GraphQL query selects the
// validation root or any issueCount field (which read the published validation
// snapshot rather than the content/graph index alone).
func OperationUsesValidation(prepared *PreparedQuery) bool {
	if prepared == nil || prepared.Introspection || prepared.Operation == nil {
		return false
	}
	uses := false
	var walk func(set ast.SelectionSet, root bool, seen map[string]bool)
	walk = func(set ast.SelectionSet, root bool, seen map[string]bool) {
		for _, sel := range set {
			if uses {
				return
			}
			switch current := sel.(type) {
			case *ast.Field:
				if (root && current.Name == "validation") || current.Name == recordFieldIssueCount {
					uses = true
					return
				}
				if len(current.SelectionSet) > 0 {
					walk(current.SelectionSet, false, seen)
				}
			case *ast.InlineFragment:
				walk(current.SelectionSet, root, seen)
			case *ast.FragmentSpread:
				if seen[current.Name] {
					continue
				}
				if prepared.Document == nil {
					continue
				}
				frag := prepared.Document.Fragments.ForName(current.Name)
				if frag == nil {
					continue
				}
				seen[current.Name] = true
				walk(frag.SelectionSet, root, seen)
				delete(seen, current.Name)
			}
		}
	}
	walk(prepared.Operation.SelectionSet, true, map[string]bool{})
	return uses
}
