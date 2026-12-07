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

var (
	groupCountsMaxCombinations = 2_000_000
	groupCountsMaxGroups       = 250_000
)

// groupCountsSDL declares the groupCounts root's input and result types.
func groupCountsSDL() string {
	return `enum GroupMode { EACH SET }

"""DAY, Monday-start ISO WEEK, MONTH, or QUARTER; a bucket value is the bucket's start date, YYYY-MM-DD."""
enum DateBucket { DAY WEEK MONTH QUARTER }

"""One grouping key: an indexed scalar or list field, an @link field (resolved target note path), a note-scoped @neighbors relation (neighbor note path), or the builtin tags (native note tags). EACH counts a record once per value; SET keys a record by its sorted set of values. bucket truncates date text to the bucket start. also reads more fields into the same values (a union, such as a record's concepts and its tags). classes then replace the values with the labels of the classes that hold them; values in no class drop out. firstClass keeps only the first class, in list order, that a record takes. required drops records with no value for the key (after bucket and classes) from the groups and the total, as a filter would."""
input GroupKeyInput {
  field: String!
  mode: GroupMode = EACH
  bucket: DateBucket
  also: [String!]
  classes: [GroupClassInput!]
  firstClass: Boolean = false
  required: Boolean = false
}

"""A named class of key values: a record takes label when any of its values for the key is in values, or, with missing, when it has no values for the key."""
input GroupClassInput {
  label: String!
  values: [String!]!
  missing: Boolean = false
}

"""values[i] holds by[i]'s value: one element (empty when missing) in EACH mode, the sorted set in SET mode. distinct counts the distinct values of the root's distinct key among the group's records; it is null without one."""
type GroupCount {
  values: [[String!]!]!
  count: Int!
  distinct: Int
}

"""total counts distinct matching records. Groups sort by count descending, then values; truncated says more groups existed than first."""
type GroupCountResult {
  total: Int!
  groups: [GroupCount!]!
  truncated: Boolean!
}

`
}

const groupCountsRootSDL = `"Counts a typed root's records grouped by indexed values, without reading notes. Filters must be indexed, or the root returns an error." groupCounts(type: String!, by: [GroupKeyInput!]!, filters: [FieldFilterInput!], first: Int = 1000, distinct: GroupKeyInput): GroupCountResult!`

type groupKey struct {
	set      bool
	required bool
	bucket   string
	sources  []semdb.OntologyGroupKey
	// classes maps a value to the sorted labels of the classes holding it;
	// nil keeps values as read. missing labels a record with no values.
	classes map[string][]string
	missing []string
	// order ranks each label by its first class, for firstClass keys; nil
	// keeps every label.
	order map[string]int
}

type groupCountRow struct {
	values   [][]string
	count    int
	distinct int
}

type groupCountResult struct {
	total     int
	groups    []groupCountRow
	truncated bool
	// distinct reports a distinct key, so groups carry its value counts.
	distinct bool
}

func (e *executor) resolveGroupCounts(ctx context.Context, field *ast.Field, path []string) (any, bool) {
	result, err := e.groupCounts(ctx, e.fieldArgs(field))
	if err != nil {
		e.addError(path, "groupCounts: "+err.Error())
		return nil, false
	}
	matchType := func(want string) func(string) bool {
		return func(condition string) bool { return condition == "" || condition == want }
	}
	return e.resolveSelections(field.SelectionSet, path, "unsupported selection on GroupCountResult", matchType("GroupCountResult"), func(current *ast.Field, fieldPath []string) (any, bool) {
		switch current.Name {
		case "__typename":
			return "GroupCountResult", true
		case "total":
			return result.total, true
		case "truncated":
			return result.truncated, true
		case "groups":
			groups := make([]any, 0, len(result.groups))
			for _, group := range result.groups {
				row := e.resolveSelections(current.SelectionSet, fieldPath, "unsupported selection on GroupCount", matchType("GroupCount"), func(subField *ast.Field, _ []string) (any, bool) {
					switch subField.Name {
					case "__typename":
						return "GroupCount", true
					case "count":
						return group.count, true
					case "values":
						return group.values, true
					case "distinct":
						if result.distinct {
							return group.distinct, true
						}
						return nil, true
					default:
						return nil, false
					}
				})
				groups = append(groups, row)
			}
			return groups, true
		default:
			return nil, false
		}
	}), true
}

func (e *executor) groupCounts(ctx context.Context, args map[string]any) (groupCountResult, error) {
	typeName := stringValue(args["type"])
	if typeName == "" || e.rootTypes[queryRootFieldName(typeName)] != typeName {
		return groupCountResult{}, fmt.Errorf("type %q has no typed root", typeName)
	}
	if e.deps.ReadOverlay != nil && !e.deps.ReadOverlay.Empty() {
		return groupCountResult{}, fmt.Errorf("counts read the index and cannot include staged edits")
	}
	// A distinct key reads like a trailing key and counts apart from the groups.
	by := slices.Clip(anyList(args["by"]))
	if args["distinct"] != nil {
		by = append(by, args["distinct"])
	}
	keys, err := e.groupKeys(typeName, by)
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
	nodes, typeNames, err := e.groupReads.nodes(ctx, e.deps.Store, plan.indexed)
	if err != nil {
		return groupCountResult{}, err
	}
	total := len(nodes)
	// values[k][i] holds node i's values for key k; a key with also joins its fields' values.
	values := make([][][]string, len(keys))
	for k, key := range keys {
		values[k] = make([][]string, total)
		for _, source := range key.sources {
			byOwner, err := e.groupReads.values(ctx, e.deps.Store, typeNames, source)
			if err != nil {
				return groupCountResult{}, err
			}
			for i, node := range nodes {
				owner := node.NodeID
				if source.ByNotePath() {
					owner = node.NotePath
				}
				if len(key.sources) == 1 {
					values[k][i] = byOwner[owner]
				} else {
					values[k][i] = append(values[k][i], byOwner[owner]...)
				}
			}
		}
	}
	first := min(max(intValue(args["first"], groupCountsFirstDefault), 1), groupCountsFirstMax)
	var groups []groupCountRow
	if args["distinct"] != nil {
		n := len(keys) - 1
		groups, total, err = countGroups(ctx, total, keys[:n], values[:n], keys[n], values[n])
	} else {
		groups, total, err = countGroups(ctx, total, keys, values, groupKey{}, nil)
	}
	if err != nil {
		return groupCountResult{}, err
	}
	result := groupCountResult{total: total, groups: groups, truncated: len(groups) > first, distinct: args["distinct"] != nil}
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
		required, _ := input["required"].(bool)
		key := groupKey{set: stringValue(input["mode"]) == "SET", required: required, bucket: stringValue(input["bucket"])}
		for _, name := range append([]string{stringValue(input["field"])}, stringListValue(input["also"])...) {
			source, err := e.groupKeySource(typeName, fields, noteRoot, name, key.bucket)
			if err != nil {
				return nil, err
			}
			if !slices.ContainsFunc(key.sources, func(s semdb.OntologyGroupKey) bool { return sameGroupSource(s, source) }) {
				key.sources = append(key.sources, source)
			}
		}
		firstClass, _ := input["firstClass"].(bool)
		if firstClass && input["classes"] == nil {
			return nil, fmt.Errorf("firstClass on %q needs classes", stringValue(input["field"]))
		}
		if input["classes"] != nil {
			key.classes = map[string][]string{}
			if firstClass {
				key.order = map[string]int{}
			}
			for i, raw := range anyList(input["classes"]) {
				class, _ := raw.(map[string]any)
				label := stringValue(class["label"])
				if _, ok := key.order[label]; firstClass && !ok {
					key.order[label] = i
				}
				for _, value := range stringListValue(class["values"]) {
					key.classes[value] = append(key.classes[value], label)
				}
				if missing, _ := class["missing"].(bool); missing {
					key.missing = append(key.missing, label)
				}
			}
			for value, labels := range key.classes {
				slices.Sort(labels)
				key.classes[value] = slices.Compact(labels)
			}
		}
		keys = append(keys, key)
	}
	return keys, nil
}

// groupKeySource resolves one field a key reads.
func (e *executor) groupKeySource(typeName string, fields map[string]*ontoschema.Field, noteRoot bool, name, bucket string) (semdb.OntologyGroupKey, error) {
	field := fields[name]
	var source semdb.OntologyGroupKey
	switch {
	case field == nil && name == groupCountsTagsField:
		source = semdb.OntologyGroupKey{Source: semdb.OntologyGroupTags}
	case field == nil:
		return source, fmt.Errorf("unknown field %q on %s", name, typeName)
	case field.Kind == ontoschema.FieldKindScalar || field.Kind == ontoschema.FieldKindEnum:
		source = semdb.OntologyGroupKey{Source: semdb.OntologyGroupField, FieldName: field.Name}
	case field.Kind == ontoschema.FieldKindLink:
		source = semdb.OntologyGroupKey{Source: semdb.OntologyGroupLink, FieldName: field.Name}
	case field.Kind == ontoschema.FieldKindNeighbor && field.Scope != ontoschema.NeighborScopeSubtree && noteRoot:
		provenance := make([]string, 0, 2)
		for name := range directionProvenance(field.Direction) {
			provenance = append(provenance, name)
		}
		slices.Sort(provenance)
		source = semdb.OntologyGroupKey{Source: semdb.OntologyGroupNeighbors, Provenance: provenance, DstTypes: e.possibleConcreteTypes(field.TypeName)}
	default:
		return source, fmt.Errorf("field %q on %s is not groupable; group by an indexed scalar, enum, or @link field, a note-scoped @neighbors relation on a note type, or tags", name, typeName)
	}
	if bucket != "" && !dateBucketable(field) {
		return source, fmt.Errorf("bucket %s needs a Date, DateTime, or String field; %q on %s is not one", bucket, name, typeName)
	}
	return source, nil
}

func sameGroupSource(a, b semdb.OntologyGroupKey) bool {
	return a.Source == b.Source && a.FieldName == b.FieldName && slices.Equal(a.Provenance, b.Provenance) && slices.Equal(a.DstTypes, b.DstTypes)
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
// key, then sorts groups by count descending, then values. A record with no
// value for a required key is skipped. With distinct values (one list per
// record), each group also counts the distinct values its records carry. It
// bounds combinations and distinct groups and stops on context cancellation.
func countGroups(ctx context.Context, total int, keys []groupKey, values [][][]string, distinctKey groupKey, distinct [][]string) ([]groupCountRow, int, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, 0, ctx.Err()
	}
	counts := map[string]*groupCountRow{}
	seen := map[*groupCountRow]map[string]struct{}{}
	var distinctValues []string
	choices := make([][][]string, len(keys))
	combo := make([][]string, len(keys))
	var buf []byte
	combinations := 0
	var walkErr error
	var walk func(int)
	walk = func(k int) {
		if walkErr != nil {
			return
		}
		if k < len(keys) {
			for _, choice := range choices[k] {
				combo[k] = choice
				walk(k + 1)
				if walkErr != nil {
					return
				}
			}
			return
		}
		combinations++
		if combinations > groupCountsMaxCombinations {
			walkErr = fmt.Errorf("group combinations exceeded limit (%d); narrow the query with filters, classes, or mode: SET", groupCountsMaxCombinations)
			return
		}
		if ctx != nil && (combinations&1023) == 0 && ctx.Err() != nil {
			walkErr = ctx.Err()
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
		row := counts[string(buf)]
		if row == nil {
			if len(counts) >= groupCountsMaxGroups {
				walkErr = fmt.Errorf("distinct groups exceeded limit (%d); narrow the query with filters, classes, or fewer grouping keys", groupCountsMaxGroups)
				return
			}
			row = &groupCountRow{values: slices.Clone(combo)}
			counts[string(buf)] = row
		}
		row.count++
		if distinct != nil {
			set := seen[row]
			if set == nil {
				set = map[string]struct{}{}
				seen[row] = set
			}
			for _, v := range distinctValues {
				set[v] = struct{}{}
			}
		}
	}
	counted := 0
records:
	for i := range total {
		if ctx != nil && (i&1023) == 0 && ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		for k, key := range keys {
			vals := groupKeyValues(values[k][i], key)
			switch {
			case key.required && len(vals) == 0:
				continue records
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
		if distinct != nil {
			distinctValues = groupKeyValues(distinct[i], distinctKey)
		}
		counted++
		walk(0)
		if walkErr != nil {
			return nil, 0, walkErr
		}
	}
	groups := make([]groupCountRow, 0, len(counts))
	for _, row := range counts {
		row.distinct = len(seen[row])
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
	return groups, counted, nil
}

// groupKeyValues returns one record's distinct values for a key, sorted,
// truncating date text to its bucket start and then replacing values with
// their class labels. Text that is not an ISO date counts as missing once
// bucketed, a value in no class drops out, and a record with no values takes
// the labels of the classes holding missing ones. A firstClass key keeps the
// label of the earliest class.
func groupKeyValues(raw []string, key groupKey) []string {
	out := make([]string, 0, len(raw))
	present := false
	for _, value := range raw {
		if key.bucket != "" {
			var ok bool
			if value, ok = dateBucketStart(value, key.bucket); !ok {
				continue
			}
		}
		present = true
		if key.classes != nil {
			out = append(out, key.classes[value]...)
			continue
		}
		out = append(out, value)
	}
	if !present {
		out = append(out, key.missing...)
	}
	if key.order != nil && len(out) > 1 {
		return []string{slices.MinFunc(out, func(a, b string) int { return cmp.Compare(key.order[a], key.order[b]) })}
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
