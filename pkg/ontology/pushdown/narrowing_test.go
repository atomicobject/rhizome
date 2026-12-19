package pushdown

import (
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/stretchr/testify/require"
)

func narrowingTestSchema() *ontoschema.Schema {
	return &ontoschema.Schema{
		Types: map[string]*ontoschema.NoteType{
			"KeyedA": {
				Name:   "KeyedA",
				Role:   ontoschema.TypeRoleEmbeddedNode,
				Record: &ontoschema.RecordSourceBinding{Key: ontoschema.RecordKey{Field: "id"}},
				ByName: map[string]*ontoschema.Field{},
			},
			"KeyedB": {
				Name:   "KeyedB",
				Role:   ontoschema.TypeRoleEmbeddedNode,
				Record: &ontoschema.RecordSourceBinding{Key: ontoschema.RecordKey{MappingKey: true}},
				ByName: map[string]*ontoschema.Field{},
			},
			"KeyedAuthoredRef": {
				Name:   "KeyedAuthoredRef",
				Role:   ontoschema.TypeRoleEmbeddedNode,
				Record: &ontoschema.RecordSourceBinding{Key: ontoschema.RecordKey{Field: "id"}},
				ByName: map[string]*ontoschema.Field{
					"ref": {Name: "ref", Kind: ontoschema.FieldKindScalar, TypeName: "String"},
				},
			},
			"Positional": {
				Name:   "Positional",
				Role:   ontoschema.TypeRoleEmbeddedNode,
				Record: &ontoschema.RecordSourceBinding{Key: ontoschema.RecordKey{Positional: true}},
				ByName: map[string]*ontoschema.Field{},
			},
			"ActionItem": {
				Name:   "ActionItem",
				Role:   ontoschema.TypeRoleEmbeddedNode,
				ByName: map[string]*ontoschema.Field{},
			},
			"EffortNote": {
				Name:   "EffortNote",
				Role:   ontoschema.TypeRoleNote,
				ByName: map[string]*ontoschema.Field{},
			},
		},
	}
}

func TestCandidateNarrowing_NotePathContains(t *testing.T) {
	schema := narrowingTestSchema()

	got := CandidateNarrowing(schema, []string{"ActionItem"}, []FilterInput{
		{Field: "notePath", Op: "contains", Value: " Focus/ "},
		{Field: "path", Op: "CONTAINS", Value: "focus/"},
		{Field: "path", Op: "contains", Value: "2026"},
		{Field: "notePath", Op: "contains", Value: "   "},
		{Field: "notePath", Op: "contains", Value: "bad\x00path"},
		{Field: "notePath", Op: "neq", Value: "other/"},
		{Field: "title", Op: "contains", Value: "hello"},
	})
	require.Equal(t, readmodel.NodeCandidateNarrowing{
		NotePathContains: []string{"focus/", "2026"},
	}, got)

	unicodeGot := CandidateNarrowing(schema, []string{"EffortNote"}, []FilterInput{
		{Field: "notePath", Op: "contains", Value: "Ärger/"},
	})
	require.Equal(t, readmodel.NodeCandidateNarrowing{
		NotePathContains: []string{"ärger/"},
	}, unicodeGot)
}

func TestCandidateNarrowing_KeyedRecordRefFragments(t *testing.T) {
	schema := narrowingTestSchema()

	t.Run("single keyed record eq normalizes case whitespace and hash in path", func(t *testing.T) {
		got := CandidateNarrowing(schema, []string{"KeyedA"}, []FilterInput{
			{Field: "ref", Op: "eq", Value: " Docs/C#/Model.YAML#RECORD:V1:ABCDEF0123 "},
		})
		require.Equal(t, []string{"record:v1:abcdef0123"}, got.Fragments)
	})

	t.Run("empty op defaults to eq and works on homogeneous keyed record interface", func(t *testing.T) {
		got := CandidateNarrowing(schema, []string{"KeyedA", "KeyedB"}, []FilterInput{
			{Field: "ref", Value: "model/a.yaml#record:v1:abc"},
		})
		require.Equal(t, []string{"record:v1:abc"}, got.Fragments)
	})

	t.Run("in requires every value to carry a canonical keyed fragment", func(t *testing.T) {
		got := CandidateNarrowing(schema, []string{"KeyedA"}, []FilterInput{
			{Field: "ref", Op: "in", Values: []string{"b.yaml#record:v1:bbb", "a.yaml#record:v1:aaa", "a.yaml#RECORD:V1:AAA"}},
		})
		require.Equal(t, []string{"record:v1:aaa", "record:v1:bbb"}, got.Fragments)

		partial := CandidateNarrowing(schema, []string{"KeyedA"}, []FilterInput{
			{Field: "ref", Op: "in", Values: []string{"a.yaml#record:v1:aaa", "no-fragment"}},
		})
		require.Empty(t, partial.Fragments)
	})

	t.Run("multiple ref filters intersect or keep smallest set when disjoint", func(t *testing.T) {
		shared := CandidateNarrowing(schema, []string{"KeyedA"}, []FilterInput{
			{Field: "ref", Op: "in", Values: []string{"a.yaml#record:v1:111", "b.yaml#record:v1:222"}},
			{Field: "ref", Op: "eq", Value: "b.yaml#record:v1:222"},
		})
		require.Equal(t, []string{"record:v1:222"}, shared.Fragments)

		disjoint := CandidateNarrowing(schema, []string{"KeyedA"}, []FilterInput{
			{Field: "ref", Op: "in", Values: []string{"a.yaml#record:v1:111", "b.yaml#record:v1:222"}},
			{Field: "ref", Op: "eq", Value: "c.yaml#record:v1:333"},
		})
		require.Equal(t, []string{"record:v1:333"}, disjoint.Fragments)
	})

	t.Run("rejects unsupported refs and non-keyed types", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			types  []string
			filter FilterInput
		}{
			{"no hash", []string{"KeyedA"}, FilterInput{Field: "ref", Op: "eq", Value: "no-match"}},
			{"positional fragment", []string{"KeyedA"}, FilterInput{Field: "ref", Op: "eq", Value: "m.yaml#record-pos:v1:hash:abc"}},
			{"empty digest", []string{"KeyedA"}, FilterInput{Field: "ref", Op: "eq", Value: "m.yaml#record:v1:"}},
			{"non-ascii fragment", []string{"KeyedA"}, FilterInput{Field: "ref", Op: "eq", Value: "m.yaml#record:v1:café"}},
			{"contains op", []string{"KeyedA"}, FilterInput{Field: "ref", Op: "contains", Value: "m.yaml#record:v1:abc"}},
			{"positional type", []string{"Positional"}, FilterInput{Field: "ref", Op: "eq", Value: "m.yaml#record:v1:abc"}},
			{"mixed keyed and positional", []string{"KeyedA", "Positional"}, FilterInput{Field: "ref", Op: "eq", Value: "m.yaml#record:v1:abc"}},
			{"checkbox embedded type", []string{"ActionItem"}, FilterInput{Field: "ref", Op: "eq", Value: "m.md#record:v1:abc"}},
			{"note type", []string{"EffortNote"}, FilterInput{Field: "ref", Op: "eq", Value: "m.md#record:v1:abc"}},
			{"authored ref field", []string{"KeyedAuthoredRef"}, FilterInput{Field: "ref", Op: "eq", Value: "m.yaml#record:v1:abc"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got := CandidateNarrowing(schema, tc.types, []FilterInput{tc.filter})
				require.True(t, got.Empty(), "expected no narrowing for %s, got %+v", tc.name, got)
			})
		}
	})
}
