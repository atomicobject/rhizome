package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
)

// summaryWhitespace lists, as SQL char(), every rune strings.TrimSpace removes.
var summaryWhitespace = func() string {
	codes := make([]string, 0, 32)
	for r := rune(0); r <= 0x3000; r++ {
		if unicode.IsSpace(r) {
			codes = append(codes, strconv.Itoa(int(r)))
		}
	}
	return "char(" + strings.Join(codes, ",") + ")"
}()

// summaryTrim is strings.TrimSpace in SQL. It skips trim() when both ends are
// code points 33-132, none of which is whitespace, as almost every value is.
func summaryTrim(expr string) string {
	return fmt.Sprintf(`(CASE WHEN unicode(%[1]s) BETWEEN 33 AND 132 AND unicode(substr(%[1]s, -1)) BETWEEN 33 AND 132 THEN %[1]s ELSE trim(%[1]s, %[2]s) END)`, expr, summaryWhitespace)
}

var (
	// summarySortTitle is the list item title type summaries sort by first.
	summarySortTitle = fmt.Sprintf(`CASE WHEN c.node_kind = 'NOTE'
		THEN COALESCE(NULLIF(%s, ''), %s)
		ELSE COALESCE(NULLIF(%s, ''), NULLIF(%s, ''), NULLIF(%s, ''), %s)
	END`, summaryTrim("COALESCE(m.title, '')"), summaryTrim("c.note_path"),
		summaryTrim("c.display_label"), summaryTrim("COALESCE(c.title, '')"), summaryTrim("c.source_locator"), summaryTrim("c.note_path"))
	summaryFragment = summaryTrim("c.fragment")
	// summarySortRef is NodeRef.String() for the list item, the tie-breaker.
	summarySortRef = fmt.Sprintf(`%s || CASE WHEN c.node_kind = 'NOTE' OR %s = '' THEN ''
		ELSE '#' || CASE WHEN substr(%s, 1, 1) = '#' THEN substr(%s, 2) ELSE %s END
	END`, summaryTrim("c.note_path"), summaryFragment, summaryFragment, summaryFragment, summaryFragment)
	// summarySharedKey groups rows that may share a node identity: identity
	// keys compare the trimmed note path and kind, and the trimmed structural
	// selector for embedded nodes, which the catalog writer stores trimmed.
	summarySharedKey = fmt.Sprintf(`%s AS path_key, c.node_kind,
		CASE WHEN c.node_kind = 'NOTE' THEN '' ELSE %s END AS structural_key`,
		summaryTrim("c.note_path"), summaryTrim("COALESCE(c.structural_fingerprint, '')"))
)

var (
	// summaryCountSQL counts rows per type and lists rows in shared groups.
	summaryCountSQL = `
		WITH w AS MATERIALIZED (
			SELECT c.id, c.type_name, ` + summarySharedKey + `
			FROM ontology_nodes c
			WHERE c.type_name IN (SELECT value FROM json_each(?)) AND c.node_kind IN ('NOTE', 'EMBEDDED')
		), groups AS (
			SELECT path_key, node_kind, structural_key FROM w GROUP BY 1, 2, 3 HAVING COUNT(*) > 1
		)
		SELECT 0, type_name, COUNT(*) FROM w GROUP BY type_name
		UNION ALL
		SELECT 1, '', w.id FROM w JOIN groups USING (path_key, node_kind, structural_key)`
	// summaryIssueSQL lists each type's distinct flagged notes. Flagged notes
	// come from a direct scan: has_issues sits after the large assessment
	// JSON, so a lookup per node would read every assessment.
	summaryIssueSQL = `
		WITH flagged AS MATERIALIZED (SELECT note_path FROM ontology_note_assessments WHERE has_issues != 0)
		SELECT DISTINCT c.type_name, c.note_path
		FROM flagged CROSS JOIN ontology_nodes c
		WHERE c.note_path = flagged.note_path AND c.type_name IN (SELECT value FROM json_each(?)) AND c.node_kind IN ('NOTE', 'EMBEDDED')`
	// summaryPreviewSQL orders one or more types' rows by their sort keys.
	summaryPreviewSQL = `
		SELECT c.id, c.type_name, ` + summarySortTitle + ` AS sort_title, ` + summarySortRef + ` AS sort_ref
		FROM ontology_nodes c
		LEFT JOIN notes m ON m.path = c.note_path AND m.indexed_at > 0
		WHERE c.type_name %s AND c.node_kind IN ('NOTE', 'EMBEDDED')
		ORDER BY c.type_name, sort_title, sort_ref`
	summarySmallPreviewSQL = fmt.Sprintf(summaryPreviewSQL, "IN (SELECT value FROM json_each(?))")
	summaryTypePreviewSQL  = fmt.Sprintf(summaryPreviewSQL, "= ?")
	summaryHydrateSQL      = `
		SELECT c.id, ` + summaryRowColumns + `
		FROM ontology_nodes c
		LEFT JOIN notes m ON m.path = c.note_path AND m.indexed_at > 0
		LEFT JOIN ontology_note_assessments a ON a.note_path = c.note_path
		WHERE c.id IN (SELECT value FROM json_each(?))`
)

// summarySmallTypeRows is the largest type previewed in the one statement shared
// by small types. Larger types get their own statement that stops reading at
// the limit, so statements stay at most one per this many rows. Ranking small
// types costs about what streaming them does, so unless larger types hold at
// least half the rows, reads leave ranking to the caller's stream.
const summarySmallTypeRows = 64

func finishSummaryRows(rows *sql.Rows) error {
	err := rows.Err()
	if closeErr := rows.Close(); err == nil {
		err = closeErr
	}
	return err
}

// OntologySummaryRead counts and ranks type summaries in SQL from one read
// snapshot. It returns per-type row counts and distinct issue notes,
// each type's preview candidates, and every row that may share an identity,
// so callers dedupe and order a bounded set instead of the whole catalog.
func (s *Store) OntologySummaryRead(ctx context.Context, types []string, version, limit int) (readmodel.SummaryRead, bool, error) {
	out := readmodel.SummaryRead{TypeRows: map[string]int{}, IssueHosts: map[string][]string{}, Previews: map[string][]readmodel.SummaryCandidate{}}
	all := normalizeNonEmptyStrings(types)
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, false, err
	}
	defer tx.Rollback()
	ready, err := summarySnapshotReady(ctx, tx, version)
	if err != nil || !ready {
		return out, false, err
	}
	typesJSON, err := json.Marshal(all)
	if err != nil {
		return out, false, err
	}

	if limit > 0 {
		// Index-only counts include other node kinds, so they only choose the route.
		var largeRows, allRows int
		err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(CASE WHEN n > ? THEN n END), 0), COALESCE(SUM(n), 0)
			FROM (SELECT COUNT(*) AS n FROM ontology_nodes WHERE type_name IN (SELECT value FROM json_each(?)) GROUP BY type_name)`,
			summarySmallTypeRows, string(typesJSON)).Scan(&largeRows, &allRows)
		if err != nil {
			return out, false, err
		}
		if largeRows*2 < allRows {
			out.Unranked = true
			return out, true, tx.Commit()
		}
	}

	shared := map[int64]bool{}
	rows, err := tx.QueryContext(ctx, summaryCountSQL, string(typesJSON))
	if err != nil {
		return out, false, err
	}
	for rows.Next() {
		var isShared bool
		var typeName string
		var value int64
		if err := rows.Scan(&isShared, &typeName, &value); err != nil {
			rows.Close()
			return out, false, err
		}
		if isShared {
			shared[value] = true
		} else {
			out.TypeRows[typeName] = int(value)
		}
	}
	if err := finishSummaryRows(rows); err != nil {
		return out, false, err
	}
	total := 0
	for _, rows := range out.TypeRows {
		total += rows
	}
	if total == 0 {
		return out, true, tx.Commit()
	}
	// Callers read and dedupe every shared row, so many of them cost what streaming does.
	if len(shared)*4 > total {
		return readmodel.SummaryRead{Unranked: true}, true, tx.Commit()
	}

	rows, err = tx.QueryContext(ctx, summaryIssueSQL, string(typesJSON))
	if err != nil {
		return out, false, err
	}
	for rows.Next() {
		var typeName, notePath string
		if err := rows.Scan(&typeName, &notePath); err != nil {
			rows.Close()
			return out, false, err
		}
		out.IssueHosts[typeName] = append(out.IssueHosts[typeName], notePath)
	}
	if err := finishSummaryRows(rows); err != nil {
		return out, false, err
	}

	type sortKeys struct{ title, ref string }
	keys := map[int64]sortKeys{}
	order := map[string][]int64{}
	ids := make([]int64, 0, len(shared))
	for id := range shared {
		ids = append(ids, id)
	}
	if limit > 0 {
		var small []string
		for _, typeName := range all {
			if rows := out.TypeRows[typeName]; rows > 0 && rows <= summarySmallTypeRows {
				small = append(small, typeName)
			}
		}
		// collect keeps, per type, rows outside shared groups through the
		// limit-th and its ties on both sort keys. Rows arrive grouped by type.
		collect := func(rows *sql.Rows, stopEarly bool) error {
			var typeName string
			var last sortKeys
			kept := 0
			for rows.Next() {
				var id int64
				var rowType string
				var key sortKeys
				if err := rows.Scan(&id, &rowType, &key.title, &key.ref); err != nil {
					rows.Close()
					return err
				}
				if rowType != typeName {
					typeName, kept = rowType, 0
				}
				if shared[id] {
					continue
				}
				if kept >= limit && key != last {
					if stopEarly {
						break
					}
					continue
				}
				kept++
				last = key
				keys[id] = key
				order[typeName] = append(order[typeName], id)
			}
			return finishSummaryRows(rows)
		}
		if len(small) > 0 {
			smallJSON, err := json.Marshal(small)
			if err != nil {
				return out, false, err
			}
			rows, err := tx.QueryContext(ctx, summarySmallPreviewSQL, string(smallJSON))
			if err != nil {
				return out, false, err
			}
			if err := collect(rows, false); err != nil {
				return out, false, err
			}
		}
		stmt, err := tx.PrepareContext(ctx, summaryTypePreviewSQL)
		if err != nil {
			return out, false, err
		}
		defer stmt.Close()
		for _, typeName := range all {
			if out.TypeRows[typeName] <= summarySmallTypeRows {
				continue
			}
			rows, err := stmt.QueryContext(ctx, typeName)
			if err != nil {
				return out, false, err
			}
			if err := collect(rows, true); err != nil {
				return out, false, err
			}
		}
		for _, typeIDs := range order {
			ids = append(ids, typeIDs...)
		}
	}
	if len(ids) == 0 {
		return out, true, tx.Commit()
	}
	idsJSON, err := json.Marshal(ids)
	if err != nil {
		return out, false, err
	}
	rows, err = tx.QueryContext(ctx, summaryHydrateSQL, string(idsJSON))
	if err != nil {
		return out, false, err
	}
	hydrated := make(map[int64]readmodel.SummaryRow, len(ids))
	for rows.Next() {
		var id int64
		row, err := scanSummaryRow(rows, &id)
		if err != nil {
			rows.Close()
			return out, false, err
		}
		hydrated[id] = row
	}
	if err := finishSummaryRows(rows); err != nil {
		return out, false, err
	}
	for id := range shared {
		out.Shared = append(out.Shared, hydrated[id])
	}
	for typeName, typeIDs := range order {
		for _, id := range typeIDs {
			out.Previews[typeName] = append(out.Previews[typeName], readmodel.SummaryCandidate{SummaryRow: hydrated[id], SortTitle: keys[id].title, SortRef: keys[id].ref})
		}
	}
	return out, true, tx.Commit()
}
