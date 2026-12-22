package views

import (
	"context"
	"slices"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
)

// filledRoots counts a group's member roots that hold notes, themselves or
// through a member nested under them. It stops at two, all the default needs.
func filledRoots(schema *ontoschema.Schema, tree viewconfig.NavigationTree, group string, holds func(string) bool) int {
	var filled func(name string) bool
	filled = func(name string) bool {
		return slices.ContainsFunc(concreteTypes(schema, name), holds) || slices.ContainsFunc(tree.Children(name), filled)
	}
	count := 0
	for _, root := range tree.Roots[group] {
		if filled(root) {
			if count++; count == 2 {
				break
			}
		}
	}
	return count
}

// typePathReader lists the indexed notes of one type; the Intel store
// implements it with one indexed read.
type typePathReader interface {
	OntologyPathsByType(ctx context.Context, typeName string, limit int) ([]string, error)
}

// holdsNotes reports whether a type has any indexed notes. Without an index, or
// when the read fails, every type counts as filled, so a group's default falls
// back to its schema.
func (s *Service) holdsNotes(ctx context.Context) func(typeName string) bool {
	reader, ok := s.opts.Store.(typePathReader)
	return func(typeName string) bool {
		if !ok {
			return true
		}
		paths, err := reader.OntologyPathsByType(ctx, typeName, 1)
		return err != nil || len(paths) > 0
	}
}
