package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
)

func (r *ontologyViewPlanReader) PageNodes(
	ctx context.Context,
	plan readmodel.NodeQueryPlan,
	bucket *readmodel.ViewBucketFilter,
	allowSortCutoff bool,
) ([]readmodel.NodeRow, error) {
	if plan.Limit <= 0 {
		return []readmodel.NodeRow{}, nil
	}

	effective := plan
	effective.Predicates = append([]readmodel.FieldPredicate(nil), plan.Predicates...)

	// Extra SQL condition on ontology_nodes (or sf) for exact bucket matching.
	bucketNodeCond, bucketNodeArgs, bucketSFKind := compileViewBucketCondition(bucket, "ontology_nodes")
	bucketSFCond, bucketSFArgs, _ := compileViewBucketCondition(bucket, "sf")

	// Fold indexed eq/bool bucket predicates into effective.Predicates so
	// compileNodeQueryPlan can drive from the field index when no other
	// predicates exist; keep exact value_text check when bucketNodeCond is set.
	if bucket != nil {
		fieldLower := strings.ToLower(strings.TrimSpace(bucket.FieldName))
		bucketNorm := viewBucketNorm(bucket)
		switch bucket.Op {
		case readmodel.ViewBucketEq:
			effective.Predicates = append(effective.Predicates, readmodel.FieldPredicate{
				FieldName: fieldLower,
				Op:        readmodel.FieldOpEq,
				Values:    []readmodel.FieldValueRow{{ValueText: bucket.Value, ValueNorm: bucketNorm}},
			})
		case readmodel.ViewBucketBool:
			if bucket.Value == "true" || bucket.Value == "false" {
				b := bucket.BoolValue
				effective.Predicates = append(effective.Predicates, readmodel.FieldPredicate{
					FieldName: fieldLower,
					Op:        readmodel.FieldOpEq,
					Values:    []readmodel.FieldValueRow{{ValueText: bucket.Value, ValueNorm: bucket.Value, ValueBool: &b}},
				})
				bucketNodeCond, bucketNodeArgs = "", nil
				bucketSFCond, bucketSFArgs = "", nil
				bucketSFKind = true
			} else {
				effective.Predicates = append(effective.Predicates, readmodel.FieldPredicate{
					FieldName: fieldLower,
					Op:        readmodel.FieldOpEq,
					Values:    []readmodel.FieldValueRow{{ValueText: bucket.Value, ValueNorm: bucketNorm}},
				})
			}
		}
	}

	if allowSortCutoff && bucketSFKind && len(effective.TypeNames) == 1 && len(effective.Sort) > 0 {
		if rows, ok, err := r.tryCoveringIndexSortPage(ctx, effective, bucketSFCond, bucketSFArgs); ok || err != nil {
			return rows, err
		}
	}

	compiled, err := compileNodeQueryPlan(effective)
	if err != nil || len(compiled.typeNames) == 0 {
		return []readmodel.NodeRow{}, err
	}
	fromSQL, fromArgs, whereSQL, whereArgs := compiled.fromAndWhere(readmodel.NodeCandidateNarrowing{})
	if bucketNodeCond != "" {
		whereSQL += " AND " + bucketNodeCond
		whereArgs = append(whereArgs, bucketNodeArgs...)
	}
	nonEmptySorts := make([]readmodel.FieldSort, 0, len(effective.Sort))
	for _, s := range effective.Sort {
		if strings.TrimSpace(s.FieldName) != "" {
			nonEmptySorts = append(nonEmptySorts, s)
		}
	}
	orderParts := make([]string, 0, len(compiled.sorts)+3)
	var orderArgs []any
	for i, spec := range compiled.sorts {
		if i < len(nonEmptySorts) && nonEmptySorts[i].ResidualNoteUpdatedAt {
			// Match general TypeInstances + enrichRowFromRecord timestamp
			// semantics for the synthesized residual builtin updatedAt sort only
			// (leaving declared lowercase `updatedat` field sorts on NULLS LAST).
			dir := "ASC"
			if nonEmptySorts[i].Desc {
				dir = "DESC"
			}
			if len(plan.Predicates) > 0 {
				orderParts = append(orderParts, "COALESCE((SELECT nm.mtime FROM notes nm WHERE nm.path = ontology_nodes.note_path AND nm.indexed_at > 0 AND nm.mtime != 0), ontology_nodes.updated_at) "+dir)
			} else {
				orderParts = append(orderParts, "COALESCE((SELECT nm.mtime FROM notes nm WHERE nm.path = ontology_nodes.note_path AND nm.indexed_at > 0), 0) "+dir)
			}
			continue
		}
		orderParts = append(orderParts, spec.directOrder)
		orderArgs = append(orderArgs, spec.selectArgs...)
	}
	orderParts = append(orderParts, "ontology_nodes.note_path ASC", "ontology_nodes.start_byte ASC", "ontology_nodes.node_id ASC")

	args := make([]any, 0, len(fromArgs)+len(whereArgs)+len(orderArgs)+2)
	args = append(args, fromArgs...)
	args = append(args, whereArgs...)
	args = append(args, orderArgs...)
	args = append(args, compiled.limit, compiled.offset)
	query := fmt.Sprintf(`
		SELECT %s
		FROM %s
		WHERE %s
		ORDER BY %s
		LIMIT ? OFFSET ?
	`, ontologyNodeSelectColumns, fromSQL, whereSQL, strings.Join(orderParts, ", "))
	return queryOntologyNodes(ctx, r.tx, query, args)
}

func viewBucketNorm(bucket *readmodel.ViewBucketFilter) string {
	if bucket != nil && bucket.ValueNorm != "" {
		return bucket.ValueNorm
	}
	if bucket == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(bucket.Value))
}

func compileViewBucketCondition(bucket *readmodel.ViewBucketFilter, nodeAlias string) (string, []any, bool) {
	if bucket == nil {
		return "", nil, true
	}
	fieldLower := strings.ToLower(strings.TrimSpace(bucket.FieldName))
	bucketNorm := viewBucketNorm(bucket)
	switch bucket.Op {
	case readmodel.ViewBucketEq:
		return fmt.Sprintf(
			"EXISTS (SELECT 1 FROM ontology_node_field_values bf WHERE bf.node_id = %s.node_id AND bf.field_name = ? AND bf.value_norm = ? AND bf.value_text = ? AND %s)",
			nodeAlias, viewScalarCond("bf"),
		), []any{fieldLower, bucketNorm, bucket.Value}, true
	case readmodel.ViewBucketBool:
		if bucket.Value == "true" || bucket.Value == "false" {
			return "", nil, true
		}
		return fmt.Sprintf(
			"EXISTS (SELECT 1 FROM ontology_node_field_values bf WHERE bf.node_id = %s.node_id AND bf.field_name = ? AND bf.value_bool IS NULL AND bf.value_norm = ? AND bf.value_text = ? AND %s)",
			nodeAlias, viewScalarCond("bf"),
		), []any{fieldLower, bucketNorm, bucket.Value}, true
	case readmodel.ViewBucketMissing:
		switch {
		case bucket.IsMonthBucket && strings.EqualFold(bucket.ValueKind, "date"):
			return fmt.Sprintf("NOT EXISTS (SELECT 1 FROM ontology_node_field_values bf WHERE bf.node_id = %s.node_id AND bf.field_name = ? AND bf.value_date IS NOT NULL)", nodeAlias), []any{fieldLower}, false
		case bucket.IsMonthBucket && strings.EqualFold(bucket.ValueKind, "datetime"):
			return fmt.Sprintf("NOT EXISTS (SELECT 1 FROM ontology_node_field_values bf WHERE bf.node_id = %s.node_id AND bf.field_name = ? AND bf.value_datetime IS NOT NULL)", nodeAlias), []any{fieldLower}, false
		default:
			return fmt.Sprintf("NOT EXISTS (SELECT 1 FROM ontology_node_field_values bf WHERE bf.node_id = %s.node_id AND bf.field_name = ? AND %s)", nodeAlias, viewScalarCond("bf")), []any{fieldLower}, false
		}
	case readmodel.ViewBucketMonthPrefix:
		if strings.EqualFold(bucket.ValueKind, "date") {
			return fmt.Sprintf("EXISTS (SELECT 1 FROM ontology_node_field_values bf WHERE bf.node_id = %s.node_id AND bf.field_name = ? AND bf.value_date >= ? AND bf.value_date < ?)", nodeAlias), []any{fieldLower, bucket.MonthStart, bucket.MonthEnd}, false
		}
		return fmt.Sprintf("EXISTS (SELECT 1 FROM ontology_node_field_values bf WHERE bf.node_id = %s.node_id AND bf.field_name = ? AND bf.value_datetime IS NOT NULL AND substr(trim(bf.value_text), 1, 7) = ?)", nodeAlias), []any{fieldLower, bucket.Value}, false
	default:
		return "", nil, false
	}
}

// tryCoveringIndexSortPage uses the covering sort index on ontology_node_field_values
// to find the (Offset+Limit)-th non-null value cutoff (with any predicates enforced),
// then restricts the exact ORDER BY query to nodes at or better than that cutoff.
func (r *ontologyViewPlanReader) tryCoveringIndexSortPage(
	ctx context.Context,
	plan readmodel.NodeQueryPlan,
	extraBucketCond string,
	extraBucketArgs []any,
) ([]readmodel.NodeRow, bool, error) {
	s0 := plan.Sort[0]
	if !s0.NullsLast && !s0.Desc {
		return nil, false, nil
	}
	fieldName := strings.ToLower(strings.TrimSpace(s0.FieldName))
	if fieldName == "" || fieldName == "path" || fieldName == "notepath" || fieldName == "updatedat" {
		return nil, false, nil
	}
	col := ontologyFieldValueColumn(s0.ValueKind)
	var nonNullCond string
	switch col {
	case "value_datetime", "value_date", "value_int", "value_real":
		nonNullCond = col + " IS NOT NULL"
	case "value_norm":
		// Authored empty strings sort before non-empty in ASC; use cutoff only for DESC.
		if !s0.Desc {
			return nil, false, nil
		}
		nonNullCond = "value_norm != ''"
	default:
		return nil, false, nil
	}
	dir := "ASC"
	cmpOp := "<="
	if s0.Desc {
		dir = "DESC"
		cmpOp = ">="
	}
	compiled, err := compileNodeQueryPlan(plan)
	if err != nil {
		return nil, true, err
	}
	if compiled.hasExactPath || len(compiled.pathConds) > 0 {
		return nil, false, nil
	}

	predConds := make([]string, 0, len(compiled.fieldPredicates)+1)
	var predArgs []any
	for _, fp := range compiled.fieldPredicates {
		c, a := fp.correlatedExists("sf")
		predConds = append(predConds, c)
		predArgs = append(predArgs, a...)
	}
	if extraBucketCond != "" {
		predConds = append(predConds, extraBucketCond)
		predArgs = append(predArgs, extraBucketArgs...)
	}
	extraPredSQL := ""
	if len(predConds) > 0 {
		extraPredSQL = " AND " + strings.Join(predConds, " AND ")
	}

	needIndex := max(0, plan.Offset) + plan.Limit - 1
	var cutoff any
	cutoffArgs := make([]any, 0, 3+len(predArgs))
	cutoffArgs = append(cutoffArgs, plan.TypeNames[0], fieldName)
	cutoffArgs = append(cutoffArgs, predArgs...)
	cutoffArgs = append(cutoffArgs, needIndex)
	cutoffQuery := fmt.Sprintf(`
		SELECT sf.%s
		FROM ontology_node_field_values sf
		WHERE sf.type_name = ? AND sf.field_name = ? AND sf.%s%s
		ORDER BY sf.%s %s
		LIMIT 1 OFFSET ?
	`, col, nonNullCond, extraPredSQL, col, dir)
	err = r.tx.QueryRowContext(ctx, cutoffQuery, cutoffArgs...).Scan(&cutoff)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, err
	}

	orderParts := make([]string, 0, len(compiled.sorts)+3)
	var orderArgs []any
	for _, spec := range compiled.sorts {
		orderParts = append(orderParts, spec.directOrder)
		orderArgs = append(orderArgs, spec.selectArgs...)
	}
	orderParts = append(orderParts, "ontology_nodes.note_path ASC", "ontology_nodes.start_byte ASC", "ontology_nodes.node_id ASC")

	args := make([]any, 0, 5+len(predArgs)+len(orderArgs))
	args = append(args, plan.TypeNames[0], fieldName, cutoff)
	args = append(args, predArgs...)
	args = append(args, orderArgs...)
	args = append(args, compiled.limit, compiled.offset)

	query := fmt.Sprintf(`
		SELECT %s
		FROM (
			SELECT DISTINCT sf.node_id
			FROM ontology_node_field_values sf
			WHERE sf.type_name = ? AND sf.field_name = ? AND sf.%s AND sf.%s %s ?%s
		) matched
		CROSS JOIN ontology_nodes ON ontology_nodes.node_id = matched.node_id
		ORDER BY %s
		LIMIT ? OFFSET ?
	`, ontologyNodeSelectColumns, nonNullCond, col, cmpOp, extraPredSQL, strings.Join(orderParts, ", "))
	rows, err := queryOntologyNodes(ctx, r.tx, query, args)
	if err != nil {
		return nil, true, err
	}
	if len(rows) < plan.Limit {
		return nil, false, nil
	}
	return rows, true, nil
}

func (r *ontologyViewPlanReader) RelationLaneDensity(ctx context.Context, plan readmodel.NodeQueryPlan, fieldName string) (int, int, error) {
	typeNames := deduplicateTypeNames(plan.TypeNames)
	fieldName = strings.ToLower(strings.TrimSpace(fieldName))
	if len(typeNames) == 0 || fieldName == "" {
		return 0, 0, nil
	}
	targetIdentityExpr := "f.node_id || char(0) || CASE WHEN f.target_node_id != '' THEN 'ref:' || f.target_node_id WHEN f.target_note_path != '' THEN 'path:' || f.target_note_path ELSE 'val:' || f.value_norm END"
	linkCond := "trim(f.value_text) != '' AND f.source_presence != 'null' AND f.value_kind != 'object' AND f.value_kind != 'array'"
	var filled, targets int
	if len(plan.Predicates) == 0 {
		typeCond, typeArgs := typeNameConditionSQL("f", typeNames)
		args := append(append([]any(nil), typeArgs...), fieldName)
		err := r.tx.QueryRowContext(ctx, fmt.Sprintf(`
			SELECT COUNT(DISTINCT f.node_id), COUNT(DISTINCT %s)
			FROM ontology_node_field_values f
			WHERE %s AND f.field_name = ? AND %s
		`, targetIdentityExpr, typeCond, linkCond), args...).Scan(&filled, &targets)
		return filled, targets, err
	}
	fromSQL, whereSQL, baseArgs, err := compileViewPlanFilter(plan, plan.Limit)
	if err != nil {
		return 0, 0, err
	}
	args := append(baseArgs, fieldName)
	err = r.tx.QueryRowContext(ctx, fmt.Sprintf(`
		WITH matched_nodes AS (
			SELECT ontology_nodes.node_id FROM %s WHERE %s
		)
		SELECT COUNT(DISTINCT m.node_id), COUNT(DISTINCT %s)
		FROM matched_nodes m
		JOIN ontology_node_field_values f ON f.node_id = m.node_id AND f.field_name = ? AND %s
	`, fromSQL, whereSQL, targetIdentityExpr, linkCond), args...).Scan(&filled, &targets)
	return filled, targets, err
}
