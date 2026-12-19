package store

import (
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
)

type compiledFieldPredicate struct {
	alias           string
	fieldName       string
	op              readmodel.FieldOperator
	typeCond        string
	typeArgs        []any
	valueCond       string
	valueArgs       []any
	hasPartialIndex bool
}

func ontologyNodePredicateSQL(idx int, typeNames []string, predicate readmodel.FieldPredicate) (string, []any, error) {
	fieldName := strings.ToLower(strings.TrimSpace(predicate.FieldName))
	switch fieldName {
	case "notepath", "path":
		cond, args, _, err := ontologyNodePathPredicateSQLForTable("n", predicate)
		return cond, args, err
	default:
		compiled, err := compileOntologyFieldPredicate(idx, typeNames, predicate)
		if err != nil {
			return "", nil, err
		}
		cond, args := compiled.inCondition("n")
		return cond, args, nil
	}
}

func ontologyNodePathPredicateSQLForTable(table string, predicate readmodel.FieldPredicate) (string, []any, bool, error) {
	op := predicate.Op
	if op == "" {
		op = readmodel.FieldOpEq
	}

	switch op {
	case readmodel.FieldOpExists:
		return table + ".note_path != ''", nil, false, nil
	case readmodel.FieldOpEq:
		if len(predicate.Values) == 0 {
			return "", nil, false, fmt.Errorf("notePath predicate requires value")
		}
		return table + ".note_path = ?", []any{strings.TrimSpace(predicate.Values[0].ValueNorm)}, true, nil
	case readmodel.FieldOpIn:
		if len(predicate.Values) == 0 {
			return "", nil, false, fmt.Errorf("notePath in predicate requires values")
		}
		holders := strings.TrimSuffix(strings.Repeat("?,", len(predicate.Values)), ",")
		args := make([]any, 0, len(predicate.Values))
		for _, value := range predicate.Values {
			args = append(args, strings.TrimSpace(value.ValueNorm))
		}
		return fmt.Sprintf("%s.note_path IN (%s)", table, holders), args, true, nil
	default:
		return "", nil, false, fmt.Errorf("unsupported notePath predicate op %q", op)
	}
}

func compileOntologyFieldPredicate(idx int, typeNames []string, predicate readmodel.FieldPredicate) (compiledFieldPredicate, error) {
	fieldName := strings.ToLower(strings.TrimSpace(predicate.FieldName))
	if fieldName == "" {
		return compiledFieldPredicate{}, fmt.Errorf("ontology field predicate requires field name")
	}
	alias := fmt.Sprintf("pred_f%d", idx)
	typeCond, typeArgs := typeNameConditionSQL(alias, typeNames)
	op := predicate.Op
	if op == "" {
		op = readmodel.FieldOpEq
	}
	out := compiledFieldPredicate{
		alias:     alias,
		fieldName: fieldName,
		op:        op,
		typeCond:  typeCond,
		typeArgs:  typeArgs,
	}
	switch op {
	case readmodel.FieldOpExists:
		out.hasPartialIndex = true
		return out, nil
	case readmodel.FieldOpEq:
		if len(predicate.Values) == 0 {
			return compiledFieldPredicate{}, fmt.Errorf("eq predicate for %s requires value", fieldName)
		}
		out.valueCond, out.valueArgs = ontologyFieldValuePredicateSQL(alias, "=", predicate.Values[0])
		out.hasPartialIndex = ontologyFieldValueHasPartialIndex(predicate.Values[0])
		return out, nil
	case readmodel.FieldOpIn:
		if len(predicate.Values) == 0 {
			return compiledFieldPredicate{}, fmt.Errorf("in predicate for %s requires values", fieldName)
		}
		out.valueCond, out.valueArgs = ontologyFieldValueInPredicateSQL(alias, predicate.Values)
		out.hasPartialIndex = true
		for _, value := range predicate.Values {
			if !ontologyFieldValueHasPartialIndex(value) {
				out.hasPartialIndex = false
				break
			}
		}
		return out, nil
	case readmodel.FieldOpGT, readmodel.FieldOpGTE, readmodel.FieldOpLT, readmodel.FieldOpLTE:
		if len(predicate.Values) == 0 {
			return compiledFieldPredicate{}, fmt.Errorf("%s predicate for %s requires value", op, fieldName)
		}
		sqlOp := map[readmodel.FieldOperator]string{
			readmodel.FieldOpGT:  ">",
			readmodel.FieldOpGTE: ">=",
			readmodel.FieldOpLT:  "<",
			readmodel.FieldOpLTE: "<=",
		}[op]
		out.valueCond, out.valueArgs = ontologyFieldValuePredicateSQL(alias, sqlOp, predicate.Values[0])
		out.hasPartialIndex = ontologyFieldValueHasPartialIndex(predicate.Values[0])
		return out, nil
	default:
		return compiledFieldPredicate{}, fmt.Errorf("unsupported ontology field predicate op %q", op)
	}
}

func ontologyFieldValueHasPartialIndex(value readmodel.FieldValueRow) bool {
	return value.ValueBool != nil ||
		value.ValueInt != nil ||
		value.ValueReal != nil ||
		value.ValueDate != nil ||
		value.ValueDateTime != nil ||
		strings.TrimSpace(value.TargetNodeID) != "" ||
		strings.TrimSpace(value.TargetNotePath) != "" ||
		strings.TrimSpace(value.ValueNorm) != ""
}

func typeNameConditionSQL(table string, typeNames []string) (string, []any) {
	if len(typeNames) == 1 {
		return table + ".type_name = ?", []any{typeNames[0]}
	}
	return fmt.Sprintf("%s.type_name IN (%s)", table, sqlPlaceholderList(len(typeNames))), sliceAny(typeNames)
}

func notePathContainsConditionSQL(column string, needles []string) ([]string, []any) {
	if len(needles) == 0 {
		return nil, nil
	}
	conds := make([]string, 0, len(needles))
	args := make([]any, 0, len(needles))
	for _, needle := range needles {
		conds = append(conds, fmt.Sprintf("(instr(lower(%s), ?) > 0 OR length(CAST(%s AS BLOB)) > length(%s))", column, column, column))
		args = append(args, needle)
	}
	return conds, args
}

func (p compiledFieldPredicate) nodeIDSubquery(distinct bool, notePathContains []string) (string, []any) {
	baseConds := []string{p.typeCond, p.alias + ".field_name = ?"}
	baseArgs := append(append([]any(nil), p.typeArgs...), p.fieldName)
	if len(notePathContains) > 0 {
		pathConds, pathArgs := notePathContainsConditionSQL(p.alias+".note_path", notePathContains)
		baseConds = append(baseConds, pathConds...)
		baseArgs = append(baseArgs, pathArgs...)
	}
	if p.op == readmodel.FieldOpExists {
		// Keep both presence sources indexed; an OR would lose the existing partial index.
		base := strings.Join(baseConds, " AND ")
		sql := fmt.Sprintf(
			"SELECT %s.node_id FROM ontology_node_field_values %s WHERE %s AND %s.value_norm != '' UNION SELECT %s.node_id FROM ontology_node_field_values %s WHERE %s AND %s.source_presence = 'value'",
			p.alias, p.alias, base, p.alias, p.alias, p.alias, base, p.alias,
		)
		return sql, append(append([]any(nil), baseArgs...), baseArgs...)
	}
	conds := append(baseConds, fmt.Sprintf("%s.source_presence != 'null' AND %s.value_kind != 'object' AND %s.value_kind != 'array'", p.alias, p.alias, p.alias), p.valueCond)
	args := append(baseArgs, p.valueArgs...)
	selectPrefix := "SELECT "
	if distinct {
		selectPrefix = "SELECT DISTINCT "
	}
	return fmt.Sprintf("%s%s.node_id FROM ontology_node_field_values %s WHERE %s", selectPrefix, p.alias, p.alias, strings.Join(conds, " AND ")), args
}

func (p compiledFieldPredicate) inCondition(nodeTable string) (string, []any) {
	subSQL, subArgs := p.nodeIDSubquery(false, nil)
	return fmt.Sprintf("%s.node_id IN (%s)", nodeTable, subSQL), subArgs
}

func (p compiledFieldPredicate) correlatedExists(nodeTable string) (string, []any) {
	conds := []string{p.alias + ".node_id = " + nodeTable + ".node_id", p.alias + ".field_name = ?", p.typeCond}
	args := append([]any{p.fieldName}, p.typeArgs...)
	if p.op == readmodel.FieldOpExists {
		conds = append(conds, fmt.Sprintf("(%s.value_norm != '' OR %s.source_presence = 'value')", p.alias, p.alias))
		return fmt.Sprintf("EXISTS (SELECT 1 FROM ontology_node_field_values %s WHERE %s)", p.alias, strings.Join(conds, " AND ")), args
	}
	conds = append(conds, fmt.Sprintf("%s.source_presence != 'null' AND %s.value_kind != 'object' AND %s.value_kind != 'array'", p.alias, p.alias, p.alias), p.valueCond)
	args = append(args, p.valueArgs...)
	return fmt.Sprintf("EXISTS (SELECT 1 FROM ontology_node_field_values %s WHERE %s)", p.alias, strings.Join(conds, " AND ")), args
}

// coveringUpperBoundSQL checks whether the partial index alone contains at
// least offset+1 matching field-value rows without reading table heap rows.
// False proves fewer than offset+1 distinct nodes match; true requires exact
// confirmation when multi-value or null/structural rows could inflate the count.
func (p compiledFieldPredicate) coveringUpperBoundSQL(offset int) (string, []any, bool) {
	if !p.hasPartialIndex {
		return "", nil, false
	}
	baseConds := []string{p.typeCond, p.alias + ".field_name = ?"}
	baseArgs := append(append([]any(nil), p.typeArgs...), p.fieldName)
	if p.op == readmodel.FieldOpExists {
		base := strings.Join(baseConds, " AND ")
		args := append(append([]any(nil), baseArgs...), baseArgs...)
		args = append(args, offset)
		sql := fmt.Sprintf(
			"SELECT EXISTS(SELECT 1 FROM (SELECT 1 FROM ontology_node_field_values %s WHERE %s AND %s.value_norm != '' UNION ALL SELECT 1 FROM ontology_node_field_values %s WHERE %s AND %s.source_presence = 'value') LIMIT 1 OFFSET ?)",
			p.alias, base, p.alias, p.alias, base, p.alias,
		)
		return sql, args, true
	}
	conds := append(baseConds, p.valueCond)
	args := append(baseArgs, p.valueArgs...)
	args = append(args, offset)
	sql := fmt.Sprintf(
		"SELECT EXISTS(SELECT 1 FROM ontology_node_field_values %s WHERE %s LIMIT 1 OFFSET ?)",
		p.alias, strings.Join(conds, " AND "),
	)
	return sql, args, true
}
