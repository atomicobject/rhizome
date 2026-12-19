package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
)

// OntologyNodesByTypePlanCandidates evaluates plan while applying conservative
// SQL narrowing hints inside the bounded candidate window. It runs the
// saturation check and narrowed read in one read-only snapshot transaction so
// callers preserve unknown_candidate_bound and exact top-Limit window semantics
// while avoiding hydration of non-matching candidate rows.
func (s *Store) OntologyNodesByTypePlanCandidates(ctx context.Context, plan readmodel.NodeQueryPlan, narrow readmodel.NodeCandidateNarrowing) (readmodel.NodeCandidateResult, error) {
	narrow = normalizeNodeCandidateNarrowing(narrow)
	if narrow.Empty() {
		rows, err := s.OntologyNodesByTypePlan(ctx, plan)
		if err != nil {
			return readmodel.NodeCandidateResult{}, err
		}
		return readmodel.NodeCandidateResult{Rows: rows, Saturated: len(rows) >= plan.Limit}, nil
	}
	compiled, err := compileNodeQueryPlan(plan)
	if err != nil {
		return readmodel.NodeCandidateResult{}, err
	}
	if len(compiled.typeNames) == 0 {
		return readmodel.NodeCandidateResult{Rows: []readmodel.NodeRow{}}, nil
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return readmodel.NodeCandidateResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	threshold := compiled.offset + compiled.limit
	saturated, err := isBasePlanSaturatedTx(ctx, tx, compiled, threshold)
	if err != nil {
		return readmodel.NodeCandidateResult{}, err
	}
	var query string
	var queryArgs []any
	if !saturated && compiled.offset == 0 {
		query, queryArgs = compiled.directSQL(narrow)
	} else {
		query, queryArgs = compiled.boundedWindowSQL(narrow)
	}
	rows, err := queryOntologyNodes(ctx, tx, query, queryArgs)
	if err != nil {
		return readmodel.NodeCandidateResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return readmodel.NodeCandidateResult{}, err
	}
	return readmodel.NodeCandidateResult{Rows: rows, Saturated: saturated}, nil
}

// boundedWindowSQL preserves the exact top-Limit (with Offset) base window of
// plan before applying narrow, ensuring rows beyond the candidate cap never
// appear and sort keys are evaluated once inside the materialized window.
func (p compiledNodePlan) boundedWindowSQL(narrow readmodel.NodeCandidateNarrowing) (string, []any) {
	fromSQL, fromArgs, whereSQL, whereArgs := p.fromAndWhere(readmodel.NodeCandidateNarrowing{})
	cteSelects := []string{
		"ontology_nodes.id",
		"ontology_nodes.fragment",
		"ontology_nodes.note_path",
		"ontology_nodes.start_byte",
		"ontology_nodes.node_id",
	}
	var cteSelectArgs []any
	cteOrders := make([]string, 0, len(p.sorts)+3)
	outerOrders := make([]string, 0, len(p.sorts)+3)
	for _, spec := range p.sorts {
		if spec.selectExpr != "" {
			cteSelects = append(cteSelects, spec.selectExpr+" AS "+spec.cteAlias)
			cteSelectArgs = append(cteSelectArgs, spec.selectArgs...)
		}
		cteOrders = append(cteOrders, spec.cteInnerOrder)
		outerOrders = append(outerOrders, spec.cteOuterOrder)
	}
	cteOrders = append(cteOrders, "ontology_nodes.note_path ASC", "ontology_nodes.start_byte ASC", "ontology_nodes.node_id ASC")
	outerOrders = append(outerOrders, "bounded.note_path ASC", "bounded.start_byte ASC", "bounded.node_id ASC")

	var outerWhere []string
	var outerArgs []any
	if fragCond, fragArgs := fragmentNarrowConditionSQL("bounded.fragment", narrow.Fragments); fragCond != "" {
		outerWhere = append(outerWhere, fragCond)
		outerArgs = append(outerArgs, fragArgs...)
	}
	if len(narrow.NotePathContains) > 0 {
		pathConds, pathArgs := notePathContainsConditionSQL("bounded.note_path", narrow.NotePathContains)
		outerWhere = append(outerWhere, pathConds...)
		outerArgs = append(outerArgs, pathArgs...)
	}
	args := make([]any, 0, len(cteSelectArgs)+len(fromArgs)+len(whereArgs)+2+len(outerArgs))
	args = append(args, cteSelectArgs...)
	args = append(args, fromArgs...)
	args = append(args, whereArgs...)
	args = append(args, p.limit, p.offset)
	args = append(args, outerArgs...)

	query := fmt.Sprintf(`
		WITH bounded AS MATERIALIZED (
			SELECT %s
			FROM %s
			WHERE %s
			ORDER BY %s
			LIMIT ? OFFSET ?
		)
		SELECT %s
		FROM bounded
		CROSS JOIN ontology_nodes ON ontology_nodes.id = bounded.id
		WHERE %s
		ORDER BY %s
	`, strings.Join(cteSelects, ", "), fromSQL, whereSQL, strings.Join(cteOrders, ", "), ontologyNodeSelectColumns, strings.Join(outerWhere, " AND "), strings.Join(outerOrders, ", "))
	return query, args
}

func isBasePlanSaturatedTx(ctx context.Context, tx *sql.Tx, compiled compiledNodePlan, threshold int) (bool, error) {
	offset := threshold - 1
	if offset < 0 {
		return false, nil
	}
	// Exact covering-index check when no field predicates apply.
	if len(compiled.fieldPredicates) == 0 {
		conds, args := compiled.nodeTableConds()
		args = append(args, offset)
		return queryExistsTx(ctx, tx, fmt.Sprintf("SELECT EXISTS(SELECT 1 FROM ontology_nodes WHERE %s LIMIT 1 OFFSET ?)", strings.Join(conds, " AND ")), args)
	}
	// Upper-bound checks: any single conjunct with fewer than threshold rows
	// proves the full conjunction is unsaturated without touching table heap
	// rows or running sorts.
	if compiled.hasExactPath {
		conds, args := compiled.nodeTableConds()
		args = append(args, offset)
		atCap, err := queryExistsTx(ctx, tx, fmt.Sprintf("SELECT EXISTS(SELECT 1 FROM ontology_nodes WHERE %s LIMIT 1 OFFSET ?)", strings.Join(conds, " AND ")), args)
		if err != nil || !atCap {
			return false, err
		}
	} else {
		var nonExists []compiledFieldPredicate
		var existsPreds []compiledFieldPredicate
		for _, fp := range compiled.fieldPredicates {
			if fp.op == readmodel.FieldOpExists {
				existsPreds = append(existsPreds, fp)
			} else {
				nonExists = append(nonExists, fp)
			}
		}
		checkPreds := nonExists
		if len(checkPreds) == 0 {
			checkPreds = existsPreds
		}
		for _, fp := range checkPreds {
			upperSQL, upperArgs, ok := fp.coveringUpperBoundSQL(offset)
			if !ok {
				continue
			}
			atCap, err := queryExistsTx(ctx, tx, upperSQL, upperArgs)
			if err != nil || !atCap {
				return false, err
			}
		}
		// Total nodes of the selected types is also a covering-index upper bound
		// (handles multi-value fields whose row count exceeds distinct node count).
		typeArgs := append(append([]any(nil), compiled.typeArgs...), offset)
		atCap, err := queryExistsTx(ctx, tx, fmt.Sprintf("SELECT EXISTS(SELECT 1 FROM ontology_nodes WHERE %s LIMIT 1 OFFSET ?)", compiled.typeCond), typeArgs)
		if err != nil || !atCap {
			return false, err
		}
	}
	// Exact distinct-node count check without sorting.
	fromSQL, fromArgs, whereSQL, whereArgs := compiled.fromAndWhere(readmodel.NodeCandidateNarrowing{})
	args := make([]any, 0, len(fromArgs)+len(whereArgs)+1)
	args = append(args, fromArgs...)
	args = append(args, whereArgs...)
	args = append(args, offset)
	return queryExistsTx(ctx, tx, fmt.Sprintf("SELECT EXISTS(SELECT 1 FROM %s WHERE %s LIMIT 1 OFFSET ?)", fromSQL, whereSQL), args)
}

func queryExistsTx(ctx context.Context, tx *sql.Tx, query string, args []any) (bool, error) {
	var exists int
	if err := tx.QueryRowContext(ctx, query, args...).Scan(&exists); err != nil {
		return false, err
	}
	return exists != 0, nil
}

func fragmentNarrowConditionSQL(column string, fragments []string) (string, []any) {
	if len(fragments) == 0 {
		return "", nil
	}
	if len(fragments) == 1 {
		return column + " = ?", []any{fragments[0]}
	}
	return fmt.Sprintf("%s IN (%s)", column, sqlPlaceholderList(len(fragments))), sliceAny(fragments)
}

func normalizeNodeCandidateNarrowing(narrow readmodel.NodeCandidateNarrowing) readmodel.NodeCandidateNarrowing {
	var out readmodel.NodeCandidateNarrowing
	if len(narrow.Fragments) > 0 {
		seen := make(map[string]struct{}, len(narrow.Fragments))
		for _, raw := range narrow.Fragments {
			frag := strings.TrimSpace(raw)
			if frag == "" {
				continue
			}
			if _, ok := seen[frag]; ok {
				continue
			}
			seen[frag] = struct{}{}
			out.Fragments = append(out.Fragments, frag)
		}
	}
	if len(narrow.NotePathContains) > 0 {
		seen := make(map[string]struct{}, len(narrow.NotePathContains))
		for _, raw := range narrow.NotePathContains {
			needle := strings.ToLower(strings.TrimSpace(raw))
			if needle == "" || strings.ContainsRune(needle, 0) {
				continue
			}
			if _, ok := seen[needle]; ok {
				continue
			}
			seen[needle] = struct{}{}
			out.NotePathContains = append(out.NotePathContains, needle)
		}
	}
	return out
}
