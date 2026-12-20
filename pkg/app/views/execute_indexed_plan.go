package views

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology/pushdown"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
)

type indexedViewPlan struct {
	resolver                defaultSourceResolver
	viewStore               readmodel.ViewPlanStore
	execReq                 ExecuteRequest
	typeNames               []string
	allNotes                bool
	profile                 *ontoschema.TypeProfile
	schemaCaps              []FieldCapability
	plan                    SourceResult
	group                   *viewconfig.GroupSpec
	groupFields             []string
	groupField              *ontoschema.Field
	groupFieldName          string
	groupValueKind          string
	isMonthBucket           bool
	capPolicy               SourceCapPolicy
	basePlan                readmodel.NodeQueryPlan
	missingBucketSort       []readmodel.FieldSort
	primarySortSingleValued bool
	usesCatalogPlan         bool
	hasPrePlanMeta          bool
	prePlanMeta             readmodel.ViewSnapshotMeta
	prebound                *preboundRuntimeFilters
}

func (s *Service) prepareIndexedViewPlan(
	ctx context.Context,
	def viewconfig.ViewDefinition,
	state ExecutionState,
	req ExecuteRequest,
) (indexedViewPlan, bool, error) {
	if s.opts.ReadOverlay != nil || s.opts.Store == nil || s.opts.Schema == nil {
		return indexedViewPlan{}, false, nil
	}
	r, ok := s.opts.SourceResolver.(defaultSourceResolver)
	if !ok {
		return indexedViewPlan{}, false, nil
	}
	viewStore, ok := s.opts.Store.(readmodel.ViewPlanStore)
	if !ok {
		return indexedViewPlan{}, false, nil
	}
	if def.SourceSpec.Kind != viewconfig.SourceKindOntologyType && def.SourceSpec.Kind != viewconfig.SourceKindOntologyInterface {
		return indexedViewPlan{}, false, nil
	}
	if strings.TrimSpace(state.Search) != "" || strings.TrimSpace(s.opts.Schema.Hash) == "" {
		return indexedViewPlan{}, false, nil
	}

	r.linkTargetResolver = pushdown.NewCatalogLinkResolver(r.opts.Schema, r.opts.Store)
	execReq := executeRequestFromState(state, req)
	if err := r.filterFieldError(def, execReq.Filters); err != nil {
		return indexedViewPlan{}, true, err
	}

	typeNames := r.sourceTypeNames(def)
	if len(typeNames) == 0 {
		return indexedViewPlan{}, false, nil
	}
	hasNote := false
	hasEmbedded := false
	seenNormAcrossTypes := map[string]string{}
	for _, tn := range typeNames {
		nt := s.opts.Schema.Types[tn]
		if nt == nil || (nt.Role != ontoschema.TypeRoleNote && nt.Role != ontoschema.TypeRoleEmbeddedNode) {
			return indexedViewPlan{}, false, nil
		}
		if nt.Role == ontoschema.TypeRoleNote {
			hasNote = true
		} else {
			hasEmbedded = true
		}
		// Fall back for aliased sources, note-root inline fields, camel-case or
		// dotted frontmatter/inline sources, section summaries, case-colliding
		// field names (shared catalog field_name), and row container collisions.
		seenNorm := make(map[string]struct{}, len(nt.Fields))
		for _, f := range nt.Fields {
			if f == nil {
				continue
			}
			normName := strings.ToLower(strings.TrimSpace(f.Name))
			if normName != "" {
				if normName == "frontmatter" || normName == "inline" {
					return indexedViewPlan{}, false, nil
				}
				if _, dup := seenNorm[normName]; dup {
					return indexedViewPlan{}, false, nil
				}
				seenNorm[normName] = struct{}{}
				if prev, dup := seenNormAcrossTypes[normName]; dup && prev != f.Name {
					return indexedViewPlan{}, false, nil
				}
				seenNormAcrossTypes[normName] = f.Name
			}
			if len(ontoschema.FieldSourceNames(f)) > 1 || ontoschema.IsSectionSummary(f) {
				return indexedViewPlan{}, false, nil
			}
			if (nt.Role == ontoschema.TypeRoleNote && f.SourceKind == ontoschema.FieldSourceInline) ||
				(f.SourceKind == ontoschema.FieldSourceCheckbox && !isStrictlyCheckboxItemType(s.opts.Schema, tn)) {
				return indexedViewPlan{}, false, nil
			}
			if f.SourcePath == "" && (f.SourceKind == ontoschema.FieldSourceFrontmatter || f.SourceKind == ontoschema.FieldSourceInline) {
				src := firstNonEmpty(f.Source, f.Name)
				if src != strings.ToLower(src) || strings.Contains(src, ".") {
					return indexedViewPlan{}, false, nil
				}
			}
		}
	}
	if hasNote && hasEmbedded {
		return indexedViewPlan{}, false, nil
	}
	allNotes := hasNote

	var profile *ontoschema.TypeProfile
	if derived, ok := sourceProfile(s.opts.Schema, def); ok {
		profile = &derived
	}
	// Pure in-memory schema eligibility check (zero DB queries) so faceted
	// relation fields and non-uniform interface bindings bail out before any
	// snapshot, assessment, property, or aggregate query runs.
	schemaCaps := r.ontologyEditCapabilities(ctx, nil, def)
	if !schemaCapabilitiesEligibleForIndexed(s.opts.Schema, typeNames, profile, schemaCaps) {
		return indexedViewPlan{}, false, nil
	}

	// Capture the snapshot generation before store-backed filter binding and
	// link-target resolution so a concurrent alias transfer triggers fallback.
	var prePlanMeta readmodel.ViewSnapshotMeta
	hasPrePlanMeta := false
	if len(execReq.Filters) > 0 {
		prePlanMeta, hasPrePlanMeta = r.readSnapshotMeta(ctx)
		if !hasPrePlanMeta {
			return indexedViewPlan{}, false, nil
		}
	}
	boundReq, bindingWarnings := r.bindRuntimeFilterValues(ctx, execReq)
	prebound := &preboundRuntimeFilters{req: boundReq, warnings: bindingWarnings}
	fallbackPlan := indexedViewPlan{prebound: prebound}
	if len(bindingWarnings) > 0 {
		return fallbackPlan, false, nil
	}

	var plan SourceResult
	if def.SourceSpec.Kind == viewconfig.SourceKindOntologyInterface {
		typePlans := make(map[string]SourceResult, len(typeNames))
		plan = SourceResult{
			ConstraintPlan:      true,
			ResidualConstraints: SourceConstraints{Search: boundReq.Search, Page: boundReq.Page},
		}
		plan.Warnings = append(plan.Warnings, r.interfacePartialFieldWarnings(ctx, typeNames, boundReq)...)
		for _, tn := range typeNames {
			tp := r.planIndexedEmbeddedViewConstraints(ctx, s.opts.Schema.Types[tn], boundReq)
			typePlans[tn] = tp
			plan.PushedConstraints.Filters = mergeFilterSpecs(plan.PushedConstraints.Filters, tp.PushedConstraints.Filters)
			plan.PushedConstraints.Sort = mergeSortSpecs(plan.PushedConstraints.Sort, tp.PushedConstraints.Sort)
			plan.ResidualConstraints.Filters = mergeFilterSpecs(plan.ResidualConstraints.Filters, tp.ResidualConstraints.Filters)
			if len(tp.ResidualConstraints.Sort) > 0 {
				plan.ResidualConstraints.Sort = append([]viewconfig.SortSpec(nil), boundReq.Sort...)
			}
		}
		if len(typeNames) > 1 && !equivalentInterfacePlans(typeNames, typePlans) {
			return fallbackPlan, false, nil
		}
		first := typePlans[typeNames[0]]
		plan.indexedPredicates = first.indexedPredicates
		plan.indexedSort = first.indexedSort
		plan.indexedWarnings = first.indexedWarnings
		if r.canUseCollapsedInterfaceSource(typeNames, plan) {
			plan.Warnings = append(plan.Warnings, first.indexedWarnings...)
		} else {
			for _, tn := range typeNames {
				plan.Warnings = append(plan.Warnings, typePlans[tn].indexedWarnings...)
			}
		}
	} else {
		plan = r.planIndexedEmbeddedViewConstraints(ctx, s.opts.Schema.Types[typeNames[0]], boundReq)
		plan.Warnings = append(plan.Warnings, plan.indexedWarnings...)
	}
	for _, w := range plan.indexedWarnings {
		if isBlockingLinkFilterWarning(w.Code) {
			return indexedViewPlan{}, true, fmt.Errorf("%w: %s", ErrInvalidRequest, w.Message)
		}
	}
	if len(plan.ResidualConstraints.Filters) > 0 {
		return fallbackPlan, false, nil
	}
	// Unsorted views without pushed predicates order by (title, ref) in
	// TypeInstances rather than SQL's (note_path, start_byte, node_id).
	if len(boundReq.Sort) == 0 && len(plan.indexedPredicates) == 0 {
		return fallbackPlan, false, nil
	}

	group := state.Group
	var groupFields []string
	if group != nil {
		groupFields = normalizedGroupFields(group)
	}
	if len(groupFields) > 1 {
		return fallbackPlan, false, nil
	}
	var groupField *ontoschema.Field
	var groupFieldName, groupValueKind string
	isMonthBucket := group != nil && group.Bucket == viewconfig.GroupBucketMonth
	if len(groupFields) == 1 {
		if group.Bucket != "" && group.Bucket != viewconfig.GroupBucketMonth {
			return fallbackPlan, false, nil
		}
		gf, kind, ok := resolveSingleValuedIndexedField(s.opts.Schema, typeNames, groupFields[0], isMonthBucket)
		if !ok || gf.Kind == ontoschema.FieldKindLink {
			return fallbackPlan, false, nil
		}
		groupField = gf
		groupFieldName = gf.Name
		groupValueKind = kind
	}

	effectiveSortSpecs := boundReq.Sort
	elidedGroupSort := false
	if groupFieldName != "" && !isMonthBucket {
		filteredSorts := make([]viewconfig.SortSpec, 0, len(boundReq.Sort))
		for _, spec := range boundReq.Sort {
			_, sf, ok := r.viewPlannerFor(s.opts.Schema.Types[typeNames[0]]).Resolver.Resolve(spec.Field)
			if ok && sf != nil && sf.Name == groupFieldName {
				elidedGroupSort = true
				continue
			}
			filteredSorts = append(filteredSorts, spec)
		}
		effectiveSortSpecs = filteredSorts
	}
	// When original sort was residual and we elided the group field, only
	// canonical checkbox booleans can drop the group key safely; remaining
	// keys must also match Go sortRows.
	if elidedGroupSort && len(plan.ResidualConstraints.Sort) > 0 {
		if groupField == nil || groupField.SourceKind != ontoschema.FieldSourceCheckbox {
			return fallbackPlan, false, nil
		}
		if !residualElidedSortMatchesGo(s.opts.Schema, typeNames, allNotes, effectiveSortSpecs) {
			return fallbackPlan, false, nil
		}
	}
	effectiveSort, ok := buildIndexedEffectiveSort(ctx, r, s.opts.Schema, typeNames, allNotes, boundReq, effectiveSortSpecs)
	if !ok {
		return fallbackPlan, false, nil
	}
	// Preserve the un-elided pushed sort for the empty group bucket so authored
	// empty strings ("") still sort before omitted (NULL) values in ASC order.
	var missingBucketSort []readmodel.FieldSort
	if elidedGroupSort && len(plan.ResidualConstraints.Sort) == 0 && len(plan.indexedSort) > 0 {
		missingBucketSort = plan.indexedSort
	}

	capPolicy := sourceCapPolicy(def, boundReq)
	primarySortSingleValued := false
	if len(effectiveSort) > 0 && len(typeNames) == 1 && !strings.EqualFold(effectiveSort[0].FieldName, "updatedat") {
		if nt := s.opts.Schema.Types[typeNames[0]]; nt != nil {
			if f := nt.ByName[effectiveSort[0].FieldName]; f != nil && !f.List {
				primarySortSingleValued = true
			}
		}
	}

	return indexedViewPlan{
		resolver:       r,
		viewStore:      viewStore,
		execReq:        execReq,
		typeNames:      typeNames,
		allNotes:       allNotes,
		profile:        profile,
		schemaCaps:     schemaCaps,
		plan:           plan,
		group:          group,
		groupFields:    groupFields,
		groupField:     groupField,
		groupFieldName: groupFieldName,
		groupValueKind: groupValueKind,
		isMonthBucket:  isMonthBucket,
		capPolicy:      capPolicy,
		basePlan: readmodel.NodeQueryPlan{
			TypeNames:  typeNames,
			Predicates: plan.indexedPredicates,
			Sort:       effectiveSort,
			Limit:      capPolicy.Limit,
		},
		missingBucketSort:       missingBucketSort,
		primarySortSingleValued: primarySortSingleValued,
		usesCatalogPlan:         len(plan.indexedPredicates) > 0 || len(plan.indexedSort) > 0,
		hasPrePlanMeta:          hasPrePlanMeta,
		prePlanMeta:             prePlanMeta,
		prebound:                prebound,
	}, true, nil
}

// buildIndexedEffectiveSort uses the canonical pushdown planner for sort keys
// and additionally allows only the single builtin updatedAt residual sort on
// under-cap note views so multi-key residual tie-breaking and ConstraintPlan
// reporting remain identical to the general executor.
func buildIndexedEffectiveSort(
	ctx context.Context,
	r defaultSourceResolver,
	schema *ontoschema.Schema,
	typeNames []string,
	allNotes bool,
	boundReq ExecuteRequest,
	specs []viewconfig.SortSpec,
) ([]readmodel.FieldSort, bool) {
	if len(specs) == 0 {
		return nil, true
	}
	sortReq := boundReq
	sortReq.Sort = specs
	firstPlan := r.planIndexedEmbeddedViewConstraints(ctx, schema.Types[typeNames[0]], sortReq)
	if len(firstPlan.ResidualConstraints.Sort) == 0 {
		for _, tn := range typeNames[1:] {
			other := r.planIndexedEmbeddedViewConstraints(ctx, schema.Types[tn], sortReq)
			if len(other.ResidualConstraints.Sort) > 0 || !slices.Equal(firstPlan.indexedSort, other.indexedSort) {
				return nil, false
			}
		}
		return firstPlan.indexedSort, true
	}
	if allNotes &&
		len(firstPlan.indexedSort) == 0 &&
		len(firstPlan.ResidualConstraints.Sort) == 1 &&
		firstPlan.ResidualConstraints.Sort[0].Field == "updatedAt" &&
		!anyTypeDeclaresField(schema, typeNames, "updatedAt") {
		return []readmodel.FieldSort{{
			FieldName:             "updatedAt",
			ValueKind:             "int",
			Desc:                  strings.EqualFold(firstPlan.ResidualConstraints.Sort[0].Direction, "desc"),
			ResidualNoteUpdatedAt: true,
		}}, true
	}
	return nil, false
}

func anyTypeDeclaresField(schema *ontoschema.Schema, typeNames []string, key string) bool {
	for _, tn := range typeNames {
		if _, field, ok := (pushdown.ViewResolver{NoteType: schema.Types[tn]}).Resolve(key); ok && field != nil {
			return true
		}
	}
	return false
}

func isBlockingLinkFilterWarning(code string) bool {
	return code == "link_filter_unresolved" ||
		code == "link_filter_ambiguous" ||
		code == "link_filter_resolution_failed" ||
		code == "link_filter_resolution_incomplete"
}

func residualElidedSortMatchesGo(schema *ontoschema.Schema, typeNames []string, allNotes bool, specs []viewconfig.SortSpec) bool {
	for i, spec := range specs {
		// Keep exact original key without TrimSpace because views.sortRows
		// passes spec.Field verbatim to fieldValue.
		field := spec.Field
		if field == "notePath" {
			// views.fieldValue has no "notePath" entry, so Go sortRows falls
			// through to ascending viewRowStableKey; only a trailing ASC matches.
			if strings.EqualFold(spec.Direction, "desc") || i != len(specs)-1 {
				return false
			}
			continue
		}
		if field == "path" {
			// Embedded rows store their full locator in row.Path while SQL
			// orders by host note_path and start_byte.
			if !allNotes {
				return false
			}
			continue
		}
		// Require exact projected capability key matching on every implementor
		// so wrong-case keys (e.g. "DUE") do not get pushed into SQL when Go
		// sortRows performs case-sensitive fieldValue lookup.
		for _, tn := range typeNames {
			nt := schema.Types[tn]
			if nt == nil {
				return false
			}
			_, sf, ok := (pushdown.ViewResolver{NoteType: nt}).Resolve(field)
			if !ok || sf == nil || sf.IsIdentifier || sf.Kind == ontoschema.FieldKindLink ||
				!schemaFieldMatchesIndexedDisplay(sf) || !slices.Contains(semanticCapabilityKeys(sf), field) {
				return false
			}
		}
	}
	return true
}

// schemaFieldMatchesIndexedDisplay reports whether views.fieldValue and
// addSemanticFields project the same value as ontology_node_field_values.
// Builtin row keys (e.g. title) and non-projected embedded source kinds
// (ITEM_TITLE/ITEM_SUMMARY/ITEM_DETAIL/PROPERTY) diverge and fall back.
func schemaFieldMatchesIndexedDisplay(field *ontoschema.Field) bool {
	if field == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(field.Name)) {
	case "title", "path", "notepath", "resolvedtype", "updatedat", "hasissues", "tags", "frontmatter", "inline":
		return false
	}
	if field.Kind == ontoschema.FieldKindScalar || field.Kind == ontoschema.FieldKindEnum || field.Kind == ontoschema.FieldKindLink {
		switch field.SourceKind {
		case ontoschema.FieldSourceFrontmatter, ontoschema.FieldSourceInline, ontoschema.FieldSourceCheckbox:
			return true
		default:
			return false
		}
	}
	return true
}

func allTypesMatchIndexedDisplay(schema *ontoschema.Schema, typeNames []string, fieldName string) bool {
	if schema == nil || len(typeNames) == 0 {
		return false
	}
	for _, tn := range typeNames {
		nt := schema.Types[tn]
		if nt == nil {
			return false
		}
		if f := nt.ByName[fieldName]; f != nil && !schemaFieldMatchesIndexedDisplay(f) {
			return false
		}
	}
	return true
}

func resolveSingleValuedIndexedField(schema *ontoschema.Schema, typeNames []string, key string, isMonthBucket bool) (*ontoschema.Field, string, bool) {
	var matched *ontoschema.Field
	var valueKind string
	for _, tn := range typeNames {
		nt := schema.Types[tn]
		if nt == nil {
			return nil, "", false
		}
		_, field, ok := pushdown.ViewResolver{NoteType: nt}.Resolve(key)
		if !ok || field == nil || field.List || field.IsIdentifier || !schemaFieldMatchesIndexedDisplay(field) || !slices.Contains(semanticCapabilityKeys(field), key) {
			return nil, "", false
		}
		cap, ok := ontoschema.FieldQueryCapabilityForField(schema, field)
		if !ok {
			return nil, "", false
		}
		if isMonthBucket {
			if normalizedValueKind(cap.ValueKind) != "date" {
				return nil, "", false
			}
		} else {
			// Exact scalar grouping requires display spelling to match catalog
			// value_text: Float (0.0000001 vs 1e-07), Int, DateTime (unquoted
			// date-only YAML vs midnight RFC3339), and non-checkbox Boolean
			// ("TRUE" vs "true") can diverge and fall back cleanly.
			vk := strings.ToLower(strings.TrimSpace(cap.ValueKind))
			switch vk {
			case "enum", "string", "url", "date":
			case "bool", "boolean":
				if field.SourceKind != ontoschema.FieldSourceCheckbox {
					return nil, "", false
				}
			default:
				return nil, "", false
			}
		}
		if matched == nil {
			matched = field
			valueKind = cap.ValueKind
		} else if matched.Name != field.Name || valueKind != cap.ValueKind {
			return nil, "", false
		}
	}
	if matched == nil {
		return nil, "", false
	}
	if _, _, okBind := uniformFieldSourceBinding(schema, typeNames, matched.Name); !okBind {
		return nil, "", false
	}
	return matched, valueKind, true
}
