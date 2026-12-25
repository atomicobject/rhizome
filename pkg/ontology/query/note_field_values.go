package query

import (
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

func (n *noteRecord) hasField(field *ontoschema.Field) bool {
	if n == nil || field == nil {
		return false
	}
	if field.SourcePath != "" {
		if len(n.IndexedFields[strings.ToLower(field.Name)]) > 0 {
			return true
		}
		_, present := ontoschema.FrontmatterPathValue(n.Frontmatter, field.SourcePath)
		return present
	}
	switch field.SourceKind {
	case ontoschema.FieldSourceInline:
		for _, name := range ontoschema.FieldSourceNames(field) {
			if _, present := caseInsensitiveLookup(n.InlineProps, name); present {
				return true
			}
		}
		return false
	default:
		for _, name := range ontoschema.FieldSourceNames(field) {
			if _, present := caseInsensitiveLookup(n.Frontmatter, name); present {
				return true
			}
		}
		return false
	}
}

func (n *noteRecord) fieldValues(field *ontoschema.Field) []string {
	if n == nil || field == nil {
		return nil
	}
	if texts, ok := n.NumberText[field.Name]; ok {
		return append([]string(nil), texts...)
	}
	if field.SourcePath != "" {
		if rows := n.IndexedFields[strings.ToLower(field.Name)]; len(rows) > 0 {
			values := make([]string, len(rows))
			for i, row := range rows {
				values[i] = row.ValueText
			}
			return values
		}
		value, _ := ontoschema.FrontmatterPathValue(n.Frontmatter, field.SourcePath)
		return ontology.FieldTextValues(field, value)
	}
	switch field.SourceKind {
	case ontoschema.FieldSourceInline:
		for _, name := range ontoschema.FieldSourceNames(field) {
			values, _ := caseInsensitiveLookup(n.InlineProps, name)
			if normalized := normalizeStrings(values); len(normalized) > 0 {
				return normalized
			}
		}
		return nil
	default:
		for _, name := range ontoschema.FieldSourceNames(field) {
			value, present := caseInsensitiveLookup(n.Frontmatter, name)
			if present && value != nil {
				return ontology.FieldTextValues(field, value)
			}
		}
		return nil
	}
}

func caseInsensitiveLookup[T any](values map[string]T, key string) (T, bool) {
	if value, ok := values[key]; ok {
		return value, true
	}
	needle := strings.ToLower(strings.TrimSpace(key))
	for currentKey, value := range values {
		if strings.ToLower(strings.TrimSpace(currentKey)) == needle {
			return value, true
		}
	}
	var zero T
	return zero, false
}
