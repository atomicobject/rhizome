package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
)

const ontologyNodeSelectColumns = `ontology_nodes.node_id, ontology_nodes.note_path, ontology_nodes.node_ref_json, ontology_nodes.node_kind, ontology_nodes.type_name,
			ontology_nodes.parent_node_id, ontology_nodes.parent_type_name, ontology_nodes.title, ontology_nodes.source_locator,
			ontology_nodes.fragment, ontology_nodes.block_id, ontology_nodes.display_label, ontology_nodes.locator_status,
			ontology_nodes.start_byte, ontology_nodes.end_byte, ontology_nodes.structural_fingerprint, ontology_nodes.relocation_fingerprint, ontology_nodes.schema_hash, ontology_nodes.updated_at, ontology_nodes.record_identity_json`

type compiledNodePlan struct {
	typeNames       []string
	typeCond        string
	typeArgs        []any
	pathConds       []string
	pathArgs        []any
	hasExactPath    bool
	fieldPredicates []compiledFieldPredicate
	sorts           []compiledNodeSort
	limit           int
	offset          int
}

type compiledNodeSort struct {
	selectExpr    string
	selectArgs    []any
	directOrder   string
	cteAlias      string
	cteInnerOrder string
	cteOuterOrder string
}

func (s *Store) OntologyNodesByTypePlan(ctx context.Context, plan readmodel.NodeQueryPlan) ([]readmodel.NodeRow, error) {
	query, queryArgs, err := ontologyNodesByTypePlanSQL(plan)
	if err != nil {
		return nil, err
	}
	if query == "" {
		return []readmodel.NodeRow{}, nil
	}
	return queryOntologyNodes(ctx, s.db, query, queryArgs)
}

func queryOntologyNodes(ctx context.Context, q noteMetadataQueryer, query string, queryArgs []any) ([]readmodel.NodeRow, error) {
	rows, err := q.QueryContext(ctx, query, queryArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []readmodel.NodeRow
	for rows.Next() {
		var node readmodel.NodeRow
		if err := scanOntologyNode(rows, &node); err != nil {
			return nil, err
		}
		out = append(out, node)
	}
	return out, rows.Err()
}

func ontologyNodesByTypePlanSQL(plan readmodel.NodeQueryPlan) (string, []any, error) {
	compiled, err := compileNodeQueryPlan(plan)
	if err != nil || len(compiled.typeNames) == 0 {
		return "", nil, err
	}
	query, args := compiled.directSQL(readmodel.NodeCandidateNarrowing{})
	return query, args, nil
}

func compileNodeQueryPlan(plan readmodel.NodeQueryPlan) (compiledNodePlan, error) {
	typeNames := deduplicateTypeNames(plan.TypeNames)
	if len(typeNames) == 0 {
		return compiledNodePlan{}, nil
	}
	if plan.Limit <= 0 {
		return compiledNodePlan{}, fmt.Errorf("ontology node query plan requires positive Limit (got %d)", plan.Limit)
	}
	offset := plan.Offset
	if offset < 0 {
		offset = 0
	}
	typeCond, typeArgs := typeNameConditionSQL("ontology_nodes", typeNames)
	out := compiledNodePlan{
		typeNames: typeNames,
		typeCond:  typeCond,
		typeArgs:  typeArgs,
		limit:     plan.Limit,
		offset:    offset,
	}
	for i, predicate := range plan.Predicates {
		switch strings.TrimSpace(predicate.FieldName) {
		case "notePath", "path":
			cond, args, exact, err := ontologyNodePathPredicateSQLForTable("ontology_nodes", predicate)
			if err != nil {
				return compiledNodePlan{}, err
			}
			out.pathConds = append(out.pathConds, cond)
			out.pathArgs = append(out.pathArgs, args...)
			if exact {
				out.hasExactPath = true
			}
		default:
			compiled, err := compileOntologyFieldPredicate(i, typeNames, predicate)
			if err != nil {
				return compiledNodePlan{}, err
			}
			out.fieldPredicates = append(out.fieldPredicates, compiled)
		}
	}
	out.sorts = compileNodePlanSorts(plan.Sort)
	return out, nil
}

func compileNodePlanSorts(sorts []readmodel.FieldSort) []compiledNodeSort {
	out := make([]compiledNodeSort, 0, len(sorts))
	for i, sortSpec := range sorts {
		fieldName := strings.ToLower(strings.TrimSpace(sortSpec.FieldName))
		if fieldName == "" {
			continue
		}
		dir := "ASC"
		if sortSpec.Desc {
			dir = "DESC"
		}
		builtin := sortSpec.ValueKind == readmodel.FieldSortBuiltin
		switch {
		case builtin && (fieldName == "notepath" || fieldName == "path"):
			out = append(out, compiledNodeSort{
				directOrder:   "ontology_nodes.note_path " + dir,
				cteInnerOrder: "ontology_nodes.note_path " + dir,
				cteOuterOrder: "bounded.note_path " + dir,
			})
		case builtin && fieldName == "updatedat":
			// The updatedAt record fact: the note's indexed modification time,
			// notes without one last in either direction (notes.path is unique).
			expr := "(SELECT nm.mtime FROM notes nm WHERE nm.path = ontology_nodes.note_path AND nm.indexed_at > 0 AND nm.mtime > 0)"
			alias := fmt.Sprintf("_sort_%d", i)
			out = append(out, compiledNodeSort{
				selectExpr:    expr,
				directOrder:   expr + " " + dir + " NULLS LAST",
				cteAlias:      alias,
				cteInnerOrder: alias + " " + dir + " NULLS LAST",
				cteOuterOrder: "bounded." + alias + " " + dir + " NULLS LAST",
			})
		default:
			column := ontologyFieldValueColumn(sortSpec.ValueKind)
			aggregate := "MIN"
			if sortSpec.Desc {
				aggregate = "MAX"
			}
			nulls := ""
			if sortSpec.NullsLast {
				nulls = " NULLS LAST"
			}
			extraCond := ""
			if column == "value_norm" {
				extraCond = " AND ontology_node_field_values.source_presence != 'null' AND ontology_node_field_values.value_kind != 'null' AND ontology_node_field_values.value_kind != 'object' AND ontology_node_field_values.value_kind != 'array' AND (ontology_node_field_values.value_norm != '' OR ontology_node_field_values.source_presence = 'value')"
			}
			expr := fmt.Sprintf("(SELECT %s(ontology_node_field_values.%s) FROM ontology_node_field_values WHERE ontology_node_field_values.node_id = ontology_nodes.node_id AND ontology_node_field_values.field_name = ?%s)", aggregate, column, extraCond)
			alias := fmt.Sprintf("_sort_%d", i)
			out = append(out, compiledNodeSort{
				selectExpr:    expr,
				selectArgs:    []any{fieldName},
				directOrder:   expr + " " + dir + nulls,
				cteAlias:      alias,
				cteInnerOrder: alias + " " + dir + nulls,
				cteOuterOrder: "bounded." + alias + " " + dir + nulls,
			})
		}
	}
	return out
}

func (p compiledNodePlan) nodeTableConds() ([]string, []any) {
	if p.hasExactPath {
		conds := append(append([]string(nil), p.pathConds...), "+"+p.typeCond)
		args := append(append([]any(nil), p.pathArgs...), p.typeArgs...)
		return conds, args
	}
	conds := append([]string{p.typeCond}, p.pathConds...)
	args := append(append([]any(nil), p.typeArgs...), p.pathArgs...)
	return conds, args
}

func (p compiledNodePlan) fromAndWhere(narrow readmodel.NodeCandidateNarrowing) (string, []any, string, []any) {
	whereConds, whereArgs := p.nodeTableConds()

	fromSQL := "ontology_nodes"
	var fromArgs []any
	if len(p.fieldPredicates) == 0 || p.hasExactPath {
		for _, fp := range p.fieldPredicates {
			cond, args := fp.correlatedExists("ontology_nodes")
			whereConds = append(whereConds, cond)
			whereArgs = append(whereArgs, args...)
		}
	} else {
		var primary []compiledFieldPredicate
		var trailingExists []compiledFieldPredicate
		for _, fp := range p.fieldPredicates {
			if fp.op == readmodel.FieldOpExists {
				trailingExists = append(trailingExists, fp)
			} else {
				primary = append(primary, fp)
			}
		}
		if len(primary) == 0 {
			primary = trailingExists
			trailingExists = nil
		}
		var matchedSQL string
		if len(primary) == 1 {
			matchedSQL, fromArgs = primary[0].nodeIDSubquery(primary[0].op != readmodel.FieldOpExists, narrow.NotePathContains)
		} else {
			terms := make([]string, 0, len(primary))
			for _, fp := range primary {
				subSQL, subArgs := fp.nodeIDSubquery(false, narrow.NotePathContains)
				if fp.op == readmodel.FieldOpExists {
					subSQL = "SELECT node_id FROM (" + subSQL + ")"
				}
				terms = append(terms, subSQL)
				fromArgs = append(fromArgs, subArgs...)
			}
			matchedSQL = strings.Join(terms, "\n\t\t\tINTERSECT\n\t\t\t")
		}
		fromSQL = fmt.Sprintf("(%s) matched\n\t\tCROSS JOIN ontology_nodes ON ontology_nodes.node_id = matched.node_id", matchedSQL)
		for _, fp := range trailingExists {
			cond, args := fp.correlatedExists("ontology_nodes")
			whereConds = append(whereConds, cond)
			whereArgs = append(whereArgs, args...)
		}
	}
	if fragCond, fragArgs := fragmentNarrowConditionSQL("ontology_nodes.fragment", narrow.Fragments); fragCond != "" {
		whereConds = append(whereConds, fragCond)
		whereArgs = append(whereArgs, fragArgs...)
	}
	if len(narrow.NotePathContains) > 0 {
		pathConds, pathArgs := notePathContainsConditionSQL("ontology_nodes.note_path", narrow.NotePathContains)
		whereConds = append(whereConds, pathConds...)
		whereArgs = append(whereArgs, pathArgs...)
	}
	return fromSQL, fromArgs, strings.Join(whereConds, " AND "), whereArgs
}

func (p compiledNodePlan) directSQL(narrow readmodel.NodeCandidateNarrowing) (string, []any) {
	fromSQL, fromArgs, whereSQL, whereArgs := p.fromAndWhere(narrow)
	orderParts := make([]string, 0, len(p.sorts)+3)
	var orderArgs []any
	for _, spec := range p.sorts {
		orderParts = append(orderParts, spec.directOrder)
		orderArgs = append(orderArgs, spec.selectArgs...)
	}
	orderParts = append(orderParts, "ontology_nodes.note_path ASC", "ontology_nodes.start_byte ASC", "ontology_nodes.node_id ASC")

	args := make([]any, 0, len(fromArgs)+len(whereArgs)+len(orderArgs)+2)
	args = append(args, fromArgs...)
	args = append(args, whereArgs...)
	args = append(args, orderArgs...)
	args = append(args, p.limit, p.offset)
	query := fmt.Sprintf(`
		SELECT %s
		FROM %s
		WHERE %s
		ORDER BY %s
		LIMIT ? OFFSET ?
	`, ontologyNodeSelectColumns, fromSQL, whereSQL, strings.Join(orderParts, ", "))
	return query, args
}

func deduplicateTypeNames(raw []string) []string {
	typeNames := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, name := range raw {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		typeNames = append(typeNames, name)
	}
	return typeNames
}

// ontologyNodePlanConditions renders a plan's type and predicate conditions
// over ontology_nodes n, with deduplicated type names.
func ontologyNodePlanConditions(plan readmodel.NodeQueryPlan) ([]string, []string, []any, error) {
	typeNames := deduplicateTypeNames(plan.TypeNames)
	if len(typeNames) == 0 {
		return nil, nil, nil, nil
	}
	typeCond, typeArgs := typeNameConditionSQL("n", typeNames)
	conditions := []string{typeCond}
	args := append([]any(nil), typeArgs...)
	for i, predicate := range plan.Predicates {
		existsSQL, existsArgs, err := ontologyNodePredicateSQL(i, typeNames, predicate)
		if err != nil {
			return nil, nil, nil, err
		}
		conditions = append(conditions, existsSQL)
		args = append(args, existsArgs...)
	}
	return typeNames, conditions, args, nil
}
