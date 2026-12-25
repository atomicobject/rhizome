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
	// HasItems is true for formats whose list items the index reads, such as Markdown.
	HasItems bool
}

// MembershipUnknown reports whether the index can be wrong about which typeName
// records source holds: the metadata that decides a type did not read, or
// nothing in the source was read. Terms that name a path still count.
func (s *Schema) MembershipUnknown(typeName string, source MalformedSource) bool {
	noteType := s.Types[typeName]
	if noteType == nil {
		return false
	}
	if EffectiveTypeRole(noteType) == TypeRoleNote {
		return s.noteMembershipUnknown(noteType, source)
	}
	if noteType.SourceShape != "" {
		// @source selects by path alone, so only an unread file hides these
		// records.
		return source.Fatal && (noteType.Record != nil || source.HasItems) &&
			(len(noteType.SourceMatchers) == 0 || slices.ContainsFunc(noteType.SourceMatchers, source.couldMatch))
	}
	for name, host := range s.Types {
		if host != nil && EffectiveTypeRole(host) == TypeRoleNote && s.noteMembershipUnknown(host, source) && s.contains(name, typeName, map[string]bool{}) {
			return true
		}
	}
	return false
}

// noteMembershipUnknown adds to membershipUnknown that a type can lose a note
// to another type that also claims it: the more specific one wins, and a tie
// resolves to neither.
func (s *Schema) noteMembershipUnknown(noteType *NoteType, source MalformedSource) bool {
	if noteType.membershipUnknown(source) {
		return true
	}
	if source.TypeName != noteType.Name {
		return false
	}
	for _, other := range s.Types {
		if other != nil && other != noteType && EffectiveTypeRole(other) == TypeRoleNote && other.membershipUnknown(source) {
			return true
		}
	}
	return false
}

// membershipUnknown reports whether the unread metadata could take source out
// of t, when the note resolved to t, or bring it in, when it did not.
func (t *NoteType) membershipUnknown(source MalformedSource) bool {
	selected := source.couldMatch
	if source.TypeName == t.Name {
		selected = func(matcher *NoteMatcher) bool { return !source.couldMiss(matcher) }
	}
	// A default type has no selectors. It takes a note no other type did.
	member := slices.ContainsFunc(t.Matchers, selected) ||
		t.Default && (source.TypeName == t.Name || source.TypeName == "" && source.HasMetadata)
	member = member && (t.AdmissionMatchers == nil || slices.ContainsFunc(t.AdmissionMatchers, selected))
	return member != (source.TypeName == t.Name)
}

func (source MalformedSource) couldMatch(matcher *NoteMatcher) bool {
	return source.couldEvaluate(matcher, true)
}

func (source MalformedSource) couldMiss(matcher *NoteMatcher) bool {
	return source.couldEvaluate(matcher, false)
}

// couldEvaluate decides paths and leaves every term that reads metadata open.
func (source MalformedSource) couldEvaluate(matcher *NoteMatcher, want bool) bool {
	if matcher.Expression == nil {
		return matcher.pathCase.Match(matcher.PathPrefix, filepath.ToSlash(source.Path)) == want
	}
	return couldMatch(matcher.Expression, want, func(input *matchInput) (matches, known bool) {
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
func (s *Schema) contains(hostName, typeName string, seen map[string]bool) bool {
	host := s.Types[hostName]
	if host == nil || seen[hostName] {
		return false
	}
	seen[hostName] = true
	return slices.ContainsFunc(host.Fields, func(field *Field) bool {
		return field.Kind == FieldKindSection && (TypeMatchesOrImplements(s, typeName, field.TypeName) || s.contains(field.TypeName, typeName, seen))
	})
}
