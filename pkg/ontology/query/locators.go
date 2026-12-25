package query

import (
	"context"
	"encoding/json"
	"fmt"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/vektah/gqlparser/v2/ast"
)

func (e *executor) resolveLocator(ctx context.Context, ref ontology.NodeRef, set ast.SelectionSet) map[string]any {
	// Docs: [[ontology-browser-workspace#^spec-0014-us5-ac3]] requires GraphQL
	// locator payloads to expose requires-fix status instead of rendering
	// fragile embedded-node links. [[ontology-graphql-query-contract]]
	// keeps the query field aligned with NodeWorkspace/copy-link semantics.
	locator := ontology.NodeLocator{
		Ref:           ref,
		Kind:          ref.Kind,
		SourceLocator: queryLocatorKey(ref),
		Status:        ontology.NodeLocatorUnresolved,
	}
	if e.loaders != nil && e.loaders.scope != nil {
		result, err := e.loaders.scope.Locators(ctx, []ontology.NodeRef{ref})
		if err == nil {
			if resolved, ok := result[queryLocatorKey(ref)]; ok {
				locator = resolved
			}
		}
	}
	return e.locatorGraphQLValue(locator, set)
}

// Public refs retain the projected fingerprint. Internal scheduling refs stay
// stable so enriching an output cannot change keys in the warmed read plan.
func (e *executor) publicSectionRef(ctx context.Context, node *sectionRecord) (ontology.NodeRef, error) {
	ref := e.sectionNodeRef(node)
	if node == nil || node.Projection != nil || !node.catalogRef.IsZero() {
		return ref, nil
	}
	projection, err := e.projectSectionRecord(ctx, node)
	if err != nil {
		return ontology.NodeRef{}, fmt.Errorf("cannot project section ref: %w", err)
	}
	if projection == nil {
		return ontology.NodeRef{}, fmt.Errorf("section ref projection is unavailable")
	}
	return projection.Ref, nil
}

func (e *executor) sectionNodeRef(node *sectionRecord) ontology.NodeRef {
	if node == nil {
		return ontology.NodeRef{}
	}
	if node.Projection != nil {
		return node.Projection.Ref
	}
	if !node.catalogRef.IsZero() {
		return node.catalogRef
	}
	if node.Node == nil {
		return ontology.NodeRef{}
	}
	kind := ontology.NodeKindSection
	if noteType := e.schema.Types[node.TypeName]; noteType != nil && noteType.Role == ontoschema.TypeRoleEmbeddedNode {
		kind = ontology.NodeKindEmbedded
	}
	ref := ontology.NodeRef{
		NotePath: node.Node.NotePath,
		Kind:     kind,
		NodeID:   node.Node.ID,
		TypeName: node.TypeName,
	}
	if blockID := strings.TrimSpace(strings.TrimPrefix(node.Node.BlockID, "^")); blockID != "" {
		ref.Fragment = "^" + blockID
	} else {
		ref.Fragment = queryFragmentFromSectionID(node.Node.NotePath, node.Node.ID)
	}
	return ref
}

func nodeCatalogTitleFromProjection(projection *ontology.NodeProjection) string {
	if projection == nil {
		return ""
	}
	if projection.Record != nil {
		return projection.DisplayTitle()
	}
	if projection.Snapshot != nil && projection.Ref.NodeID != "" {
		if span := projection.Snapshot.SourceSpansByID[projection.Ref.NodeID]; span != nil {
			return span.Title
		}
	}
	return projection.Ref.String()
}

func projectionRecordContent(projection *ontology.NodeProjection) string {
	if projection != nil && projection.Record != nil {
		return projection.SourceContent().Text
	}
	if projection == nil || projection.Snapshot == nil {
		return ""
	}
	if span := projection.Snapshot.SourceSpansByID[projection.Ref.NodeID]; span != nil {
		return strings.TrimSpace(span.Content)
	}
	if section := projection.Snapshot.SectionsByID[projection.Ref.NodeID]; section != nil {
		return ontology.SectionBody(section)
	}
	return ""
}

func codeNodeRef(node *codeRecord) ontology.NodeRef {
	ref := ontology.NodeRef{NotePath: node.Path, Kind: "CODE_FILE", TypeName: "CodeFile"}
	if node.Anchor != nil {
		ref.Kind = "CODE_SYMBOL"
		ref.TypeName = "CodeSymbol"
		ref.NodeID = node.Anchor.AnchorID
		ref.Fragment = "symbol:" + firstNonEmpty(node.Anchor.FQN, node.Anchor.Symbol, node.Anchor.AnchorID)
	}
	return ref
}

func isCodeNodeKind(kind ontology.NodeKind) bool {
	switch kind {
	case "CODE_FILE", "CODE_SYMBOL", "MODULE":
		return true
	default:
		return false
	}
}

func allowsCodeFileFallback(ref ontology.NodeRef) bool {
	if ref.Kind != "" && ref.Kind != ontology.NodeKindNote && ref.Kind != ontology.NodeKindSection {
		return false
	}
	if strings.TrimSpace(ref.NodeID) != "" || strings.TrimSpace(ref.Structural) != "" {
		return false
	}
	// A catalog miss may still name an indexed code symbol. Do not use the
	// filename extension to decide: rootCode confirms code ownership before it
	// returns a code record.
	return true
}

func (e *executor) locatorGraphQLValue(locator ontology.NodeLocator, set ast.SelectionSet) map[string]any {
	kind := locator.Kind
	if kind == "" {
		kind = locator.Ref.Kind
	}
	target := locator.LinkTarget
	return e.resolveObject(set, func(field *ast.Field) any {
		switch field.Name {
		case "ref":
			return e.nodeRefGraphQLValue(locator.Ref, field.SelectionSet)
		case "kind":
			return graphQLNodeKind(kind)
		case "sourceLocator":
			return locator.SourceLocator
		case "status":
			return string(locator.Status)
		case "diagnostics":
			return e.locatorDiagnosticsGraphQLValue(locator.Diagnostics, field.SelectionSet)
		case "fixActions":
			return e.locatorFixActionsGraphQLValue(locator.FixActions, field.SelectionSet)
		case "exists":
			return target != nil && target.Exists
		case "requiresFix":
			if target == nil {
				return locator.Status == ontology.NodeLocatorRequiresFix
			}
			return target.RequiresFix
		}
		if target == nil {
			return nil
		}
		switch field.Name {
		case "durability":
			return emptyNil(target.Durability)
		case "revision":
			return emptyNil(target.Revision)
		case "linkTarget":
			return e.linkTargetGraphQLValue(*target, field.SelectionSet)
		case "wikilink":
			return target.Wikilink
		case "markdown":
			return target.Markdown
		}
		return nil
	})
}

// nodeRefGraphQLValue also keeps the fields the request left out, under their
// schema names. Saved-query views rebuild a row's identity from Result.Data; the
// ordered response drops the extras.
func (e *executor) nodeRefGraphQLValue(ref ontology.NodeRef, set ast.SelectionSet) map[string]any {
	kind := graphQLNodeKind(ref.Kind)
	fields := map[string]any{
		"ref":        publicLocatorKey(ref),
		"notePath":   notePathForNodeKind(kind, ref.NotePath),
		"path":       ref.NotePath,
		"fragment":   emptyNil(ref.Fragment),
		"kind":       kind,
		"nodeId":     emptyNil(ref.NodeID),
		"structural": emptyNil(ref.Structural),
		"typeName":   emptyNil(ref.TypeName),
	}
	out := e.resolveObject(set, func(field *ast.Field) any { return fields[field.Name] })
	for name, value := range fields {
		if _, selected := out[name]; !selected {
			out[name] = value
		}
	}
	return out
}

func publicLocatorKey(ref ontology.NodeRef) string {
	if !strings.Contains(ref.NotePath, "#") || isCodeNodeKind(ref.Kind) {
		return queryLocatorKey(ref)
	}
	// A literal hash in the path is indistinguishable from the fragment separator.
	identity := ontology.NodeRef{Kind: ref.Kind, NotePath: ref.NotePath}
	if ref.Kind != ontology.NodeKindNote {
		switch {
		case strings.HasPrefix(ref.Fragment, "^") || ontology.IsRecordSelector(ref.Fragment):
			identity.Fragment = ref.Fragment
		case ref.Structural != "":
			identity.Structural = ref.Structural
		default:
			identity.Fragment = ref.Fragment
			identity.NodeID = ref.NodeID
		}
	}
	encoded, _ := json.Marshal(identity)
	return string(encoded)
}

func notePathForNodeKind(kind string, notePath string) any {
	switch kind {
	case "NOTE", "SECTION", "EMBEDDED":
		return notePath
	default:
		return nil
	}
}

func graphQLNodeKind(kind ontology.NodeKind) string {
	switch kind {
	case ontology.NodeKindNote:
		return "NOTE"
	case ontology.NodeKindSection:
		return "SECTION"
	case ontology.NodeKindEmbedded:
		return "EMBEDDED"
	case "CODE_SYMBOL":
		return "CODE_SYMBOL"
	case "MODULE":
		return "MODULE"
	default:
		return "CODE_FILE"
	}
}

func emptyNil(value string) any {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return value
}

func (e *executor) linkTargetGraphQLValue(target ontology.NodeLinkTarget, set ast.SelectionSet) map[string]any {
	return e.resolveObject(set, func(field *ast.Field) any {
		switch field.Name {
		case "ref":
			return e.nodeRefGraphQLValue(target.Ref, field.SelectionSet)
		case "markdown":
			return target.Markdown
		case "wikilink":
			return target.Wikilink
		case "displayLabel":
			return target.DisplayLabel
		case "exists":
			return target.Exists
		case "requiresFix":
			return target.RequiresFix
		case "blockId":
			return target.BlockID
		case "durability":
			return emptyNil(target.Durability)
		case "revision":
			return emptyNil(target.Revision)
		}
		return nil
	})
}

func (e *executor) locatorDiagnosticsGraphQLValue(diagnostics []ontology.NodeLinkDiagnostic, set ast.SelectionSet) []any {
	out := make([]any, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		out = append(out, e.resolveObject(set, func(field *ast.Field) any {
			switch field.Name {
			case "code":
				return diagnostic.Code
			case "notePath":
				return emptyNil(diagnostic.NotePath)
			case "ref":
				if diagnostic.Ref.IsZero() {
					return nil
				}
				return e.nodeRefGraphQLValue(diagnostic.Ref, field.SelectionSet)
			case "blockId":
				return emptyNil(diagnostic.BlockID)
			case "message":
				return diagnostic.Message
			}
			return nil
		}))
	}
	return out
}

func (e *executor) locatorFixActionsGraphQLValue(actions []ontology.NodeLinkFixAction, set ast.SelectionSet) []any {
	out := make([]any, 0, len(actions))
	for _, action := range actions {
		out = append(out, e.resolveObject(set, func(field *ast.Field) any {
			switch field.Name {
			case "ref":
				return e.nodeRefGraphQLValue(action.Ref, field.SelectionSet)
			case "blockId":
				return action.BlockID
			}
			return nil
		}))
	}
	return out
}

func queryLocatorKey(ref ontology.NodeRef) string {
	ref.NotePath = strings.TrimSpace(ref.NotePath)
	ref.Fragment = strings.TrimSpace(ref.Fragment)
	ref.NodeID = strings.TrimSpace(ref.NodeID)
	ref.Structural = strings.TrimSpace(ref.Structural)
	if ref.Kind == ontology.NodeKindNote {
		return ref.NotePath
	}
	if ref.Fragment != "" {
		return ref.String()
	}
	if ref.NodeID != "" {
		if fragment := queryFragmentFromSectionID(ref.NotePath, ref.NodeID); fragment != "" {
			return ref.NotePath + "#" + fragment
		}
		return ref.NotePath + "#node:" + ref.NodeID
	}
	if ref.Structural != "" {
		return ref.NotePath + "#struct:" + ref.Structural
	}
	return ref.String()
}

func queryFragmentFromSectionID(notePath, id string) string {
	id = strings.TrimSpace(id)
	prefix := strings.TrimSpace(notePath) + "#"
	if strings.HasPrefix(id, prefix) {
		return strings.TrimPrefix(id, prefix)
	}
	if idx := strings.LastIndex(id, "#"); idx >= 0 && idx+1 < len(id) {
		return id[idx+1:]
	}
	return ""
}
