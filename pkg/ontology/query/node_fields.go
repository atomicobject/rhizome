package query

import (
	"context"
	"fmt"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/vektah/gqlparser/v2/ast"
)

func (e *executor) resolveNodeSelectionSet(ctx context.Context, node *noteRecord, set ast.SelectionSet, path []string) map[string]any {
	return e.resolveSelections(set, path, "unsupported selection on NoteNode", func(condition string) bool {
		return e.noteMatchesTypeCondition(node, condition)
	}, func(field *ast.Field, fieldPath []string) (any, bool) {
		return e.resolveNodeField(ctx, node, field, fieldPath)
	})
}

// noteBuiltinFields are the built-in fields a note node resolves before any
// authored field of the same name; every other name resolves the authored
// field first. resolveNodeField's built-in switch runs only for these names,
// so this set is the precedence the read cache classifies by.
var noteBuiltinFields = map[string]bool{
	"ref": true, "nodeId": true, "nodeKind": true, "path": true, "title": true, "__typename": true,
	"resolvedType": true, "content": true, "format": true, "sourceRepresentation": true,
	"evidenceRepresentation": true, "sourceCapabilities": true, "frontmatter": true, "tags": true,
	"score": true, "locator": true, "workspace": true, "neighborhood": true, "localGraph": true,
	"linked": true, "backlinked": true, "connected": true,
}

// NoteBuiltinFieldPrecedes reports whether a note node resolves the built-in
// field name even when its type declares an authored field of that name.
// Section nodes resolve authored fields first.
func NoteBuiltinFieldPrecedes(name string) bool {
	return noteBuiltinFields[name]
}

// declaredScoreField returns the numeric `score` a note type declares when a
// selection reads it. The built-in score is a search result's relevance, which
// a selection on Note or NoteNode still reads.
func (e *executor) declaredScoreField(typeName string, field *ast.Field) *ontoschema.Field {
	if field.Name != "score" || field.ObjectDefinition == nil {
		return nil
	}
	noteType := e.schema.Types[typeName]
	if noteType == nil {
		return nil
	}
	score := noteType.ByName["score"]
	if score == nil || score.Kind != ontoschema.FieldKindScalar || score.List {
		return nil
	}
	if kind := ontoschema.ScalarKindForType(score.TypeName); kind != ontoschema.ScalarKindInt && kind != ontoschema.ScalarKindReal {
		return nil
	}
	parent := field.ObjectDefinition.Name
	if parent == "Note" || parent == "NoteNode" {
		return nil
	}
	if iface := e.schema.Interfaces[parent]; parent != typeName && (iface == nil || iface.ByName["score"] == nil) {
		return nil
	}
	return score
}

// NoteRelationReadsIndexOnly reports whether a note node resolves the authored
// relation field from the index's edges alone. An ambient @neighbors list
// reads indexed body-link and backlink edges (resolveNeighborField), and a
// @reverse list onto a note type reads indexed structural edges and hydrates
// note records from the index (resolveReverseField). A SUBTREE neighbor scans
// section bodies, and a reverse list whose targets may be sections, embedded
// nodes, or records projects them from their note files (rootSection).
func NoteRelationReadsIndexOnly(schema *ontoschema.Schema, field *ontoschema.Field) bool {
	if schema == nil || field == nil || !field.List {
		return false
	}
	switch field.Kind {
	case ontoschema.FieldKindNeighbor:
		return field.Scope != ontoschema.NeighborScopeSubtree
	case ontoschema.FieldKindReverse:
		target := schema.Types[field.TypeName]
		return target != nil && target.Role == ontoschema.TypeRoleNote && target.Record == nil
	}
	return false
}

func (e *executor) resolveNodeField(ctx context.Context, node *noteRecord, field *ast.Field, path []string) (any, bool) {
	if noteBuiltinFields[field.Name] && e.declaredScoreField(node.TypeName, field) == nil {
		return e.resolveNoteBuiltinField(ctx, node, field, path)
	}
	return e.resolveNoteAuthoredField(ctx, node, field, path)
}

func (e *executor) resolveNoteBuiltinField(ctx context.Context, node *noteRecord, field *ast.Field, path []string) (any, bool) {
	switch field.Name {
	case "ref":
		return e.nodeRefGraphQLValue(ontology.NodeRef{NotePath: node.Path, Kind: ontology.NodeKindNote, TypeName: node.TypeName}, field.SelectionSet), true
	case "nodeId":
		return "note:" + node.Path, true
	case "nodeKind":
		return "NOTE", true
	case "path":
		return node.Path, true
	case "title":
		return node.Title, true
	case "__typename":
		return noteGraphQLTypeName(node), true
	case "resolvedType":
		return node.TypeName, true
	case "content":
		if node.Content == "" {
			if record, err := e.loaders.hydrateContentForPath(ctx, node.Path); err == nil && record != nil {
				node.Content = record.Content
				node.InlineProps = cloneInlineProps(record.InlineProps)
			}
		}
		return node.Content, true
	case "format":
		return string(node.Format), true
	case "sourceRepresentation":
		return string(node.SourceRepresentation), true
	case "evidenceRepresentation":
		return string(node.EvidenceRepresentation), true
	case "sourceCapabilities":
		values := make([]string, 0, len(node.Capabilities))
		for _, capability := range node.Capabilities {
			values = append(values, string(capability))
		}
		return values, true
	case "frontmatter":
		return node.cloneFrontmatter(), true
	case "tags":
		return node.cloneTags(), true
	case "score":
		if node.Score == nil {
			return nil, true
		}
		return *node.Score, true
	case "locator":
		ref := ontology.NodeRef{NotePath: node.Path, Kind: ontology.NodeKindNote}
		return e.resolveLocator(ctx, ref, field.SelectionSet), true
	case "workspace":
		return e.resolveWorkspaceSelectionSet(ctx, ontology.NodeRef{NotePath: node.Path, Kind: ontology.NodeKindNote, TypeName: node.TypeName}, field.SelectionSet, path), true
	case "neighborhood":
		return e.resolveNeighborhoodSelectionSet(ctx, ontology.NodeRef{NotePath: node.Path, Kind: ontology.NodeKindNote, TypeName: node.TypeName}, true, field, path), true
	case "localGraph":
		return e.resolveLocalGraphSelectionSet(ctx, ontology.NodeRef{NotePath: node.Path, Kind: ontology.NodeKindNote, TypeName: node.TypeName}, field, path), true
	case "linked", "backlinked", "connected":
		return e.resolveNoteLinks(ctx, node, field, path)
	}
	e.addError(path, fmt.Sprintf("built-in field %q has no resolver", field.Name))
	return nil, false
}

func (e *executor) resolveNoteAuthoredField(ctx context.Context, node *noteRecord, field *ast.Field, path []string) (any, bool) {
	schemaField := e.noteFieldForNode(node, field.Name)
	if schemaField == nil {
		if count, ok := e.relationCount(ontology.NodeRef{NotePath: node.Path, Kind: ontology.NodeKindNote, TypeName: node.TypeName}, node.TypeName, field.Name, nil); ok {
			return count, true
		}
		switch field.Name {
		case recordFieldUpdatedAt:
			return e.recordUpdatedAt(node.Path), true
		case recordFieldIssueCount:
			return e.recordIssueCount(ontology.NodeRef{NotePath: node.Path, Kind: ontology.NodeKindNote}), true
		case recordFieldNotePath:
			return node.Path, true
		}
		typeName := strings.TrimSpace(node.TypeName)
		if typeName == "" {
			typeName = "NoteNode"
		}
		e.addError(path, fmt.Sprintf("field %q does not exist on %s", field.Name, typeName))
		return nil, false
	}

	switch schemaField.Kind {
	case ontoschema.FieldKindScalar, ontoschema.FieldKindEnum:
		return e.resolveScalarField(ctx, node, schemaField, path)
	case ontoschema.FieldKindLink:
		return e.resolveStructuralField(ctx, node, schemaField, field.SelectionSet, path, e.relationFirst(field))
	case ontoschema.FieldKindNeighbor:
		return e.resolveNeighborField(ctx, node, schemaField, field.SelectionSet, path, e.relationFirst(field))
	case ontoschema.FieldKindReverse:
		return e.resolveReverseField(ctx, ontology.NodeRef{NotePath: node.Path, Kind: ontology.NodeKindNote, TypeName: node.TypeName}, schemaField, field.SelectionSet, path, e.relationFirst(field))
	case ontoschema.FieldKindSection:
		return e.resolveSectionField(ctx, node, schemaField, field, path)
	default:
		e.addError(path, fmt.Sprintf("unsupported field kind %q", schemaField.Kind))
		return nil, false
	}
}

func (e *executor) noteFieldForNode(node *noteRecord, fieldName string) *ontoschema.Field {
	if e == nil || e.schema == nil || node == nil {
		return nil
	}
	if noteType := e.schema.Types[node.TypeName]; noteType != nil {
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

func (e *executor) resolveSectionField(ctx context.Context, node *noteRecord, field *ontoschema.Field, gqlField *ast.Field, path []string) (any, bool) {
	if node == nil {
		return nil, true
	}
	var sections []*sectionRecord
	var err error
	handledIndexed := false
	if !e.readOverlayTouchesPath(node.Path) && e.sectionFieldReadsIndexOnly(node.TypeName, gqlField) {
		sections, handledIndexed, err = e.matchIndexedSectionsForNoteField(ctx, node, field, gqlField.SelectionSet)
		if err != nil {
			e.addError(path, err.Error())
			return nil, false
		}
	}
	if !handledIndexed {
		sections, err = e.matchSectionsForField(ctx, node, field)
		if err != nil {
			e.addError(path, err.Error())
			return nil, false
		}
	}
	if field.SectionRequired && len(sections) == 0 {
		e.addError(path, fmt.Sprintf("required section %s.%s is missing", node.TypeName, field.Name))
		return nil, false
	}
	if !field.List && len(sections) > 1 {
		e.addError(path, fmt.Sprintf("section %s.%s must match a single heading", node.TypeName, field.Name))
		return nil, false
	}
	if field.List {
		out := make([]any, 0, len(sections))
		for _, section := range sections {
			out = append(out, e.resolveSectionSelectionSet(ctx, section, gqlField.SelectionSet, path))
		}
		return out, true
	}
	if len(sections) == 0 {
		return nil, true
	}
	return e.resolveSectionSelectionSet(ctx, sections[0], gqlField.SelectionSet, path), true
}

func (e *executor) resolveSectionSelectionSet(ctx context.Context, node *sectionRecord, set ast.SelectionSet, path []string) map[string]any {
	return e.resolveSelections(set, path, "unsupported selection on Section", func(condition string) bool {
		return e.sectionMatchesTypeCondition(node, condition)
	}, func(field *ast.Field, fieldPath []string) (any, bool) {
		return e.resolveSectionNodeField(ctx, node, field, fieldPath)
	})
}

func (e *executor) resolveAnyNodeSelectionSet(ctx context.Context, node *resolvedNode, set ast.SelectionSet, path []string) map[string]any {
	if node == nil {
		return nil
	}
	switch {
	case node.Note != nil:
		return e.resolveNodeSelectionSet(ctx, node.Note, set, path)
	case node.Section != nil:
		return e.resolveSectionSelectionSet(ctx, node.Section, set, path)
	case node.Code != nil:
		return e.resolveCodeSelectionSet(ctx, node.Code, set, path)
	default:
		return nil
	}
}

func (e *executor) resolveSectionNodeField(ctx context.Context, node *sectionRecord, field *ast.Field, path []string) (any, bool) {
	if node == nil {
		return nil, true
	}
	ref := e.sectionNodeRef(node)
	resolveBuiltin := func() (any, bool, bool) {
		switch field.Name {
		case "ref":
			ref, err := e.publicSectionRef(ctx, node)
			if err != nil {
				e.addError(path, err.Error())
				return nil, true, true
			}
			return e.nodeRefGraphQLValue(ref, field.SelectionSet), true, true
		case "nodeId":
			return "section:" + ref.NotePath + "#" + ref.NodeID, true, true
		case "nodeKind":
			if ref := e.sectionNodeRef(node); ref.Kind == ontology.NodeKindEmbedded {
				return "EMBEDDED", true, true
			}
			return "SECTION", true, true
		case "id":
			if node.Projection != nil {
				return node.Projection.Ref.NodeID, true, true
			}
			return ref.NodeID, true, true
		case "path":
			if node.Projection != nil {
				return node.Projection.Ref.String(), true, true
			}
			return ref.String(), true, true
		case "notePath":
			return ref.NotePath, true, true
		case "title":
			if node.Projection != nil {
				return nodeCatalogTitleFromProjection(node.Projection), true, true
			}
			if node.Node != nil {
				return node.Node.Title, true, true
			}
			return node.catalogTitle, true, true
		case "__typename":
			return sectionGraphQLTypeName(node), true, true
		case "resolvedType":
			return node.TypeName, true, true
		case recordFieldUpdatedAt:
			return e.recordUpdatedAt(ref.NotePath), true, true
		case recordFieldIssueCount:
			return e.recordIssueCount(e.sectionNodeRef(node)), true, true
		case "level":
			if node.Node == nil || node.Node.Level == "" {
				return "", true, true
			}
			return string(node.Node.Level), true, true
		case "content":
			if node.Projection != nil {
				return projectionRecordContent(node.Projection), true, true
			}
			return ontology.SectionBody(node.Node), true, true
		case "locator":
			return e.resolveLocator(ctx, e.sectionNodeRef(node), field.SelectionSet), true, true
		case "workspace":
			return e.resolveWorkspaceSelectionSet(ctx, e.sectionNodeRef(node), field.SelectionSet, path), true, true
		case "neighborhood":
			sourceRef := e.sectionNodeRef(node)
			canonicalSource := node.Projection != nil && node.Projection.Record != nil && !node.Projection.Record.Positional
			if canonicalSource && sourceRef.TypeName == "" {
				sourceRef.TypeName = strings.TrimSpace(node.Projection.ResolvedType)
			}
			return e.resolveNeighborhoodSelectionSet(ctx, sourceRef, canonicalSource, field, path), true, true
		case "localGraph":
			return e.resolveLocalGraphSelectionSet(ctx, e.sectionNodeRef(node), field, path), true, true
		case "children":
			heading := node.Node != nil && node.Node.Level != ""
			if node.Projection != nil && !heading {
				children := e.sectionRecordsFromProjectionField(node.Projection, node.Note, &ontoschema.Field{Name: "children"})
				if node.Projection.Record != nil {
					refs, _ := node.Projection.Prepared.Children(ref)
					children = nil
					for _, childRef := range refs {
						child, err := node.Projection.Prepared.ProjectBound(childRef)
						if err == nil {
							children = append(children, e.sectionRecordFromProjection(node.Note, child))
						}
					}
				}
				first := 20
				if args := e.fieldArgs(field); args != nil {
					first = intValue(args["first"], 20)
				}
				if first > 0 && len(children) > first {
					children = children[:first]
				}
				out := make([]any, 0, len(children))
				for _, child := range children {
					out = append(out, e.resolveSectionSelectionSet(ctx, child, field.SelectionSet, path))
				}
				return out, true, true
			}
			if node.Node == nil {
				return []any{}, true, true
			}
			first := 20
			if args := e.fieldArgs(field); args != nil {
				first = intValue(args["first"], 20)
			}
			children := node.Node.Children
			if first > 0 && len(children) > first {
				children = children[:first]
			}
			out := make([]any, 0, len(children))
			for _, child := range children {
				out = append(out, e.resolveSectionSelectionSet(ctx, &sectionRecord{
					Node:         child,
					Note:         node.Note,
					TypeName:     e.childSectionType(node, child),
					PropertyCase: node.PropertyCase,
				}, field.SelectionSet, path))
			}
			return out, true, true
		default:
			return nil, false, false
		}
	}

	noteType := e.schema.Types[node.TypeName]
	if noteType == nil {
		if value, ok, handled := resolveBuiltin(); handled {
			return value, ok
		}
		e.addError(path, fmt.Sprintf("unknown ontology section type %q", node.TypeName))
		return nil, false
	}
	schemaField := noteType.ByName[field.Name]
	if schemaField == nil {
		if count, ok := e.relationCount(e.sectionNodeRef(node), node.TypeName, field.Name, node.Projection); ok {
			return count, true
		}
		if value, ok, handled := resolveBuiltin(); handled {
			return value, ok
		}
		e.addError(path, fmt.Sprintf("field %q does not exist on %s", field.Name, node.TypeName))
		return nil, false
	}
	switch schemaField.Kind {
	case ontoschema.FieldKindSection:
		var matches []*sectionRecord
		var err error
		handledIndexed := false
		if node.catalogNodeID != "" && node.Note != nil && !e.readOverlayTouchesPath(node.Note.Path) && e.sectionFieldReadsIndexOnly(node.TypeName, field) {
			matches, handledIndexed, err = e.matchIndexedNestedSections(ctx, node, schemaField, field.SelectionSet)
			if err != nil {
				e.addError(path, err.Error())
				return nil, false
			}
		}
		if !handledIndexed {
			matches, err = e.matchNestedSections(ctx, node, schemaField)
			if err != nil {
				e.addError(path, err.Error())
				return nil, false
			}
		}
		if schemaField.SectionRequired && len(matches) == 0 {
			e.addError(path, fmt.Sprintf("required section %s.%s is missing", node.TypeName, field.Name))
			return nil, false
		}
		if !schemaField.List && len(matches) > 1 {
			e.addError(path, fmt.Sprintf("section %s.%s must match a single heading", node.TypeName, field.Name))
			return nil, false
		}
		if schemaField.List {
			out := make([]any, 0, len(matches))
			for _, match := range matches {
				out = append(out, e.resolveSectionSelectionSet(ctx, match, field.SelectionSet, path))
			}
			return out, true
		}
		if len(matches) == 0 {
			return nil, true
		}
		return e.resolveSectionSelectionSet(ctx, matches[0], field.SelectionSet, path), true
	case ontoschema.FieldKindLink:
		return e.resolveSectionStructuralField(ctx, node, schemaField, field.SelectionSet, path, e.relationFirst(field))
	case ontoschema.FieldKindScalar, ontoschema.FieldKindEnum:
		return e.resolveSectionScalarField(ctx, node, schemaField, path)
	case ontoschema.FieldKindNeighbor:
		return e.resolveSectionNeighborField(ctx, node, schemaField, field.SelectionSet, path, e.relationFirst(field))
	default:
		e.addError(path, fmt.Sprintf("unsupported field kind %q on section type", schemaField.Kind))
		return nil, false
	}
}
