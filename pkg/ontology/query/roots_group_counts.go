package query

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/vektah/gqlparser/v2/ast"
)

const (
	groupCountsFirstDefault = 1000
	groupCountsFirstMax     = 10000
	groupCountsTagsField    = "tags"
)

// groupCountsSDL declares the groupCounts root's input and result types.
func groupCountsSDL() string {
	return `enum GroupMode { EACH SET }

"""DAY, Monday-start ISO WEEK, MONTH, or QUARTER; a bucket value is the bucket's start date, YYYY-MM-DD."""
enum DateBucket { DAY WEEK MONTH QUARTER }

"""One grouping key: an indexed scalar or list field, an @link field (resolved target note path), a note-scoped @neighbors relation (neighbor note path), or the builtin tags (native note tags). EACH counts a record once per value; SET keys a record by its sorted set of values. bucket truncates date text to the bucket start."""
input GroupKeyInput {
  field: String!
  mode: GroupMode = EACH
  bucket: DateBucket
}

"""values[i] holds by[i]'s value: one element (empty when missing) in EACH mode, the sorted set in SET mode."""
type GroupCount {
  values: [[String!]!]!
  count: Int!
}

"""total counts distinct matching records. Groups sort by count descending, then values; truncated says more groups existed than first."""
type GroupCountResult {
  total: Int!
  groups: [GroupCount!]!
  truncated: Boolean!
}

`
}

const groupCountsRootSDL = `"Counts a typed root's records grouped by indexed values, without reading notes. Filters must be indexed, or the root returns an error." groupCounts(type: String!, by: [GroupKeyInput!]!, filters: [FieldFilterInput!], first: Int = 1000): GroupCountResult!`

type groupKey struct {
	set    bool
	bucket string
	source semdb.OntologyGroupKey
}

type groupCountRow struct {
	values [][]string
	count  int
}

type groupCountResult struct {
	total     int
	groups    []groupCountRow
	truncated bool
}

func (e *executor) resolveGroupCounts(ctx context.Context, field *ast.Field, path []string) (any, bool) {
	result, err := e.groupCounts(ctx, e.fieldArgs(field))
	if err != nil {
		e.addError(path, "groupCounts: "+err.Error())
		return nil, false
	}
	out := map[string]any{}
	for _, selection := range field.SelectionSet {
		current, ok := selection.(*ast.Field)
		if !ok {
			continue
		}
		key := responseKey(current)
		switch current.Name {
		case "__typename":
			out[key] = "GroupCountResult"
		case "total":
			out[key] = result.total
		case "truncated":
			out[key] = result.truncated
		case "groups":
			groups := make([]any, 0, len(result.groups))
			for _, group := range result.groups {
				row := map[string]any{}
				for _, sub := range current.SelectionSet {
					if subField, ok := sub.(*ast.Field); ok {
						switch subField.Name {
						case "__typename":
							row[responseKey(subField)] = "GroupCount"
						case "count":
							row[responseKey(subField)] = group.count
						case "values":
							row[responseKey(subField)] = group.values
						}
					}
				}
				groups = append(groups, row)
			}
			out[key] = groups
		}
	}
	return out, true
}

func (e *executor) groupCounts(ctx context.Context, args map[string]any) (groupCountResult, error) {
	typeName := stringValue(args["type"])
	if typeName == "" || e.rootTypes[queryRootFieldName(typeName)] != typeName {
		return groupCountResult{}, fmt.Errorf("type %q has no typed root", typeName)
	}
	if e.deps.ReadOverlay != nil && !e.deps.ReadOverlay.Empty() {
		return groupCountResult{}, fmt.Errorf("counts read the index and cannot include staged edits")
	}
	keys, err := e.groupKeys(typeName, anyList(args["by"]))
	if err != nil {
		return groupCountResult{}, err
	}
	e = e.withInterfaceLinkResolver(typeName)
	if e.schema.Interfaces[typeName] != nil {
		err = e.validateInterfaceRootConstraints(ctx, typeName, args)
	} else {
		err = e.validateLinkRootFilters(ctx, typeName, args["filters"])
	}
	if err != nil {
		return groupCountResult{}, err
	}
	plan := e.indexedOntologyNodeRootPlan(ctx, typeName, map[string]any{"filters": args["filters"]})
	if len(plan.residual) > 0 {
		names := make([]string, 0, len(plan.residual))
		for _, filter := range plan.residual {
			names = append(names, fmt.Sprintf("%s %s", filter.Field, cmp.Or(filter.Op, "eq")))
		}
		return groupCountResult{}, fmt.Errorf("filters [%s] cannot be evaluated from the index, so counts would be partial; use an indexed field and operator", strings.Join(names, ", "))
	}
	sources := make([]semdb.OntologyGroupKey, len(keys))
	for i, key := range keys {
		sources[i] = key.source
	}
	total, values, err := e.deps.Store.OntologyGroupValues(ctx, plan.indexed, sources)
	if err != nil {
		return groupCountResult{}, err
	}
	first := min(max(intValue(args["first"], groupCountsFirstDefault), 1), groupCountsFirstMax)
	groups := countGroups(total, keys, values)
	result := groupCountResult{total: total, groups: groups, truncated: len(groups) > first}
	if result.truncated {
		result.groups = groups[:first]
	}
	return result, nil
}

// groupKeys resolves each GroupKeyInput against the root type's fields. An
// authored field named tags wins over the builtin.
func (e *executor) groupKeys(typeName string, raw []any) ([]groupKey, error) {
	var fields map[string]*ontoschema.Field
	noteRoot := false
	if noteType := e.schema.Types[typeName]; noteType != nil {
		fields, noteRoot = noteType.ByName, noteType.Role == ontoschema.TypeRoleNote
	} else if iface := e.schema.Interfaces[typeName]; iface != nil {
		fields, noteRoot = iface.ByName, len(noteInterfaceRootTypes(e.schema, typeName)) > 0
	}
	keys := make([]groupKey, 0, len(raw))
	for _, item := range raw {
		input, _ := item.(map[string]any)
		name := stringValue(input["field"])
		key := groupKey{set: stringValue(input["mode"]) == "SET", bucket: stringValue(input["bucket"])}
		field := fields[name]
		switch {
		case field == nil && name == groupCountsTagsField:
			key.source = semdb.OntologyGroupKey{Source: semdb.OntologyGroupTags}
		case field == nil:
			return nil, fmt.Errorf("unknown field %q on %s", name, typeName)
		case field.Kind == ontoschema.FieldKindScalar || field.Kind == ontoschema.FieldKindEnum:
			key.source = semdb.OntologyGroupKey{Source: semdb.OntologyGroupField, FieldName: field.Name}
		case field.Kind == ontoschema.FieldKindLink:
			key.source = semdb.OntologyGroupKey{Source: semdb.OntologyGroupLink, FieldName: field.Name}
		case field.Kind == ontoschema.FieldKindNeighbor && field.Scope != ontoschema.NeighborScopeSubtree && noteRoot:
			provenance := make([]string, 0, 2)
			for name := range directionProvenance(field.Direction) {
				provenance = append(provenance, name)
			}
			slices.Sort(provenance)
			key.source = semdb.OntologyGroupKey{Source: semdb.OntologyGroupNeighbors, Provenance: provenance, DstTypes: e.possibleConcreteTypes(field.TypeName)}
		default:
			return nil, fmt.Errorf("field %q on %s is not groupable; group by an indexed scalar, enum, or @link field, a note-scoped @neighbors relation on a note type, or tags", name, typeName)
		}
		if key.bucket != "" && !dateBucketable(field) {
			return nil, fmt.Errorf("bucket %s needs a Date, DateTime, or String field; %q on %s is not one", key.bucket, name, typeName)
		}
		keys = append(keys, key)
	}
	return keys, nil
}

// dateBucketable reports a Date, DateTime, or String scalar field, whose text
// a bucket can truncate.
func dateBucketable(field *ontoschema.Field) bool {
	if field == nil || field.Kind != ontoschema.FieldKindScalar {
		return false
	}
	kind := ontoschema.ScalarKindForType(field.TypeName)
	return kind == ontoschema.ScalarKindDate || kind == ontoschema.ScalarKindDateTime || kind == ontoschema.ScalarKindString
}

// countGroups keys each record by one value per EACH key (cartesian across
// EACH keys, an empty value when missing) and its sorted value set per SET
// key, then sorts groups by count descending, then values.
func countGroups(total int, keys []groupKey, values [][][]string) []groupCountRow {
	counts := map[string]*groupCountRow{}
	choices := make([][][]string, len(keys))
	combo := make([][]string, len(keys))
	var buf []byte
	var walk func(int)
	walk = func(k int) {
		if k < len(keys) {
			for _, choice := range choices[k] {
				combo[k] = choice
				walk(k + 1)
			}
			return
		}
		// Length-prefixed, so distinct value tuples never share a key.
		buf = buf[:0]
		for _, vals := range combo {
			buf = append(strconv.AppendInt(buf, int64(len(vals)), 10), '|')
			for _, v := range vals {
				buf = append(append(strconv.AppendInt(buf, int64(len(v)), 10), ':'), v...)
			}
		}
		if row := counts[string(buf)]; row != nil {
			row.count++
			return
		}
		counts[string(buf)] = &groupCountRow{values: slices.Clone(combo), count: 1}
	}
	for i := range total {
		for k, key := range keys {
			vals := groupKeyValues(values[k][i], key.bucket)
			switch {
			case key.set:
				choices[k] = [][]string{vals}
			case len(vals) == 0:
				choices[k] = [][]string{{}}
			default:
				choices[k] = make([][]string, len(vals))
				for j := range vals {
					choices[k][j] = vals[j : j+1 : j+1]
				}
			}
		}
		walk(0)
	}
	groups := make([]groupCountRow, 0, len(counts))
	for _, row := range counts {
		groups = append(groups, *row)
	}
	slices.SortFunc(groups, func(a, b groupCountRow) int {
		if a.count != b.count {
			return b.count - a.count
		}
		for k := range a.values {
			if c := slices.Compare(a.values[k], b.values[k]); c != 0 {
				return c
			}
		}
		return 0
	})
	return groups
}

// groupKeyValues returns one record's distinct values for a key, sorted,
// truncating date text to its bucket start. Text that is not an ISO date
// counts as missing once bucketed.
func groupKeyValues(raw []string, bucket string) []string {
	out := make([]string, 0, len(raw))
	for _, value := range raw {
		if bucket != "" {
			var ok bool
			if value, ok = dateBucketStart(value, bucket); !ok {
				continue
			}
		}
		out = append(out, value)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// dateBucketStart reads the authored calendar date that starts date or
// datetime text (YYYY-MM-DD, optionally followed by T or a space and a time)
// and returns its DAY, WEEK (ISO, Monday), MONTH, or QUARTER start.
func dateBucketStart(text, bucket string) (string, bool) {
	if len(text) > 10 && text[10] != 'T' && text[10] != 't' && text[10] != ' ' {
		return "", false
	}
	day, err := time.Parse(time.DateOnly, text[:min(len(text), 10)])
	if err != nil {
		return "", false
	}
	switch bucket {
	case "WEEK":
		day = day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
	case "MONTH":
		day = time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, time.UTC)
	case "QUARTER":
		day = time.Date(day.Year(), (day.Month()-1)/3*3+1, 1, 0, 0, 0, 0, time.UTC)
	}
	return day.Format(time.DateOnly), true
}
