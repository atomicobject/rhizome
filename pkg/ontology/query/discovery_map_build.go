package query

import (
	"slices"
	"sort"
	"strings"
	"unicode"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/vektah/gqlparser/v2/ast"
)

func (idx *schemaMapIndex) entry(name string) SchemaMapType {
	if existing, ok := idx.entries[name]; ok {
		return existing
	}
	entry := idx.buildEntry(name)
	idx.entries[name] = entry
	return entry
}

func (idx *schemaMapIndex) identify(name string) (SchemaMapType, []*ontoschema.Field) {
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
		// A stored record key can have a different public field name.
		if keyField == "" && nt.Record != nil && nt.Record.Key.Field != "" {
			for _, f := range nt.Fields {
				if f != nil && f.Record != nil && f.Record.Path.Text == nt.Record.Key.Field && def.Fields.ForName(f.Name) != nil {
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
		entry.Implementors = idx.implementors[name]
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
		}
	}

	return entry, authoredFields
}

func (idx *schemaMapIndex) buildEntry(name string) SchemaMapType {
	entry, authoredFields := idx.identify(name)
	if idx.previews != nil && !idx.previews[name] {
		item := SchemaMapType{Name: name, Kind: entry.Kind, Label: entry.Label, KeyField: entry.KeyField}
		if entry.Root != nil {
			item.Root = &SchemaMapRoot{Name: entry.Root.Name}
		}
		return item
	}
	def := idx.exec.Schema.Types[name]
	if nt := idx.schema.Types[name]; nt != nil {
		src := &SchemaMapSource{Paths: nt.Paths}
		if len(nt.SourcePaths) > 0 {
			src.Paths = nt.SourcePaths
		}
		if nt.Record != nil {
			src.Select = nt.Record.Select.Text
			src.Key = nt.Record.Key.Field
		}
		if len(src.Paths) > 0 || src.Select != "" {
			entry.Source = src
		}
	}
	if len(authoredFields) > 0 {
		idx.populateAuthoredMembers(&entry, def, authoredFields, entry.KeyField)
	} else if def != nil {
		idx.populateASTFallbackMembers(&entry, def)
	}

	idx.populateInboundRelations(&entry, def, authoredFields)
	entry.Example = idx.buildExample(name, entry)
	entry.Lookup = idx.keyLookup(entry)
	if idx.previews != nil {
		// Include one-hop directions without repeating operator lists per column.
		for _, f := range entry.Fields {
			entry.FieldNames = append(entry.FieldNames, f.Name)
		}
		entry.Fields = nil
		for _, relations := range [][]SchemaMapRelation{entry.Inbound, entry.Outbound} {
			for i := range relations {
				relations[i].IndexedFilterOps = nil
				relations[i].TargetKeys = nil
			}
		}
	}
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
		storage := fieldStorage(f)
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
						TypedOnly:        storage.typedOnly,
						Edge:             storage.edgeName,
						Direction:        storage.forwardDirection,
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
				TypedOnly:   storage.typedOnly,
				Edge:        storage.edgeName,
				Direction:   storage.forwardDirection,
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
				TypedOnly:   storage.typedOnly,
				Edge:        storage.edgeName,
				Direction:   storage.forwardDirection,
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

func capStringSlice(items []string, limit int) []string {
	if len(items) <= limit {
		return append([]string(nil), items...)
	}
	return append([]string(nil), items[:limit]...)
}
