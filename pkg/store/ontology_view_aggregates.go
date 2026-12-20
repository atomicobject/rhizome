package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
)

// viewScalarCond matches non-empty indexed scalar/enum/link rows while keeping
// idx_ontology_node_field_values_norm covering. Catalog writers always store
// value_norm == ” for null, object, and array placeholder rows
// (pkg/ontology/node_catalog.go, pkg/ontology/record_values.go).
func viewScalarCond(alias string) string {
	return alias + ".value_norm != ''"
}

func (r *ontologyViewPlanReader) GroupCounts(
	ctx context.Context,
	plan readmodel.NodeQueryPlan,
	req readmodel.ViewGroupCountRequest,
) (readmodel.ViewGroupCounts, error) {
	out := readmodel.ViewGroupCounts{Counts: map[string]int{}}
	typeNames := deduplicateTypeNames(plan.TypeNames)
	fieldName := strings.ToLower(strings.TrimSpace(req.FieldName))
	if len(typeNames) == 0 || fieldName == "" {
		return out, nil
	}

	if len(plan.Predicates) == 0 {
		return r.unfilteredGroupCounts(ctx, typeNames, fieldName, req)
	}
	return r.filteredGroupCounts(ctx, plan, fieldName, req)
}

func (r *ontologyViewPlanReader) unfilteredGroupCounts(
	ctx context.Context,
	typeNames []string,
	fieldName string,
	req readmodel.ViewGroupCountRequest,
) (readmodel.ViewGroupCounts, error) {
	out := readmodel.ViewGroupCounts{Counts: map[string]int{}}
	typeCond, typeArgs := typeNameConditionSQL("f", typeNames)
	args := append(append([]any(nil), typeArgs...), fieldName)

	if req.IsMonthBucket {
		unsupported, err := r.unfilteredHasUnsupportedDateFormat(ctx, typeCond, args, strings.EqualFold(req.ValueKind, "datetime"))
		if err != nil {
			return readmodel.ViewGroupCounts{}, err
		}
		if unsupported {
			return readmodel.ViewGroupCounts{HasUnsupportedFormat: true}, nil
		}
	}

	// Fast bounded-distinct cardinality probe so high-cardinality fields (e.g.
	// unique ids, sprints, dates) bail out before scanning all buckets or stats.
	if req.MaxBuckets > 0 {
		exceeded, _, err := r.unfilteredExceedsGroupLimit(ctx, typeNames, fieldName, req.ValueKind, req.IsMonthBucket, req.MaxBuckets, 0)
		if err != nil {
			return readmodel.ViewGroupCounts{}, err
		}
		if exceeded {
			return readmodel.ViewGroupCounts{ExceededBucketLimit: true}, nil
		}
	}

	usedNormFastPath := false
	if req.AllowNormFastPath && !req.MayHaveMultiRow && !req.IsMonthBucket && len(req.KnownValues) > 0 {
		raw := map[string]int{}
		query := fmt.Sprintf(`
			SELECT f.value_norm, COUNT(*)
			FROM ontology_node_field_values f
			WHERE %s AND f.field_name = ? AND f.value_norm != ''
			GROUP BY f.value_norm
		`, typeCond)
		if err := scanStringIntMapTx(ctx, r.tx, query, args, raw); err != nil {
			return readmodel.ViewGroupCounts{}, err
		}
		allKnown := true
		for norm := range raw {
			if _, ok := req.KnownValues[norm]; !ok {
				allKnown = false
				break
			}
		}
		if allKnown {
			for norm, cnt := range raw {
				out.Counts[req.KnownValues[norm]] += cnt
			}
			out.MatchedNodes = sumMapValues(out.Counts)
			usedNormFastPath = true
		}
	}

	if !usedNormFastPath {
		selectExpr, extraCond := viewGroupSelectAndCond("f", req.ValueKind, req.IsMonthBucket)
		countExpr := "COUNT(DISTINCT f.node_id)"
		if !req.MayHaveMultiRow {
			countExpr = "COUNT(*)"
		}
		query := fmt.Sprintf(`
			SELECT %s, %s
			FROM ontology_node_field_values f
			WHERE %s AND f.field_name = ? AND %s
			GROUP BY 1
		`, selectExpr, countExpr, typeCond, extraCond)
		if err := scanStringIntMapTx(ctx, r.tx, query, args, out.Counts); err != nil {
			return readmodel.ViewGroupCounts{}, err
		}
		if req.MaxBuckets > 0 && len(out.Counts) > req.MaxBuckets {
			return readmodel.ViewGroupCounts{ExceededBucketLimit: true}, nil
		}
		if !req.MayHaveMultiRow {
			out.MatchedNodes = sumMapValues(out.Counts)
		} else {
			distinctQuery := fmt.Sprintf(`
				SELECT COUNT(DISTINCT f.node_id), COUNT(*)
				FROM ontology_node_field_values f
				WHERE %s AND f.field_name = ? AND %s
			`, typeCond, extraCond)
			var totalRows int
			if err := r.tx.QueryRowContext(ctx, distinctQuery, args...).Scan(&out.MatchedNodes, &totalRows); err != nil {
				return readmodel.ViewGroupCounts{}, err
			}
			// Detect both multi-bucket nodes and repeated identical rows (e.g.
			// status: [doing, doing], which formats as "doing doing" in Go).
			if sumMapValues(out.Counts) != out.MatchedNodes || totalRows != out.MatchedNodes {
				out.HasMultiBucketNode = true
			}
		}
	}

	if req.MaxBuckets > 0 && len(out.Counts) > req.MaxBuckets {
		return readmodel.ViewGroupCounts{ExceededBucketLimit: true}, nil
	}
	if len(req.ActiveValues) > 0 && req.StaleBefore > 0 {
		stale, err := r.unfilteredStaleCount(ctx, typeCond, typeArgs, fieldName, req.NoteOnly, usedNormFastPath, req.UseCatalogUpdatedAt, req.ActiveValues, req.StaleBefore)
		if err != nil {
			return readmodel.ViewGroupCounts{}, err
		}
		out.StaleCount = stale
	}
	return out, nil
}

func (r *ontologyViewPlanReader) filteredGroupCounts(
	ctx context.Context,
	plan readmodel.NodeQueryPlan,
	fieldName string,
	req readmodel.ViewGroupCountRequest,
) (readmodel.ViewGroupCounts, error) {
	out := readmodel.ViewGroupCounts{Counts: map[string]int{}}
	fromSQL, whereSQL, baseArgs, err := compileViewPlanFilter(plan, plan.Limit)
	if err != nil {
		return readmodel.ViewGroupCounts{}, err
	}

	if req.MaxBuckets > 0 {
		exceeded, _, err := r.filteredExceedsGroupLimit(ctx, plan, fieldName, req.ValueKind, req.IsMonthBucket, req.MaxBuckets, 0)
		if err != nil {
			return readmodel.ViewGroupCounts{}, err
		}
		if exceeded {
			return readmodel.ViewGroupCounts{ExceededBucketLimit: true}, nil
		}
	}

	if req.IsMonthBucket {
		unsupported, err := r.filteredHasUnsupportedDateFormat(ctx, fromSQL, whereSQL, baseArgs, fieldName, strings.EqualFold(req.ValueKind, "datetime"))
		if err != nil {
			return readmodel.ViewGroupCounts{}, err
		}
		if unsupported {
			return readmodel.ViewGroupCounts{HasUnsupportedFormat: true}, nil
		}
	}

	selectExpr, extraCond := viewGroupSelectAndCond("f", req.ValueKind, req.IsMonthBucket)
	countExpr := "COUNT(DISTINCT m.node_id)"
	if !req.MayHaveMultiRow {
		countExpr = "COUNT(*)"
	}
	args := append(append([]any(nil), baseArgs...), fieldName)
	query := fmt.Sprintf(`
		WITH matched_nodes AS (
			SELECT ontology_nodes.node_id
			FROM %s
			WHERE %s
		)
		SELECT %s, %s
		FROM matched_nodes m
		JOIN ontology_node_field_values f ON f.node_id = m.node_id AND f.field_name = ? AND %s
		GROUP BY 1
	`, fromSQL, whereSQL, selectExpr, countExpr, extraCond)
	if err := scanStringIntMapTx(ctx, r.tx, query, args, out.Counts); err != nil {
		return readmodel.ViewGroupCounts{}, err
	}
	if req.MaxBuckets > 0 && len(out.Counts) > req.MaxBuckets {
		return readmodel.ViewGroupCounts{ExceededBucketLimit: true}, nil
	}
	if !req.MayHaveMultiRow {
		out.MatchedNodes = sumMapValues(out.Counts)
	} else {
		distinctQuery := fmt.Sprintf(`
			WITH matched_nodes AS (
				SELECT ontology_nodes.node_id
				FROM %s
				WHERE %s
			)
			SELECT COUNT(DISTINCT m.node_id), COUNT(*)
			FROM matched_nodes m
			JOIN ontology_node_field_values f ON f.node_id = m.node_id AND f.field_name = ? AND %s
		`, fromSQL, whereSQL, extraCond)
		var totalRows int
		if err := r.tx.QueryRowContext(ctx, distinctQuery, args...).Scan(&out.MatchedNodes, &totalRows); err != nil {
			return readmodel.ViewGroupCounts{}, err
		}
		if sumMapValues(out.Counts) != out.MatchedNodes || totalRows != out.MatchedNodes {
			out.HasMultiBucketNode = true
		}
	}
	if len(req.ActiveValues) > 0 && req.StaleBefore > 0 {
		stale, err := r.filteredStaleCount(ctx, fromSQL, whereSQL, baseArgs, fieldName, req.NoteOnly, req.ActiveValues, req.StaleBefore)
		if err != nil {
			return readmodel.ViewGroupCounts{}, err
		}
		out.StaleCount = stale
	}
	return out, nil
}

func viewGroupSelectAndCond(alias, valueKind string, isMonthBucket bool) (string, string) {
	switch {
	case isMonthBucket:
		if strings.EqualFold(valueKind, "date") {
			return "substr(" + alias + ".value_date, 1, 7)", alias + ".value_date IS NOT NULL"
		}
		return "substr(trim(" + alias + ".value_text), 1, 7)", alias + ".value_datetime IS NOT NULL"
	case strings.EqualFold(valueKind, "bool"):
		return fmt.Sprintf("CASE WHEN %s.value_bool = 1 THEN 'true' WHEN %s.value_bool = 0 THEN 'false' ELSE %s.value_text END", alias, alias, alias), viewScalarCond(alias)
	default:
		return alias + ".value_text", viewScalarCond(alias)
	}
}

func (r *ontologyViewPlanReader) FieldFillCounts(
	ctx context.Context,
	plan readmodel.NodeQueryPlan,
	regular []readmodel.ViewFieldFillSpec,
	reverse []readmodel.ViewReverseFillSpec,
) (map[string]int, error) {
	out := map[string]int{}
	typeNames := deduplicateTypeNames(plan.TypeNames)
	if len(typeNames) == 0 {
		return out, nil
	}

	keyByLowerField := make(map[string][]string, len(regular))
	needsDistinct := make(map[string]bool, len(regular))
	needsText := make(map[string]bool, len(regular))
	var fieldOrder []string
	for _, spec := range regular {
		lower := strings.ToLower(strings.TrimSpace(spec.FieldName))
		if lower == "" {
			continue
		}
		if _, seen := keyByLowerField[lower]; !seen {
			fieldOrder = append(fieldOrder, lower)
		}
		keyByLowerField[lower] = append(keyByLowerField[lower], spec.Key)
		if spec.List || spec.MayRepeat {
			needsDistinct[lower] = true
		}
		if spec.CheckText {
			needsText[lower] = true
		}
	}
	var singleFields, distinctFields, textFields []string
	for _, f := range fieldOrder {
		switch {
		case needsText[f]:
			textFields = append(textFields, f)
		case needsDistinct[f]:
			distinctFields = append(distinctFields, f)
		default:
			singleFields = append(singleFields, f)
		}
	}

	if len(plan.Predicates) == 0 {
		typeCond, typeArgs := typeNameConditionSQL("f", typeNames)
		runBatch := func(fields []string, countExpr, valueCond string) error {
			if len(fields) == 0 {
				return nil
			}
			args := append(append([]any(nil), typeArgs...), sliceAny(fields)...)
			query := fmt.Sprintf(`
				SELECT f.field_name, %s
				FROM ontology_node_field_values f
				WHERE %s AND f.field_name IN (%s) AND %s
				GROUP BY f.field_name
			`, countExpr, typeCond, sqlPlaceholderList(len(fields)), valueCond)
			raw := map[string]int{}
			if err := scanStringIntMapTx(ctx, r.tx, query, args, raw); err != nil {
				return err
			}
			for field, cnt := range raw {
				for _, key := range keyByLowerField[field] {
					out[key] = cnt
				}
			}
			return nil
		}
		if err := runBatch(singleFields, "COUNT(*)", viewScalarCond("f")); err != nil {
			return nil, err
		}
		if err := runBatch(distinctFields, "COUNT(DISTINCT f.node_id)", viewScalarCond("f")); err != nil {
			return nil, err
		}
		if err := runBatch(textFields, "COUNT(DISTINCT f.node_id)", "trim(f.value_text) != '' AND f.source_presence != 'null' AND f.value_kind != 'object' AND f.value_kind != 'array'"); err != nil {
			return nil, err
		}
		nTypeCond, nTypeArgs := typeNameConditionSQL("n", typeNames)
		for _, rev := range reverse {
			var cnt int
			args := append(append([]any(nil), nTypeArgs...), rev.RelationName)
			targetFilter := ""
			if len(rev.TargetTypes) > 0 {
				targetFilter = fmt.Sprintf(" AND EXISTS (SELECT 1 FROM ontology_note_types st WHERE st.note_path = e.src_path AND st.type_name IN (%s))", sqlPlaceholderList(len(rev.TargetTypes)))
				args = append(args, sliceAny(rev.TargetTypes)...)
			}
			query := fmt.Sprintf(`
				SELECT COUNT(*)
				FROM ontology_nodes n
				WHERE %s AND EXISTS (
					SELECT 1 FROM ontology_edges e
					WHERE e.dst_path = n.note_path AND e.dst_node_id = '' AND e.structural = 1 AND e.relation_name = ? AND e.src_node_id = ''%s
				)
			`, nTypeCond, targetFilter)
			if err := r.tx.QueryRowContext(ctx, query, args...).Scan(&cnt); err != nil {
				return nil, err
			}
			out[rev.Key] = cnt
		}
		return out, nil
	}

	fromSQL, whereSQL, baseArgs, err := compileViewPlanFilter(plan, plan.Limit)
	if err != nil {
		return nil, err
	}
	runFilteredBatch := func(fields []string, valueCond string) error {
		if len(fields) == 0 {
			return nil
		}
		args := append(append([]any(nil), baseArgs...), sliceAny(fields)...)
		query := fmt.Sprintf(`
			WITH matched_nodes AS (
				SELECT ontology_nodes.node_id
				FROM %s
				WHERE %s
			)
			SELECT f.field_name, COUNT(DISTINCT m.node_id)
			FROM matched_nodes m
			JOIN ontology_node_field_values f ON f.node_id = m.node_id AND f.field_name IN (%s) AND %s
			GROUP BY f.field_name
		`, fromSQL, whereSQL, sqlPlaceholderList(len(fields)), valueCond)
		raw := map[string]int{}
		if err := scanStringIntMapTx(ctx, r.tx, query, args, raw); err != nil {
			return err
		}
		for field, cnt := range raw {
			for _, key := range keyByLowerField[field] {
				out[key] = cnt
			}
		}
		return nil
	}
	normFields := append(append([]string(nil), singleFields...), distinctFields...)
	if err := runFilteredBatch(normFields, viewScalarCond("f")); err != nil {
		return nil, err
	}
	if err := runFilteredBatch(textFields, "trim(f.value_text) != '' AND f.source_presence != 'null' AND f.value_kind != 'object' AND f.value_kind != 'array'"); err != nil {
		return nil, err
	}
	for _, rev := range reverse {
		var cnt int
		args := append(append([]any(nil), baseArgs...), rev.RelationName)
		targetFilter := ""
		if len(rev.TargetTypes) > 0 {
			targetFilter = fmt.Sprintf(" AND EXISTS (SELECT 1 FROM ontology_note_types st WHERE st.note_path = e.src_path AND st.type_name IN (%s))", sqlPlaceholderList(len(rev.TargetTypes)))
			args = append(args, sliceAny(rev.TargetTypes)...)
		}
		query := fmt.Sprintf(`
			SELECT COUNT(*)
			FROM %s
			WHERE %s AND EXISTS (
				SELECT 1 FROM ontology_edges e
				WHERE e.dst_path = ontology_nodes.note_path AND e.dst_node_id = '' AND e.structural = 1 AND e.relation_name = ? AND e.src_node_id = ''%s
			)
		`, fromSQL, whereSQL, targetFilter)
		if err := r.tx.QueryRowContext(ctx, query, args...).Scan(&cnt); err != nil {
			return nil, err
		}
		out[rev.Key] = cnt
	}
	return out, nil
}

func sumMapValues(m map[string]int) int {
	total := 0
	for _, v := range m {
		total += v
	}
	return total
}

func lowerTrimSlice(values []string) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = strings.ToLower(strings.TrimSpace(v))
	}
	return out
}

func scanStringIntMapTx(ctx context.Context, q nodeRowQueryer, query string, args []any, dst map[string]int) error {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var cnt int
		if err := rows.Scan(&key, &cnt); err != nil {
			return err
		}
		dst[key] += cnt
	}
	return rows.Err()
}
