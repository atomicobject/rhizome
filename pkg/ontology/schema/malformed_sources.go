package schema

import (
	"path/filepath"
	"slices"

	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// MalformedSource is a note whose metadata, or whole source when Fatal, did not parse.
type MalformedSource struct {
	Path string
	// TypeName is the type the note resolved to without its metadata.
	TypeName string
	Fatal    bool
	// HasMetadata is false for formats such as YAML that never carry tags or properties.
	HasMetadata bool
}

// CouldHide reports whether source could hold records of typeName that the
// index does not: its path admits the type, but the metadata that decides the
// type did not read, or nothing in the source was read. A note already
// resolved to the type hides nothing. The default type has no selectors, so it
// is never reported.
func (s *Schema) CouldHide(typeName string, source MalformedSource) bool {
	noteType := s.Types[typeName]
	if noteType == nil {
		return false
	}
	if EffectiveTypeRole(noteType) == TypeRoleNote {
		return source.TypeName != typeName && noteType.couldTake(source)
	}
	if noteType.SourceShape != "" {
		// @source selects by path alone, so only an unread body hides these records.
		return source.Fatal && (len(noteType.SourceMatchers) == 0 || slices.ContainsFunc(noteType.SourceMatchers, source.couldMatch))
	}
	if s.contains(source.TypeName, typeName, nil) {
		return false
	}
	for name, host := range s.Types {
		if host != nil && EffectiveTypeRole(host) == TypeRoleNote && s.contains(name, typeName, nil) && host.couldTake(source) {
			return true
		}
	}
	return false
}

func (t *NoteType) couldTake(source MalformedSource) bool {
	return slices.ContainsFunc(t.Matchers, source.couldMatch) &&
		(t.AdmissionMatchers == nil || slices.ContainsFunc(t.AdmissionMatchers, source.couldMatch))
}

// couldMatch decides paths and leaves every term that reads metadata open.
func (source MalformedSource) couldMatch(matcher *NoteMatcher) bool {
	if matcher.Expression == nil {
		return matcher.pathCase.Match(matcher.PathPrefix, filepath.ToSlash(source.Path))
	}
	return couldMatch(matcher.Expression, true, func(input *matchInput) (matches, known bool) {
		switch input.Type {
		case matchInputFile:
			return matchSelectorPath(matcher.pathCase, source.Path, input.Value), true
		case matchInputFind:
			if obsidian.FuzzyMatch(input.Value, source.Path) {
				return true, true
			}
		}
		return false, !source.HasMetadata
	})
}

// contains reports whether hostName declares sections of typeName at any depth.
func (s *Schema) contains(hostName, typeName string, seen []string) bool {
	host := s.Types[hostName]
	if host == nil || slices.Contains(seen, hostName) {
		return false
	}
	seen = append(seen, hostName)
	return slices.ContainsFunc(host.Fields, func(field *Field) bool {
		return field.Kind == FieldKindSection && (TypeMatchesOrImplements(s, typeName, field.TypeName) || s.contains(field.TypeName, typeName, seen))
	})
}
