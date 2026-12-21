package views

import (
	"context"
	"strings"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
)

const (
	// boardOpenRecordLimit is the most open or active records a generated
	// workflow view shows as its default Board.
	boardOpenRecordLimit = 60

	// parentGroupLimit is the most embedded records a generated view groups by
	// parent note by default. That grouping reads every row, where the indexed
	// path reads one page.
	parentGroupLimit = 500
)

// fieldValueCounter counts indexed records per normalized field value, and
// how many records fill a field; the Intel store implements both with indexed
// aggregates.
type fieldValueCounter interface {
	OntologyFieldValueCounts(ctx context.Context, typeNames []string, fieldName string) (map[string]int, error)
	OntologyFieldFill(ctx context.Context, typeNames []string, fieldName string) (filled, total int, err error)
}

// countedDefaults applies SPEC-0112's count-derived defaults to a generated
// view. A mostly blank field neither groups its Table nor opens its Board.
// Otherwise the variant is Board when its shape is workflow, at least two open
// or active lifecycle values have records, and at most 60 records are open or
// active. Authored views keep theirs.
//
// ponytail: up to two indexed count queries per generated view on each catalog
// read, uncached; cache by index generation if catalog reads become hot.
func (s *Service) countedDefaults(ctx context.Context, entry CatalogEntry) viewconfig.DefaultsSpec {
	defaults := entry.Defaults
	def := entry.Definition
	if !entry.Generated || defaults.Group == nil {
		return defaults
	}
	counter, ok := s.opts.Store.(fieldValueCounter)
	if !ok {
		return defaults
	}
	typeNames := defaultSourceResolver{opts: s.opts}.sourceTypeNames(def)
	filled, total, err := counter.OntologyFieldFill(ctx, typeNames, defaults.Group.Field)
	if err != nil {
		return defaults
	}
	if filled*2 < total {
		defaults.Group = nil
		if total <= parentGroupLimit && allEmbedded(s.opts.Schema, typeNames) {
			defaults.Group = &viewconfig.GroupSpec{Field: parentNoteField}
		}
		return defaults
	}
	profile, ok := sourceProfile(s.opts.Schema, def)
	if !ok || def.Variants.Kanban == nil || profile.Shape != ontoschema.ShapeWorkflow {
		return defaults
	}
	stages := enumValueStages(lifecycleEnum(s.opts.Schema, subjectFields(s.opts.Schema, sourceSubject(def)), profile))
	counts, err := counter.OntologyFieldValueCounts(ctx, typeNames, profile.LifecycleField)
	if err == nil && boardFitsOpenWork(stages, counts) {
		defaults.Variant = "kanban"
	}
	return defaults
}

// allEmbedded reports whether every named type lives inside notes, so its
// records share parent notes.
func allEmbedded(schema *ontoschema.Schema, typeNames []string) bool {
	if schema == nil {
		return false
	}
	for _, name := range typeNames {
		if role := ontoschema.EffectiveTypeRole(schema.Types[name]); role != ontoschema.TypeRoleSection && role != ontoschema.TypeRoleEmbeddedNode {
			return false
		}
	}
	return len(typeNames) > 0
}

// boardFitsOpenWork reports whether open work spans two or more lifecycle
// values and fits on one board. counts are keyed by lowercased value.
func boardFitsOpenWork(stages map[string]ontoschema.LifecycleStage, counts map[string]int) bool {
	populated, open := 0, 0
	for value, stage := range stages {
		if stage != ontoschema.StageOpen && stage != ontoschema.StageActive {
			continue
		}
		if count := counts[strings.ToLower(value)]; count > 0 {
			populated++
			open += count
		}
	}
	return populated >= 2 && open <= boardOpenRecordLimit
}
