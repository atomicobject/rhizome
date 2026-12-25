package views

import (
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

// constraintValue reads the value a filter or sort names. Such a name may differ
// in case from the note's, as pushdown.ViewResolver allows.
func constraintValue(row TableRow, selector string) (any, bool) {
	if value, ok := fieldValue(row, selector); ok {
		return value, true
	}
	return sourceFieldValue(row.Fields, selector)
}

func sourceFieldValue(fields map[string]any, selector string) (any, bool) {
	source, name, ok := strings.Cut(selector, ".")
	if !ok || (source != "frontmatter" && source != "inline") {
		return nil, false
	}
	values, _ := fields[source].(map[string]any)
	for key, value := range values {
		if strings.EqualFold(key, name) {
			return value, true
		}
	}
	return nil, false
}

// addWrittenTitle lets every name a view may use for a declared title, such as
// frontmatter.title, read the value in the note. The index holds the shown title.
func addWrittenTitle(fields map[string]any, noteType *ontoschema.NoteType) {
	field := noteType.ByName["title"]
	if !ontology.ReadsNoteTitle(field) {
		return
	}
	source := strings.ToLower(string(field.SourceKind))
	values, _ := fields[source].(map[string]any)
	if value, ok := ontoschema.FrontmatterPathValue(values, field.SourcePath); ok && field.SourcePath != "" {
		values[field.Name] = value
		return
	}
	names := append(ontoschema.FieldSourceNames(field), field.Name)
	for _, name := range names {
		value, ok := sourceFieldValue(fields, source+"."+name)
		if !ok {
			continue
		}
		for _, other := range names {
			if _, ok := sourceFieldValue(fields, source+"."+other); !ok {
				values[other] = value
			}
		}
		return
	}
}
