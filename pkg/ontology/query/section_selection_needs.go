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
	return sectionFieldReadsIndexOnlyForType(schema, fragments, nil, parentName, field, map[string]bool{})
}

func (e *executor) sectionFieldReadsIndexOnly(parentTypeName string, field *ast.Field) bool {
	if e == nil || e.schema == nil || field == nil {
		return false
	}
	return sectionFieldReadsIndexOnlyForType(e.schema, e.fragments, nil, parentTypeName, field, map[string]bool{})
}

func sectionFieldReadsIndexOnlyForType(schema *ontoschema.Schema, fragments ast.FragmentDefinitionList, rootNoteType *ontoschema.NoteType, parentTypeName string, field *ast.Field, visitedTypes map[string]bool) bool {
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
		if !sectionSchemaFieldIndexEligible(schema, rootNoteType, parentType, schemaField) {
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
		nextRoot := rootNoteType
		if nextRoot == nil && parentType.Role == ontoschema.TypeRoleNote {
			nextRoot = parentType
		}
		visitedTypes[key] = true
		ok := sectionSelectionSetReadsIndexOnly(schema, fragments, nextRoot, sectionType, field.SelectionSet, map[string]bool{}, visitedTypes)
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

func sectionSchemaFieldIndexEligible(schema *ontoschema.Schema, rootNoteType *ontoschema.NoteType, parentType *ontoschema.NoteType, field *ontoschema.Field) bool {
	if schema == nil || parentType == nil || field == nil {
		return false
	}
	if field.Kind != ontoschema.FieldKindSection || field.Record != nil {
		return false
	}
	if !indexedSectionShape(field.EmbeddedSourceShape) {
		return false
	}
	sectionType := schema.Types[field.TypeName]
	if sectionType == nil || sectionType.Record != nil {
		return false
	}
	// Item instances can nest (note-level matching includes nested items) and
	// item projections have no heading children, so byte containment inside an
	// item parent can return rows projection never would.
	if typeBoundAsItem(schema, parentType) {
		return false
	}
	if isItemShape(field.EmbeddedSourceShape) {
		// The catalog stores neither markers nor parent links for item rows, so
		// rows are matched by type and byte range. That equals the projected
		// direct children only when no other binding can type an item span.
		if sectionType.Role != ontoschema.TypeRoleEmbeddedNode || parentType.Record != nil || globalSourceMayTypeItems(schema, field) {
			return false
		}
	}
	// Determine which root note type(s) own this section binding when
	// indexNestedSectionTypes materializes ontology_nodes.
	items := isItemShape(field.EmbeddedSourceShape)
	if items {
		// Nested execution re-checks without a root, so admission must check
		// every owning note type too or the cache and execution disagree.
		rootNoteType = nil
	}
	roots := sectionAmbiguityRoots(schema, rootNoteType, parentType, items)
	for _, root := range roots {
		if sectionFieldHasAmbiguousBindingUnderRoot(schema, root, parentType, field, items) {
			return false
		}
	}
	return true
}

func isItemShape(shape ontoschema.EmbeddedSourceShape) bool {
	return shape == ontoschema.EmbeddedSourceShapeListItem || shape == ontoschema.EmbeddedSourceShapeCheckboxItem
}

func indexedSectionShape(shape ontoschema.EmbeddedSourceShape) bool {
	return shape == "" || shape == ontoschema.EmbeddedSourceShapeSection || isItemShape(shape)
}

// typeBoundAsItem reports whether typ can type item spans, through a
// type-level item @source or as the target of an item-shaped field.
func typeBoundAsItem(schema *ontoschema.Schema, typ *ontoschema.NoteType) bool {
	if typ == nil {
		return false
	}
	if isItemShape(typ.SourceShape) {
		return true
	}
	for _, owner := range schema.Types {
		if owner == nil {
			continue
		}
		for _, f := range owner.Fields {
			if f != nil && f.Kind == ontoschema.FieldKindSection && f.TypeName == typ.Name && isItemShape(f.EmbeddedSourceShape) {
				return true
			}
		}
	}
	return false
}

// globalSourceMayTypeItems reports whether a type-level @source could type
// spans outside field bindings: by being the field's type, or through an item
// field (overwriting a span of the same shape or adding rows of the same type).
func globalSourceMayTypeItems(schema *ontoschema.Schema, field *ontoschema.Field) bool {
	for _, typ := range schema.Types {
		if typ == nil || !isItemShape(typ.SourceShape) {
			continue
		}
		if typ.Name == field.TypeName {
			return true
		}
		bindings, hasCycle := collectSectionBindingsForRoot(schema, typ, true)
		if hasCycle {
			return true
		}
		for _, entry := range bindings {
			if isItemShape(entry.field.EmbeddedSourceShape) && (entry.field.EmbeddedSourceShape == field.EmbeddedSourceShape || entry.field.TypeName == field.TypeName) {
				return true
			}
		}
	}
	return false
}

type sectionBindingEntry struct {
	owner *ontoschema.NoteType
	field *ontoschema.Field
	path  []*ontoschema.Field
}

func sectionAmbiguityRoots(schema *ontoschema.Schema, rootNoteType *ontoschema.NoteType, parentType *ontoschema.NoteType, items bool) []*ontoschema.NoteType {
	if rootNoteType != nil {
		return []*ontoschema.NoteType{rootNoteType}
	}
	if parentType.Role == ontoschema.TypeRoleNote {
		return []*ontoschema.NoteType{parentType}
	}
	var owners []*ontoschema.NoteType
	for _, typ := range schema.Types {
		if typ == nil || typ.Role != ontoschema.TypeRoleNote {
			continue
		}
		bindings, hasCycle := collectSectionBindingsForRoot(schema, typ, items)
		if hasCycle {
			owners = append(owners, typ)
			continue
		}
		for _, entry := range bindings {
			if entry.owner == parentType {
				owners = append(owners, typ)
				break
			}
		}
	}
	if len(owners) == 0 {
		return []*ontoschema.NoteType{parentType}
	}
	return owners
}

// collectSectionBindingsForRoot walks heading-section bindings under root, and
// item bindings too when items is set, so item targets see other item bindings
// as collisions. Heading targets keep the heading-only walk, so a recursive
// item type cannot turn their analysis into a cycle.
func collectSectionBindingsForRoot(schema *ontoschema.Schema, root *ontoschema.NoteType, items bool) ([]sectionBindingEntry, bool) {
	if schema == nil || root == nil {
		return nil, false
	}
	var out []sectionBindingEntry
	hasCycle := false
	active := map[string]bool{root.Name: true}
	var walk func(typ *ontoschema.NoteType, path []*ontoschema.Field)
	walk = func(typ *ontoschema.NoteType, path []*ontoschema.Field) {
		for _, f := range typ.Fields {
			if f == nil || f.Kind != ontoschema.FieldKindSection || f.Record != nil {
				continue
			}
			if f.EmbeddedSourceShape != "" && f.EmbeddedSourceShape != ontoschema.EmbeddedSourceShapeSection && !(items && isItemShape(f.EmbeddedSourceShape)) {
				continue
			}
			nextPath := make([]*ontoschema.Field, len(path)+1)
			copy(nextPath, path)
			nextPath[len(path)] = f
			out = append(out, sectionBindingEntry{owner: typ, field: f, path: nextPath})
			child := schema.Types[f.TypeName]
			if child == nil || child.Record != nil {
				continue
			}
			if active[child.Name] {
				hasCycle = true
				continue
			}
			active[child.Name] = true
			walk(child, nextPath)
			delete(active, child.Name)
		}
	}
	walk(root, nil)
	return out, hasCycle
}

func sectionFieldHasAmbiguousBindingUnderRoot(schema *ontoschema.Schema, root *ontoschema.NoteType, parentType *ontoschema.NoteType, targetField *ontoschema.Field, items bool) bool {
	bindings, hasCycle := collectSectionBindingsForRoot(schema, root, items)
	if hasCycle {
		return true
	}
	for i, a := range bindings {
		if a.owner != parentType || a.field != targetField {
			continue
		}
		for j, b := range bindings {
			if i == j {
				continue
			}
			if sectionBindingCollidesWithOther(a, b) {
				return true
			}
		}
	}
	return false
}

func sectionBindingCollidesWithOther(target, other sectionBindingEntry) bool {
	// Find the first point where the two binding paths diverge from the root.
	minLen := len(target.path)
	if len(other.path) < minLen {
		minLen = len(other.path)
	}
	disjointContainers := false
	for k := 0; k < minLen; k++ {
		if target.path[k] != other.path[k] {
			if sectionContainersDisjoint(target.path[k], other.path[k]) {
				disjointContainers = true
				// When target is strictly nested inside target.path[k], target's
				// catalog scan is bounded to target.path[k]'s byte range and
				// cannot see rows inside other.path[k], nor can their headings
				// collide at index time.
				if k < len(target.path)-1 {
					return false
				}
			}
			break
		}
	}
	// When target itself is the divergent container (k == len(target.path)-1),
	// headings inside other.path[k] cannot collide with target at index time,
	// so only a same-TypeName heading match can leak into target's wider
	// parent-scoped catalog scan.
	if !disjointContainers && sectionSelectorsOverlap(target.field, other.field) {
		return true
	}
	if target.field.TypeName == other.field.TypeName {
		ha := strings.TrimSpace(target.field.SectionHeading)
		hb := strings.TrimSpace(other.field.SectionHeading)
		if ha == "" || hb == "" || strings.EqualFold(ha, hb) {
			return true
		}
	}
	return false
}

func sectionSelectorsOverlap(a, b *ontoschema.Field) bool {
	if a == nil || b == nil {
		return false
	}
	if (isItemShape(a.EmbeddedSourceShape) || isItemShape(b.EmbeddedSourceShape)) && a.EmbeddedSourceShape != b.EmbeddedSourceShape {
		// A span has one shape, so selectors of different shapes never match it.
		return false
	}
	ha := strings.TrimSpace(a.SectionHeading)
	hb := strings.TrimSpace(b.SectionHeading)
	levelOverlap := a.SectionLevel == "" || b.SectionLevel == "" || a.SectionLevel == b.SectionLevel
	headingOverlap := ha == "" || hb == "" || strings.EqualFold(ha, hb)
	return levelOverlap && headingOverlap
}

func sectionContainersDisjoint(a, b *ontoschema.Field) bool {
	if a == nil || b == nil {
		return false
	}
	ha := strings.TrimSpace(a.SectionHeading)
	hb := strings.TrimSpace(b.SectionHeading)
	return a.SectionLevel != "" && a.SectionLevel == b.SectionLevel && ha != "" && hb != "" && !strings.EqualFold(ha, hb)
}

func sectionSelectionSetReadsIndexOnly(schema *ontoschema.Schema, fragments ast.FragmentDefinitionList, rootNoteType *ontoschema.NoteType, sectionType *ontoschema.NoteType, set ast.SelectionSet, seenFragments map[string]bool, visitedTypes map[string]bool) bool {
	for _, selection := range set {
		switch current := selection.(type) {
		case *ast.Field:
			if !sectionChildFieldReadsIndexOnly(schema, fragments, rootNoteType, sectionType, current, visitedTypes) {
				return false
			}
		case *ast.InlineFragment:
			cond := strings.TrimSpace(current.TypeCondition)
			if cond != "" && !sectionTypeMatchesCondition(schema, sectionType, cond) {
				continue
			}
			if !sectionSelectionSetReadsIndexOnly(schema, fragments, rootNoteType, sectionType, current.SelectionSet, seenFragments, visitedTypes) {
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
			ok := sectionSelectionSetReadsIndexOnly(schema, fragments, rootNoteType, sectionType, fragment.SelectionSet, seenFragments, visitedTypes)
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

func sectionChildFieldReadsIndexOnly(schema *ontoschema.Schema, fragments ast.FragmentDefinitionList, rootNoteType *ontoschema.NoteType, sectionType *ontoschema.NoteType, field *ast.Field, visitedTypes map[string]bool) bool {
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
			return sectionFieldReadsIndexOnlyForType(schema, fragments, rootNoteType, sectionType.Name, field, visitedTypes)
		default:
			return false
		}
	}
	switch field.Name {
	case "title":
		// The catalog stores the file stem for an item with no text, where
		// projection returns an empty title.
		return !typeBoundAsItem(schema, sectionType)
	case "__typename", "id", "nodeId", "nodeKind", "notePath", "path", "ref", "resolvedType", recordFieldUpdatedAt, recordFieldIssueCount:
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
