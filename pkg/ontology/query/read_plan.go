package query

import (
	"context"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/vektah/gqlparser/v2/ast"
)

type prefetchedReverseRelation struct {
	refs      []ontology.NodeRef
	truncated bool
}

type prefetchedStructuralRelation struct {
	rows      []semdb.OntologyEdgeRow
	truncated bool
}

func (e *executor) executeNodeReadPlan(ctx context.Context, records []*noteRecord, set ast.SelectionSet) {
	if e == nil || len(records) == 0 || len(set) == 0 {
		return
	}
	if e.loaders == nil || e.loaders.scope == nil {
		return
	}
	roots := nodeReadRootsForRecords(records)
	if len(roots) == 0 {
		return
	}
	sourceTypes := possibleTypesForRecords(records)
	relations := e.compileNodeRelationSelections(set, sourceTypes)
	fields := e.compileNodeFieldSelection(set, sourceTypes)
	if len(relations) == 0 && !fields.IncludeContent && !fields.IncludeLocators {
		return
	}
	rootHydrate := noderead.HydrateOptions{
		NoteFields: e.compileNoteSelectionNeeds(set, sourceTypes, nil, nil),
	}
	if fields.IncludeContent {
		rootHydrate.Profile = noderead.HydrateContent
	}
	result, err := e.loaders.scope.Execute(ctx, noderead.NodeReadPlan{
		Roots:       roots,
		Fields:      fields,
		Relations:   relations,
		Hydrate:     rootHydrate,
		Diagnostics: false,
	})
	if err != nil {
		e.addError(nil, err.Error())
		return
	}
	e.loaders.rememberNodeViews(result.Roots)
	e.loaders.rememberNodeViews(result.Nodes)
	for _, group := range result.Groups {
		noteType := e.schema.Types[group.Source.TypeName]
		if noteType == nil {
			continue
		}
		fieldName, _, _ := strings.Cut(group.Name, relationCacheSeparator)
		field := noteType.ByName[fieldName]
		if field == nil {
			continue
		}
		switch field.Kind {
		case ontoschema.FieldKindReverse:
			key := noderead.RefIdentityKey(group.Source)
			if e.reverseRelations == nil {
				e.reverseRelations = map[string]map[string]prefetchedReverseRelation{}
			}
			if e.reverseRelations[key] == nil {
				e.reverseRelations[key] = map[string]prefetchedReverseRelation{}
			}
			refs := make([]ontology.NodeRef, 0, len(group.Edges))
			for _, edge := range group.Edges {
				refs = append(refs, edge.Target)
			}
			e.reverseRelations[key][group.Name] = prefetchedReverseRelation{
				refs:      refs,
				truncated: group.Truncated,
			}
		case ontoschema.FieldKindLink:
			if group.Source.Kind != ontology.NodeKindNote {
				continue
			}
			if e.structuralRelations == nil {
				e.structuralRelations = map[string]map[string]prefetchedStructuralRelation{}
			}
			if e.structuralRelations[group.Source.NotePath] == nil {
				e.structuralRelations[group.Source.NotePath] = map[string]prefetchedStructuralRelation{}
			}
			edgeRows := make([]semdb.OntologyEdgeRow, 0, len(group.Edges))
			for _, edge := range group.Edges {
				row := edge.Edge
				if row.DstType == "" {
					row.DstType = edge.TargetType
				}
				edgeRows = append(edgeRows, row)
			}
			e.structuralRelations[group.Source.NotePath][group.Name] = prefetchedStructuralRelation{
				rows:      edgeRows,
				truncated: group.Truncated,
			}
		}
	}
}

func (e *executor) compileNodeRelationSelections(set ast.SelectionSet, sourceTypes []string) []noderead.RelationSelection {
	return e.compileNodeRelationSelectionsWithSeen(set, sourceTypes, map[string]bool{})
}

func (e *executor) compileNodeRelationSelectionsWithSeen(set ast.SelectionSet, sourceTypes []string, seenFragments map[string]bool) []noderead.RelationSelection {
	if e == nil || len(set) == 0 {
		return nil
	}
	out := make([]noderead.RelationSelection, 0)
	for _, selection := range set {
		switch current := selection.(type) {
		case *ast.Field:
			out = append(out, e.compileNodeRelationField(current, sourceTypes)...)
		case *ast.InlineFragment:
			fragmentTypes := sourceTypes
			if current.TypeCondition != "" && current.TypeCondition != "NoteNode" && current.TypeCondition != "Node" && current.TypeCondition != "Note" {
				fragmentTypes = intersectStrings(sourceTypes, e.possibleConcreteTypes(current.TypeCondition))
			}
			out = append(out, e.compileNodeRelationSelectionsWithSeen(current.SelectionSet, fragmentTypes, seenFragments)...)
		case *ast.FragmentSpread:
			if seenFragments[current.Name] {
				continue
			}
			fragment := e.fragments.ForName(current.Name)
			if fragment == nil {
				continue
			}
			fragmentTypes := sourceTypes
			if fragment.TypeCondition != "" && fragment.TypeCondition != "NoteNode" && fragment.TypeCondition != "Node" && fragment.TypeCondition != "Note" {
				fragmentTypes = intersectStrings(sourceTypes, e.possibleConcreteTypes(fragment.TypeCondition))
			}
			seenFragments[current.Name] = true
			out = append(out, e.compileNodeRelationSelectionsWithSeen(fragment.SelectionSet, fragmentTypes, seenFragments)...)
			delete(seenFragments, current.Name)
		}
	}
	return out
}

func (e *executor) relationFieldForCount(typeName, countName string) (*ontoschema.Field, bool) {
	if e == nil || e.schema == nil || !strings.HasSuffix(countName, "Count") {
		return nil, false
	}
	noteType := e.schema.Types[typeName]
	if noteType == nil || noteType.ByName[countName] != nil {
		return nil, false
	}
	field := noteType.ByName[strings.TrimSuffix(countName, "Count")]
	return field, field != nil && (field.Kind == ontoschema.FieldKindNeighbor || field.Kind == ontoschema.FieldKindReverse) && field.List
}

func (e *executor) compileNodeRelationField(field *ast.Field, sourceTypes []string) []noderead.RelationSelection {
	if field == nil {
		return nil
	}
	switch field.Name {
	case "linked", "backlinked", "connected":
		args := e.fieldArgs(field)
		typeFilter := strings.TrimSpace(stringValue(args["type"]))
		first := intValue(args["first"], 20)
		if first <= 0 {
			first = 20
		}
		loadType := typeFilter
		if _, ok := e.schema.Interfaces[typeFilter]; ok {
			loadType = ""
		}
		targetTypes := e.possibleConcreteTypes(typeFilter)
		return []noderead.RelationSelection{{
			Name:           field.Name,
			SourceTypes:    cloneStrings(sourceTypes),
			Provenance:     builtinProvenance(field.Name),
			IncludeAmbient: true,
			TargetTypes:    optionalSingle(loadType),
			FirstPerSource: first,
			Fields:         e.compileNodeFieldSelection(field.SelectionSet, targetTypes),
			Hydrate:        noderead.HydrateOptions{NoteFields: e.compileNoteSelectionNeeds(field.SelectionSet, targetTypes, nil, nil)},
			Children:       e.compileNodeRelationSelections(field.SelectionSet, targetTypes),
		}}
	}
	out := make([]noderead.RelationSelection, 0)
	for _, typeName := range sourceTypes {
		noteType := e.schema.Types[typeName]
		if noteType == nil {
			continue
		}
		schemaField := noteType.ByName[field.Name]
		if schemaField == nil {
			continue
		}
		switch schemaField.Kind {
		case ontoschema.FieldKindLink:
			targetTypes := e.possibleConcreteTypes(schemaField.TypeName)
			out = append(out, noderead.RelationSelection{
				Name:              relationCacheName(schemaField.Name, e.relationFirst(field)),
				FirstPerSource:    e.relationFirst(field),
				SourceTypes:       []string{typeName},
				RelationNames:     []string{schemaField.Name},
				IncludeStructural: true,
				Fields:            e.compileNodeFieldSelection(field.SelectionSet, targetTypes),
				Hydrate:           noderead.HydrateOptions{NoteFields: e.compileNoteSelectionNeeds(field.SelectionSet, targetTypes, nil, nil)},
				Children:          e.compileNodeRelationSelections(field.SelectionSet, targetTypes),
			})
		case ontoschema.FieldKindNeighbor, ontoschema.FieldKindReverse:
			selection, ok := noderead.RelationSelectionForField(e.schema, schemaField)
			if !ok {
				continue
			}
			first := e.relationFirst(field)
			targetTypes := e.possibleConcreteTypes(schemaField.TypeName)
			selection.SourceTypes = []string{typeName}
			selection.FirstPerSource = first
			selection.Name = relationCacheName(schemaField.Name, first)
			selection.Fields = e.compileNodeFieldSelection(field.SelectionSet, targetTypes)
			selection.Hydrate = noderead.HydrateOptions{NoteFields: e.compileNoteSelectionNeeds(field.SelectionSet, targetTypes, nil, nil)}
			selection.Children = e.compileNodeRelationSelections(field.SelectionSet, targetTypes)
			out = append(out, selection)
		}
	}
	return out
}

func (e *executor) compileNodeFieldSelection(set ast.SelectionSet, sourceTypes []string) noderead.FieldSelection {
	return e.compileNodeFieldSelectionWithSeen(set, sourceTypes, map[string]bool{})
}

func (e *executor) compileNodeFieldSelectionWithSeen(set ast.SelectionSet, sourceTypes []string, seenFragments map[string]bool) noderead.FieldSelection {
	fields := noderead.FieldSelection{}
	for _, selection := range set {
		switch current := selection.(type) {
		case *ast.Field:
			fields.Names = append(fields.Names, current.Name)
			switch current.Name {
			case "path", "title", "frontmatter", "tags", "format", "sourceRepresentation", "evidenceRepresentation", "sourceCapabilities":
				fields.IncludeBuiltin = true
			case "content":
				fields.IncludeBuiltin = true
				fields.IncludeContent = true
			case "locator":
				fields.IncludeBuiltin = true
				fields.IncludeLocators = true
			case "linked", "backlinked", "connected":
				continue
			default:
				for _, sourceType := range sourceTypes {
					noteType := e.schema.Types[sourceType]
					if noteType == nil {
						continue
					}
					schemaField := noteType.ByName[current.Name]
					if schemaField == nil {
						continue
					}
					fields.IncludeBuiltin = true
				}
			}
		case *ast.InlineFragment:
			fragmentTypes := sourceTypes
			if current.TypeCondition != "" && current.TypeCondition != "NoteNode" && current.TypeCondition != "Node" && current.TypeCondition != "Note" {
				fragmentTypes = intersectStrings(sourceTypes, e.possibleConcreteTypes(current.TypeCondition))
			}
			fields = mergeFieldSelections(fields, e.compileNodeFieldSelectionWithSeen(current.SelectionSet, fragmentTypes, seenFragments))
		case *ast.FragmentSpread:
			if seenFragments[current.Name] {
				continue
			}
			fragment := e.fragments.ForName(current.Name)
			if fragment == nil {
				continue
			}
			fragmentTypes := sourceTypes
			if fragment.TypeCondition != "" && fragment.TypeCondition != "NoteNode" && fragment.TypeCondition != "Node" && fragment.TypeCondition != "Note" {
				fragmentTypes = intersectStrings(sourceTypes, e.possibleConcreteTypes(fragment.TypeCondition))
			}
			seenFragments[current.Name] = true
			fields = mergeFieldSelections(fields, e.compileNodeFieldSelectionWithSeen(fragment.SelectionSet, fragmentTypes, seenFragments))
			delete(seenFragments, current.Name)
		}
	}
	fields.Names = normalizeStrings(fields.Names)
	return fields
}

func mergeFieldSelections(a, b noderead.FieldSelection) noderead.FieldSelection {
	a.Names = append(a.Names, b.Names...)
	a.Names = normalizeStrings(a.Names)
	a.IncludeBuiltin = a.IncludeBuiltin || b.IncludeBuiltin
	a.IncludeIssues = a.IncludeIssues || b.IncludeIssues
	a.IncludeContent = a.IncludeContent || b.IncludeContent
	a.IncludeLocators = a.IncludeLocators || b.IncludeLocators
	return a
}

func nodeReadRootsForRecords(records []*noteRecord) []noderead.NodeReadRoot {
	roots := make([]noderead.NodeReadRoot, 0, len(records))
	seen := make(map[string]struct{}, len(records))
	for _, record := range records {
		if record == nil || strings.TrimSpace(record.Path) == "" {
			continue
		}
		ref := ontology.NodeRef{NotePath: record.Path, Kind: ontology.NodeKindNote, TypeName: record.TypeName}
		key := ref.String()
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		roots = append(roots, noderead.NodeReadRoot{Ref: ref, TypeName: record.TypeName})
	}
	return roots
}

func possibleTypesForRecords(records []*noteRecord) []string {
	seen := make(map[string]struct{}, len(records))
	out := make([]string, 0, len(records))
	for _, record := range records {
		if record == nil || strings.TrimSpace(record.TypeName) == "" {
			continue
		}
		if _, ok := seen[record.TypeName]; ok {
			continue
		}
		seen[record.TypeName] = struct{}{}
		out = append(out, record.TypeName)
	}
	sort.Strings(out)
	return out
}

func (e *executor) possibleConcreteTypes(typeName string) []string {
	typeName = strings.TrimSpace(typeName)
	if typeName == "" || typeName == "NoteNode" {
		out := make([]string, 0, len(e.schema.Types))
		for name, typ := range e.schema.Types {
			if typ != nil && typ.Role != ontoschema.TypeRoleEmbeddedNode {
				out = append(out, name)
			}
		}
		sort.Strings(out)
		return out
	}
	if typeName == "Node" {
		out := make([]string, 0, len(e.schema.Types))
		for name, typ := range e.schema.Types {
			if typ != nil {
				out = append(out, name)
			}
		}
		sort.Strings(out)
		return out
	}
	if _, ok := e.schema.Interfaces[typeName]; ok {
		out := make([]string, 0)
		for name := range e.schema.Types {
			if e.typeMatchesOrImplements(name, typeName) {
				out = append(out, name)
			}
		}
		sort.Strings(out)
		return out
	}
	if typeName == "Note" {
		out := make([]string, 0, len(e.schema.Types))
		for name, typ := range e.schema.Types {
			if typ != nil && typ.Role != ontoschema.TypeRoleEmbeddedNode {
				out = append(out, name)
			}
		}
		sort.Strings(out)
		return out
	}
	return []string{typeName}
}

func intersectStrings(a, b []string) []string {
	if a == nil {
		return cloneStrings(b)
	}
	if len(a) == 0 {
		return []string{}
	}
	allowed := make(map[string]struct{}, len(b))
	for _, value := range b {
		allowed[value] = struct{}{}
	}
	out := make([]string, 0)
	for _, value := range a {
		if _, ok := allowed[value]; ok {
			out = append(out, value)
		}
	}
	return out
}

func optionalSingle(value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return []string{value}
}
