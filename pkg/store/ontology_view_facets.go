package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
)

func (r *ontologyViewPlanReader) DistinctTags(ctx context.Context, plan readmodel.NodeQueryPlan, limit int) ([]string, error) {
	typeNames := deduplicateTypeNames(plan.TypeNames)
	if len(typeNames) == 0 || limit <= 0 {
		return nil, nil
	}
	var query string
	var args []any
	if len(plan.Predicates) == 0 {
		typeCond, typeArgs := typeNameConditionSQL("ot", typeNames)
		args = append(append([]any(nil), typeArgs...), limit)
		// Drive from matched notes so small/untagged views never enumerate
		// vault-wide tags.
		query = fmt.Sprintf(`
			SELECT DISTINCT nt.tag_norm
			FROM ontology_note_types ot
			CROSS JOIN notes nm ON nm.path = ot.note_path AND nm.indexed_at > 0
			CROSS JOIN note_tags nt ON nt.note_id = nm.id
			WHERE %s
			ORDER BY nt.tag_norm
			LIMIT ?
		`, typeCond)
	} else {
		fromSQL, whereSQL, baseArgs, err := compileViewPlanFilter(plan, plan.Limit)
		if err != nil {
			return nil, err
		}
		args = append(baseArgs, limit)
		query = fmt.Sprintf(`
			WITH matched_paths AS (
				SELECT DISTINCT ontology_nodes.note_path FROM %s WHERE %s
			)
			SELECT DISTINCT nt.tag_norm
			FROM matched_paths mp
			JOIN notes nm ON nm.path = mp.note_path AND nm.indexed_at > 0
			JOIN note_tags nt ON nt.note_id = nm.id
			ORDER BY nt.tag_norm
			LIMIT ?
		`, fromSQL, whereSQL)
	}
	rows, err := r.tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var tag string
		if err := rows.Scan(&tag); err != nil {
			return nil, err
		}
		if tag != "" {
			out = append(out, tag)
		}
	}
	return out, rows.Err()
}

func (r *ontologyViewPlanReader) DistinctFieldValues(ctx context.Context, plan readmodel.NodeQueryPlan, fieldName string, knownValues map[string]string, allowNormFastPath bool, limit int) ([]string, error) {
	typeNames := deduplicateTypeNames(plan.TypeNames)
	fieldName = strings.ToLower(strings.TrimSpace(fieldName))
	if len(typeNames) == 0 || fieldName == "" || limit <= 0 {
		return nil, nil
	}
	var query string
	var args []any
	if len(plan.Predicates) == 0 {
		typeCond, typeArgs := typeNameConditionSQL("f", typeNames)
		if allowNormFastPath && len(knownValues) > 0 {
			normArgs := append(append([]any(nil), typeArgs...), fieldName, limit)
			nRows, err := r.tx.QueryContext(ctx, fmt.Sprintf(`
				SELECT DISTINCT f.value_norm
				FROM ontology_node_field_values f
				WHERE %s AND f.field_name = ? AND f.value_norm != ''
				LIMIT ?
			`, typeCond), normArgs...)
			if err != nil {
				return nil, err
			}
			var norms []string
			allKnown := true
			for nRows.Next() {
				var v string
				if err := nRows.Scan(&v); err != nil {
					nRows.Close()
					return nil, err
				}
				if _, ok := knownValues[v]; !ok {
					allKnown = false
				}
				norms = append(norms, v)
			}
			if err := nRows.Err(); err != nil {
				nRows.Close()
				return nil, err
			}
			nRows.Close()
			if allKnown {
				out := make([]string, 0, len(norms))
				for _, n := range norms {
					out = append(out, knownValues[n])
				}
				return out, nil
			}
		}
		args = append(append([]any(nil), typeArgs...), fieldName, limit)
		query = fmt.Sprintf(`
			SELECT DISTINCT f.value_text
			FROM ontology_node_field_values f
			WHERE %s AND f.field_name = ? AND %s
			LIMIT ?
		`, typeCond, viewScalarCond("f"))
	} else {
		fromSQL, whereSQL, baseArgs, err := compileViewPlanFilter(plan, plan.Limit)
		if err != nil {
			return nil, err
		}
		args = append(baseArgs, fieldName, limit)
		query = fmt.Sprintf(`
			WITH matched_nodes AS (
				SELECT ontology_nodes.node_id FROM %s WHERE %s
			)
			SELECT DISTINCT f.value_text
			FROM matched_nodes m
			JOIN ontology_node_field_values f ON f.node_id = m.node_id AND f.field_name = ? AND %s
			LIMIT ?
		`, fromSQL, whereSQL, viewScalarCond("f"))
	}
	rows, err := r.tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		if v != "" {
			out = append(out, v)
		}
	}
	return out, rows.Err()
}

func (r *ontologyViewPlanReader) DistinctNotePropertyValues(ctx context.Context, plan readmodel.NodeQueryPlan, propName string, source int, limit int) ([]string, bool, error) {
	typeNames := deduplicateTypeNames(plan.TypeNames)
	propName = strings.ToLower(strings.TrimSpace(propName))
	if len(typeNames) == 0 || propName == "" || limit <= 0 {
		return nil, false, nil
	}
	var query string
	var args []any
	nonStringExpr := fmt.Sprintf("CASE WHEN v.source = %d AND v.value_kind IN (%d,%d,%d,%d) THEN 1 ELSE 0 END",
		int(NotePropertySourceFrontmatter), int(NotePropertyValueBool), int(NotePropertyValueInt), int(NotePropertyValueFloat), int(NotePropertyValueJSON))
	if len(plan.Predicates) == 0 {
		typeCond, typeArgs := typeNameConditionSQL("ot", typeNames)
		args = make([]any, 0, 3+len(typeArgs))
		args = append(args, source, propName)
		args = append(args, typeArgs...)
		args = append(args, limit)
		query = fmt.Sprintf(`
			SELECT DISTINCT v.value_text, %s
			FROM property_keys k
			CROSS JOIN ontology_note_types ot
			CROSS JOIN notes nm ON nm.path = ot.note_path AND nm.indexed_at > 0
			CROSS JOIN note_property_values v ON v.note_id = nm.id AND v.property_id = k.property_id AND v.source = ?
			WHERE k.property_name = ? AND %s AND v.value_text != ''
			LIMIT ?
		`, nonStringExpr, typeCond)
	} else {
		fromSQL, whereSQL, baseArgs, err := compileViewPlanFilter(plan, plan.Limit)
		if err != nil {
			return nil, false, err
		}
		args = append(baseArgs, source, propName, limit)
		query = fmt.Sprintf(`
			WITH matched_paths AS (SELECT DISTINCT ontology_nodes.note_path FROM %s WHERE %s)
			SELECT DISTINCT v.value_text, %s
			FROM matched_paths mp
			JOIN notes nm ON nm.path = mp.note_path AND nm.indexed_at > 0
			JOIN note_property_values v ON v.note_id = nm.id AND v.source = ?
			JOIN property_keys k ON k.property_id = v.property_id AND k.property_name = ?
			WHERE v.value_text != ''
			LIMIT ?
		`, fromSQL, whereSQL, nonStringExpr)
	}
	rows, err := r.tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	seen := map[string]struct{}{}
	var out []string
	for rows.Next() {
		var val string
		var nonString int
		if err := rows.Scan(&val, &nonString); err != nil {
			return nil, false, err
		}
		if nonString != 0 {
			return nil, true, nil
		}
		if val == "" {
			continue
		}
		if _, dup := seen[val]; !dup {
			seen[val] = struct{}{}
			out = append(out, val)
		}
	}
	return out, false, rows.Err()
}

func (r *ontologyViewPlanReader) unfilteredStaleCount(ctx context.Context, typeCond string, typeArgs []any, fieldName string, noteOnly, normOnly, useCatalogUpdatedAt bool, activeValues []string, staleBefore int64) (int, error) {
	lowerActive := lowerTrimSlice(activeValues)
	args := append(append([]any(nil), typeArgs...), fieldName)
	args = append(args, sliceAny(lowerActive)...)
	textCond := ""
	if !normOnly {
		textCond = fmt.Sprintf(" AND f.value_text IN (%s)", sqlPlaceholderList(len(activeValues)))
		args = append(args, sliceAny(activeValues)...)
	}
	args = append(args, staleBefore)
	var query string
	switch {
	case noteOnly && useCatalogUpdatedAt:
		query = fmt.Sprintf(`
			SELECT COUNT(DISTINCT f.node_id)
			FROM ontology_node_field_values f
			JOIN ontology_nodes n ON n.node_id = f.node_id
			LEFT JOIN notes nm ON nm.path = f.note_path AND nm.indexed_at > 0 AND nm.mtime != 0
			WHERE %s AND f.field_name = ? AND f.value_norm IN (%s)%s
			  AND %s
			  AND COALESCE(nm.mtime, n.updated_at) > 0 AND COALESCE(nm.mtime, n.updated_at) < ?
		`, typeCond, sqlPlaceholderList(len(lowerActive)), textCond, viewScalarCond("f"))
	case noteOnly:
		query = fmt.Sprintf(`
			SELECT COUNT(DISTINCT f.node_id)
			FROM ontology_node_field_values f
			JOIN notes nm ON nm.path = f.note_path
			WHERE %s AND f.field_name = ? AND f.value_norm IN (%s)%s
			  AND %s
			  AND nm.indexed_at > 0 AND nm.mtime > 0 AND nm.mtime < ?
		`, typeCond, sqlPlaceholderList(len(lowerActive)), textCond, viewScalarCond("f"))
	default:
		query = fmt.Sprintf(`
			SELECT COUNT(DISTINCT f.node_id)
			FROM ontology_node_field_values f
			JOIN ontology_nodes n ON n.node_id = f.node_id
			WHERE %s AND f.field_name = ? AND f.value_norm IN (%s)%s
			  AND %s
			  AND n.updated_at > 0 AND n.updated_at < ?
		`, typeCond, sqlPlaceholderList(len(lowerActive)), textCond, viewScalarCond("f"))
	}
	var cnt int
	err := r.tx.QueryRowContext(ctx, query, args...).Scan(&cnt)
	return cnt, err
}

func (r *ontologyViewPlanReader) filteredStaleCount(ctx context.Context, fromSQL, whereSQL string, baseArgs []any, fieldName string, noteOnly bool, activeValues []string, staleBefore int64) (int, error) {
	lowerActive := lowerTrimSlice(activeValues)
	args := append(append([]any(nil), baseArgs...), fieldName)
	args = append(args, sliceAny(lowerActive)...)
	args = append(args, sliceAny(activeValues)...)
	args = append(args, staleBefore)
	var query string
	if noteOnly {
		query = fmt.Sprintf(`
			WITH matched_nodes AS (
				SELECT ontology_nodes.node_id, ontology_nodes.note_path, ontology_nodes.updated_at
				FROM %s
				WHERE %s
			)
			SELECT COUNT(DISTINCT m.node_id)
			FROM matched_nodes m
			JOIN ontology_node_field_values f ON f.node_id = m.node_id AND f.field_name = ?
			  AND f.value_norm IN (%s) AND f.value_text IN (%s) AND %s
			LEFT JOIN notes nm ON nm.path = m.note_path AND nm.indexed_at > 0 AND nm.mtime != 0
			WHERE COALESCE(nm.mtime, m.updated_at) > 0 AND COALESCE(nm.mtime, m.updated_at) < ?
		`, fromSQL, whereSQL, sqlPlaceholderList(len(lowerActive)), sqlPlaceholderList(len(activeValues)), viewScalarCond("f"))
	} else {
		query = fmt.Sprintf(`
			WITH matched_nodes AS (
				SELECT ontology_nodes.node_id, ontology_nodes.updated_at
				FROM %s
				WHERE %s
			)
			SELECT COUNT(DISTINCT m.node_id)
			FROM matched_nodes m
			JOIN ontology_node_field_values f ON f.node_id = m.node_id AND f.field_name = ?
			  AND f.value_norm IN (%s) AND f.value_text IN (%s) AND %s
			WHERE m.updated_at > 0 AND m.updated_at < ?
		`, fromSQL, whereSQL, sqlPlaceholderList(len(lowerActive)), sqlPlaceholderList(len(activeValues)), viewScalarCond("f"))
	}
	var cnt int
	err := r.tx.QueryRowContext(ctx, query, args...).Scan(&cnt)
	return cnt, err
}

func (r *ontologyViewPlanReader) GroupExceedsLimit(
	ctx context.Context,
	plan readmodel.NodeQueryPlan,
	req readmodel.ViewGroupCountRequest,
) (bool, bool, error) {
	typeNames := deduplicateTypeNames(plan.TypeNames)
	fieldName := strings.ToLower(strings.TrimSpace(req.FieldName))
	if len(typeNames) == 0 || fieldName == "" || req.MaxBuckets <= 0 {
		return false, false, nil
	}
	if len(plan.Predicates) == 0 {
		return r.unfilteredExceedsGroupLimit(ctx, typeNames, fieldName, req.ValueKind, req.IsMonthBucket, req.MaxBuckets, req.PageBuckets)
	}
	return r.filteredExceedsGroupLimit(ctx, plan, fieldName, req.ValueKind, req.IsMonthBucket, req.MaxBuckets, req.PageBuckets)
}

func (r *ontologyViewPlanReader) unfilteredExceedsGroupLimit(
	ctx context.Context,
	typeNames []string,
	fieldName string,
	valueKind string,
	isMonthBucket bool,
	maxBuckets int,
	pageBuckets int,
) (bool, bool, error) {
	typeCond, typeArgs := typeNameConditionSQL("f", typeNames)
	baseArgs := append(append([]any(nil), typeArgs...), fieldName)
	var query string
	switch {
	case !isMonthBucket && !strings.EqualFold(valueKind, "bool"):
		// DISTINCT value_text with LIMIT halts after maxBuckets+1 case-distinct
		// buckets, catching both unique-stem and mixed-case high cardinality
		// before assessments or full bucket aggregation run.
		query = fmt.Sprintf(`
			SELECT COUNT(*) FROM (
				SELECT DISTINCT f.value_text
				FROM ontology_node_field_values f
				WHERE %s AND f.field_name = ? AND f.value_norm != ''
				LIMIT ?
			)
		`, typeCond)
	case isMonthBucket && strings.EqualFold(valueKind, "date"):
		query = fmt.Sprintf(`
			SELECT COUNT(*) FROM (
				SELECT DISTINCT substr(f.value_date, 1, 7)
				FROM ontology_node_field_values f
				WHERE %s AND f.field_name = ? AND f.value_date IS NOT NULL
				LIMIT ?
			)
		`, typeCond)
	case isMonthBucket && strings.EqualFold(valueKind, "datetime"):
		query = fmt.Sprintf(`
			SELECT COUNT(*) FROM (
				SELECT DISTINCT substr(trim(f.value_text), 1, 7)
				FROM ontology_node_field_values f
				WHERE %s AND f.field_name = ? AND f.value_datetime IS NOT NULL
				LIMIT ?
			)
		`, typeCond)
	default:
		return false, false, nil
	}
	var cnt int
	probeArgs := append(append([]any(nil), baseArgs...), maxBuckets+1)
	if err := r.tx.QueryRowContext(ctx, query, probeArgs...).Scan(&cnt); err != nil {
		return false, false, err
	}
	if cnt > maxBuckets {
		return true, true, nil
	}
	mayExceedPage := pageBuckets > 0 && cnt >= pageBuckets
	if cnt < maxBuckets {
		return false, mayExceedPage, nil
	}
	// Exact boundary (maxBuckets populated buckets): check whether any matched
	// node falls into the missing/empty bucket, pushing total groups over limit.
	_, extraCond := viewGroupSelectAndCond("f", valueKind, isMonthBucket)
	nTypeCond, nTypeArgs := typeNameConditionSQL("n", typeNames)
	var hasMissing int
	missingArgs := append(append([]any(nil), nTypeArgs...), fieldName)
	missingQuery := fmt.Sprintf(`
		SELECT EXISTS (
			SELECT 1
			FROM ontology_nodes n
			WHERE %s AND NOT EXISTS (
				SELECT 1
				FROM ontology_node_field_values f
				WHERE f.node_id = n.node_id AND f.field_name = ? AND %s
			)
		)
	`, nTypeCond, extraCond)
	if err := r.tx.QueryRowContext(ctx, missingQuery, missingArgs...).Scan(&hasMissing); err != nil {
		return false, false, err
	}
	return hasMissing != 0, mayExceedPage || hasMissing != 0, nil
}

func compileFilteredExceedsGroupSQL(plan readmodel.NodeQueryPlan, fieldName, valueKind string, isMonthBucket bool, maxBuckets int) (distinctQuery string, distinctArgs []any, missingQuery string, missingArgs []any, err error) {
	fromSQL, whereSQL, baseArgs, _, err := compileStreamingFilteredNodes(plan, plan.Limit)
	if err != nil {
		return "", nil, "", nil, err
	}
	selectExpr, extraCond := viewGroupSelectAndCond("f", valueKind, isMonthBucket)
	distinctQuery = fmt.Sprintf(`
		SELECT COUNT(*) FROM (
			SELECT DISTINCT %s
			FROM %s
			JOIN ontology_node_field_values f ON f.node_id = ontology_nodes.node_id AND f.field_name = ? AND %s
			WHERE %s
			LIMIT ?
		)
	`, selectExpr, fromSQL, extraCond, whereSQL)
	distinctArgs = make([]any, 0, len(baseArgs)+2)
	distinctArgs = append(distinctArgs, fieldName)
	distinctArgs = append(distinctArgs, baseArgs...)
	distinctArgs = append(distinctArgs, maxBuckets+1)

	missingQuery = fmt.Sprintf(`
		SELECT EXISTS (
			SELECT 1
			FROM %s
			WHERE %s
			  AND NOT EXISTS (
				SELECT 1
				FROM ontology_node_field_values f
				WHERE f.node_id = ontology_nodes.node_id AND f.field_name = ? AND %s
			  )
		)
	`, fromSQL, whereSQL, extraCond)
	missingArgs = append(append([]any(nil), baseArgs...), fieldName)
	return distinctQuery, distinctArgs, missingQuery, missingArgs, nil
}

func (r *ontologyViewPlanReader) filteredExceedsGroupLimit(
	ctx context.Context,
	plan readmodel.NodeQueryPlan,
	fieldName, valueKind string,
	isMonthBucket bool,
	maxBuckets int,
	pageBuckets int,
) (bool, bool, error) {
	distinctQuery, distinctArgs, missingQuery, missingArgs, err := compileFilteredExceedsGroupSQL(plan, fieldName, valueKind, isMonthBucket, maxBuckets)
	if err != nil {
		return false, false, err
	}
	var cnt int
	if err := r.tx.QueryRowContext(ctx, distinctQuery, distinctArgs...).Scan(&cnt); err != nil {
		return false, false, err
	}
	if cnt > maxBuckets {
		return true, true, nil
	}
	mayExceedPage := pageBuckets > 0 && cnt >= pageBuckets
	if cnt < maxBuckets {
		return false, mayExceedPage, nil
	}
	var hasMissing int
	if err := r.tx.QueryRowContext(ctx, missingQuery, missingArgs...).Scan(&hasMissing); err != nil {
		return false, false, err
	}
	return hasMissing != 0, mayExceedPage || hasMissing != 0, nil
}
