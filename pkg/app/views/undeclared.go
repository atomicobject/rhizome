package views

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology/pushdown"
	"github.com/atomicobject/rhizome/pkg/ontology/queryrecipe"
	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
)

// UndeclaredNames lists what a view execution names that no source type in the
// service's schema declares: fields of the view, of req, and of also, or the
// recipe when it does not compile. Row values such as title are listed too,
// under every schema. It returns the error Execute would return for a view or
// layout the schema does not offer. Comparing two schemas' lists shows whether
// an execution needs the newer one. It reads no rows.
func (s *Service) UndeclaredNames(ctx context.Context, id string, req ExecuteRequest, also ...string) ([]string, error) {
	entry, err := s.entry(ctx, id)
	if err != nil {
		return nil, err
	}
	if hasBlockingIssues(entry.Issues) {
		return nil, fmt.Errorf("%w: %s", ErrInvalidView, id)
	}
	def := entry.Definition
	switch def.SourceSpec.Kind {
	case viewconfig.SourceKindCustom:
		return nil, nil
	case viewconfig.SourceKindQueryRecipe:
		return s.uncompiledRecipe(def, req)
	}
	if variant := stateVariant(def, req); !slices.Contains(entry.AvailableVariants, variant) {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedVariant, variant)
	}
	var resolvers []pushdown.ViewResolver
	for _, name := range (defaultSourceResolver{opts: s.opts}).sourceTypeNames(def) {
		resolvers = append(resolvers, pushdown.ViewResolver{NoteType: s.opts.Schema.Types[name]})
	}
	var undeclared []string
	for _, name := range append(namedFields(def, req), also...) {
		name = strings.TrimSpace(name)
		if name == "" || slices.Contains(undeclared, name) || slices.ContainsFunc(resolvers, func(r pushdown.ViewResolver) bool {
			_, _, ok := r.Resolve(name)
			return ok
		}) {
			continue
		}
		undeclared = append(undeclared, name)
	}
	return undeclared, nil
}

func (s *Service) uncompiledRecipe(def viewconfig.ViewDefinition, req ExecuteRequest) ([]string, error) {
	id := def.SourceSpec.QueryRecipe
	if s.opts.ExecSchema == nil {
		return []string{id}, nil
	}
	recipes, loadIssues := s.opts.QueryRecipes.Catalog()
	_, _, issues, err := queryrecipe.Prepare(recipes, loadIssues, id, recipeInputs(def, req), nil, s.opts.ExecSchema)
	if err != nil && !errors.Is(err, queryrecipe.ErrNotFound) {
		return nil, fmt.Errorf("%w: query recipe %q failed: %s", ErrInvalidRequest, id, err)
	}
	if err != nil || len(issues) > 0 {
		return []string{id}, nil
	}
	return nil, nil
}

func namedFields(def viewconfig.ViewDefinition, req ExecuteRequest) []string {
	names := []string{req.ColumnField, req.LaneField}
	columns := func(items []viewconfig.ViewColumn) {
		for _, item := range items {
			names = append(names, item.Field)
		}
	}
	card := func(spec *viewconfig.CardSpec) {
		if spec != nil {
			names = append(names, spec.Eyebrow, spec.Title, spec.Preview)
			columns(spec.Fields)
		}
	}
	filters := func(items []viewconfig.FilterSpec) {
		for _, item := range items {
			names = append(names, item.Field)
		}
	}
	if table := def.Variants.Table; table != nil {
		columns(table.Columns)
	}
	card(def.Variants.Card)
	if kanban := def.Variants.Kanban; kanban != nil {
		names = append(names, kanban.ColumnField, kanban.LaneField)
		card(kanban.Card)
	}
	filters(def.Defaults.Filters)
	filters(req.Filters)
	filters(filtersForPreset(def, req.FilterPreset))
	for _, item := range slices.Concat(def.Defaults.Sort, req.Sort) {
		names = append(names, item.Field)
	}
	for _, group := range []*viewconfig.GroupSpec{def.Defaults.Group, req.Group} {
		if group != nil {
			names = append(names, normalizedGroupFields(group)...)
		}
	}
	return names
}
