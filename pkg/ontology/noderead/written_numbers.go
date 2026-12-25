package noderead

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

// projectedNumberText returns NumberText for a projected note.
func projectedNumberText(projection *ontology.NodeProjection) map[string][]string {
	if projection.Type == nil || projection.Ref.Kind != ontology.NodeKindNote {
		return nil
	}
	frontmatter := projectionFrontmatter(projection)
	var out map[string][]string
	for _, field := range projection.Type.Fields {
		if ontology.KeepsWrittenNumber(field, frontmatterFieldValue(frontmatter, field)) {
			if out == nil {
				out = map[string][]string{}
			}
			out[field.Name] = append([]string(nil), projection.Fields[field.Name].Values...)
		}
	}
	return out
}

// readNumberTextLocked sets NumberText on saved notes from their index rows. It
// reads no rows unless a String or ID field holds such a number.
func (s *Scope) readNumberTextLocked(ctx context.Context, paths []string, records map[string]NodeRecord) error {
	if s.service.Schema == nil {
		return nil
	}
	var candidates []string
	for _, path := range paths {
		for _, value := range records[path].Frontmatter {
			if holdsDecimal(value) {
				candidates = append(candidates, path)
				break
			}
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	types, err := s.typesByPathsLocked(ctx, candidates)
	if err != nil {
		return err
	}
	fieldsByPath := make(map[string][]*ontoschema.Field)
	var selected []NodeRecord
	var names []string
	for _, path := range candidates {
		record := records[path]
		noteType := s.service.Schema.Types[types[path].TypeName]
		if noteType == nil {
			continue
		}
		for _, field := range noteType.Fields {
			if ontology.KeepsWrittenNumber(field, frontmatterFieldValue(record.Frontmatter, field)) {
				fieldsByPath[path] = append(fieldsByPath[path], field)
				names = append(names, writtenRowName(field))
			}
		}
		if len(fieldsByPath[path]) > 0 {
			selected = append(selected, record)
		}
	}
	if len(selected) == 0 {
		return nil
	}
	slices.Sort(names)
	rows, err := s.indexedRecordFieldValues(ctx, selected, slices.Compact(names))
	if err != nil {
		return err
	}
	for _, record := range selected {
		record.NumberText = map[string][]string{}
		for _, field := range fieldsByPath[record.Path] {
			var texts []string
			for _, row := range rows[RefIdentityKey(record.Ref)] {
				if strings.EqualFold(row.FieldName, writtenRowName(field)) {
					texts = append(texts, row.ValueText)
				}
			}
			values := ontology.FieldTextValues(field, frontmatterFieldValue(record.Frontmatter, field))
			if len(texts) != len(values) {
				continue
			}
			for i, text := range texts {
				// The rows can lag behind the note's metadata after an edit.
				if ontology.SameNumber(text, values[i]) {
					values[i] = text
				}
			}
			record.NumberText[field.Name] = values
		}
		records[record.Path] = record
	}
	return nil
}

func holdsDecimal(value any) bool {
	switch value := value.(type) {
	case float64, json.Number:
		return true
	case []any:
		return slices.ContainsFunc(value, holdsDecimal)
	case map[string]any:
		for _, item := range value {
			if holdsDecimal(item) {
				return true
			}
		}
	}
	return false
}

func writtenRowName(field *ontoschema.Field) string {
	if ontology.HasWrittenTitle(field) {
		return ontology.WrittenTitleField
	}
	return field.Name
}

// frontmatterFieldValue returns the authored value a frontmatter field reads.
func frontmatterFieldValue(frontmatter map[string]any, field *ontoschema.Field) any {
	if field == nil {
		return nil
	}
	if field.SourcePath != "" {
		value, _ := ontoschema.FrontmatterPathValue(frontmatter, field.SourcePath)
		return value
	}
	for _, name := range ontoschema.FieldSourceNames(field) {
		if value, _ := caseInsensitiveValue(frontmatter, name); value != nil {
			return value
		}
	}
	return nil
}
