package ontology

import (
	"fmt"
	"strings"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

func extractFieldValues(doc *noteDoc, field *ontoschema.Field) ([]string, bool) {
	if doc == nil || field == nil {
		return nil, false
	}
	if field.SourcePath != "" {
		value, present := ontoschema.FrontmatterPathValue(doc.Frontmatter, field.SourcePath)
		return FieldTextValues(field, value), present
	}
	present := false
	for _, name := range ontoschema.FieldSourceNames(field) {
		if field.SourceKind == ontoschema.FieldSourceInline {
			raw, ok := lookupProperty(doc.Inline, name)
			present = present || ok
			if values := normalizeStringValues(raw); len(values) > 0 {
				return values, true
			}
			continue
		}
		value, ok := lookupProperty(doc.Frontmatter, name)
		present = present || ok
		// A null key allows an alias to supply the value. An empty list does not.
		if value != nil {
			return FieldTextValues(field, value), true
		}
	}
	return nil, present
}

func lookupProperty[T any](values map[string]T, key string) (T, bool) {
	if value, ok := values[key]; ok {
		return value, true
	}
	needle := strings.ToLower(strings.TrimSpace(key))
	var matched string
	var value T
	found := false
	for name, candidate := range values {
		if strings.ToLower(strings.TrimSpace(name)) == needle && (!found || name < matched) {
			matched, value, found = name, candidate, true
		}
	}
	return value, found
}

func normalizeStringValues(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		out = append(out, value)
	}
	return out
}

func validateScalarValue(raw string, field *ontoschema.Field, schema *ontoschema.Schema) bool {
	raw = strings.TrimSpace(raw)
	switch field.Kind {
	case ontoschema.FieldKindEnum:
		return ontoschema.EnumTypeForName(schema, field.TypeName).HasValue(raw)
	case ontoschema.FieldKindScalar:
		_, ok := ontoschema.ParseScalar(field, raw)
		return ok
	default:
		return true
	}
}

// UnwrapLinkValue removes balanced wikilink markup and an authored alias.
// Plain values retain their literal punctuation.
func UnwrapLinkValue(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "[[") && strings.HasSuffix(raw, "]]") {
		raw = strings.TrimPrefix(strings.TrimSuffix(raw, "]]"), "[[")
		if idx := strings.Index(raw, "|"); idx >= 0 {
			raw = raw[:idx]
		}
	}
	return strings.TrimSpace(raw)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return ""
}

func stringValue(v interface{}) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}
