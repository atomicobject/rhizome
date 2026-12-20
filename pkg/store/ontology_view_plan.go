package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
)

type ontologyViewPlanReader struct {
	tx *sql.Tx
}

// WithOntologyViewRead runs fn against one read-only SQLite snapshot so view
// readiness, aggregates, facets, and page rows observe the same commit.
func (s *Store) WithOntologyViewRead(ctx context.Context, fn func(readmodel.ViewPlanReader) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(&ontologyViewPlanReader{tx: tx}); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *ontologyViewPlanReader) SnapshotMeta(ctx context.Context, schemaHash string, materializationVersion int) (readmodel.ViewSnapshotMeta, error) {
	ready, err := summarySnapshotReadyForSchema(ctx, r.tx, schemaHash, materializationVersion)
	if err != nil {
		return readmodel.ViewSnapshotMeta{}, err
	}
	var writeGen int64
	if err := r.tx.QueryRowContext(ctx, `SELECT value FROM write_generation WHERE id = 1`).Scan(&writeGen); err != nil && err != sql.ErrNoRows {
		return readmodel.ViewSnapshotMeta{}, err
	}
	var notesHash string
	var loadedAt int64
	err = r.tx.QueryRowContext(ctx, `SELECT notes_hash, loaded_at FROM ontology_schema_state ORDER BY loaded_at DESC LIMIT 1`).Scan(&notesHash, &loadedAt)
	if err != nil && err != sql.ErrNoRows {
		return readmodel.ViewSnapshotMeta{}, err
	}
	return readmodel.ViewSnapshotMeta{
		WriteGeneration: writeGen,
		NotesHash:       notesHash,
		OntologyLoaded:  loadedAt,
		SummaryReady:    ready,
	}, nil
}

func (r *ontologyViewPlanReader) MatchedSummary(ctx context.Context, plan readmodel.NodeQueryPlan, capLimit int, noteOnly bool) (readmodel.ViewMatchedSummary, error) {
	counts, err := r.MatchedCounts(ctx, plan, capLimit)
	if err != nil {
		return readmodel.ViewMatchedSummary{}, err
	}
	out := readmodel.ViewMatchedSummary{
		Total:  counts.Total,
		Capped: counts.Capped,
		Kinds:  counts.Kinds,
	}
	if out.Capped || out.Total == 0 {
		return out, nil
	}
	issues, ambig, err := r.MatchedDetails(ctx, plan, noteOnly)
	if err != nil {
		return readmodel.ViewMatchedSummary{}, err
	}
	out.IssueCount = issues
	out.HasAmbiguousEmbedded = ambig
	return out, nil
}

func (r *ontologyViewPlanReader) MatchedCounts(ctx context.Context, plan readmodel.NodeQueryPlan, capLimit int) (readmodel.ViewMatchedCounts, error) {
	typeNames := deduplicateTypeNames(plan.TypeNames)
	out := readmodel.ViewMatchedCounts{Kinds: map[string]int{}}
	if len(typeNames) == 0 {
		return out, nil
	}

	if len(plan.Predicates) == 0 {
		typeCond, typeArgs := typeNameConditionSQL("ontology_nodes", typeNames)
		if len(typeNames) == 1 {
			var count int
			var err error
			if capLimit > 0 {
				err = r.tx.QueryRowContext(
					ctx,
					"SELECT COUNT(*) FROM (SELECT 1 FROM ontology_nodes WHERE "+typeCond+" LIMIT ?)",
					append(append([]any(nil), typeArgs...), capLimit)...,
				).Scan(&count)
			} else {
				err = r.tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM ontology_nodes WHERE "+typeCond, typeArgs...).Scan(&count)
			}
			if err != nil {
				return readmodel.ViewMatchedCounts{}, err
			}
			out.Total = count
			if count > 0 {
				out.Kinds[typeNames[0]] = count
			}
		} else {
			var query string
			var qArgs []any
			if capLimit > 0 {
				query = "SELECT type_name, COUNT(*) FROM (SELECT type_name FROM ontology_nodes WHERE " + typeCond + " LIMIT ?) GROUP BY type_name"
				qArgs = append(append([]any(nil), typeArgs...), capLimit)
			} else {
				query = "SELECT type_name, COUNT(*) FROM ontology_nodes WHERE " + typeCond + " GROUP BY type_name"
				qArgs = typeArgs
			}
			rows, err := r.tx.QueryContext(ctx, query, qArgs...)
			if err != nil {
				return readmodel.ViewMatchedCounts{}, err
			}
			defer rows.Close()
			for rows.Next() {
				var tn string
				var cnt int
				if err := rows.Scan(&tn, &cnt); err != nil {
					return readmodel.ViewMatchedCounts{}, err
				}
				out.Kinds[tn] = cnt
				out.Total += cnt
			}
			if err := rows.Err(); err != nil {
				return readmodel.ViewMatchedCounts{}, err
			}
		}
		if capLimit > 0 && out.Total >= capLimit {
			out.Capped = true
		}
		return out, nil
	}

	// Count up to capLimit via a streaming query (never UNION or INTERSECT
	// candidate materialization) so over-cap exists/multi-filter views halt at
	// capLimit without building full distinct candidate sets.
	countQuery, countArgs, err := compileBoundedFilteredCountsSQL(plan, capLimit)
	if err != nil {
		return readmodel.ViewMatchedCounts{}, err
	}
	rows, err := r.tx.QueryContext(ctx, countQuery, countArgs...)
	if err != nil {
		return readmodel.ViewMatchedCounts{}, err
	}
	for rows.Next() {
		var tn string
		var cnt int
		if err := rows.Scan(&tn, &cnt); err != nil {
			rows.Close()
			return readmodel.ViewMatchedCounts{}, err
		}
		out.Kinds[tn] = cnt
		out.Total += cnt
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return readmodel.ViewMatchedCounts{}, err
	}
	rows.Close()
	if capLimit > 0 && out.Total >= capLimit {
		out.Capped = true
	}
	return out, nil
}

func (r *ontologyViewPlanReader) MatchedDetails(ctx context.Context, plan readmodel.NodeQueryPlan, noteOnly bool) (int, bool, error) {
	typeNames := deduplicateTypeNames(plan.TypeNames)
	if len(typeNames) == 0 {
		return 0, false, nil
	}
	var issueCount int
	if len(plan.Predicates) == 0 {
		if noteOnly {
			nCond, nArgs := typeNameConditionSQL("n", typeNames)
			if err := r.tx.QueryRowContext(ctx,
				"SELECT COUNT(*) FROM ontology_nodes n CROSS JOIN ontology_note_assessments a ON a.note_path = n.note_path WHERE "+nCond+" AND a.has_issues != 0",
				nArgs...,
			).Scan(&issueCount); err != nil {
				return 0, false, err
			}
			return issueCount, false, nil
		}
		nCond, nArgs := typeNameConditionSQL("ontology_nodes", typeNames)
		// Deduplicate host note_paths before probing WITHOUT ROWID assessments.
		if err := r.tx.QueryRowContext(ctx,
			"SELECT COALESCE(SUM(c.cnt), 0) FROM (SELECT note_path, COUNT(*) AS cnt FROM ontology_nodes WHERE "+nCond+" GROUP BY note_path) c CROSS JOIN ontology_note_assessments a ON a.note_path = c.note_path WHERE a.has_issues != 0",
			nArgs...,
		).Scan(&issueCount); err != nil {
			return 0, false, err
		}
		ambig, err := r.unfilteredHasAmbiguousEmbedded(ctx, typeNames)
		if err != nil {
			return 0, false, err
		}
		return issueCount, ambig, nil
	}

	fromSQL, whereSQL, args, err := compileViewPlanFilter(plan, plan.Limit)
	if err != nil {
		return 0, false, err
	}
	issueQuery := fmt.Sprintf(`
		WITH matched_paths AS (
			SELECT ontology_nodes.note_path AS note_path, COUNT(*) AS cnt
			FROM %s
			WHERE %s
			GROUP BY ontology_nodes.note_path
		)
		SELECT COALESCE(SUM(mp.cnt), 0)
		FROM matched_paths mp
		CROSS JOIN ontology_note_assessments a ON a.note_path = mp.note_path
		WHERE a.has_issues != 0
	`, fromSQL, whereSQL)
	if err := r.tx.QueryRowContext(ctx, issueQuery, args...).Scan(&issueCount); err != nil {
		return 0, false, err
	}
	if !noteOnly {
		ambig, err := r.filteredHasAmbiguousEmbedded(ctx, fromSQL, whereSQL, args)
		if err != nil {
			return 0, false, err
		}
		return issueCount, ambig, nil
	}
	return issueCount, false, nil
}

// unfilteredHasAmbiguousEmbedded mirrors noderead's positionalCatalogKey check
// across matched hosts in one grouped pass (avoiding O(K^2) sibling probes on
// large checklists) so off-page duplicate unanchored items trigger fallback.
func (r *ontologyViewPlanReader) unfilteredHasAmbiguousEmbedded(ctx context.Context, typeNames []string) (bool, error) {
	nCond, nArgs := typeNameConditionSQL("n", typeNames)
	var found int
	query := fmt.Sprintf(`
		WITH positional_matched AS (
			SELECT DISTINCT n.note_path, n.node_kind, COALESCE(n.structural_fingerprint, '') AS fp
			FROM ontology_nodes n
			WHERE %s
			  AND COALESCE(n.structural_fingerprint, '') != ''
			  AND (n.fragment LIKE 'item-%%' OR n.fragment LIKE '#item-%%' OR n.node_id LIKE '%%#item-%%')
		),
		host_fps AS (
			SELECT o.note_path, o.node_kind, o.structural_fingerprint AS fp, o.node_id
			FROM (SELECT DISTINCT note_path FROM positional_matched) h
			CROSS JOIN ontology_nodes o ON o.note_path = h.note_path
			WHERE COALESCE(o.structural_fingerprint, '') != ''
			UNION
			SELECT o.note_path, o.node_kind, o.relocation_fingerprint AS fp, o.node_id
			FROM (SELECT DISTINCT note_path FROM positional_matched) h
			CROSS JOIN ontology_nodes o ON o.note_path = h.note_path
			WHERE o.relocation_fingerprint != ''
		),
		ambig_fps AS (
			SELECT note_path, node_kind, fp
			FROM host_fps
			GROUP BY note_path, node_kind, fp
			HAVING COUNT(*) > 1
		)
		SELECT EXISTS (
			SELECT 1
			FROM positional_matched pm
			JOIN ambig_fps a ON a.note_path = pm.note_path AND a.node_kind = pm.node_kind AND a.fp = pm.fp
		)
	`, nCond)
	if err := r.tx.QueryRowContext(ctx, query, nArgs...).Scan(&found); err != nil {
		return false, err
	}
	return found != 0, nil
}

func (r *ontologyViewPlanReader) filteredHasAmbiguousEmbedded(ctx context.Context, fromSQL, whereSQL string, args []any) (bool, error) {
	var found int
	query := fmt.Sprintf(`
		WITH positional_matched AS (
			SELECT DISTINCT ontology_nodes.note_path, ontology_nodes.node_kind,
			       COALESCE(ontology_nodes.structural_fingerprint, '') AS fp
			FROM %s
			WHERE %s
			  AND COALESCE(ontology_nodes.structural_fingerprint, '') != ''
			  AND (ontology_nodes.fragment LIKE 'item-%%' OR ontology_nodes.fragment LIKE '#item-%%' OR ontology_nodes.node_id LIKE '%%#item-%%')
		),
		host_fps AS (
			SELECT o.note_path, o.node_kind, o.structural_fingerprint AS fp, o.node_id
			FROM (SELECT DISTINCT note_path FROM positional_matched) h
			CROSS JOIN ontology_nodes o ON o.note_path = h.note_path
			WHERE COALESCE(o.structural_fingerprint, '') != ''
			UNION
			SELECT o.note_path, o.node_kind, o.relocation_fingerprint AS fp, o.node_id
			FROM (SELECT DISTINCT note_path FROM positional_matched) h
			CROSS JOIN ontology_nodes o ON o.note_path = h.note_path
			WHERE o.relocation_fingerprint != ''
		),
		ambig_fps AS (
			SELECT note_path, node_kind, fp
			FROM host_fps
			GROUP BY note_path, node_kind, fp
			HAVING COUNT(*) > 1
		)
		SELECT EXISTS (
			SELECT 1
			FROM positional_matched pm
			JOIN ambig_fps a ON a.note_path = pm.note_path AND a.node_kind = pm.node_kind AND a.fp = pm.fp
		)
	`, fromSQL, whereSQL)
	if err := r.tx.QueryRowContext(ctx, query, args...).Scan(&found); err != nil {
		return false, err
	}
	return found != 0, nil
}

// OntologyViewEditCandidates returns up to limit note-type link picker
// candidates from indexed metadata without loading assessments or tags.
// Returns usable=false when note metadata is not ready or when a candidate
// carries a malformed list/JSON/float label property that requires full hydration.
func (s *Store) OntologyViewEditCandidates(ctx context.Context, typeName string, labelField string, limit int) ([]readmodel.ViewEditCandidateRow, bool, error) {
	typeName = strings.TrimSpace(typeName)
	labelField = strings.ToLower(strings.TrimSpace(labelField))
	if typeName == "" || limit <= 0 {
		return nil, true, nil
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	state, err := currentNoteMetadataStateTx(ctx, tx)
	if err != nil {
		return nil, false, err
	}
	if !state.Ready || state.LoadedAt == 0 {
		return nil, false, tx.Commit()
	}
	var query string
	var args []any
	if labelField != "" {
		// Bound candidate paths first, then join note_property_values so
		// case-distinct YAML keys (e.g. name + Name) cannot consume limit
		// slots and are caught as duplicate note_path rows below.
		query = `
			SELECT c.note_path,
			       CASE WHEN nm.id IS NULL THEN 0 ELSE 1 END,
			       COALESCE(nm.title, ''),
			       COALESCE(v.value_text, ''),
			       COALESCE(v.is_list, 0),
			       COALESCE(v.value_kind, 0)
			FROM (
				SELECT note_path
				FROM ontology_note_types
				WHERE type_name = ?
				ORDER BY note_path ASC
				LIMIT ?
			) c
			LEFT JOIN notes nm ON nm.path = c.note_path AND nm.indexed_at > 0
			LEFT JOIN property_keys k ON k.property_name = ?
			LEFT JOIN note_property_values v ON v.note_id = nm.id AND v.property_id = k.property_id AND v.source = ?
			ORDER BY c.note_path ASC
		`
		args = []any{typeName, limit, labelField, int(NotePropertySourceFrontmatter)}
	} else {
		query = `
			SELECT ot.note_path,
			       CASE WHEN nm.id IS NULL THEN 0 ELSE 1 END,
			       COALESCE(nm.title, ''), '', 0, 0
			FROM ontology_note_types ot
			LEFT JOIN notes nm ON nm.path = ot.note_path AND nm.indexed_at > 0
			WHERE ot.type_name = ?
			ORDER BY ot.note_path ASC
			LIMIT ?
		`
		args = []any{typeName, limit}
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := make([]readmodel.ViewEditCandidateRow, 0, min(limit, 200))
	prevPath := ""
	for rows.Next() {
		var row readmodel.ViewEditCandidateRow
		var hasMeta, isList, valKind int
		row.TypeName = typeName
		if err := rows.Scan(&row.NotePath, &hasMeta, &row.Title, &row.PropLabel, &isList, &valKind); err != nil {
			return nil, false, err
		}
		if hasMeta == 0 || row.NotePath == prevPath || isList != 0 || valKind == int(NotePropertyValueJSON) || valKind == int(NotePropertyValueFloat) || row.PropLabel == "<nil>" {
			return nil, false, nil
		}
		prevPath = row.NotePath
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	return out, true, tx.Commit()
}

// compileStreamingFilteredNodes compiles a filtered query plan into a streaming
// FROM/WHERE pair (driving from the first non-exists predicate via CROSS JOIN
// or from ontology_nodes, with remaining predicates as correlated EXISTS) so
// bounded LIMIT probes never materialize UNION or INTERSECT candidate sets.
func compileStreamingFilteredNodes(plan readmodel.NodeQueryPlan, limitHint int) (fromSQL, whereSQL string, args []any, driverAlias string, err error) {
	planCopy := plan
	planCopy.Limit = max(limitHint, 1)
	compiled, err := compileNodeQueryPlan(planCopy)
	if err != nil {
		return "", "", nil, "", err
	}
	nodeConds, nodeArgs := compiled.nodeTableConds()
	driveIdx := -1
	if !compiled.hasExactPath {
		for i, fp := range compiled.fieldPredicates {
			if fp.op != readmodel.FieldOpExists {
				driveIdx = i
				break
			}
		}
	}
	var conds []string
	if driveIdx >= 0 {
		driver := compiled.fieldPredicates[driveIdx]
		driverAlias = driver.alias
		fromSQL = fmt.Sprintf(
			"ontology_node_field_values %s CROSS JOIN ontology_nodes ON ontology_nodes.node_id = %s.node_id",
			driver.alias, driver.alias,
		)
		conds = append(conds,
			driver.typeCond,
			driver.alias+".field_name = ?",
			fmt.Sprintf("%s.source_presence != 'null' AND %s.value_kind != 'object' AND %s.value_kind != 'array'", driver.alias, driver.alias, driver.alias),
			driver.valueCond,
		)
		args = append(args, driver.typeArgs...)
		args = append(args, driver.fieldName)
		args = append(args, driver.valueArgs...)
		conds = append(conds, nodeConds...)
		args = append(args, nodeArgs...)
	} else {
		fromSQL = "ontology_nodes"
		conds = append(conds, nodeConds...)
		args = append(args, nodeArgs...)
	}
	for i, fp := range compiled.fieldPredicates {
		if i == driveIdx {
			continue
		}
		exCond, exArgs := fp.correlatedExists("ontology_nodes")
		conds = append(conds, exCond)
		args = append(args, exArgs...)
	}
	return fromSQL, strings.Join(conds, " AND "), args, driverAlias, nil
}

func compileBoundedFilteredCountsSQL(plan readmodel.NodeQueryPlan, capLimit int) (string, []any, error) {
	fromSQL, whereSQL, args, driverAlias, err := compileStreamingFilteredNodes(plan, capLimit)
	if err != nil {
		return "", nil, err
	}
	selectExpr := "ontology_nodes.type_name AS type_name"
	if driverAlias != "" {
		selectExpr = fmt.Sprintf("DISTINCT %s.node_id, ontology_nodes.type_name AS type_name", driverAlias)
	}
	limitClause := ""
	if capLimit > 0 {
		limitClause = "\n\t\t\t\tLIMIT ?"
		args = append(args, capLimit)
	}
	return fmt.Sprintf(`
		SELECT type_name, COUNT(*)
		FROM (
			SELECT %s
			FROM %s
			WHERE %s%s
		)
		GROUP BY type_name
	`, selectExpr, fromSQL, whereSQL, limitClause), args, nil
}

func compileViewPlanFilter(plan readmodel.NodeQueryPlan, limitHint int) (fromSQL, whereSQL string, args []any, err error) {
	planCopy := plan
	planCopy.Limit = max(limitHint, 1)
	compiled, err := compileNodeQueryPlan(planCopy)
	if err != nil {
		return "", "", nil, err
	}
	var fromArgs, whereArgs []any
	fromSQL, fromArgs, whereSQL, whereArgs = compiled.fromAndWhere(readmodel.NodeCandidateNarrowing{})
	args = make([]any, 0, len(fromArgs)+len(whereArgs))
	args = append(args, fromArgs...)
	args = append(args, whereArgs...)
	return fromSQL, whereSQL, args, nil
}
