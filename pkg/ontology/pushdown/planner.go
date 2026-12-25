package pushdown

import (
	"context"
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/diag"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

// LinkResolver resolves a wikilink-shaped value to an authoritative note path.
// Implementations may consult an index/store; the views path passes nil, the
// GraphQL path supplies an executor-backed resolver. When nil, predicates
// fall back to ontology.UnwrapLinkValue only.
type LinkResolver interface {
	ResolveLinkTarget(ctx context.Context, field *ontoschema.Field, raw string) (string, diag.Warning)
}

// Planner builds predicates and partitions sort specs.
type Planner struct {
	Schema       *ontoschema.Schema
	Resolver     Resolver
	LinkResolver LinkResolver
}

func (p Planner) Plan(ctx context.Context, filters []FilterInput, sorts []SortInput) Plan {
	var plan Plan
	for _, filter := range filters {
		result, supported := p.BuildPredicate(ctx, filter)
		plan.Warnings = append(plan.Warnings, result.Warnings...)
		if supported {
			plan.Pushed.Predicates = append(plan.Pushed.Predicates, result.Predicate)
			plan.PushedFilters = append(plan.PushedFilters, filter)
		} else {
			plan.Residual = append(plan.Residual, filter)
		}
	}
	for _, input := range sorts {
		if spec, ok := p.BuildSort(input); ok && len(plan.Sort) == 0 {
			plan.Pushed.Sort = append(plan.Pushed.Sort, spec)
			plan.PushedSort = append(plan.PushedSort, input)
		} else if len(plan.Sort) == 0 {
			plan.Sort = append([]SortInput(nil), sorts...)
		}
	}
	return plan
}

// FilterFieldError rejects a filter field that no resolver knows, or that
// names a computed @neighbors or @reverse relation, which no read stores to
// filter on. Either would otherwise match nothing and report complete.
func FilterFieldError(key string, resolvers ...Resolver) error {
	known := false
	for _, resolver := range resolvers {
		_, field, ok := resolver.Resolve(key)
		if !ok {
			continue
		}
		if field != nil && (field.Kind == ontoschema.FieldKindNeighbor || field.Kind == ontoschema.FieldKindReverse) {
			return fmt.Errorf("filter field %q is a computed @neighbors or @reverse relation, which filters cannot evaluate", key)
		}
		known = true
	}
	if !known {
		return fmt.Errorf("unknown filter field %q", key)
	}
	return nil
}

// FilterRangeError rejects a range filter whose bound does not parse as the
// field's declared type in any resolver, before a read selects rows.
func FilterRangeError(filter FilterInput, resolvers ...Resolver) error {
	for _, resolver := range resolvers {
		if _, field, ok := resolver.Resolve(filter.Field); ok {
			if _, err := OperandRow(field, normalizeOp(filter.Op), filter.Value); err != nil {
				return err
			}
		}
	}
	return nil
}

// OperandRow builds the row a filter compares records with. A range bound (gt,
// gte, lt, lte) on an Int, Float, Date, DateTime, or Boolean field must fill
// that type's column: without it the comparison would fall back to text order
// and select unrelated records. A date alone bounds a DateTime field at
// midnight UTC, the instant an authored YAML date has there. Other operators
// and text fields keep the raw operand.
func OperandRow(field *ontoschema.Field, op readmodel.FieldOperator, raw string) (readmodel.FieldValueRow, error) {
	row := ontology.FieldValueRow(field, raw)
	switch op {
	case readmodel.FieldOpGT, readmodel.FieldOpGTE, readmodel.FieldOpLT, readmodel.FieldOpLTE:
	default:
		return row, nil
	}
	if field == nil || field.Kind != ontoschema.FieldKindScalar {
		return row, nil
	}
	var valid bool
	var want string
	switch ontoschema.ScalarKindForType(field.TypeName) {
	case ontoschema.ScalarKindInt:
		valid, want = row.ValueInt != nil, "a whole number"
	case ontoschema.ScalarKindReal:
		valid, want = row.ValueReal != nil, "a number"
	case ontoschema.ScalarKindBoolean:
		valid, want = row.ValueBool != nil, "true or false"
	case ontoschema.ScalarKindDate:
		valid, want = row.ValueDate != nil, "a calendar date such as 2026-03-20"
	case ontoschema.ScalarKindDateTime:
		if date, ok := ontoschema.ParseScalar(&ontoschema.Field{Kind: ontoschema.FieldKindScalar, TypeName: "Date"}, raw); ok {
			row = ontology.FieldValueRow(field, date.Canonical+"T00:00:00Z")
		}
		valid, want = row.ValueDateTime != nil, "a timestamp such as 2026-03-20T09:00:00Z, or a date"
	default:
		return row, nil
	}
	if !valid {
		return row, fmt.Errorf("filter %q %s needs a valid %s bound (%s), got %q", field.Name, op, field.TypeName, want, raw)
	}
	return row, nil
}

// BuildPredicate constructs an OntologyFieldPredicate. Returns (_, false, _)
// when the field/op cannot be pushed. Link-typed fields will use the
// configured LinkResolver when present; otherwise the raw target path from
// ontology.UnwrapLinkValue is used.
func (p Planner) BuildPredicate(ctx context.Context, filter FilterInput) (PredicateResult, bool) {
	op := normalizeOp(filter.Op)
	key, field, ok := p.Resolver.Resolve(filter.Field)
	if !ok {
		return PredicateResult{}, false
	}
	if readsRawTitle(key, field) {
		return PredicateResult{}, false
	}
	if key.IsBuiltin() {
		predicate, ok := buildBuiltinPredicate(key.Canonical, op, filter)
		return PredicateResult{Predicate: predicate, Key: key}, ok
	}
	operand, err := OperandRow(field, op, filter.Value)
	if err != nil {
		return PredicateResult{Warnings: []diag.Warning{{Code: "invalid_range_bound", Message: err.Error(), Path: filter.Field}}}, false
	}
	capability, ok := ontoschema.FieldQueryCapabilityForField(p.Schema, field)
	if !ok {
		return PredicateResult{}, false
	}
	allowed := false
	for _, candidate := range capability.IndexedFilterOps {
		if strings.EqualFold(candidate, string(op)) {
			allowed = true
			break
		}
	}
	if !allowed {
		if field.Kind == ontoschema.FieldKindLink {
			return PredicateResult{Warnings: []diag.Warning{{Code: "link_filter_operator_unsupported", Message: fmt.Sprintf("link field %q supports eq, in, and exists; %s does not test resolved target membership", field.Name, op)}}}, false
		}
		return PredicateResult{}, false
	}
	predicate := readmodel.FieldPredicate{FieldName: field.Name, Op: op}
	var warnings []diag.Warning
	switch op {
	case readmodel.FieldOpExists:
		return PredicateResult{Predicate: predicate, Key: key}, true
	case readmodel.FieldOpIn:
		for _, value := range filter.Values {
			row, valueWarnings := p.resolveLink(ctx, field, value, ontology.FieldValueRow(field, value))
			warnings = append(warnings, valueWarnings...)
			if hasNonEmptyPredicateValue([]readmodel.FieldValueRow{row}) {
				predicate.Values = append(predicate.Values, row)
			}
		}
		ok := len(predicate.Values) > 0
		return PredicateResult{Predicate: predicate, Key: key, Warnings: warnings}, ok
	default:
		row, valueWarnings := p.resolveLink(ctx, field, filter.Value, operand)
		warnings = append(warnings, valueWarnings...)
		predicate.Values = []readmodel.FieldValueRow{row}
		return PredicateResult{Predicate: predicate, Key: key, Warnings: warnings}, len(predicate.Values) > 0 && hasNonEmptyPredicateValue(predicate.Values)
	}
}

func (p Planner) resolveLink(ctx context.Context, field *ontoschema.Field, value string, row readmodel.FieldValueRow) (readmodel.FieldValueRow, []diag.Warning) {
	if field == nil || field.Kind != ontoschema.FieldKindLink || p.LinkResolver == nil {
		return row, nil
	}
	resolved, warning := p.LinkResolver.ResolveLinkTarget(ctx, field, value)
	if resolved != "" {
		row.TargetNotePath = resolved
	}
	if warning.Code != "" {
		return row, []diag.Warning{warning}
	}
	return row, nil
}

// BuildSort builds a single OntologyFieldSort. Returns false if the sort key
// is not pushable.
func (p Planner) BuildSort(sortItem SortInput) (readmodel.FieldSort, bool) {
	desc := strings.EqualFold(strings.TrimSpace(sortItem.Direction), "desc")
	key, field, ok := p.Resolver.Resolve(sortItem.Field)
	if !ok || readsRawTitle(key, field) {
		return readmodel.FieldSort{}, false
	}
	if key.IsBuiltin() {
		return readmodel.FieldSort{FieldName: key.Canonical, ValueKind: readmodel.FieldSortBuiltin, Desc: desc}, true
	}
	capability, ok := ontoschema.FieldQueryCapabilityForField(p.Schema, field)
	if !ok || !capability.Sortable {
		return readmodel.FieldSort{}, false
	}
	return readmodel.FieldSort{
		FieldName: field.Name,
		ValueKind: capability.ValueKind,
		Desc:      desc,
		NullsLast: true,
	}, true
}

// readsRawTitle reports whether key names the title written in the note's
// source, such as frontmatter.title. The index stores the title shown instead.
func readsRawTitle(key FieldKey, field *ontoschema.Field) bool {
	return (key.Source == FieldKeyFrontmatter || key.Source == FieldKeyInline) && ontology.ReadsNoteTitle(field)
}

func normalizeOp(op string) readmodel.FieldOperator {
	value := readmodel.FieldOperator(strings.ToLower(strings.TrimSpace(op)))
	if value == "" {
		return readmodel.FieldOpEq
	}
	return value
}

func builtinFilterOpAllowed(op readmodel.FieldOperator) bool {
	switch op {
	case readmodel.FieldOpEq, readmodel.FieldOpIn, readmodel.FieldOpExists:
		return true
	}
	return false
}

func buildBuiltinPredicate(fieldName string, op readmodel.FieldOperator, filter FilterInput) (readmodel.FieldPredicate, bool) {
	if !builtinFilterOpAllowed(op) {
		return readmodel.FieldPredicate{}, false
	}
	predicate := readmodel.FieldPredicate{FieldName: fieldName, Op: op}
	switch op {
	case readmodel.FieldOpExists:
		return predicate, true
	case readmodel.FieldOpIn:
		for _, value := range filter.Values {
			value = strings.TrimSpace(value)
			if value == "" {
				continue
			}
			for _, variant := range PathPredicateVariants(value) {
				predicate.Values = append(predicate.Values, readmodel.FieldValueRow{ValueText: variant, ValueNorm: variant})
			}
		}
		return predicate, len(predicate.Values) > 0
	default:
		value := strings.TrimSpace(filter.Value)
		if value == "" {
			return predicate, false
		}
		variants := PathPredicateVariants(value)
		if len(variants) > 1 {
			predicate.Op = readmodel.FieldOpIn
		}
		for _, variant := range variants {
			predicate.Values = append(predicate.Values, readmodel.FieldValueRow{ValueText: variant, ValueNorm: variant})
		}
		return predicate, len(predicate.Values) > 0
	}
}

func hasNonEmptyPredicateValue(values []readmodel.FieldValueRow) bool {
	for _, value := range values {
		if value.ValueText != "" || value.ValueBool != nil || value.ValueInt != nil || value.ValueReal != nil || value.ValueDate != nil || value.ValueDateTime != nil || value.TargetNotePath != "" {
			return true
		}
	}
	return false
}
