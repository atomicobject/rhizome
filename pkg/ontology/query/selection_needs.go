package query

import (
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/atomicobject/rhizome/pkg/ontology/pushdown"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/vektah/gqlparser/v2/ast"
)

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
				case "path", "nodeId", "nodeKind", "content":
					// No note metadata, properties, tags, issues, or catalog fields required.
				case "score":
					for _, typeName := range types {
						if sf := e.declaredScoreField(typeName, current); sf != nil {
							needs.NeedTypes = true
							addAuthoredField(sf)
						}
					}
				case recordFieldUpdatedAt, recordFieldIssueCount, recordFieldNotePath:
					// Record facts need no note hydration unless an authored field shadows the name.
					candidateTypes := types
					if len(candidateTypes) == 0 {
						for name, nt := range e.schema.Types {
							if nt != nil && nt.Role != ontoschema.TypeRoleEmbeddedNode {
								candidateTypes = append(candidateTypes, name)
							}
						}
					}
					for _, typeName := range candidateTypes {
						if sf := e.noteFieldForTypeName(typeName, current.Name); sf != nil {
							needs.NeedTypes = true
							addAuthoredField(sf)
						}
					}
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
		case "", "path", "notePath", "ref":
			return
		case recordFieldUpdatedAt:
			for _, typeName := range sourceTypes {
				if sf := e.noteFieldForTypeName(typeName, fieldName); sf != nil {
					needs.NeedTypes = true
					addAuthoredField(sf)
				}
			}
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

type noteAssessmentNeed int

const (
	noteAssessmentNone noteAssessmentNeed = iota
	noteAssessmentIssuesOnly
	noteAssessmentFull
)

// selectionNoteAssessmentNeed classifies whether resolving set on notes of
// sourceTypes needs full note assessments (workspace), issue-gated note
// assessments (authored scalar/enum/link fields), or no assessments at all.
func (e *executor) selectionNoteAssessmentNeed(set ast.SelectionSet, sourceTypes []string) noteAssessmentNeed {
	if e == nil || e.schema == nil || len(set) == 0 {
		return noteAssessmentNone
	}
	need := noteAssessmentNone
	var visit func(ast.SelectionSet, []string, map[string]bool)
	visit = func(selSet ast.SelectionSet, types []string, seenFragments map[string]bool) {
		for _, selection := range selSet {
			if need == noteAssessmentFull {
				return
			}
			switch current := selection.(type) {
			case *ast.Field:
				if current.Name == "workspace" {
					need = noteAssessmentFull
					return
				}
				for _, typeName := range types {
					sf := e.declaredScoreField(typeName, current)
					if !noteBuiltinFields[current.Name] {
						sf = e.noteFieldForTypeName(typeName, current.Name)
					}
					if sf == nil {
						continue
					}
					switch sf.Kind {
					case ontoschema.FieldKindScalar, ontoschema.FieldKindEnum, ontoschema.FieldKindLink:
						if need < noteAssessmentIssuesOnly {
							need = noteAssessmentIssuesOnly
						}
					}
				}
			case *ast.InlineFragment:
				fragmentTypes := types
				if cond := strings.TrimSpace(current.TypeCondition); cond != "" && cond != "Node" && cond != "Note" && cond != "NoteNode" {
					fragmentTypes = intersectStrings(types, e.possibleConcreteTypes(cond))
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
					fragmentTypes = intersectStrings(types, e.possibleConcreteTypes(cond))
				}
				seenFragments[current.Name] = true
				visit(fragment.SelectionSet, fragmentTypes, seenFragments)
				delete(seenFragments, current.Name)
			}
		}
	}
	visit(set, sourceTypes, map[string]bool{})
	return need
}
