package query

import (
	"iter"
	"sort"
	"strings"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/vektah/gqlparser/v2/ast"
)

// Map lists follow the authored field. A RECORD binding may store its edge
// the other way around. In that case both endpoints need an explicit
// neighborhood direction, even if the edge and field have the same name.
type schemaMapStorage struct {
	typedOnly        bool
	edgeName         string
	forwardDirection string
	reverseDirection string
}

func fieldStorage(f *ontoschema.Field) schemaMapStorage {
	var edge *ontoschema.RecordEdge
	switch {
	case f.RecordContains != nil:
		edge = f.RecordContains.Edge
	case f.Record != nil && f.Record.References != nil:
		edge = f.Record.References.Edge
	default:
		return schemaMapStorage{typedOnly: f.Kind == ontoschema.FieldKindSection}
	}
	if edge == nil {
		return schemaMapStorage{typedOnly: true}
	}
	var storage schemaMapStorage
	if edge.Name != f.Name {
		storage.edgeName = edge.Name
	}
	if edge.Direction == ontoschema.NeighborDirectionInbound {
		storage.forwardDirection = string(ontoschema.NeighborDirectionInbound)
		storage.reverseDirection = string(ontoschema.NeighborDirectionOutbound)
	}
	return storage
}

func (idx *schemaMapIndex) collectInboundEdges() {
	rootedInterfaceLinks := map[string]map[string]string{}
	for ifaceName, iface := range idx.schema.Interfaces {
		if !publicDiscoveryType(ifaceName) || idx.exec.Schema.Types[ifaceName] == nil || idx.rootsByType[ifaceName] == nil {
			continue
		}
		rootedInterfaceLinks[ifaceName] = map[string]string{}
		for _, f := range iface.Fields {
			if f != nil && f.Kind == ontoschema.FieldKindLink && publicDiscoveryType(f.TypeName) && fieldStorage(f) == (schemaMapStorage{}) {
				rootedInterfaceLinks[ifaceName][f.Name] = f.TypeName
			}
		}
	}

	recordEdge := func(sourceName string, f *ontoschema.Field) {
		if f == nil {
			return
		}
		switch f.Kind {
		case ontoschema.FieldKindLink:
			if !publicDiscoveryType(f.TypeName) || idx.exec.Schema.Types[f.TypeName] == nil {
				return
			}
			var indexedOps []string
			if capInfo, ok := ontoschema.FieldQueryCapabilityForField(idx.schema, f); ok {
				indexedOps = capInfo.IndexedFilterOps
			}
			var targetKeys []string
			if f.Record != nil && f.Record.References != nil && len(f.Record.References.TargetKeys) > 0 {
				targetKeys = append([]string(nil), f.Record.References.TargetKeys...)
			}
			edge := inboundSchemaEdge{
				source:           sourceName,
				viaField:         f.Name,
				kind:             "link",
				schemaMapStorage: fieldStorage(f),
				list:             f.List,
				indexedFilterOps: indexedOps,
				targetKeys:       targetKeys,
			}
			idx.inboundLinks[f.TypeName] = append(idx.inboundLinks[f.TypeName], edge)
		case ontoschema.FieldKindScalar:
			if f.Record == nil || f.Record.References == nil {
				return
			}
			var indexedOps []string
			if capInfo, ok := ontoschema.FieldQueryCapabilityForField(idx.schema, f); ok {
				indexedOps = capInfo.IndexedFilterOps
			}
			var targetKeys []string
			if len(f.Record.References.TargetKeys) > 0 {
				targetKeys = append([]string(nil), f.Record.References.TargetKeys...)
			}
			for _, target := range schemaMapReferenceTargets(f.Record.References) {
				if !publicDiscoveryType(target) || idx.exec.Schema.Types[target] == nil {
					continue
				}
				edge := inboundSchemaEdge{
					source:           sourceName,
					viaField:         f.Name,
					kind:             "reference",
					schemaMapStorage: fieldStorage(f),
					list:             f.List,
					indexedFilterOps: indexedOps,
					targetKeys:       targetKeys,
				}
				idx.inboundLinks[target] = append(idx.inboundLinks[target], edge)
			}
		case ontoschema.FieldKindSection:
			if !publicDiscoveryType(f.TypeName) || idx.exec.Schema.Types[f.TypeName] == nil {
				return
			}
			idx.inboundLinks[f.TypeName] = append(idx.inboundLinks[f.TypeName], inboundSchemaEdge{
				source:           sourceName,
				viaField:         f.Name,
				kind:             "contains",
				schemaMapStorage: fieldStorage(f),
				list:             f.List,
			})
		}
	}

	for _, name := range idx.domainTypes {
		if iface := idx.schema.Interfaces[name]; iface != nil {
			if idx.rootsByType[name] == nil {
				continue
			}
			for _, f := range iface.Fields {
				recordEdge(name, f)
			}
			continue
		}
		nt := idx.schema.Types[name]
		if nt == nil {
			continue
		}
		for _, f := range nt.Fields {
			if f == nil {
				continue
			}
			if f.Kind == ontoschema.FieldKindLink && fieldStorage(f) == (schemaMapStorage{}) && coveredByRootedInterface(nt.Implements, f.Name, f.TypeName, rootedInterfaceLinks) {
				continue
			}
			recordEdge(name, f)
		}
	}
}

func isBuiltinSharedTarget(name string) bool {
	switch name {
	case "Note", "NoteNode", "Node", "Section":
		return true
	default:
		return false
	}
}

// Keep each edge under its declared target. Only expand shared targets for
// display. Using them to rank --about would make every note match a link to Note.
func (idx *schemaMapIndex) inboundEdgesFor(typeName string, includeShared bool) iter.Seq2[bool, inboundSchemaEdge] {
	return func(yield func(shared bool, edge inboundSchemaEdge) bool) {
		for _, edge := range idx.inboundLinks[typeName] {
			if !yield(false, edge) {
				return
			}
		}
		for _, target := range idx.exec.Schema.Types[typeName].Interfaces {
			shared := isBuiltinSharedTarget(target)
			if shared && !includeShared {
				continue
			}
			for _, edge := range idx.inboundLinks[target] {
				// Containment is declared for an exact section type.
				if edge.kind != "contains" && !yield(shared, edge) {
					return
				}
			}
		}
	}
}

func coveredByRootedInterface(implements []string, fieldName, targetType string, rooted map[string]map[string]string) bool {
	for _, iface := range implements {
		if fields, ok := rooted[iface]; ok && fields[fieldName] == targetType {
			return true
		}
	}
	return false
}

func (idx *schemaMapIndex) populateInboundRelations(entry *SchemaMapType, def *ast.Definition, authoredFields []*ontoschema.Field) {
	var inbound []SchemaMapRelation
	type reverseCoverage struct {
		sourceType string
		viaField   string
	}
	var covered []reverseCoverage

	if def != nil {
		for _, f := range authoredFields {
			if f == nil || !publicDiscoveryType(f.TypeName) {
				continue
			}
			astField := def.Fields.ForName(f.Name)
			if astField == nil {
				continue
			}
			switch f.Kind {
			case ontoschema.FieldKindReverse:
				storage := idx.reverseStorage(f.TypeName, f.ReverseField)
				inbound = append(inbound, SchemaMapRelation{
					Field:       f.Name,
					ViaField:    f.ReverseField,
					Source:      f.TypeName,
					Kind:        "reverse",
					TypedOnly:   storage.typedOnly,
					Edge:        storage.edgeName,
					Direction:   storage.reverseDirection,
					List:        f.List,
					Required:    f.Required,
					HasFirstArg: astField.Arguments.ForName("first") != nil,
					CountField:  idx.relationCountFieldName(def, f),
				})
				covered = append(covered, reverseCoverage{sourceType: f.TypeName, viaField: f.ReverseField})
			case ontoschema.FieldKindNeighbor:
				if f.Direction != ontoschema.NeighborDirectionInbound && f.Direction != ontoschema.NeighborDirectionBoth {
					continue
				}
				inbound = append(inbound, SchemaMapRelation{
					Field:       f.Name,
					Source:      f.TypeName,
					Kind:        "neighbors",
					Direction:   string(f.Direction),
					List:        f.List,
					Required:    f.Required,
					HasFirstArg: astField.Arguments.ForName("first") != nil,
					CountField:  idx.relationCountFieldName(def, f),
				})
			}
		}
	}

	seen := map[string]bool{}
	var sharedLinks []SchemaMapRelation
	for shared, edge := range idx.inboundEdgesFor(entry.Name, true) {
		if edge.kind == "link" {
			alreadyCovered := false
			for _, cov := range covered {
				if cov.viaField == edge.viaField && (cov.sourceType == edge.source || edge.schemaMapStorage == (schemaMapStorage{})) && ontoschema.TypeMatchesOrImplements(idx.schema, edge.source, cov.sourceType) {
					alreadyCovered = true
					break
				}
			}
			if alreadyCovered {
				continue
			}
		}
		key := edge.kind + "\x00" + edge.source + "\x00" + edge.viaField
		if seen[key] {
			continue
		}
		seen[key] = true
		relation := SchemaMapRelation{
			ViaField:         edge.viaField,
			Source:           edge.source,
			Kind:             edge.kind,
			TypedOnly:        edge.typedOnly,
			Edge:             edge.edgeName,
			Direction:        edge.reverseDirection,
			List:             edge.list,
			IndexedFilterOps: append([]string(nil), edge.indexedFilterOps...),
			TargetKeys:       append([]string(nil), edge.targetKeys...),
		}
		if shared {
			sharedLinks = append(sharedLinks, relation)
		} else {
			inbound = append(inbound, relation)
		}
	}

	// A large number of generic links must not evict type-specific routes.
	sortMapRelations(inbound)
	sortMapRelations(sharedLinks)
	inbound = append(inbound, sharedLinks...)
	if len(inbound) > schemaMapMaxRelationsPerDirection {
		entry.OmittedRelations += len(inbound) - schemaMapMaxRelationsPerDirection
		inbound = inbound[:schemaMapMaxRelationsPerDirection]
	}
	entry.Inbound = inbound
}

func (idx *schemaMapIndex) relationCountFieldName(def *ast.Definition, field *ontoschema.Field) string {
	var authored map[string]*ontoschema.Field
	if note := idx.schema.Types[def.Name]; note != nil {
		authored = note.ByName
	} else if iface := idx.schema.Interfaces[def.Name]; iface != nil {
		authored = iface.ByName
	}
	name := derivedRelationCountName(field, authored)
	if name == "" || def.Fields.ForName(name) == nil {
		return ""
	}
	return name
}

func sortMapRelations(rels []SchemaMapRelation) {
	sort.Slice(rels, func(i, j int) bool {
		if rels[i].Field != rels[j].Field {
			if rels[i].Field == "" {
				return false
			}
			if rels[j].Field == "" {
				return true
			}
			return rels[i].Field < rels[j].Field
		}
		if rels[i].ViaField != rels[j].ViaField {
			return rels[i].ViaField < rels[j].ViaField
		}
		if rels[i].Target != rels[j].Target {
			return rels[i].Target < rels[j].Target
		}
		if rels[i].Source != rels[j].Source {
			return rels[i].Source < rels[j].Source
		}
		return rels[i].Kind < rels[j].Kind
	})
}

func schemaMapReferenceTargets(ref *ontoschema.RecordReferenceBinding) []string {
	if ref == nil {
		return nil
	}
	seen := map[string]bool{}
	var targets []string
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		targets = append(targets, name)
	}
	for _, name := range ref.To {
		add(name)
	}
	for _, target := range ref.Targets {
		add(target.Type)
	}
	sort.Strings(targets)
	return targets
}

// A reverse field can point at an interface whose implementations store the
// same link differently. Advertise shared metadata only on agreement. The
// individual rows still describe any exceptional implementation.
func (idx *schemaMapIndex) reverseStorage(source, field string) schemaMapStorage {
	if note := idx.schema.Types[source]; note != nil {
		if f := note.ByName[field]; f != nil {
			return fieldStorage(f)
		}
		return schemaMapStorage{}
	}
	var shared schemaMapStorage
	for i, name := range idx.implementors[source] {
		note := idx.schema.Types[name]
		if note == nil || note.ByName[field] == nil {
			return schemaMapStorage{}
		}
		current := fieldStorage(note.ByName[field])
		if i > 0 && current != shared {
			return schemaMapStorage{}
		}
		shared = current
	}
	return shared
}
