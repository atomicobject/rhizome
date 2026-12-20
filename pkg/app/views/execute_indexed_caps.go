package views

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

func couldExposeCapabilityValues(key string) bool {
	return shouldExposeCapabilityValues(key, 1)
}

type precomputedGroupCounts struct {
	groupCounts     map[string]int
	hasLifecycle    bool
	lifecycleCounts map[string]int
	staleCount      int
}

func staleQuerySpec(cap FieldCapability) ([]string, int64) {
	rule := newStaleRule(cap, time.Now())
	if len(rule.active) == 0 || rule.before <= 0 {
		return nil, 0
	}
	active := make([]string, 0, len(rule.active))
	for v := range rule.active {
		active = append(active, v)
	}
	sort.Strings(active)
	return active, rule.before
}

func buildIndexedCapabilitiesAndCounts(
	ctx context.Context,
	reader readmodel.ViewPlanReader,
	schema *ontoschema.Schema,
	typeNames []string,
	basePlan readmodel.NodeQueryPlan,
	baseCaps []FieldCapability,
	profile *ontoschema.TypeProfile,
	summary readmodel.ViewMatchedSummary,
	allNotes bool,
	usesCatalogPlan bool,
	groupFieldName, groupValueKind string,
	isMonthBucket bool,
	precomputed precomputedGroupCounts,
) ([]FieldCapability, map[string]int, int, map[string]int, bool, error) {
	byKey := map[string]FieldCapability{}
	schemaBacked := false
	for _, cap := range baseCaps {
		schemaBacked = schemaBacked || cap.schemaOrderKnown
		if cap.Key != "" {
			cap.Importance = effectiveFieldImportance(cap.Importance)
			cap.FilterOps = unionStrings(cap.FilterOps, cap.IndexedFilterOps, cap.ResidualFilterOps)
			byKey[cap.Key] = cap
		}
	}
	for _, key := range []string{"title", "path", "resolvedType", "updatedAt", "hasIssues", "tags"} {
		if _, ok := byKey[key]; !ok {
			cap := capability(key, "builtin", SourceComplete)
			cap.cardinalityKnown = true
			cap.List = key == "tags"
			if key == "updatedAt" {
				cap.Label = "Changed"
			}
			byKey[key] = cap
		}
	}
	builtin := make(map[string]struct{}, len(byKey))
	for key := range byKey {
		builtin[key] = struct{}{}
	}

	// Discover undeclared note properties or observed embedded inline fields.
	if allNotes && summary.Total > 0 {
		var exclFM, exclInline, singularFM []string
		for key, cap := range byKey {
			if !cap.cardinalityKnown {
				continue
			}
			if prop, ok := strings.CutPrefix(key, "frontmatter."); ok {
				exclFM = append(exclFM, prop)
				if !cap.List {
					singularFM = append(singularFM, prop)
				}
			} else if prop, ok := strings.CutPrefix(key, "inline."); ok {
				exclInline = append(exclInline, prop)
			}
		}
		var strictStringFM []string
		if groupFieldName != "" && (!isMonthBucket || strings.EqualFold(groupValueKind, "date")) {
			srcKind, propName, okProp := uniformFieldSourceBinding(schema, typeNames, groupFieldName)
			if !okProp {
				return nil, nil, 0, nil, false, nil
			}
			if srcKind == ontoschema.FieldSourceFrontmatter {
				strictStringFM = append(strictStringFM, propName)
			}
		}
		if profile != nil && profile.LifecycleField != "" {
			srcKind, propName, okLC := uniformFieldSourceBinding(schema, typeNames, profile.LifecycleField)
			if !okLC {
				return nil, nil, 0, nil, false, nil
			}
			if srcKind == ontoschema.FieldSourceFrontmatter {
				strictStringFM = append(strictStringFM, propName)
			}
		}
		if profile != nil && profile.PrimaryDateField != "" {
			if pdCap, ok := byKey[profile.PrimaryDateField]; ok && pdCap.CanonicalField != "" {
				allDate, allDateTime := primaryDateFieldKinds(schema, typeNames, pdCap.CanonicalField)
				if !allDate && !allDateTime {
					return nil, nil, 0, nil, false, nil
				}
				if allDate {
					srcKind, propName, okPD := uniformFieldSourceBinding(schema, typeNames, pdCap.CanonicalField)
					if !okPD {
						return nil, nil, 0, nil, false, nil
					}
					if srcKind == ontoschema.FieldSourceFrontmatter {
						strictStringFM = append(strictStringFM, propName)
					}
				}
			}
		}
		observed, needsFallback, err := reader.UndeclaredNoteProps(ctx, basePlan, exclFM, exclInline, singularFM, strictStringFM, summary.Total)
		if err != nil {
			return nil, nil, 0, nil, false, err
		}
		if needsFallback {
			// Nested frontmatter JSON or a YAML list on a singular frontmatter
			// field requires full hydration for exact capabilities, groups, and stats.
			return nil, nil, 0, nil, false, nil
		}
		for _, prop := range observed {
			prefix := "frontmatter."
			isList := prop.IsList
			if prop.Source == 2 {
				prefix = "inline."
				// Hydrated inline properties are always represented as []string.
				isList = true
			}
			full := prefix + prop.Name
			if existing, ok := byKey[full]; !ok {
				cap := capability(full, strings.TrimSuffix(prefix, "."), SourceComplete)
				cap.List = isList
				byKey[full] = cap
			} else if !existing.cardinalityKnown && !existing.List && isList {
				existing.List = true
				byKey[full] = existing
			}
		}
		if schemaBacked {
			for key, cap := range byKey {
				if _, ok := builtin[key]; !ok {
					cap.SemanticRole = builtinRole(key)
					byKey[key] = cap
				}
			}
		}
	} else if !allNotes && summary.Total > 0 {
		// Embedded catalog hydration projects every indexed field into InlineProps ([]string).
		observedFields, err := reader.ObservedEmbeddedFields(ctx, basePlan)
		if err != nil {
			return nil, nil, 0, nil, false, err
		}
		for _, fieldName := range observedFields {
			full := "inline." + fieldName
			if existing, ok := byKey[full]; !ok {
				cap := capability(full, "inline", SourceComplete)
				cap.List = true
				if schemaBacked {
					cap.SemanticRole = builtinRole(full)
				}
				byKey[full] = cap
			} else if !existing.cardinalityKnown && !existing.List {
				existing.List = true
				byKey[full] = existing
			}
		}
	}

	// Compute lifecycle counts (+ staleCount) and group counts (reusing any
	// precomputed early-check counts and sharing one query when same field).
	lifecycleCounts := precomputed.lifecycleCounts
	staleCount := precomputed.staleCount
	groupCounts := precomputed.groupCounts

	lifecycleField := ""
	if profile != nil && profile.LifecycleField != "" && summary.Total > 0 {
		lifecycleField = profile.LifecycleField
		if !allTypesMatchIndexedDisplay(schema, typeNames, lifecycleField) {
			return nil, nil, 0, nil, false, nil
		}
		if _, _, okBind := uniformFieldSourceBinding(schema, typeNames, lifecycleField); !okBind {
			return nil, nil, 0, nil, false, nil
		}
		if !precomputed.hasLifecycle {
			lc, hasLC := byKey[lifecycleField]
			if hasLC && lc.List {
				return nil, nil, 0, nil, false, nil
			}
			var activeValues []string
			var staleBefore int64
			var lifecycleKnown map[string]string
			if hasLC {
				activeValues, staleBefore = staleQuerySpec(lc)
				lifecycleKnown = uniformKnownEnumValueMap(schema, typeNames, lifecycleField)
			}
			mayHaveMultiRow := summary.IssueCount > 0 || fieldMayRepeatInIndex(schema, typeNames, lifecycleField)
			lcRes, err := reader.GroupCounts(ctx, basePlan, readmodel.ViewGroupCountRequest{
				FieldName:           lifecycleField,
				ValueKind:           "enum",
				NoteOnly:            allNotes,
				MayHaveMultiRow:     mayHaveMultiRow,
				AllowNormFastPath:   allNotes && summary.IssueCount == 0 && len(lifecycleKnown) > 0,
				KnownValues:         lifecycleKnown,
				ActiveValues:        activeValues,
				StaleBefore:         staleBefore,
				UseCatalogUpdatedAt: usesCatalogPlan,
			})
			if err != nil {
				return nil, nil, 0, nil, false, err
			}
			if lcRes.HasMultiBucketNode {
				return nil, nil, 0, nil, false, nil
			}
			lifecycleCounts = lcRes.Counts
			staleCount = lcRes.StaleCount
		}
	}

	if groupFieldName != "" && summary.Total > 0 && groupCounts == nil {
		if !isMonthBucket && strings.EqualFold(groupFieldName, lifecycleField) && lifecycleCounts != nil {
			groupCounts = lifecycleCounts
		} else {
			groupKnown := uniformKnownEnumValueMap(schema, typeNames, groupFieldName)
			mayHaveMultiRow := summary.IssueCount > 0 || fieldMayRepeatInIndex(schema, typeNames, groupFieldName)
			gcRes, err := reader.GroupCounts(ctx, basePlan, readmodel.ViewGroupCountRequest{
				FieldName:         groupFieldName,
				ValueKind:         groupValueKind,
				IsMonthBucket:     isMonthBucket,
				NoteOnly:          allNotes,
				MayHaveMultiRow:   mayHaveMultiRow,
				AllowNormFastPath: allNotes && summary.IssueCount == 0 && len(groupKnown) > 0,
				KnownValues:       groupKnown,
			})
			if err != nil {
				return nil, nil, 0, nil, false, err
			}
			if gcRes.HasMultiBucketNode || gcRes.HasUnsupportedFormat {
				return nil, nil, 0, nil, false, nil
			}
			groupCounts = gcRes.Counts
		}
	}

	// Collect facets only for keys that shouldExposeCapabilityValues accepts.
	valueSets := map[string][]any{}
	if summary.Total > 0 {
		var issueVals []any
		if summary.IssueCount < summary.Total {
			issueVals = append(issueVals, false)
		}
		if summary.IssueCount > 0 {
			issueVals = append(issueVals, true)
		}
		if len(issueVals) > 0 {
			valueSets["hasIssues"] = issueVals
		}
		if len(summary.Kinds) > 0 && len(summary.Kinds) <= 50 {
			types := make([]any, 0, len(summary.Kinds))
			for tn := range summary.Kinds {
				types = append(types, tn)
			}
			sort.SliceStable(types, func(i, j int) bool { return fmt.Sprint(types[i]) < fmt.Sprint(types[j]) })
			valueSets["resolvedType"] = types
		}
		if allNotes {
			tags, err := reader.DistinctTags(ctx, basePlan, 51)
			if err != nil {
				return nil, nil, 0, nil, false, err
			}
			if len(tags) > 0 && len(tags) <= 50 {
				vals := make([]any, len(tags))
				for i, t := range tags {
					vals[i] = t
				}
				valueSets["tags"] = vals
			}
		}

		fetchedByCanonical := map[string][]any{}
		for key, cap := range byKey {
			if key == "hasIssues" || key == "resolvedType" || key == "tags" {
				continue
			}
			if !couldExposeCapabilityValues(key) {
				continue
			}
			if normalizedValueKind(cap.ValueKind) == "relation" {
				// Relation facets require target title labels and canonical link rewriting.
				return nil, nil, 0, nil, false, nil
			}
			if cap.schemaOrderKnown {
				vk := strings.ToLower(strings.TrimSpace(cap.ValueKind))
				if vk != "string" && vk != "enum" && vk != "url" && vk != "id" {
					// Preserve typed JSON scalar values (bool/int/float) via the general path.
					return nil, nil, 0, nil, false, nil
				}
				canonical := cap.CanonicalField
				if canonical == "" {
					continue
				}
				allEnum, okKind := allTypesFacetValueKindEligible(schema, typeNames, canonical)
				if !okKind || !allTypesMatchIndexedDisplay(schema, typeNames, canonical) || !allTypesDeclareField(schema, typeNames, canonical) || anyTypeIdentifierField(schema, typeNames, canonical) {
					return nil, nil, 0, nil, false, nil
				}
				srcKind, propName, okBinding := uniformFieldSourceBinding(schema, typeNames, canonical)
				if !okBinding {
					return nil, nil, 0, nil, false, nil
				}
				if cached, ok := fetchedByCanonical[canonical]; ok {
					if len(cached) > 0 && len(cached) <= 20 {
						valueSets[key] = append([]any(nil), cached...)
					}
					continue
				}
				// For frontmatter String/URL/ID fields (on any implementor) or
				// dirty enums, verify note_property_values so non-string YAML
				// scalars (e.g. int 1, bool true) fall back to preserve JSON types.
				if allNotes && (!allEnum || summary.IssueCount > 0) && srcKind == ontoschema.FieldSourceFrontmatter {
					rawVals, hasNonString, err := reader.DistinctNotePropertyValues(ctx, basePlan, propName, 1, 21)
					if err != nil {
						return nil, nil, 0, nil, false, err
					}
					if hasNonString {
						return nil, nil, 0, nil, false, nil
					}
					vals := sortedStringsAny(rawVals, 20)
					fetchedByCanonical[canonical] = vals
					if len(vals) > 0 {
						valueSets[key] = append([]any(nil), vals...)
					}
					continue
				}
				if strings.EqualFold(canonical, lifecycleField) && lifecycleCounts != nil {
					vals := sortedMapKeysAny(lifecycleCounts, 20)
					fetchedByCanonical[canonical] = vals
					if len(vals) > 0 {
						valueSets[key] = append([]any(nil), vals...)
					}
					continue
				}
				if !isMonthBucket && strings.EqualFold(canonical, groupFieldName) && groupCounts != nil {
					vals := sortedMapKeysAny(groupCounts, 20)
					fetchedByCanonical[canonical] = vals
					if len(vals) > 0 {
						valueSets[key] = append([]any(nil), vals...)
					}
					continue
				}
				known := uniformKnownEnumValueMap(schema, typeNames, canonical)
				rawVals, err := reader.DistinctFieldValues(ctx, basePlan, canonical, known, allNotes && summary.IssueCount == 0 && len(known) > 0, 21)
				if err != nil {
					return nil, nil, 0, nil, false, err
				}
				vals := sortedStringsAny(rawVals, 20)
				fetchedByCanonical[canonical] = vals
				if len(vals) > 0 {
					valueSets[key] = append([]any(nil), vals...)
				}
				continue
			}

			// Undeclared note property or observed embedded inline key matching a facet name.
			// Literal dotted property names (e.g. "work.status") cannot be reached
			// by nestedFieldValue's "." path split in general execution, so skip them.
			if allNotes {
				src := 1
				propName := ""
				if p, ok := strings.CutPrefix(key, "frontmatter."); ok {
					propName = p
				} else if p, ok := strings.CutPrefix(key, "inline."); ok {
					src = 2
					propName = p
				}
				if propName == "" || strings.Contains(propName, ".") {
					continue
				}
				rawVals, hasNonString, err := reader.DistinctNotePropertyValues(ctx, basePlan, propName, src, 21)
				if err != nil {
					return nil, nil, 0, nil, false, err
				}
				if hasNonString {
					return nil, nil, 0, nil, false, nil
				}
				if vals := sortedStringsAny(rawVals, 20); len(vals) > 0 {
					valueSets[key] = vals
				}
			} else if fieldName, ok := strings.CutPrefix(key, "inline."); ok {
				if strings.Contains(fieldName, ".") {
					continue
				}
				rawVals, err := reader.DistinctFieldValues(ctx, basePlan, fieldName, nil, false, 21)
				if err != nil {
					return nil, nil, 0, nil, false, err
				}
				if vals := sortedStringsAny(rawVals, 20); len(vals) > 0 {
					valueSets[key] = vals
				}
			}
		}
	}

	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]FieldCapability, 0, len(keys))
	for _, key := range keys {
		cap := byKey[key]
		if values := valueSets[key]; len(values) > 0 && len(values) <= 50 {
			cap.Values = values
			cap.Facets = &FacetCapability{Values: values}
			if len(values) <= 20 {
				cap.FilterOps = preferInFilter(cap.FilterOps)
				cap.ResidualFilterOps = preferInFilter(cap.ResidualFilterOps)
			}
		}
		cap.FilterOps = unionStrings(cap.FilterOps, cap.IndexedFilterOps, cap.ResidualFilterOps)
		if cap.Filter == nil && len(cap.FilterOps) > 0 {
			cap.Filter = &FilterCapability{Ops: append([]string(nil), cap.FilterOps...)}
		}
		out = append(out, cap)
	}
	return out, lifecycleCounts, staleCount, groupCounts, true, nil
}

func sortedMapKeysAny(counts map[string]int, maxLen int) []any {
	if len(counts) == 0 || len(counts) > maxLen {
		return nil
	}
	vals := make([]any, 0, len(counts))
	for v := range counts {
		if v != "" {
			vals = append(vals, v)
		}
	}
	if len(vals) == 0 || len(vals) > maxLen {
		return nil
	}
	sort.SliceStable(vals, func(i, j int) bool { return fmt.Sprint(vals[i]) < fmt.Sprint(vals[j]) })
	return vals
}

func sortedStringsAny(raw []string, maxLen int) []any {
	if len(raw) == 0 || len(raw) > maxLen {
		return nil
	}
	vals := make([]any, len(raw))
	for i, v := range raw {
		vals[i] = v
	}
	sort.SliceStable(vals, func(i, j int) bool { return fmt.Sprint(vals[i]) < fmt.Sprint(vals[j]) })
	return vals
}

// uniformKnownEnumValueMap returns the canonical enum map only when every
// implementor declares fieldName with the same enum type, preventing distinct
// implementor enums (e.g. Open vs open) from collapsing on value_norm.
func uniformKnownEnumValueMap(schema *ontoschema.Schema, typeNames []string, fieldName string) map[string]string {
	if schema == nil || len(typeNames) == 0 || fieldName == "" {
		return nil
	}
	wantEnum := ""
	for i, tn := range typeNames {
		nt := schema.Types[tn]
		if nt == nil {
			return nil
		}
		f := nt.ByName[fieldName]
		if f == nil || f.Kind != ontoschema.FieldKindEnum || f.TypeName == "" {
			return nil
		}
		if i == 0 {
			wantEnum = f.TypeName
		} else if wantEnum != f.TypeName {
			return nil
		}
	}
	return knownEnumValueMap(schema, wantEnum)
}
