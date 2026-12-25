package ontology

import (
	"slices"
	"strings"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

// WrittenTitleField names the rows that keep a declared title as written, beside
// the title rows that can hold the shown one. A view reads them as
// frontmatter.title.
const WrittenTitleField = "title@written"

// HasWrittenTitle reports whether a note's declared field has written title rows.
func HasWrittenTitle(field *ontoschema.Field) bool {
	return field != nil && field.Name == "title" && field.Kind == ontoschema.FieldKindScalar && !field.List &&
		ontoschema.ScalarKindForType(field.TypeName) == ontoschema.ScalarKindString
}

// ReadsNoteTitle reports whether a note's declared field answers with the title
// shown for the note, which can come from its heading. The built-in title hides
// a declared one, so filters and sorts must read what is shown. An identifier
// or a value that is not text stays the authored value. So does the title of a
// type that also declares Title, because the two fields share index rows.
func ReadsNoteTitle(noteType *ontoschema.NoteType, field *ontoschema.Field) bool {
	return noteType != nil && HasWrittenTitle(field) && !field.IsIdentifier &&
		!slices.ContainsFunc(noteType.Fields, func(other *ontoschema.Field) bool {
			return other != nil && other.Name != "title" && strings.EqualFold(other.Name, "title")
		})
}

// RowField returns the declared field whose values the index stores under name.
func RowField(noteType *ontoschema.NoteType, name string) *ontoschema.Field {
	if noteType == nil {
		return nil
	}
	if name == WrittenTitleField {
		name = "title"
	}
	return noteType.ByName[name]
}
