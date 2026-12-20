package views

import (
	"strings"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

func allTypesDeclareField(schema *ontoschema.Schema, typeNames []string, fieldName string) bool {
	if schema == nil || len(typeNames) == 0 {
		return false
	}
	for _, tn := range typeNames {
		nt := schema.Types[tn]
		if nt == nil || nt.ByName[fieldName] == nil {
			return false
		}
	}
	return true
}

func anyTypeIdentifierField(schema *ontoschema.Schema, typeNames []string, fieldName string) bool {
	if schema == nil {
		return false
	}
	for _, tn := range typeNames {
		if nt := schema.Types[tn]; nt != nil {
			if f := nt.ByName[fieldName]; f != nil && f.IsIdentifier {
				return true
			}
		}
	}
	return false
}

// uniformFieldSourceBinding verifies every implementor binds fieldName with the
// same SourceKind and authored property name so interface facets, groups,
// lifecycle counts, field fills, and date statistics cannot disagree.
func uniformFieldSourceBinding(schema *ontoschema.Schema, typeNames []string, fieldName string) (ontoschema.FieldSource, string, bool) {
	if schema == nil || len(typeNames) == 0 {
		return "", "", false
	}
	var wantKind ontoschema.FieldSource
	var wantProp string
	for i, tn := range typeNames {
		nt := schema.Types[tn]
		if nt == nil {
			return "", "", false
		}
		f := nt.ByName[fieldName]
		if f == nil || f.SourcePath != "" {
			return "", "", false
		}
		prop := ""
		if f.SourceKind == ontoschema.FieldSourceFrontmatter || f.SourceKind == ontoschema.FieldSourceInline {
			prop = firstNonEmpty(f.Source, f.Name)
		}
		if i == 0 {
			wantKind = f.SourceKind
			wantProp = prop
		} else if wantKind != f.SourceKind || wantProp != prop {
			return "", "", false
		}
	}
	return wantKind, wantProp, true
}

// allTypesFacetValueKindEligible verifies every concrete implementor declares
// fieldName as an enum or string/url/id scalar (not relation, int, float, bool,
// or date/datetime) so mixed interface facets never lose JSON scalar types.
func allTypesFacetValueKindEligible(schema *ontoschema.Schema, typeNames []string, fieldName string) (allEnum bool, ok bool) {
	if schema == nil || len(typeNames) == 0 || fieldName == "" {
		return false, false
	}
	allEnum = true
	for _, tn := range typeNames {
		nt := schema.Types[tn]
		if nt == nil {
			return false, false
		}
		f := nt.ByName[fieldName]
		if f == nil {
			return false, false
		}
		switch f.Kind {
		case ontoschema.FieldKindEnum:
		case ontoschema.FieldKindScalar:
			allEnum = false
			fc, okCap := ontoschema.FieldQueryCapabilityForField(schema, f)
			if !okCap {
				return false, false
			}
			vk := strings.ToLower(strings.TrimSpace(fc.ValueKind))
			if vk != "string" && vk != "url" && vk != "id" {
				return false, false
			}
		default:
			return false, false
		}
	}
	return allEnum, true
}

// isStrictlyCheckboxItemType reports whether typeName is an embedded node type
// backed exclusively by CHECKBOX_ITEM sources (never SECTION, LIST_ITEM, or
// RECORD), guaranteeing canonical "true"/"false" checkbox values.
func isStrictlyCheckboxItemType(schema *ontoschema.Schema, typeName string) bool {
	if schema == nil {
		return false
	}
	nt := schema.Types[typeName]
	if nt == nil || nt.Role != ontoschema.TypeRoleEmbeddedNode {
		return false
	}
	if nt.SourceShape != "" && nt.SourceShape != ontoschema.EmbeddedSourceShapeCheckboxItem {
		return false
	}
	matched := nt.SourceShape == ontoschema.EmbeddedSourceShapeCheckboxItem
	for _, parent := range schema.Types {
		if parent == nil {
			continue
		}
		for _, f := range parent.Fields {
			if f == nil || f.Kind != ontoschema.FieldKindSection || f.TypeName != typeName {
				continue
			}
			if f.EmbeddedSourceShape != ontoschema.EmbeddedSourceShapeCheckboxItem {
				return false
			}
			matched = true
		}
	}
	return matched
}

func primaryDateFieldKinds(schema *ontoschema.Schema, typeNames []string, fieldName string) (allDate, allDateTime bool) {
	if schema == nil || len(typeNames) == 0 {
		return false, false
	}
	allDate, allDateTime = true, true
	for _, tn := range typeNames {
		nt := schema.Types[tn]
		if nt == nil || nt.ByName[fieldName] == nil || nt.ByName[fieldName].Kind != ontoschema.FieldKindScalar {
			return false, false
		}
		k := ontoschema.ScalarKindForType(nt.ByName[fieldName].TypeName)
		allDate = allDate && k == ontoschema.ScalarKindDate
		allDateTime = allDateTime && k == ontoschema.ScalarKindDateTime
	}
	return allDate, allDateTime
}

func fieldMayRepeatInIndex(schema *ontoschema.Schema, typeNames []string, fieldName string) bool {
	if schema == nil {
		return true
	}
	for _, tn := range typeNames {
		nt := schema.Types[tn]
		if nt == nil {
			return true
		}
		f := nt.ByName[fieldName]
		if f == nil || f.List || f.SourceKind == ontoschema.FieldSourceInline {
			return true
		}
	}
	return false
}

// schemaCapabilitiesEligibleForIndexed rejects schema-knowable incompatibilities
// (such as faceted relation fields like category: Category @link, faceted
// non-string scalars, or non-uniform interface bindings) before any SQLite
// snapshot, assessment, or aggregate query runs.
func schemaCapabilitiesEligibleForIndexed(
	schema *ontoschema.Schema,
	typeNames []string,
	profile *ontoschema.TypeProfile,
	schemaCaps []FieldCapability,
) bool {
	for _, cap := range schemaCaps {
		if cap.Key == "" || cap.Key == "hasIssues" || cap.Key == "resolvedType" || cap.Key == "tags" {
			continue
		}
		if !couldExposeCapabilityValues(cap.Key) {
			continue
		}
		if normalizedValueKind(cap.ValueKind) == "relation" {
			return false
		}
		if !cap.schemaOrderKnown {
			continue
		}
		vk := strings.ToLower(strings.TrimSpace(cap.ValueKind))
		if vk != "string" && vk != "enum" && vk != "url" && vk != "id" {
			return false
		}
		canonical := cap.CanonicalField
		if canonical == "" {
			continue
		}
		if _, okKind := allTypesFacetValueKindEligible(schema, typeNames, canonical); !okKind {
			return false
		}
		if !allTypesMatchIndexedDisplay(schema, typeNames, canonical) ||
			!allTypesDeclareField(schema, typeNames, canonical) ||
			anyTypeIdentifierField(schema, typeNames, canonical) {
			return false
		}
		if _, _, okBind := uniformFieldSourceBinding(schema, typeNames, canonical); !okBind {
			return false
		}
	}
	if profile != nil {
		if profile.LifecycleField != "" {
			if !allTypesMatchIndexedDisplay(schema, typeNames, profile.LifecycleField) {
				return false
			}
			if _, _, okBind := uniformFieldSourceBinding(schema, typeNames, profile.LifecycleField); !okBind {
				return false
			}
			if lc, ok := resolveCapability(schemaCaps, profile.LifecycleField); ok && lc.List {
				return false
			}
		}
		if profile.PrimaryDateField != "" {
			if dc, ok := resolveCapability(schemaCaps, profile.PrimaryDateField); ok {
				if dc.List || !allTypesMatchIndexedDisplay(schema, typeNames, dc.CanonicalField) {
					return false
				}
				if _, _, okBind := uniformFieldSourceBinding(schema, typeNames, dc.CanonicalField); !okBind {
					return false
				}
				if allDate, allDateTime := primaryDateFieldKinds(schema, typeNames, dc.CanonicalField); !allDate && !allDateTime {
					return false
				}
			}
		}
	}
	return true
}

func knownEnumValueMap(schema *ontoschema.Schema, typeName string) map[string]string {
	if schema == nil || schema.EnumTypes == nil {
		return nil
	}
	et := schema.EnumTypes[typeName]
	if et == nil {
		return nil
	}
	out := make(map[string]string, len(et.Values))
	for _, v := range et.Values {
		if v == nil || v.Name == "" {
			continue
		}
		norm := strings.ToLower(strings.TrimSpace(v.Name))
		if existing, dup := out[norm]; dup && existing != v.Name {
			// Case-colliding enum values cannot map uniquely by value_norm.
			return nil
		}
		out[norm] = v.Name
	}
	return out
}
