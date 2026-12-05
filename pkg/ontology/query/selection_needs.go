package query

import (
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/atomicobject/rhizome/pkg/ontology/pushdown"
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
	// Check sibling ambiguity: two FieldKindSection fields on the same parent type
	// sharing TypeName without distinct non-empty headings cannot be separated in
	// ontology_nodes alone.
	fieldHeading := strings.TrimSpace(field.SectionHeading)
	for _, sibling := range parentType.Fields {
		if sibling == nil || sibling == field || sibling.Kind != ontoschema.FieldKindSection {
			continue
		}
		if sibling.TypeName != field.TypeName {
			continue
		}
		sibHeading := strings.TrimSpace(sibling.SectionHeading)
		if fieldHeading == "" || sibHeading == "" || fieldHeading == sibHeading {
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

// compileNoteSelectionNeeds analyzes a GraphQL selection set (expanding inline
// and named fragments) plus any residual root filters and sorts to compute the
// minimal noderead.NoteHydrateFields needed to resolve note records.
func (e *executor) compileNoteSelectionNeeds(set ast.SelectionSet, sourceTypes []string, residualFilters []pushdown.FilterInput, residualSort []pushdown.SortInput) *noderead.NoteHydrateFields {
	if e == nil || e.schema == nil {
		return nil
	}
	needs := &noderead.NoteHydrateFields{}
	props := make(map[string]struct{})
	catalog := make(map[string]struct{})
	requireFull := false

	addProp := func(name string) {
		norm := strings.ToLower(strings.TrimSpace(name))
		if norm != "" {
			props[norm] = struct{}{}
		}
	}
	addCatalog := func(name string) {
		norm := strings.ToLower(strings.TrimSpace(name))
		if norm != "" {
			catalog[norm] = struct{}{}
		}
	}
	addAuthoredField := func(schemaField *ontoschema.Field) {
		if schemaField == nil {
			return
		}
		switch schemaField.Kind {
		case ontoschema.FieldKindScalar, ontoschema.FieldKindEnum, ontoschema.FieldKindLink:
			if schemaField.SourcePath != "" {
				addCatalog(schemaField.Name)
				if root := sourcePathRootKey(schemaField.SourcePath); root != "" {
					addProp(root)
				}
				return
			}
			names := ontoschema.FieldSourceNames(schemaField)
			if len(names) == 0 {
				needs.AllProperties = true
				return
			}
			for _, name := range names {
				addProp(name)
			}
		case ontoschema.FieldKindSection:
			if ontoschema.IsSectionSummary(schemaField) {
				addCatalog(schemaField.Name)
			} else {
				needs.NeedTypes = true
			}
		case ontoschema.FieldKindNeighbor, ontoschema.FieldKindReverse:
			needs.NeedTypes = true
		}
	}

	var visit func(ast.SelectionSet, []string, map[string]bool)
	visit = func(selSet ast.SelectionSet, types []string, seenFragments map[string]bool) {
		if requireFull {
			return
		}
		for _, selection := range selSet {
			if requireFull {
				return
			}
			switch current := selection.(type) {
			case *ast.Field:
				switch current.Name {
				case "path", "nodeId", "nodeKind", "score", "content", recordFieldUpdatedAt, recordFieldIssueCount:
					// No note metadata, properties, tags, issues, or catalog fields required.
				case "ref", "__typename", "resolvedType", "neighborhood", "localGraph", "linked", "backlinked", "connected":
					needs.NeedTypes = true
				case "title":
					needs.NeedMetadata = true
					needs.NeedTitleRole = true
					needs.NeedTypes = true
				case "format", "sourceRepresentation", "evidenceRepresentation", "sourceCapabilities":
					needs.NeedMetadata = true
				case "locator":
					needs.NeedMetadata = true
					needs.NeedTypes = true
				case "frontmatter":
					needs.AllProperties = true
				case "tags":
					needs.NeedTags = true
				case "workspace":
					requireFull = true
					return
				default:
					needs.NeedTypes = true
					if len(types) == 0 {
						// Unknown concrete note type: fall back to full hydration for authored fields.
						requireFull = true
						return
					}
					foundAny := false
					for _, typeName := range types {
						if sf := e.noteFieldForTypeName(typeName, current.Name); sf != nil {
							foundAny = true
							addAuthoredField(sf)
						} else if _, isCount := e.relationFieldForCount(typeName, current.Name); isCount {
							foundAny = true
						}
					}
					if !foundAny && e.schema.NoteInterfaceAuthored {
						if iface := e.schema.Interfaces["Note"]; iface != nil {
							if sf := iface.ByName[current.Name]; sf != nil {
								addAuthoredField(sf)
							}
						}
					}
				}
			case *ast.InlineFragment:
				fragmentTypes := types
				if cond := strings.TrimSpace(current.TypeCondition); cond != "" && cond != "Node" && cond != "Note" && cond != "NoteNode" {
					needs.NeedTypes = true
					if cond == "UntypedNote" {
						fragmentTypes = nil
					} else if len(types) == 0 {
						fragmentTypes = e.possibleConcreteTypes(cond)
					} else {
						fragmentTypes = intersectStrings(types, e.possibleConcreteTypes(cond))
					}
				}
				visit(current.SelectionSet, fragmentTypes, seenFragments)
			case *ast.FragmentSpread:
				if seenFragments[current.Name] {
					continue
				}
				fragment := e.fragments.ForName(current.Name)
				if fragment == nil {
					continue
				}
				fragmentTypes := types
				if cond := strings.TrimSpace(fragment.TypeCondition); cond != "" && cond != "Node" && cond != "Note" && cond != "NoteNode" {
					needs.NeedTypes = true
					if cond == "UntypedNote" {
						fragmentTypes = nil
					} else if len(types) == 0 {
						fragmentTypes = e.possibleConcreteTypes(cond)
					} else {
						fragmentTypes = intersectStrings(types, e.possibleConcreteTypes(cond))
					}
				}
				seenFragments[current.Name] = true
				visit(fragment.SelectionSet, fragmentTypes, seenFragments)
				delete(seenFragments, current.Name)
			}
		}
	}

	visit(set, sourceTypes, map[string]bool{})
	if requireFull {
		return nil
	}

	addFilterOrSortField := func(fieldName string) {
		fieldName = strings.TrimSpace(fieldName)
		switch fieldName {
		case "", "path", "notePath", "ref", recordFieldUpdatedAt:
			return
		case "title":
			needs.NeedMetadata = true
			needs.NeedTitleRole = true
			needs.NeedTypes = true
			return
		}
		needs.NeedTypes = true
		if len(sourceTypes) == 0 {
			needs.AllProperties = true
			return
		}
		matched := false
		for _, typeName := range sourceTypes {
			noteType := e.schema.Types[typeName]
			if noteType == nil {
				continue
			}
			sf := rootSchemaField(noteType, fieldName)
			if sf == nil {
				sf = noteType.ByName[fieldName]
			}
			if sf != nil {
				matched = true
				addAuthoredField(sf)
			}
		}
		if !matched {
			needs.AllProperties = true
		}
	}
	for _, filter := range residualFilters {
		addFilterOrSortField(filter.Field)
	}
	for _, spec := range residualSort {
		addFilterOrSortField(spec.Field)
	}

	if !needs.AllProperties && len(props) > 0 {
		needs.OnlyProperties = make([]string, 0, len(props))
		for name := range props {
			needs.OnlyProperties = append(needs.OnlyProperties, name)
		}
		sort.Strings(needs.OnlyProperties)
	}
	if len(catalog) > 0 {
		needs.CatalogFields = make([]string, 0, len(catalog))
		for name := range catalog {
			needs.CatalogFields = append(needs.CatalogFields, name)
		}
		sort.Strings(needs.CatalogFields)
	}
	return needs
}

func (e *executor) noteFieldForTypeName(typeName, fieldName string) *ontoschema.Field {
	if e == nil || e.schema == nil {
		return nil
	}
	if noteType := e.schema.Types[typeName]; noteType != nil {
		if field := noteType.ByName[fieldName]; field != nil {
			return field
		}
	}
	if e.schema.NoteInterfaceAuthored {
		if iface := e.schema.Interfaces["Note"]; iface != nil {
			if field := iface.ByName[fieldName]; field != nil {
				return field
			}
		}
	}
	return nil
}

func sourcePathRootKey(sourcePath string) string {
	sourcePath = strings.TrimSpace(sourcePath)
	if sourcePath == "" {
		return ""
	}
	root, _, _ := strings.Cut(sourcePath, ".")
	return strings.TrimSpace(root)
}

// selectionNeedsNoteAssessments reports whether resolving set on notes of
// sourceTypes reads any note assessment (authored scalar, enum, link, or
// workspace field). Builtin, section, neighbor, reverse, and count fields do
// not consult note assessments.
func (e *executor) selectionNeedsNoteAssessments(set ast.SelectionSet, sourceTypes []string) bool {
	if e == nil || e.schema == nil || len(set) == 0 {
		return false
	}
	var visit func(ast.SelectionSet, []string, map[string]bool) bool
	visit = func(selSet ast.SelectionSet, types []string, seenFragments map[string]bool) bool {
		for _, selection := range selSet {
			switch current := selection.(type) {
			case *ast.Field:
				if current.Name == "workspace" {
					return true
				}
				if noteBuiltinFields[current.Name] || current.Name == recordFieldUpdatedAt || current.Name == recordFieldIssueCount {
					continue
				}
				for _, typeName := range types {
					sf := e.noteFieldForTypeName(typeName, current.Name)
					if sf == nil {
						continue
					}
					switch sf.Kind {
					case ontoschema.FieldKindScalar, ontoschema.FieldKindEnum, ontoschema.FieldKindLink:
						return true
					}
				}
			case *ast.InlineFragment:
				fragmentTypes := types
				if cond := strings.TrimSpace(current.TypeCondition); cond != "" && cond != "Node" && cond != "Note" && cond != "NoteNode" {
					fragmentTypes = intersectStrings(types, e.possibleConcreteTypes(cond))
				}
				if visit(current.SelectionSet, fragmentTypes, seenFragments) {
					return true
				}
			case *ast.FragmentSpread:
				if seenFragments[current.Name] {
					continue
				}
				fragment := e.fragments.ForName(current.Name)
				if fragment == nil {
					continue
				}
				fragmentTypes := types
				if cond := strings.TrimSpace(fragment.TypeCondition); cond != "" && cond != "Node" && cond != "Note" && cond != "NoteNode" {
					fragmentTypes = intersectStrings(types, e.possibleConcreteTypes(cond))
				}
				seenFragments[current.Name] = true
				matched := visit(fragment.SelectionSet, fragmentTypes, seenFragments)
				delete(seenFragments, current.Name)
				if matched {
					return true
				}
			}
		}
		return false
	}
	return visit(set, sourceTypes, map[string]bool{})
}
