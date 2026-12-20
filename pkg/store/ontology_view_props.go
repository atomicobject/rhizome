package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
)

// viewStrictRFC3339Cond matches timestamps accepted by views.timeValue
// (time.RFC3339 / time.RFC3339Nano) and excludes slash or zone-less timestamps
// that schema.ParseScalar accepts into value_datetime.
func viewStrictRFC3339Cond(alias string) string {
	return fmt.Sprintf(
		"length(%s.value_text) >= 20 AND substr(%s.value_text, 5, 1) = '-' AND substr(%s.value_text, 8, 1) = '-' AND substr(%s.value_text, 11, 1) = 'T' AND (substr(%s.value_text, -1) = 'Z' OR substr(%s.value_text, -6, 1) IN ('+', '-'))",
		alias, alias, alias, alias, alias, alias,
	)
}

func viewUnsupportedDateExpr(alias string, isDateTime bool) string {
	if isDateTime {
		return fmt.Sprintf(
			"((%s.value_datetime IS NOT NULL AND (NOT (%s) OR %s.value_datetime = '0001-01-01T00:00:00.000000000Z' OR %s.value_datetime NOT GLOB '[0-9][0-9][0-9][0-9]-*')) OR (%s.value_datetime IS NULL AND %s.value_text GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]'))",
			alias, viewStrictRFC3339Cond(alias), alias, alias, alias, alias,
		)
	}
	return fmt.Sprintf(
		"((%s.value_date IS NOT NULL AND (%s.value_text != %s.value_date OR %s.value_date = '0001-01-01')) OR (%s.value_date IS NULL AND %s.value_text GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T*'))",
		alias, alias, alias, alias, alias, alias,
	)
}

func (r *ontologyViewPlanReader) unfilteredHasUnsupportedDateFormat(ctx context.Context, typeCond string, args []any, isDateTime bool) (bool, error) {
	var found int
	query := fmt.Sprintf(`
		SELECT EXISTS (
			SELECT 1
			FROM ontology_node_field_values f
			WHERE %s AND f.field_name = ? AND f.value_norm != '' AND %s
		)
	`, typeCond, viewUnsupportedDateExpr("f", isDateTime))
	if err := r.tx.QueryRowContext(ctx, query, args...).Scan(&found); err != nil {
		return false, err
	}
	return found != 0, nil
}

func (r *ontologyViewPlanReader) filteredHasUnsupportedDateFormat(ctx context.Context, fromSQL, whereSQL string, baseArgs []any, fieldName string, isDateTime bool) (bool, error) {
	var found int
	args := append(append([]any(nil), baseArgs...), fieldName)
	query := fmt.Sprintf(`
		WITH matched_nodes AS (SELECT ontology_nodes.node_id FROM %s WHERE %s)
		SELECT EXISTS (
			SELECT 1
			FROM matched_nodes m
			JOIN ontology_node_field_values f ON f.node_id = m.node_id AND f.field_name = ? AND f.value_norm != ''
			WHERE %s
		)
	`, fromSQL, whereSQL, viewUnsupportedDateExpr("f", isDateTime))
	if err := r.tx.QueryRowContext(ctx, query, args...).Scan(&found); err != nil {
		return false, err
	}
	return found != 0, nil
}

func (r *ontologyViewPlanReader) DateRange(ctx context.Context, plan readmodel.NodeQueryPlan, fieldName string, isDateTime, mayHaveMultiRow bool) (readmodel.ViewDateRange, error) {
	out := readmodel.ViewDateRange{Months: map[string]int{}}
	typeNames := deduplicateTypeNames(plan.TypeNames)
	fieldName = strings.ToLower(strings.TrimSpace(fieldName))
	if len(typeNames) == 0 || fieldName == "" {
		return out, nil
	}

	var monthExpr, valCol string
	if isDateTime {
		monthExpr = "CASE WHEN f.value_datetime IS NOT NULL THEN substr(f.value_text, 1, 7) ELSE '' END"
		valCol = "f.value_datetime"
	} else {
		monthExpr = "CASE WHEN f.value_date IS NOT NULL THEN substr(f.value_date, 1, 7) ELSE '' END"
		valCol = "f.value_date"
	}
	unsupportedExpr := viewUnsupportedDateExpr("f", isDateTime)

	var query, typeCond, fromSQL, whereSQL string
	var typeArgs, baseArgs, args []any
	if len(plan.Predicates) == 0 {
		typeCond, typeArgs = typeNameConditionSQL("f", typeNames)
		args = append(append([]any(nil), typeArgs...), fieldName)
		if mayHaveMultiRow {
			var hasDup int
			dupQuery := fmt.Sprintf(`
				SELECT EXISTS (
					SELECT 1
					FROM ontology_node_field_values f
					WHERE %s AND f.field_name = ? AND %s IS NOT NULL
					GROUP BY f.node_id
					HAVING COUNT(*) > 1
				)
			`, typeCond, valCol)
			if err := r.tx.QueryRowContext(ctx, dupQuery, args...).Scan(&hasDup); err != nil {
				return readmodel.ViewDateRange{}, err
			}
			if hasDup != 0 {
				return readmodel.ViewDateRange{HasUnsupportedFormat: true}, nil
			}
		}
		query = fmt.Sprintf(`
			SELECT %s, COALESCE(MIN(%s), ''), COALESCE(MAX(%s), ''), COUNT(DISTINCT f.node_id),
			       MAX(CASE WHEN %s THEN 1 ELSE 0 END)
			FROM ontology_node_field_values f
			WHERE %s AND f.field_name = ? AND f.value_norm != ''
			GROUP BY 1
			ORDER BY 1
		`, monthExpr, valCol, valCol, unsupportedExpr, typeCond)
	} else {
		var err error
		fromSQL, whereSQL, baseArgs, err = compileViewPlanFilter(plan, plan.Limit)
		if err != nil {
			return readmodel.ViewDateRange{}, err
		}
		args = append(append([]any(nil), baseArgs...), fieldName)
		if mayHaveMultiRow {
			var hasDup int
			dupQuery := fmt.Sprintf(`
				WITH matched_nodes AS (
					SELECT ontology_nodes.node_id FROM %s WHERE %s
				)
				SELECT EXISTS (
					SELECT 1
					FROM matched_nodes m
					JOIN ontology_node_field_values f ON f.node_id = m.node_id AND f.field_name = ? AND %s IS NOT NULL
					GROUP BY m.node_id
					HAVING COUNT(*) > 1
				)
			`, fromSQL, whereSQL, valCol)
			if err := r.tx.QueryRowContext(ctx, dupQuery, args...).Scan(&hasDup); err != nil {
				return readmodel.ViewDateRange{}, err
			}
			if hasDup != 0 {
				return readmodel.ViewDateRange{HasUnsupportedFormat: true}, nil
			}
		}
		query = fmt.Sprintf(`
			WITH matched_nodes AS (
				SELECT ontology_nodes.node_id FROM %s WHERE %s
			)
			SELECT %s, COALESCE(MIN(%s), ''), COALESCE(MAX(%s), ''), COUNT(DISTINCT m.node_id),
			       MAX(CASE WHEN %s THEN 1 ELSE 0 END)
			FROM matched_nodes m
			JOIN ontology_node_field_values f ON f.node_id = m.node_id AND f.field_name = ? AND f.value_norm != ''
			GROUP BY 1
			ORDER BY 1
		`, fromSQL, whereSQL, monthExpr, valCol, valCol, unsupportedExpr)
	}

	rows, err := r.tx.QueryContext(ctx, query, args...)
	if err != nil {
		return readmodel.ViewDateRange{}, err
	}
	var minVal, maxVal string
	for rows.Next() {
		var ym, mn, mx string
		var cnt, unsupported int
		if err := rows.Scan(&ym, &mn, &mx, &cnt, &unsupported); err != nil {
			rows.Close()
			return readmodel.ViewDateRange{}, err
		}
		if unsupported != 0 {
			rows.Close()
			return readmodel.ViewDateRange{HasUnsupportedFormat: true}, nil
		}
		if ym == "" {
			continue
		}
		out.Months[ym] = cnt
		if mn != "" && (minVal == "" || mn < minVal) {
			minVal = mn
		}
		if mx != "" && (maxVal == "" || mx > maxVal) {
			maxVal = mx
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return readmodel.ViewDateRange{}, err
	}
	rows.Close()

	if len(out.Months) == 0 {
		return out, nil
	}
	if !isDateTime {
		out.First, out.Last = minVal, maxVal
		return out, nil
	}

	// DateTime: resolve authored local date text for min/max UTC instants.
	// If multiple authored calendar dates share the exact min or max UTC instant,
	// fall back so first/last tie-breaking matches the general executor's row order.
	resolveInstantDate := func(instant string) (string, bool, error) {
		var q string
		var qArgs []any
		if len(plan.Predicates) == 0 {
			q = fmt.Sprintf(`
				SELECT DISTINCT substr(f.value_text, 1, 10)
				FROM ontology_node_field_values f
				WHERE %s AND f.field_name = ? AND f.value_datetime = ?
				LIMIT 2
			`, typeCond)
			qArgs = append(append([]any(nil), typeArgs...), fieldName, instant)
		} else {
			q = fmt.Sprintf(`
				WITH matched_nodes AS (SELECT ontology_nodes.node_id FROM %s WHERE %s)
				SELECT DISTINCT substr(f.value_text, 1, 10)
				FROM matched_nodes m
				JOIN ontology_node_field_values f ON f.node_id = m.node_id AND f.field_name = ? AND f.value_datetime = ?
				LIMIT 2
			`, fromSQL, whereSQL)
			qArgs = append(append([]any(nil), baseArgs...), fieldName, instant)
		}
		dRows, err := r.tx.QueryContext(ctx, q, qArgs...)
		if err != nil {
			return "", false, err
		}
		defer dRows.Close()
		var dates []string
		for dRows.Next() {
			var d string
			if err := dRows.Scan(&d); err != nil {
				return "", false, err
			}
			dates = append(dates, d)
		}
		if err := dRows.Err(); err != nil {
			return "", false, err
		}
		if len(dates) != 1 {
			return "", false, nil
		}
		return dates[0], true, nil
	}

	firstDate, ok, err := resolveInstantDate(minVal)
	if err != nil {
		return readmodel.ViewDateRange{}, err
	}
	if !ok {
		return readmodel.ViewDateRange{HasUnsupportedFormat: true}, nil
	}
	lastDate, ok, err := resolveInstantDate(maxVal)
	if err != nil {
		return readmodel.ViewDateRange{}, err
	}
	if !ok {
		return readmodel.ViewDateRange{HasUnsupportedFormat: true}, nil
	}
	out.First, out.Last = firstDate, lastDate
	return out, nil
}

// UndeclaredNoteProps discovers undeclared note properties and detects nested
// frontmatter JSON (on both declared and undeclared keys), YAML lists authored
// on singular frontmatter fields, or non-string YAML scalars on exact string/
// url/date group or lifecycle frontmatter fields in one pass scoped strictly
// to matched notes via idx_note_property_values_note.
func (r *ontologyViewPlanReader) UndeclaredNoteProps(
	ctx context.Context,
	plan readmodel.NodeQueryPlan,
	excludedFrontmatter, excludedInline, singularFrontmatter, strictStringFrontmatter []string,
	_ int,
) ([]readmodel.ViewObservedProp, bool, error) {
	typeNames := deduplicateTypeNames(plan.TypeNames)
	if len(typeNames) == 0 {
		return nil, false, nil
	}
	exclFM := toLowerSet(excludedFrontmatter)
	exclInline := toLowerSet(excludedInline)
	singFM := toLowerSet(singularFrontmatter)
	strictFM := toLowerSet(strictStringFrontmatter)

	// Drive strictly from matched notes and resolve only matched property_ids
	// via PK lookup on property_keys (no vault-wide property_keys load).
	var query string
	var args []any
	nonStrKinds := fmt.Sprintf("(%d,%d,%d,%d,%d)", int(NotePropertyValueBool), int(NotePropertyValueInt), int(NotePropertyValueFloat), int(NotePropertyValueDateTime), int(NotePropertyValueJSON))
	fmSrc := int(NotePropertySourceFrontmatter)
	if len(plan.Predicates) == 0 {
		typeCond, typeArgs := typeNameConditionSQL("ot", typeNames)
		args = make([]any, 0, 4+len(typeArgs))
		args = append(args, fmSrc, int(NotePropertyValueJSON), fmSrc, fmSrc)
		args = append(args, typeArgs...)
		query = fmt.Sprintf(`
			SELECT k.property_name, agg.source, agg.is_list, agg.has_json, agg.has_non_string, agg.has_dup_fm
			FROM (
				SELECT v.property_id, v.source,
				       MAX(v.is_list) AS is_list,
				       MAX(CASE WHEN v.source = ? AND v.value_kind = ? THEN 1 ELSE 0 END) AS has_json,
				       MAX(CASE WHEN v.source = ? AND v.value_kind IN %s THEN 1 ELSE 0 END) AS has_non_string,
				       CASE WHEN v.source = ? AND (
				           SUM(CASE WHEN v.list_ordinal = 0 THEN 1 ELSE 0 END) > COUNT(DISTINCT v.note_id)
				           OR SUM(CASE WHEN v.is_list = 0 THEN 1 ELSE 0 END) + COUNT(DISTINCT CASE WHEN v.is_list != 0 THEN v.note_id END) > COUNT(DISTINCT v.note_id)
				       ) THEN 1 ELSE 0 END AS has_dup_fm
				FROM ontology_note_types ot
				CROSS JOIN notes nm ON nm.path = ot.note_path AND nm.indexed_at > 0
				CROSS JOIN note_property_values v ON v.note_id = nm.id
				WHERE %s
				GROUP BY v.property_id, v.source
			) agg
			JOIN property_keys k ON k.property_id = agg.property_id
		`, nonStrKinds, typeCond)
	} else {
		fromSQL, whereSQL, baseArgs, err := compileViewPlanFilter(plan, plan.Limit)
		if err != nil {
			return nil, false, err
		}
		args = make([]any, 0, len(baseArgs)+4)
		args = append(args, baseArgs...)
		args = append(args, fmSrc, int(NotePropertyValueJSON), fmSrc, fmSrc)
		query = fmt.Sprintf(`
			WITH matched_paths AS (
				SELECT DISTINCT ontology_nodes.note_path FROM %s WHERE %s
			)
			SELECT k.property_name, agg.source, agg.is_list, agg.has_json, agg.has_non_string, agg.has_dup_fm
			FROM (
				SELECT v.property_id, v.source,
				       MAX(v.is_list) AS is_list,
				       MAX(CASE WHEN v.source = ? AND v.value_kind = ? THEN 1 ELSE 0 END) AS has_json,
				       MAX(CASE WHEN v.source = ? AND v.value_kind IN %s THEN 1 ELSE 0 END) AS has_non_string,
				       CASE WHEN v.source = ? AND (
				           SUM(CASE WHEN v.list_ordinal = 0 THEN 1 ELSE 0 END) > COUNT(DISTINCT v.note_id)
				           OR SUM(CASE WHEN v.is_list = 0 THEN 1 ELSE 0 END) + COUNT(DISTINCT CASE WHEN v.is_list != 0 THEN v.note_id END) > COUNT(DISTINCT v.note_id)
				       ) THEN 1 ELSE 0 END AS has_dup_fm
				FROM matched_paths mp
				JOIN notes nm ON nm.path = mp.note_path AND nm.indexed_at > 0
				JOIN note_property_values v ON v.note_id = nm.id
				GROUP BY v.property_id, v.source
			) agg
			JOIN property_keys k ON k.property_id = agg.property_id
		`, fromSQL, whereSQL, nonStrKinds)
	}

	rows, err := r.tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []readmodel.ViewObservedProp
	for rows.Next() {
		var name string
		var src, isList, hasJSON, hasNonString, hasDupFM int
		if err := rows.Scan(&name, &src, &isList, &hasJSON, &hasNonString, &hasDupFM); err != nil {
			return nil, false, err
		}
		if hasJSON != 0 || hasDupFM != 0 {
			// Detect nested frontmatter JSON and case-distinct duplicate YAML
			// keys (e.g. priority + Priority) even on declared (excluded) keys.
			return nil, true, nil
		}
		lowerName := strings.ToLower(strings.TrimSpace(name))
		if src == int(NotePropertySourceFrontmatter) && isList != 0 && singFM[lowerName] {
			// A YAML list authored on a singular frontmatter field (e.g.
			// status: [doing, ""]) can retain empty elements in hydrated
			// frontmatter that catalog field rows omit.
			return nil, true, nil
		}
		if src == int(NotePropertySourceFrontmatter) && strictFM[lowerName] && hasNonString != 0 {
			// A non-string YAML scalar (e.g. Float 0.0000001 -> 1e-07) on an
			// exact group or lifecycle frontmatter field can format differently in Go.
			return nil, true, nil
		}
		if isPropExcluded(name, src, exclFM, exclInline) {
			continue
		}
		out = append(out, readmodel.ViewObservedProp{Name: name, Source: src, IsList: isList != 0})
	}
	return out, false, rows.Err()
}

func toLowerSet(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, v := range values {
		if norm := strings.ToLower(strings.TrimSpace(v)); norm != "" {
			out[norm] = true
		}
	}
	return out
}

func isPropExcluded(name string, source int, exclFM, exclInline map[string]bool) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if source == int(NotePropertySourceInline) {
		return exclInline[lower]
	}
	return exclFM[lower]
}

func (r *ontologyViewPlanReader) ObservedEmbeddedFields(ctx context.Context, plan readmodel.NodeQueryPlan) ([]string, error) {
	typeNames := deduplicateTypeNames(plan.TypeNames)
	if len(typeNames) == 0 {
		return nil, nil
	}
	var query string
	var args []any
	if len(plan.Predicates) == 0 {
		typeCond, typeArgs := typeNameConditionSQL("f", typeNames)
		query = fmt.Sprintf(`SELECT DISTINCT f.field_name FROM ontology_node_field_values f WHERE %s`, typeCond)
		args = typeArgs
	} else {
		fromSQL, whereSQL, baseArgs, err := compileViewPlanFilter(plan, plan.Limit)
		if err != nil {
			return nil, err
		}
		args = baseArgs
		query = fmt.Sprintf(`
			WITH matched_nodes AS (SELECT ontology_nodes.node_id FROM %s WHERE %s)
			SELECT DISTINCT f.field_name
			FROM matched_nodes m
			JOIN ontology_node_field_values f ON f.node_id = m.node_id
		`, fromSQL, whereSQL)
	}
	rows, err := r.tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var fieldName string
		if err := rows.Scan(&fieldName); err != nil {
			return nil, err
		}
		if fieldName = strings.TrimSpace(fieldName); fieldName != "" {
			out = append(out, fieldName)
		}
	}
	return out, rows.Err()
}
