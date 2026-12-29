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

func (vp *indexedViewPlan) buildCapabilitiesAndCounts(
	ctx context.Context,
	reader readmodel.ViewPlanReader,
	schema *ontoschema.Schema,
	summary readmodel.ViewMatchedSummary,
	precomputed precomputedGroupCounts,
) ([]FieldCapability, map[string]int, int, bool, error) {
	byKey, schemaBacked := seedCapabilities(vp.schemaCaps, SourceComplete)

	// Discover undeclared note properties or observed embedded inline fields.
	if vp.allNotes && summary.Total > 0 {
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
		if vp.groupFieldName != "" && (!vp.isMonthBucket || strings.EqualFold(vp.groupValueKind, "date")) {
			srcKind, propName, _ := uniformFieldSourceBinding(schema, vp.typeNames, vp.groupFieldName)
			if srcKind == ontoschema.FieldSourceFrontmatter {
				strictStringFM = append(strictStringFM, propName)
			}
		}
		if vp.profile != nil && vp.profile.LifecycleField != "" {
			srcKind, propName, _ := uniformFieldSourceBinding(schema, vp.typeNames, vp.profile.LifecycleField)
			if srcKind == ontoschema.FieldSourceFrontmatter {
				strictStringFM = append(strictStringFM, propName)
			}
		}
		if vp.profile != nil && vp.profile.PrimaryDateField != "" {
			if pdCap, ok := byKey[vp.profile.PrimaryDateField]; ok && pdCap.CanonicalField != "" {
				if allDate, _ := primaryDateFieldKinds(schema, vp.typeNames, pdCap.CanonicalField); allDate {
					srcKind, propName, _ := uniformFieldSourceBinding(schema, vp.typeNames, pdCap.CanonicalField)
					if srcKind == ontoschema.FieldSourceFrontmatter {
						strictStringFM = append(strictStringFM, propName)
					}
				}
			}
		}
		observed, needsFallback, err := reader.UndeclaredNoteProps(ctx, vp.basePlan, exclFM, exclInline, singularFM, strictStringFM, summary.Total)
		if err != nil {
			return nil, nil, 0, false, err
		}
		if needsFallback {
			// Nested frontmatter JSON or a YAML list on a singular frontmatter
			// field requires full hydration for exact capabilities, groups, and stats.
			return nil, nil, 0, false, nil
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
				cap := observedCapability(full, strings.TrimSuffix(prefix, "."), SourceComplete, schemaBacked)
				cap.List = isList
				byKey[full] = cap
			} else if !existing.cardinalityKnown && !existing.List && isList {
				existing.List = true
				byKey[full] = existing
			}
		}
	} else if !vp.allNotes && summary.Total > 0 {
		// Embedded catalog hydration projects every indexed field into InlineProps ([]string).
		observedFields, err := reader.ObservedEmbeddedFields(ctx, vp.basePlan)
		if err != nil {
			return nil, nil, 0, false, err
		}
		for _, fieldName := range observedFields {
			full := "inline." + fieldName
			if existing, ok := byKey[full]; !ok {
				cap := observedCapability(full, "inline", SourceComplete, schemaBacked)
				cap.List = true
				byKey[full] = cap
			} else if !existing.cardinalityKnown && !existing.List {
				existing.List = true
				byKey[full] = existing
			}
		}
	}

	// Group counts are always precomputed for matching rows. Lifecycle counts
	// (+ staleCount) are too when the view groups by the lifecycle field.
	lifecycleCounts := precomputed.lifecycleCounts
	staleCount := precomputed.staleCount
	groupCounts := precomputed.groupCounts

	lifecycleField := ""
	if vp.profile != nil && vp.profile.LifecycleField != "" && summary.Total > 0 {
		lifecycleField = vp.profile.LifecycleField
		if !precomputed.hasLifecycle {
			lc, hasLC := byKey[lifecycleField]
			if hasLC && lc.List {
				return nil, nil, 0, false, nil
			}
			var activeValues []string
			var staleBefore int64
			var lifecycleKnown map[string]string
			if hasLC {
				activeValues, staleBefore = staleQuerySpec(lc)
				lifecycleKnown = uniformKnownEnumValueMap(schema, vp.typeNames, lifecycleField)
			}
			mayHaveMultiRow := summary.IssueCount > 0 || fieldMayRepeatInIndex(schema, vp.typeNames, lifecycleField)
			lcRes, err := reader.GroupCounts(ctx, vp.basePlan, readmodel.ViewGroupCountRequest{
				FieldName:           lifecycleField,
				ValueKind:           "enum",
				NoteOnly:            vp.allNotes,
				MayHaveMultiRow:     mayHaveMultiRow,
				AllowNormFastPath:   vp.allNotes && summary.IssueCount == 0 && len(lifecycleKnown) > 0,
				KnownValues:         lifecycleKnown,
				ActiveValues:        activeValues,
				StaleBefore:         staleBefore,
				UseCatalogUpdatedAt: vp.usesCatalogPlan,
			})
			if err != nil {
				return nil, nil, 0, false, err
			}
			if lcRes.HasMultiBucketNode {
				return nil, nil, 0, false, nil
			}
			lifecycleCounts = lcRes.Counts
			staleCount = lcRes.StaleCount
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
		if vp.allNotes {
			tags, err := reader.DistinctTags(ctx, vp.basePlan, 51)
			if err != nil {
				return nil, nil, 0, false, err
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
			if cap.schemaOrderKnown {
				canonical := cap.CanonicalField
				if canonical == "" {
					continue
				}
				allEnum, _ := allTypesFacetValueKindEligible(schema, vp.typeNames, canonical)
				srcKind, propName, _ := uniformFieldSourceBinding(schema, vp.typeNames, canonical)
				if cached, ok := fetchedByCanonical[canonical]; ok {
					if len(cached) > 0 && len(cached) <= 20 {
						valueSets[key] = append([]any(nil), cached...)
					}
					continue
				}
				// For frontmatter String/URL/ID fields (on any implementor) or
				// dirty enums, verify note_property_values so non-string YAML
				// scalars (e.g. int 1, bool true) fall back to preserve JSON types.
				if vp.allNotes && (!allEnum || summary.IssueCount > 0) && srcKind == ontoschema.FieldSourceFrontmatter {
					rawVals, hasNonString, err := reader.DistinctNotePropertyValues(ctx, vp.basePlan, propName, 1, 21)
					if err != nil {
						return nil, nil, 0, false, err
					}
					if hasNonString {
						return nil, nil, 0, false, nil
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
				if !vp.isMonthBucket && strings.EqualFold(canonical, vp.groupFieldName) && groupCounts != nil {
					vals := sortedMapKeysAny(groupCounts, 20)
					fetchedByCanonical[canonical] = vals
					if len(vals) > 0 {
						valueSets[key] = append([]any(nil), vals...)
					}
					continue
				}
				known := uniformKnownEnumValueMap(schema, vp.typeNames, canonical)
				rawVals, err := reader.DistinctFieldValues(ctx, vp.basePlan, canonical, known, vp.allNotes && summary.IssueCount == 0 && len(known) > 0, 21)
				if err != nil {
					return nil, nil, 0, false, err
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
			if vp.allNotes {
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
				rawVals, hasNonString, err := reader.DistinctNotePropertyValues(ctx, vp.basePlan, propName, src, 21)
				if err != nil {
					return nil, nil, 0, false, err
				}
				if hasNonString {
					return nil, nil, 0, false, nil
				}
				if vals := sortedStringsAny(rawVals, 20); len(vals) > 0 {
					valueSets[key] = vals
				}
			} else if fieldName, ok := strings.CutPrefix(key, "inline."); ok {
				if strings.Contains(fieldName, ".") {
					continue
				}
				rawVals, err := reader.DistinctFieldValues(ctx, vp.basePlan, fieldName, nil, false, 21)
				if err != nil {
					return nil, nil, 0, false, err
				}
				if vals := sortedStringsAny(rawVals, 20); len(vals) > 0 {
					valueSets[key] = vals
				}
			}
		}
	}

	return finishCapabilities(byKey, valueSets), lifecycleCounts, staleCount, true, nil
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
