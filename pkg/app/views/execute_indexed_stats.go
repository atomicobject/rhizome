package views

import (
	"context"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
)

func buildIndexedExecutionStats(
	ctx context.Context,
	reader readmodel.ViewPlanReader,
	schema *ontoschema.Schema,
	def viewconfig.ViewDefinition,
	profile ontoschema.TypeProfile,
	typeNames []string,
	basePlan readmodel.NodeQueryPlan,
	capabilities []FieldCapability,
	counted []string,
	summary readmodel.ViewMatchedSummary,
	allNotes bool,
	lifecycleCounts map[string]int,
	staleCount int,
) (*ExecutionStats, bool, error) {
	stats := &ExecutionStats{
		Total:      summary.Total,
		IssueCount: summary.IssueCount,
		StaleCount: staleCount,
	}
	if lifecycle, ok := resolveCapability(capabilities, profile.LifecycleField); ok && len(lifecycleCounts) > 0 {
		copied := make(map[string]int, len(lifecycleCounts))
		for k, v := range lifecycleCounts {
			copied[k] = v
		}
		stats.Lifecycle = enumOrderedCounts(lifecycle.EnumValues, copied)
	}
	if def.SourceSpec.Kind == viewconfig.SourceKindOntologyInterface {
		stats.Kinds = countsByFrequency(summary.Kinds)
	}

	fields := subjectFields(schema, sourceSubject(def))
	var names []string
	seen := map[string]bool{}
	add := func(name string) {
		if !seen[name] && schemaFieldByName(fields, name) != nil {
			seen[name] = true
			names = append(names, name)
		}
	}
	interfaceSource := def.SourceSpec.Kind == viewconfig.SourceKindOntologyInterface
	for _, column := range generatedColumns(schema, fields, profile, generatedIdentifierField(fields), interfaceSource) {
		add(column.Field)
	}
	for _, field := range fields {
		if field != nil && field.Display.EffectiveImportance() == ontoschema.FieldImportanceKey {
			add(field.Name)
		}
	}

	var regularSpecs []readmodel.ViewFieldFillSpec
	var reverseSpecs []readmodel.ViewReverseFillSpec
	var outputOrder []string
	for _, name := range names {
		cap, ok := resolveCapability(capabilities, name)
		if ok && cap.SemanticRole == "count" && !slices.Contains(counted, cap.Key) {
			continue
		}
		outputOrder = append(outputOrder, name)
		if summary.Total == 0 {
			continue
		}
		schemaField := schemaFieldByName(fields, name)
		if schemaField == nil {
			continue
		}
		if ok && cap.SemanticRole == "count" {
			if !allNotes {
				return nil, false, nil
			}
			revSpec, okRev := uniformReverseFillSpec(schema, typeNames, name)
			if !okRev {
				// Ambient @neighbors, embedded @reverse, or interface implementors
				// with differing concrete @reverse bindings fall back for parity.
				return nil, false, nil
			}
			reverseSpecs = append(reverseSpecs, revSpec)
			continue
		}
		if schemaField.Kind == ontoschema.FieldKindSection || ontoschema.IsSectionSummary(schemaField) ||
			!schemaFieldMatchesIndexedDisplay(schemaField) || !allTypesMatchIndexedDisplay(schema, typeNames, schemaField.Name) {
			return nil, false, nil
		}
		if _, _, okBind := uniformFieldSourceBinding(schema, typeNames, schemaField.Name); !okBind {
			return nil, false, nil
		}
		regularSpecs = append(regularSpecs, readmodel.ViewFieldFillSpec{
			Key:       name,
			FieldName: schemaField.Name,
			List:      schemaField.List,
			MayRepeat: summary.IssueCount > 0 || fieldMayRepeatInIndex(schema, typeNames, schemaField.Name),
			CheckText: anyTypeIdentifierField(schema, typeNames, schemaField.Name) || (schemaField.Kind == ontoschema.FieldKindLink && (!allNotes || summary.IssueCount > 0)),
		})
	}

	fillCounts := map[string]int{}
	if summary.Total > 0 && (len(regularSpecs) > 0 || len(reverseSpecs) > 0) {
		var err error
		fillCounts, err = reader.FieldFillCounts(ctx, basePlan, regularSpecs, reverseSpecs)
		if err != nil {
			return nil, false, err
		}
	}
	stats.Fields = make([]StatsFieldFill, 0, len(outputOrder))
	for _, name := range outputOrder {
		stats.Fields = append(stats.Fields, StatsFieldFill{Field: name, Filled: fillCounts[name]})
	}

	if profile.PrimaryDateField != "" {
		dr := &StatsDateRange{Field: profile.PrimaryDateField}
		if summary.Total > 0 {
			if cap, ok := resolveCapability(capabilities, profile.PrimaryDateField); ok {
				if cap.List || !allTypesMatchIndexedDisplay(schema, typeNames, cap.CanonicalField) {
					return nil, false, nil
				}
				if _, _, okBind := uniformFieldSourceBinding(schema, typeNames, cap.CanonicalField); !okBind {
					return nil, false, nil
				}
				allDate, allDateTime := primaryDateFieldKinds(schema, typeNames, cap.CanonicalField)
				if !allDate && !allDateTime {
					return nil, false, nil
				}
				isDateTime := allDateTime
				mayHaveMultiRow := summary.IssueCount > 0 || fieldMayRepeatInIndex(schema, typeNames, cap.CanonicalField)
				sqlDR, err := reader.DateRange(ctx, basePlan, cap.CanonicalField, isDateTime, mayHaveMultiRow)
				if err != nil {
					return nil, false, err
				}
				if sqlDR.HasUnsupportedFormat {
					return nil, false, nil
				}
				dr.First = sqlDR.First
				dr.Last = sqlDR.Last
				for ym, cnt := range sqlDR.Months {
					dr.Months = append(dr.Months, StatsValueCount{Value: ym, Count: cnt})
				}
				sort.Slice(dr.Months, func(i, j int) bool { return dr.Months[i].Value < dr.Months[j].Value })
			}
		}
		stats.Dates = dr
	}
	return stats, true, nil
}

func expandTargetFilters(schema *ontoschema.Schema, targetName string) ([]string, []string) {
	targetName = strings.TrimSpace(targetName)
	if schema == nil || targetName == "" || targetName == "Note" {
		return nil, nil
	}
	if schema.Interfaces != nil && schema.Interfaces[targetName] != nil {
		return nil, []string{targetName}
	}
	return []string{targetName}, nil
}

func expandNoteOnlyTypes(schema *ontoschema.Schema, types []string, ifaces []string) []string {
	seen := map[string]bool{}
	var out []string
	addType := func(name string) bool {
		nt := schema.Types[name]
		if nt == nil || nt.Role != ontoschema.TypeRoleNote {
			return false
		}
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
		return true
	}
	for _, t := range types {
		if !addType(t) {
			return nil
		}
	}
	for _, iface := range ifaces {
		for name, nt := range schema.Types {
			if nt == nil {
				continue
			}
			if slices.Contains(nt.Implements, iface) {
				if !addType(name) {
					return nil
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

type indexedGroupBucket struct {
	bucket rowBucket
	count  int
	filter *readmodel.ViewBucketFilter
}

func buildIndexedGroups(
	requestedField string,
	groupField *ontoschema.Field,
	canonicalField string,
	valueKind string,
	isMonthBucket bool,
	counts map[string]int,
	total int,
	cap FieldCapability,
	overrides map[string]viewconfig.GroupValueSpec,
	generated bool,
) ([]TableGroup, []indexedGroupBucket) {
	items := make([]indexedGroupBucket, 0, len(counts)+1)
	sumNonEmpty := 0
	for val, cnt := range counts {
		if cnt <= 0 {
			continue
		}
		sumNonEmpty += cnt
		var filter *readmodel.ViewBucketFilter
		var label string
		switch {
		case isMonthBucket:
			label = monthLabel(val, firstNonEmpty(cap.Label, labelForField(requestedField)))
			start, end := monthDateBounds(val)
			filter = &readmodel.ViewBucketFilter{
				FieldName:     canonicalField,
				ValueKind:     valueKind,
				Op:            readmodel.ViewBucketMonthPrefix,
				IsMonthBucket: true,
				Value:         val,
				MonthStart:    start,
				MonthEnd:      end,
			}
		case normalizedValueKind(valueKind) == "bool":
			b, _ := strconv.ParseBool(val)
			filter = &readmodel.ViewBucketFilter{
				FieldName: canonicalField,
				ValueKind: valueKind,
				Op:        readmodel.ViewBucketBool,
				Value:     val,
				ValueNorm: ontology.FieldValueRow(groupField, val).ValueNorm,
				BoolValue: b,
			}
		default:
			filter = &readmodel.ViewBucketFilter{
				FieldName: canonicalField,
				ValueKind: valueKind,
				Op:        readmodel.ViewBucketEq,
				Value:     val,
				ValueNorm: ontology.FieldValueRow(groupField, val).ValueNorm,
			}
		}
		items = append(items, indexedGroupBucket{
			bucket: rowBucket{value: val, label: label, sortValue: val},
			count:  cnt,
			filter: filter,
		})
	}
	if emptyCount := total - sumNonEmpty; emptyCount > 0 {
		label := ""
		if isMonthBucket {
			label = monthLabel("", firstNonEmpty(cap.Label, labelForField(requestedField)))
		}
		items = append(items, indexedGroupBucket{
			bucket: rowBucket{value: "", label: label, sortValue: ""},
			count:  emptyCount,
			filter: &readmodel.ViewBucketFilter{
				FieldName:     canonicalField,
				ValueKind:     valueKind,
				Op:            readmodel.ViewBucketMissing,
				IsMonthBucket: isMonthBucket,
			},
		})
	}

	if isMonthBucket {
		sort.SliceStable(items, func(i, j int) bool {
			if (items[i].bucket.value == "") != (items[j].bucket.value == "") {
				return items[j].bucket.value == ""
			}
			return items[i].bucket.value > items[j].bucket.value
		})
	} else {
		enumRanks := enumRankMap(cap)
		if ranks := lifecycleGroupRanks(cap, generated); ranks != nil {
			enumRanks = ranks
		}
		enumOrder := enumOrderMap(cap)
		sort.SliceStable(items, func(i, j int) bool {
			return groupBucketLess(requestedField, &items[i].bucket, &items[j].bucket, cap, enumRanks, enumOrder, overrides)
		})
	}

	groups := make([]TableGroup, 0, len(items))
	nextStart := 0
	for _, item := range items {
		start := nextStart
		nextStart += item.count
		gKey := groupKey("", requestedField, item.bucket.value)
		groups = append(groups, TableGroup{
			Field:              requestedField,
			Key:                gKey,
			Label:              groupLabel(requestedField, item.bucket.value, item.bucket.label, cap, overrides),
			Value:              item.bucket.value,
			Count:              item.count,
			TotalCount:         item.count,
			Tone:               groupTone(item.bucket.value, cap),
			Depth:              0,
			RowStart:           start,
			RowEnd:             nextStart,
			CollapsedByDefault: groupCollapsedByDefault(requestedField, item.bucket.value, cap, overrides),
		})
	}
	return groups, items
}

func monthDateBounds(ym string) (string, string) {
	parsed, err := time.Parse("2006-01", ym)
	if err != nil {
		return ym + "-01", ym + "-99"
	}
	next := parsed.AddDate(0, 1, 0)
	return parsed.Format("2006-01-02"), next.Format("2006-01-02")
}

func indexedDefaultLaneField(
	ctx context.Context,
	reader readmodel.ViewPlanReader,
	schema *ontoschema.Schema,
	typeNames []string,
	profile *ontoschema.TypeProfile,
	columnField string,
	capabilities []FieldCapability,
	stats *ExecutionStats,
	summary readmodel.ViewMatchedSummary,
	allNotes bool,
	basePlan readmodel.NodeQueryPlan,
) (string, bool, error) {
	if profile == nil {
		return "", true, nil
	}
	filledByField := map[string]int{}
	if stats != nil {
		for _, f := range stats.Fields {
			filledByField[f.Field] = f.Filled
		}
	}
	keyCapability := func(name string) (FieldCapability, bool) {
		cap, ok := resolveCapability(capabilities, name)
		ok = ok && cap.Key != columnField && effectiveFieldImportance(cap.Importance) == ontoschema.FieldImportanceKey
		return cap, ok
	}
	for _, name := range profile.OrderedFields {
		if cap, ok := keyCapability(name); ok {
			if filled, known := filledByField[name]; known {
				if filled > 0 {
					return cap.Key, true, nil
				}
				continue
			}
			fMap, err := reader.FieldFillCounts(ctx, basePlan, []readmodel.ViewFieldFillSpec{{Key: name, FieldName: cap.CanonicalField, List: cap.List, CheckText: anyTypeIdentifierField(schema, typeNames, cap.CanonicalField)}}, nil)
			if err != nil {
				return "", false, err
			}
			if fMap[name] > 0 {
				return cap.Key, true, nil
			}
		}
	}
	for _, name := range profile.RelationFields {
		cap, ok := keyCapability(name)
		if !ok {
			continue
		}
		if summary.IssueCount > 0 {
			// Malformed link syntax (e.g. "[[]]") can affect lane density.
			return "", false, nil
		}
		if !cap.List && allNotes && !fieldMayRepeatInIndex(schema, typeNames, cap.CanonicalField) {
			if filled, known := filledByField[name]; known {
				if filled > 0 {
					return cap.Key, true, nil
				}
				continue
			}
		}
		filled, targets, err := reader.RelationLaneDensity(ctx, basePlan, cap.CanonicalField)
		if err != nil {
			return "", false, err
		}
		if filled > 0 && float64(targets) <= maxLaneTargetsPerRecord*float64(filled) {
			return cap.Key, true, nil
		}
	}
	return "", true, nil
}

// uniformReverseFillSpec verifies every concrete implementor binds name to the
// same note-scoped @reverse relation and target types before counting in SQL.
func uniformReverseFillSpec(schema *ontoschema.Schema, typeNames []string, name string) (readmodel.ViewReverseFillSpec, bool) {
	if schema == nil || len(typeNames) == 0 {
		return readmodel.ViewReverseFillSpec{}, false
	}
	var spec readmodel.ViewReverseFillSpec
	for i, tn := range typeNames {
		nt := schema.Types[tn]
		if nt == nil {
			return readmodel.ViewReverseFillSpec{}, false
		}
		f := nt.ByName[name]
		if f == nil || f.Kind != ontoschema.FieldKindReverse || !f.List {
			return readmodel.ViewReverseFillSpec{}, false
		}
		targetTypes, targetIfaces := expandTargetFilters(schema, f.TypeName)
		expandedTargets := expandNoteOnlyTypes(schema, targetTypes, targetIfaces)
		if expandedTargets == nil {
			return readmodel.ViewReverseFillSpec{}, false
		}
		if i == 0 {
			spec = readmodel.ViewReverseFillSpec{
				Key:          name,
				RelationName: f.ReverseField,
				TargetTypes:  expandedTargets,
			}
		} else if spec.RelationName != f.ReverseField || !slices.Equal(spec.TargetTypes, expandedTargets) {
			return readmodel.ViewReverseFillSpec{}, false
		}
	}
	return spec, true
}
