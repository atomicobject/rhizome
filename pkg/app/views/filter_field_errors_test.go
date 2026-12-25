package views

import (
	"context"
	"testing"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
	"github.com/stretchr/testify/require"
)

// SPEC-0136 R8: a view filter that would silently match nothing is an error
// naming the field, as in GraphQL; fields views can evaluate stay filterable.
func TestViewFiltersRejectUnknownFieldsAndUncountableComputedRelations(t *testing.T) {
	t.Parallel()
	schema := &ontoschema.Schema{Types: map[string]*ontoschema.NoteType{
		"Task": {Name: "Task", Implements: []string{"Work"}, Fields: []*ontoschema.Field{
			{Name: "summary", Kind: ontoschema.FieldKindScalar, TypeName: "String", SourceKind: ontoschema.FieldSourceFrontmatter},
			{Name: "meetings", Kind: ontoschema.FieldKindReverse, TypeName: "Meeting", List: true},
			{Name: "lead", Kind: ontoschema.FieldKindNeighbor, TypeName: "Person"},
		}},
		"Bug": {Name: "Bug", Implements: []string{"Work"}, Fields: []*ontoschema.Field{
			{Name: "severity", Kind: ontoschema.FieldKindScalar, TypeName: "String", SourceKind: ontoschema.FieldSourceFrontmatter},
		}},
	}}
	resolver := defaultSourceResolver{opts: ServiceOptions{Schema: schema}}
	typeView := viewconfig.ViewDefinition{ID: "tasks", SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Task"}}
	interfaceView := viewconfig.ViewDefinition{ID: "work", SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyInterface, Interface: "Work"}}
	resolve := func(view viewconfig.ViewDefinition, field string) error {
		_, err := resolver.ResolveSource(context.Background(), view, ExecuteRequest{Filters: []viewconfig.FilterSpec{{Field: field, Op: "exists"}}})
		return err
	}

	for _, field := range []string{"summary", "Summary", "frontmatter.summary", "frontmatter.undeclared", "inline.anything", "title", "path", "notePath", "resolvedType", "updatedAt", "hasIssues", "tags", "stale", "meetings"} {
		require.NoError(t, resolve(typeView, field), field)
	}
	require.NoError(t, resolve(interfaceView, "severity"), "a field one implementor declares")

	for field, message := range map[string]string{
		"nope": `unknown filter field "nope"`,
		"lead": `filter field "lead" is a computed @neighbors or @reverse relation`,
	} {
		err := resolve(typeView, field)
		require.ErrorIs(t, err, ErrInvalidRequest, field)
		require.ErrorContains(t, err, message)
	}
	require.ErrorContains(t, resolve(interfaceView, "nope"), `unknown filter field "nope"`)
}

func TestViewFiltersRejectMalformedTypedRangeBounds(t *testing.T) {
	t.Parallel()
	taskType := &ontoschema.NoteType{
		Name: "Task", Implements: []string{"Work"},
		Fields: []*ontoschema.Field{
			{Name: "due", Kind: ontoschema.FieldKindScalar, TypeName: "Date", Source: "due", SourceKind: ontoschema.FieldSourceFrontmatter},
			{Name: "at", Kind: ontoschema.FieldKindScalar, TypeName: "DateTime", Source: "at", SourceKind: ontoschema.FieldSourceFrontmatter},
			{Name: "rank", Kind: ontoschema.FieldKindScalar, TypeName: "Int", Source: "rank", SourceKind: ontoschema.FieldSourceFrontmatter},
			{Name: "score", Kind: ontoschema.FieldKindScalar, TypeName: "Float", Source: "score", SourceKind: ontoschema.FieldSourceFrontmatter},
			{Name: "label", Kind: ontoschema.FieldKindScalar, TypeName: "String", Source: "label", SourceKind: ontoschema.FieldSourceFrontmatter},
		},
		ByName: map[string]*ontoschema.Field{},
	}
	for _, field := range taskType.Fields {
		taskType.ByName[field.Name] = field
	}
	schema := &ontoschema.Schema{Types: map[string]*ontoschema.NoteType{"Task": taskType}}
	resolver := defaultSourceResolver{opts: ServiceOptions{Schema: schema}}
	typeView := viewconfig.ViewDefinition{ID: "tasks", SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Task"}}
	interfaceView := viewconfig.ViewDefinition{ID: "work", SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyInterface, Interface: "Work"}}

	for _, filter := range []viewconfig.FilterSpec{
		{Field: "due", Op: "lte", Value: "next week"},
		{Field: "due", Op: "lte", Value: "2025-02-30"},
		{Field: "frontmatter.due", Op: "gt", Value: "next week"},
		{Field: "at", Op: "lt", Value: "2026-03"},
		{Field: "rank", Op: "lte", Value: "lots"},
		{Field: "score", Op: "lte", Value: "NaN"},
	} {
		for _, view := range []viewconfig.ViewDefinition{typeView, interfaceView} {
			_, err := resolver.ResolveSource(context.Background(), view, ExecuteRequest{Filters: []viewconfig.FilterSpec{filter}})
			require.ErrorIs(t, err, ErrInvalidRequest, "%s %+v", view.ID, filter)
			require.ErrorContains(t, err, "Task: filter ", "the error names the type that rejects the bound")
		}
	}

	// Residual applySearchAndFilters also rejects invalid typed ranges even on empty row sets.
	caps := []FieldCapability{
		{Key: "due", ValueKind: "date", IndexedFilterOps: []string{"eq", "in", "exists", "gt", "gte", "lt", "lte"}},
		{Key: "rank", ValueKind: "int", IndexedFilterOps: []string{"eq", "in", "exists", "gt", "gte", "lt", "lte"}},
		{Key: "score", ValueKind: "real", IndexedFilterOps: []string{"eq", "in", "exists", "gt", "gte", "lt", "lte"}},
		{Key: "label", ValueKind: "string", IndexedFilterOps: []string{"eq", "in", "exists"}},
	}
	_, err := applySearchAndFilters(nil, "", []viewconfig.FilterSpec{{Field: "due", Op: "lte", Value: "next week"}}, caps)
	require.ErrorIs(t, err, ErrInvalidRequest)
	_, err = applySearchAndFilters(nil, "", []viewconfig.FilterSpec{{Field: "rank", Op: "lte", Value: "lots"}}, caps)
	require.ErrorIs(t, err, ErrInvalidRequest)
	_, err = applySearchAndFilters(nil, "", []viewconfig.FilterSpec{{Field: "score", Op: "lte", Value: "NaN"}}, caps)
	require.ErrorIs(t, err, ErrInvalidRequest)

	_, err = applySearchAndFilters(nil, "", []viewconfig.FilterSpec{{Field: "rank", Op: "gt", Value: "[[people/alice]]", ValueFrom: "ontology.currentUser.resolvedRef"}}, caps)
	require.ErrorIs(t, err, ErrInvalidRequest)

	// Valid typed ranges, Float +Inf, text ordering, raw equality, and undeclared frontmatter stay allowed.
	for _, filter := range []viewconfig.FilterSpec{
		{Field: "due", Op: "lte", Value: "2026-03-20"},
		{Field: "due", Op: "gte", Value: "2026/03/20"},
		{Field: "at", Op: "gte", Value: "2026-03-20"},
		{Field: "score", Op: "lt", Value: "+Inf"},
		{Field: "label", Op: "lt", Value: "2"},
		{Field: "due", Op: "eq", Value: "2025-02-30"},
		{Field: "frontmatter.undeclared", Op: "lte", Value: "next week"},
	} {
		_, err := resolver.ResolveSource(context.Background(), typeView, ExecuteRequest{Filters: []viewconfig.FilterSpec{filter}})
		require.NoError(t, err, "%+v", filter)
	}
	_, err = applySearchAndFilters(nil, "", []viewconfig.FilterSpec{{Field: "score", Op: "lt", Value: "+Inf"}, {Field: "label", Op: "lt", Value: "2"}}, caps)
	require.NoError(t, err)
}
