package query

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/vektah/gqlparser/v2/ast"
)

func (idx *schemaMapIndex) collectInboundEdges() {
	rootedInterfaceLinks := map[string]map[string]string{}
	for ifaceName, iface := range idx.schema.Interfaces {
		if !publicDiscoveryType(ifaceName) || idx.exec.Schema.Types[ifaceName] == nil || idx.rootsByType[ifaceName] == nil {
			continue
		}
		rootedInterfaceLinks[ifaceName] = map[string]string{}
		for _, f := range iface.Fields {
			if f != nil && f.Kind == ontoschema.FieldKindLink && publicDiscoveryType(f.TypeName) {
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
				list:             f.List,
				indexedFilterOps: indexedOps,
				targetKeys:       targetKeys,
			}
			idx.inboundLinks[f.TypeName] = append(idx.inboundLinks[f.TypeName], edge)
			if f.TypeName != "Note" && f.TypeName != "Node" && f.TypeName != "Section" {
				for _, impl := range idx.implementors[f.TypeName] {
					idx.inboundLinks[impl] = append(idx.inboundLinks[impl], edge)
				}
			}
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
					list:             f.List,
					indexedFilterOps: indexedOps,
					targetKeys:       targetKeys,
				}
				idx.inboundLinks[target] = append(idx.inboundLinks[target], edge)
				if target != "Note" && target != "Node" && target != "Section" {
					for _, impl := range idx.implementors[target] {
						idx.inboundLinks[impl] = append(idx.inboundLinks[impl], edge)
					}
				}
			}
		case ontoschema.FieldKindSection:
			if !publicDiscoveryType(f.TypeName) || idx.exec.Schema.Types[f.TypeName] == nil {
				return
			}
			idx.inboundLinks[f.TypeName] = append(idx.inboundLinks[f.TypeName], inboundSchemaEdge{
				source:   sourceName,
				viaField: f.Name,
				kind:     "contains",
				list:     f.List,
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
			if f.Kind == ontoschema.FieldKindLink && coveredByRootedInterface(nt.Implements, f.Name, f.TypeName, rootedInterfaceLinks) {
				continue
			}
			recordEdge(name, f)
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

func (idx *schemaMapIndex) entry(name string) SchemaMapType {
	if existing, ok := idx.entries[name]; ok {
		return existing
	}
	entry := idx.buildEntry(name)
	idx.entries[name] = entry
	return entry
}

func (idx *schemaMapIndex) buildEntry(name string) SchemaMapType {
	def := idx.exec.Schema.Types[name]
	entry := SchemaMapType{
		Name: name,
		Kind: mapDefKind(def),
		Root: idx.rootsByType[name],
	}

	var authoredFields []*ontoschema.Field
	var keyField string
	if nt := idx.schema.Types[name]; nt != nil {
		entry.Role = string(ontoschema.EffectiveTypeRole(nt))
		if nt.LabelAuthored && strings.TrimSpace(nt.Label) != "" && nt.Label != nt.Name {
			entry.Label = strings.TrimSpace(nt.Label)
		}
		if len(nt.DeclaredTypes) > 0 {
			aliases := make([]string, 0, len(nt.DeclaredTypes))
			for _, a := range nt.DeclaredTypes {
				if trimmed := strings.TrimSpace(a); trimmed != "" && trimmed != nt.Name {
					aliases = append(aliases, trimmed)
				}
			}
			sort.Strings(aliases)
			entry.Aliases = slices.Compact(aliases)
		}
		entry.Description = compactMapText(nt.Description, schemaMapMaxDescriptionRunes)
		if pref := nt.PreferredIdentifierField(); pref != nil {
			keyField = pref.Name
		} else if strings.TrimSpace(nt.KeyField) != "" {
			keyField = strings.TrimSpace(nt.KeyField)
		} else {
			for _, f := range nt.Fields {
				if f != nil && f.IsIdentifier {
					keyField = f.Name
					break
				}
			}
		}
		entry.KeyField = keyField
		entry.Implements = publicAuthoredInterfaces(idx.schema, idx.exec, nt.Implements)
		authoredFields = nt.Fields
	} else if iface := idx.schema.Interfaces[name]; iface != nil {
		entry.Role = string(ontoschema.TypeRoleInterface)
		if strings.TrimSpace(iface.Label) != "" && iface.Label != iface.Name {
			entry.Label = strings.TrimSpace(iface.Label)
		}
		entry.Description = compactMapText(iface.Description, schemaMapMaxDescriptionRunes)
		entry.Implements = publicAuthoredInterfaces(idx.schema, idx.exec, iface.Implements)
		entry.Implementors = capStringSlice(idx.implementors[name], schemaMapMaxRelationsPerDirection)
		authoredFields = iface.Fields
	} else if def != nil {
		entry.Description = compactMapText(def.Description, schemaMapMaxDescriptionRunes)
		if def.Kind == ast.Interface {
			for _, impl := range idx.exec.Schema.PossibleTypes[def.Name] {
				if publicDiscoveryType(impl.Name) {
					entry.Implementors = append(entry.Implementors, impl.Name)
				}
			}
			sort.Strings(entry.Implementors)
			entry.Implementors = capStringSlice(entry.Implementors, schemaMapMaxRelationsPerDirection)
		}
	}

	if len(authoredFields) > 0 {
		idx.populateAuthoredMembers(&entry, def, authoredFields, keyField)
	} else if def != nil {
		idx.populateASTFallbackMembers(&entry, def)
	}

	idx.populateInboundRelations(&entry, def, authoredFields)
	entry.Example = idx.buildExample(name, entry)
	return entry
}

func (idx *schemaMapIndex) populateAuthoredMembers(entry *SchemaMapType, def *ast.Definition, authoredFields []*ontoschema.Field, keyField string) {
	var fields []SchemaMapField
	var outbound []SchemaMapRelation

	for _, f := range authoredFields {
		if f == nil || def == nil {
			continue
		}
		astField := def.Fields.ForName(f.Name)
		if astField == nil {
			continue
		}
		switch f.Kind {
		case ontoschema.FieldKindScalar, ontoschema.FieldKindEnum:
			mf := SchemaMapField{
				Name:        f.Name,
				Type:        astField.Type.String(),
				Kind:        string(f.Kind),
				Required:    f.Required,
				List:        f.List,
				Identifier:  f.IsIdentifier || f.IsPreferredIdentifier,
				PreferredID: f.IsPreferredIdentifier,
			}
			if capInfo, ok := ontoschema.FieldQueryCapabilityForField(idx.schema, f); ok {
				mf.IndexedFilterOps = append([]string(nil), capInfo.IndexedFilterOps...)
				mf.ResidualFilterOps = append([]string(nil), capInfo.ResidualFilterOps...)
				mf.Sortable = capInfo.Sortable
				mf.Groupable = capInfo.Groupable
			}
			if f.Kind == ontoschema.FieldKindEnum {
				if enumType := idx.schema.EnumTypes[f.TypeName]; enumType != nil {
					for _, val := range enumType.Values {
						if val == nil || val.Name == "" {
							continue
						}
						if len(mf.EnumValues) >= schemaMapMaxEnumValues {
							break
						}
						mf.EnumValues = append(mf.EnumValues, val.Name)
					}
				}
			}
			fields = append(fields, mf)
			if f.Kind == ontoschema.FieldKindScalar && f.Record != nil && f.Record.References != nil {
				for _, target := range schemaMapReferenceTargets(f.Record.References) {
					if !publicDiscoveryType(target) || idx.exec.Schema.Types[target] == nil {
						continue
					}
					rel := SchemaMapRelation{
						Field:            f.Name,
						Target:           target,
						Kind:             "reference",
						List:             f.List,
						Required:         f.Required,
						IndexedFilterOps: append([]string(nil), mf.IndexedFilterOps...),
					}
					if len(f.Record.References.TargetKeys) > 0 {
						rel.TargetKeys = append([]string(nil), f.Record.References.TargetKeys...)
					}
					outbound = append(outbound, rel)
				}
			}
		case ontoschema.FieldKindLink:
			if !publicDiscoveryType(f.TypeName) {
				continue
			}
			rel := SchemaMapRelation{
				Field:       f.Name,
				Target:      f.TypeName,
				Kind:        "link",
				List:        f.List,
				Required:    f.Required,
				HasFirstArg: astField.Arguments.ForName("first") != nil,
				Inverse:     f.Inverse,
			}
			if capInfo, ok := ontoschema.FieldQueryCapabilityForField(idx.schema, f); ok {
				rel.IndexedFilterOps = append([]string(nil), capInfo.IndexedFilterOps...)
			}
			if f.Record != nil && f.Record.References != nil && len(f.Record.References.TargetKeys) > 0 {
				rel.TargetKeys = append([]string(nil), f.Record.References.TargetKeys...)
			}
			outbound = append(outbound, rel)
		case ontoschema.FieldKindSection:
			if !publicDiscoveryType(f.TypeName) {
				continue
			}
			outbound = append(outbound, SchemaMapRelation{
				Field:       f.Name,
				Target:      f.TypeName,
				Kind:        "contains",
				List:        f.List,
				Required:    f.Required,
				HasFirstArg: astField.Arguments.ForName("first") != nil,
			})
		case ontoschema.FieldKindNeighbor:
			if !publicDiscoveryType(f.TypeName) {
				continue
			}
			if f.Direction == ontoschema.NeighborDirectionInbound {
				continue
			}
			outbound = append(outbound, SchemaMapRelation{
				Field:       f.Name,
				Target:      f.TypeName,
				Kind:        "neighbors",
				Direction:   string(f.Direction),
				List:        f.List,
				Required:    f.Required,
				HasFirstArg: astField.Arguments.ForName("first") != nil,
				CountField:  relationCountFieldName(def, f.Name),
			})
		case ontoschema.FieldKindReverse:
			// Handled in populateInboundRelations.
		}
	}

	sortMapFields(fields, keyField)
	if len(fields) > schemaMapMaxFieldsPerType {
		entry.OmittedFields = len(fields) - schemaMapMaxFieldsPerType
		fields = fields[:schemaMapMaxFieldsPerType]
	}
	entry.Fields = fields

	sortMapRelations(outbound)
	if len(outbound) > schemaMapMaxRelationsPerDirection {
		entry.OmittedRelations += len(outbound) - schemaMapMaxRelationsPerDirection
		outbound = outbound[:schemaMapMaxRelationsPerDirection]
	}
	entry.Outbound = outbound
}

func (idx *schemaMapIndex) populateASTFallbackMembers(entry *SchemaMapType, def *ast.Definition) {
	if def.Kind == ast.Enum {
		var values []string
		for _, val := range def.EnumValues {
			if len(values) >= schemaMapMaxEnumValues {
				break
			}
			values = append(values, val.Name)
		}
		if len(values) > 0 {
			entry.Fields = []SchemaMapField{{Name: def.Name, Type: def.Name, Kind: "enum", EnumValues: values}}
		}
		return
	}
	var fields []SchemaMapField
	var outbound []SchemaMapRelation
	for _, astField := range def.Fields {
		if strings.HasPrefix(astField.Name, "__") {
			continue
		}
		targetName := astField.Type.Name()
		if !publicDiscoveryType(targetName) {
			continue
		}
		targetDef := idx.exec.Schema.Types[targetName]
		if targetDef == nil {
			continue
		}
		if targetDef.Kind == ast.Scalar || targetDef.Kind == ast.Enum {
			kind := "scalar"
			if targetDef.Kind == ast.Enum {
				kind = "enum"
			}
			fields = append(fields, SchemaMapField{
				Name:     astField.Name,
				Type:     astField.Type.String(),
				Kind:     kind,
				Required: astField.Type.NonNull,
				List:     isASTListType(astField.Type),
			})
		} else if targetDef.Kind == ast.Object || targetDef.Kind == ast.Interface {
			outbound = append(outbound, SchemaMapRelation{
				Field:       astField.Name,
				Target:      targetName,
				Kind:        "link",
				List:        isASTListType(astField.Type),
				Required:    astField.Type.NonNull,
				HasFirstArg: astField.Arguments.ForName("first") != nil,
			})
		}
	}
	sortMapFields(fields, "")
	if len(fields) > schemaMapMaxFieldsPerType {
		entry.OmittedFields = len(fields) - schemaMapMaxFieldsPerType
		fields = fields[:schemaMapMaxFieldsPerType]
	}
	entry.Fields = fields
	sortMapRelations(outbound)
	if len(outbound) > schemaMapMaxRelationsPerDirection {
		entry.OmittedRelations += len(outbound) - schemaMapMaxRelationsPerDirection
		outbound = outbound[:schemaMapMaxRelationsPerDirection]
	}
	entry.Outbound = outbound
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
				inbound = append(inbound, SchemaMapRelation{
					Field:       f.Name,
					ViaField:    f.ReverseField,
					Source:      f.TypeName,
					Kind:        "reverse",
					List:        f.List,
					Required:    f.Required,
					HasFirstArg: astField.Arguments.ForName("first") != nil,
					CountField:  relationCountFieldName(def, f.Name),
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
					CountField:  relationCountFieldName(def, f.Name),
				})
			}
		}
	}

	seen := map[string]bool{}
	for _, edge := range idx.inboundLinks[entry.Name] {
		if edge.kind == "link" {
			alreadyCovered := false
			for _, cov := range covered {
				if cov.viaField == edge.viaField && ontoschema.TypeMatchesOrImplements(idx.schema, edge.source, cov.sourceType) {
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
		inbound = append(inbound, SchemaMapRelation{
			ViaField:         edge.viaField,
			Source:           edge.source,
			Kind:             edge.kind,
			List:             edge.list,
			IndexedFilterOps: append([]string(nil), edge.indexedFilterOps...),
			TargetKeys:       append([]string(nil), edge.targetKeys...),
		})
	}

	sortMapRelations(inbound)
	if len(inbound) > schemaMapMaxRelationsPerDirection {
		entry.OmittedRelations += len(inbound) - schemaMapMaxRelationsPerDirection
		inbound = inbound[:schemaMapMaxRelationsPerDirection]
	}
	entry.Inbound = inbound
}

func (idx *schemaMapIndex) buildExample(name string, entry SchemaMapType) string {
	def := idx.exec.Schema.Types[name]
	if def == nil || (def.Kind != ast.Object && def.Kind != ast.Interface) {
		return ""
	}
	if entry.Root != nil {
		return idx.buildRootExample(entry.Root.Name, def, entry)
	}
	// For section/embedded types without their own root, synthesize an example
	// through the first parent type that exposes a typed root and contains it.
	for _, rel := range entry.Inbound {
		if rel.Kind != "contains" || rel.Source == "" || rel.ViaField == "" {
			continue
		}
		parentRoot := idx.rootsByType[rel.Source]
		parentDef := idx.exec.Schema.Types[rel.Source]
		if parentRoot == nil || parentDef == nil {
			continue
		}
		containsField := parentDef.Fields.ForName(rel.ViaField)
		if containsField == nil {
			continue
		}
		parentLeaves := idx.pickLeafSelections(parentDef, "", nil, 1)
		childLeaves := idx.pickLeafSelections(def, entry.KeyField, entry.Fields, 3)
		if len(childLeaves) == 0 {
			continue
		}
		nestedCall := rel.ViaField
		if containsField.Arguments.ForName("first") != nil {
			nestedCall = fmt.Sprintf("%s(first: %d)", rel.ViaField, schemaMapExampleFirst)
		}
		rootCall := idx.boundedRootCall(parentRoot.Name)
		selection := append(parentLeaves, fmt.Sprintf("%s { %s }", nestedCall, strings.Join(childLeaves, " ")))
		candidate := fmt.Sprintf("{ %s { %s } }", rootCall, strings.Join(selection, " "))
		if _, errs := Prepare(idx.exec, candidate); len(errs) == 0 {
			return candidate
		}
	}
	return ""
}

func (idx *schemaMapIndex) buildRootExample(rootName string, def *ast.Definition, entry SchemaMapType) string {
	rootCall := idx.boundedRootCall(rootName)
	leaves := idx.pickLeafSelections(def, entry.KeyField, entry.Fields, 3)
	if len(leaves) == 0 {
		return ""
	}
	leafOnly := fmt.Sprintf("{ %s { %s } }", rootCall, strings.Join(leaves, " "))

	var relationSelections []string
	if relSel := idx.pickRelationSelection(def, entry.Outbound); relSel != "" {
		relationSelections = append(relationSelections, relSel)
	}
	if relSel := idx.pickRelationSelection(def, entry.Inbound); relSel != "" && len(relationSelections) == 0 {
		relationSelections = append(relationSelections, relSel)
	}
	if len(relationSelections) > 0 {
		withRel := fmt.Sprintf("{ %s { %s %s } }", rootCall, strings.Join(leaves, " "), strings.Join(relationSelections, " "))
		if _, errs := Prepare(idx.exec, withRel); len(errs) == 0 {
			return withRel
		}
	}
	if _, errs := Prepare(idx.exec, leafOnly); len(errs) == 0 {
		return leafOnly
	}
	return ""
}

func (idx *schemaMapIndex) boundedRootCall(rootName string) string {
	if idx.exec.Schema.Query != nil {
		if f := idx.exec.Schema.Query.Fields.ForName(rootName); f != nil && f.Arguments.ForName("first") != nil {
			return fmt.Sprintf("%s(first: %d)", rootName, schemaMapExampleFirst)
		}
	}
	return rootName
}

func (idx *schemaMapIndex) pickLeafSelections(def *ast.Definition, keyField string, fields []SchemaMapField, limit int) []string {
	var out []string
	seen := map[string]bool{}
	add := func(fieldName string) {
		if fieldName == "" || seen[fieldName] || len(out) >= limit {
			return
		}
		f := def.Fields.ForName(fieldName)
		if f == nil || len(f.Arguments) > 0 || !isASTLeafType(idx.exec.Schema, f.Type.Name()) {
			return
		}
		seen[fieldName] = true
		out = append(out, fieldName)
	}
	add("title")
	if keyField != "" {
		add(keyField)
	}
	for _, f := range fields {
		if len(out) >= limit {
			break
		}
		add(f.Name)
	}
	if len(out) == 0 {
		for _, fallback := range []string{"id", "nodeId", "path"} {
			add(fallback)
		}
	}
	if len(out) == 0 {
		for _, f := range def.Fields {
			if strings.HasPrefix(f.Name, "__") {
				continue
			}
			add(f.Name)
			if len(out) > 0 {
				break
			}
		}
	}
	return out
}

func (idx *schemaMapIndex) pickRelationSelection(def *ast.Definition, rels []SchemaMapRelation) string {
	for _, preferredKinds := range [][]string{{"reverse", "link", "neighbors"}, {"contains"}} {
		for _, rel := range rels {
			if rel.Field == "" || !slices.Contains(preferredKinds, rel.Kind) {
				continue
			}
			astField := def.Fields.ForName(rel.Field)
			if astField == nil {
				continue
			}
			targetDef := idx.exec.Schema.Types[astField.Type.Name()]
			if targetDef == nil || (targetDef.Kind != ast.Object && targetDef.Kind != ast.Interface) {
				continue
			}
			targetKey := ""
			if nt := idx.schema.Types[targetDef.Name]; nt != nil {
				if pref := nt.PreferredIdentifierField(); pref != nil {
					targetKey = pref.Name
				} else {
					targetKey = nt.KeyField
				}
			}
			subLeaves := idx.pickLeafSelections(targetDef, targetKey, nil, 1)
			if len(subLeaves) == 0 {
				continue
			}
			call := rel.Field
			if astField.Arguments.ForName("first") != nil {
				call = fmt.Sprintf("%s(first: %d)", rel.Field, schemaMapExampleFirst)
			}
			return fmt.Sprintf("%s { %s }", call, strings.Join(subLeaves, " "))
		}
	}
	return ""
}

func publicAuthoredInterfaces(schema *ontoschema.Schema, exec *ExecutableSchema, names []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, name := range names {
		if name == "" || seen[name] || !publicDiscoveryType(name) || exec.Schema.Types[name] == nil {
			continue
		}
		if schema.Interfaces[name] == nil && name != "Section" {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func relationCountFieldName(def *ast.Definition, fieldName string) string {
	if def == nil || fieldName == "" {
		return ""
	}
	candidate := fieldName + "Count"
	if def.Fields.ForName(candidate) != nil {
		return candidate
	}
	return ""
}

func mapDefKind(def *ast.Definition) string {
	if def == nil {
		return "type"
	}
	switch def.Kind {
	case ast.Interface:
		return "interface"
	case ast.Enum:
		return "enum"
	case ast.InputObject:
		return "input"
	case ast.Union:
		return "union"
	case ast.Scalar:
		return "scalar"
	default:
		return "type"
	}
}

func isASTListType(typ *ast.Type) bool {
	return typ != nil && typ.Elem != nil
}

func isASTLeafType(schema *ast.Schema, typeName string) bool {
	if schema == nil || typeName == "" {
		return false
	}
	def := schema.Types[typeName]
	return def != nil && (def.Kind == ast.Scalar || def.Kind == ast.Enum)
}

func sortMapFields(fields []SchemaMapField, keyField string) {
	sort.Slice(fields, func(i, j int) bool {
		pi := fieldSortRank(fields[i], keyField)
		pj := fieldSortRank(fields[j], keyField)
		if pi != pj {
			return pi < pj
		}
		return fields[i].Name < fields[j].Name
	})
}

func fieldSortRank(f SchemaMapField, keyField string) int {
	switch {
	case f.PreferredID || (keyField != "" && f.Name == keyField):
		return 0
	case f.Identifier:
		return 1
	case f.Required:
		return 2
	default:
		return 3
	}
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

func compactMapText(raw string, maxRunes int) string {
	collapsed := strings.Join(strings.Fields(raw), " ")
	if collapsed == "" || maxRunes <= 0 {
		return ""
	}
	runes := []rune(collapsed)
	if len(runes) <= maxRunes {
		return collapsed
	}
	if maxRunes <= 3 {
		return string(runes[:maxRunes])
	}
	return strings.TrimRightFunc(string(runes[:maxRunes-3]), unicode.IsSpace) + "..."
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

func capStringSlice(items []string, limit int) []string {
	if len(items) <= limit {
		return append([]string(nil), items...)
	}
	return append([]string(nil), items[:limit]...)
}
