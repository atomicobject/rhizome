package ontology

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

// ProjectedEditFieldValue returns the exact edit-level value and kind ("unset",
// "null", "scalar", "list", "raw-list", or "object") currently stored for
// fieldName on projection without collapsing empty lists, blank list elements,
// empty scalars, or null values together.
func ProjectedEditFieldValue(projection *NodeProjection, fieldName string) ([]string, string, bool) {
	if projection == nil {
		return nil, "", false
	}
	binding, ok := projection.Fields[fieldName]
	if !ok {
		return nil, "", false
	}
	var field *ontoschema.Field
	if projection.Type != nil {
		field = projection.Type.ByName[fieldName]
	}
	if projection.Ref.Kind == NodeKindNote && field != nil && field.SourceKind == ontoschema.FieldSourceFrontmatter && field.SourcePath == "" {
		if frontmatter := projectionFrontmatter(projection); frontmatter != nil {
			if values, kind, found := frontmatterEditFieldValue(frontmatter, field); found {
				return values, kind, true
			}
		}
	}
	if !binding.Present {
		return nil, "unset", true
	}
	kind := "scalar"
	if field != nil && (field.List || field.Kind == ontoschema.FieldKindLink) {
		kind = "list"
	}
	values := slices.Clone(binding.Values)
	if kind == "scalar" && len(values) == 0 {
		values = []string{""}
	}
	if kind == "list" && values == nil {
		values = []string{}
	}
	return values, kind, true
}

// ProjectedFieldMatchesValue reports whether fieldName on projection already
// holds desiredKind/desiredValues for no-op pruning. Mismatched scalar/list
// cardinality returns false so invalid edits still reach validation rather than
// being pruned. Non-empty single scalars (such as a single relation stored as a
// YAML string) match their single-item list form, while null, empty list [],
// blank item [""], empty scalar "", and unset remain distinct so writes that
// change representation are never pruned.
func ProjectedFieldMatchesValue(projection *NodeProjection, fieldName, desiredKind string, desiredValues []string) bool {
	if projection != nil && projection.Type != nil {
		if field := projection.Type.ByName[fieldName]; field != nil && desiredKind != "unset" && field.Kind != ontoschema.FieldKindLink {
			if (desiredKind == "list") != field.List {
				return false
			}
		}
	}
	values, kind, ok := ProjectedEditFieldValue(projection, fieldName)
	if !ok {
		return false
	}
	values, kind = projectedValueInStatedForm(desiredKind, values, kind)
	return equalEditFieldValue(kind, values, desiredKind, desiredValues)
}

// ProjectedFieldMatchesExpected reports whether the field on projection matches
// an explicit caller witness without conflating empty lists, blank items, empty
// scalars, null values, or unset fields. Null list/relation keys and blank
// single relations match the empty-list witness that workspace editors emit.
func ProjectedFieldMatchesExpected(projection *NodeProjection, fieldName, expectedKind string, expectedValues []string) bool {
	if projection == nil {
		return false
	}
	if strings.EqualFold(fieldName, "title") {
		if _, ok := projection.Fields[fieldName]; !ok {
			return equalEditFieldValue("scalar", []string{projectedNodeTitle(projection)}, expectedKind, expectedValues)
		}
	}
	values, kind, ok := ProjectedEditFieldValue(projection, fieldName)
	if !ok {
		return false
	}
	var field *ontoschema.Field
	if projection.Type != nil {
		field = projection.Type.ByName[fieldName]
	}
	values, kind = witnessValueInStatedForm(field, expectedKind, values, kind)
	return equalEditFieldValue(kind, values, expectedKind, expectedValues)
}

func witnessValueInStatedForm(field *ontoschema.Field, expectedKind string, values []string, kind string) ([]string, string) {
	if kind == "null" {
		if field != nil && (field.List || field.Kind == ontoschema.FieldKindLink) {
			if expectedKind == "list" {
				return []string{}, "list"
			}
			return nil, "list"
		}
		return []string{""}, "scalar"
	}
	if (kind == "raw-list" || kind == "object") && expectedKind == "scalar" {
		return values, "scalar"
	}
	if expectedKind == "list" && kind == "scalar" && len(values) == 1 && values[0] == "" && field != nil && field.Kind == ontoschema.FieldKindLink {
		return []string{}, "list"
	}
	return projectedValueInStatedForm(expectedKind, values, kind)
}

func projectionFrontmatter(projection *NodeProjection) map[string]any {
	if projection == nil {
		return nil
	}
	if projection.Snapshot != nil && projection.Snapshot.Frontmatter != nil {
		return projection.Snapshot.Frontmatter
	}
	if projection.RootSnapshot != nil && projection.RootSnapshot.Metadata != nil {
		return projection.RootSnapshot.Metadata
	}
	return nil
}

func frontmatterEditFieldValue(frontmatter map[string]any, field *ontoschema.Field) ([]string, string, bool) {
	if field == nil {
		return nil, "", false
	}
	present := false
	for _, name := range ontoschema.FieldSourceNames(field) {
		raw, ok := lookupProperty(frontmatter, name)
		present = present || ok
		if !ok || raw == nil {
			continue
		}
		values, kind := rawEditFieldValue(field, raw)
		return values, kind, true
	}
	if !present {
		return nil, "unset", true
	}
	return nil, "null", true
}

func rawEditFieldValue(field *ontoschema.Field, raw any) ([]string, string) {
	switch typed := raw.(type) {
	case []any:
		values := make([]string, 0, len(typed))
		hasNull := false
		for _, item := range typed {
			if item == nil {
				hasNull = true
				continue
			}
			values = append(values, rawEditListItem(field, item))
		}
		if hasNull {
			return []string{marshalCanonicalEditValue(field, typed)}, "raw-list"
		}
		return values, "list"
	case []string:
		values := make([]string, 0, len(typed))
		for _, item := range typed {
			values = append(values, normalizeFieldValue(field, item))
		}
		return values, "list"
	case map[string]any, map[any]any:
		return []string{marshalCanonicalEditValue(field, typed)}, "object"
	case string:
		return []string{normalizeFieldValue(field, typed)}, "scalar"
	default:
		values := FieldTextValues(field, typed)
		if len(values) == 0 {
			return []string{fmt.Sprint(typed)}, "scalar"
		}
		return normalizeFieldValues(field, values), "scalar"
	}
}

func marshalCanonicalEditValue(field *ontoschema.Field, raw any) string {
	normalized := normalizeCanonicalEditValue(field, raw)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(normalized); err != nil {
		return fmt.Sprintf("%#v", normalized)
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

func normalizeCanonicalEditValue(field *ontoschema.Field, raw any) any {
	switch typed := raw.(type) {
	case nil:
		return nil
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = normalizeCanonicalEditValue(field, item)
		}
		return out
	case []string:
		out := make([]string, len(typed))
		for i, item := range typed {
			out[i] = normalizeFieldValue(field, item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, v := range typed {
			out[k] = normalizeCanonicalEditValue(field, v)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(typed))
		for k, v := range typed {
			out[fmt.Sprint(k)] = normalizeCanonicalEditValue(field, v)
		}
		return out
	default:
		return rawEditListItem(field, typed)
	}
}

func rawEditListItem(field *ontoschema.Field, item any) string {
	switch typed := item.(type) {
	case string:
		return normalizeFieldValue(field, typed)
	default:
		if values := FieldTextValues(field, typed); len(values) == 1 {
			return normalizeFieldValue(field, values[0])
		}
		return fmt.Sprint(typed)
	}
}

// projectedValueInStatedForm converts only a non-empty single scalar (such as a
// singular relation stored as a YAML string) into the single-item list form that
// callers state. Empty scalars, empty lists, blank list elements, null values,
// and objects keep their exact kind so none can masquerade as another.
func projectedValueInStatedForm(expectedKind string, values []string, kind string) ([]string, string) {
	if expectedKind == kind || expectedKind == "unset" || len(values) != 1 || values[0] == "" {
		return values, kind
	}
	if kind == "scalar" && expectedKind == "list" {
		return values, "list"
	}
	return values, kind
}
