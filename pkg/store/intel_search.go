package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/sqliteutil"
)

type IntelSearchRow struct {
	// NodeRefJSON and ParentNodeID carry an ontology_record row's catalog identity.
	NodeRefJSON  string
	ParentNodeID string
	SourceNodeID string
	SectionIndex int
	StartByte    int64
	EndByte      int64
	Type         string
	ID           string
	Path         string
	Title        string
	Snippet      string
	TitleHit     bool
	BodyHit      bool
	Score        float64
	Lang         string
	Kind         string
	FQN          string
}

// IntelSearchFilters limits FTS candidates before the ranked query LIMIT is
// applied. NoteTypes are resolved types of the owning note, so they include
// doc sections belonging to that note.
type IntelSearchFilters struct {
	Types        []string
	PathPrefixes []string
	NoteTypes    []string
	ExactSymbols []string
	TestsOnly    bool
	ExcludeTests bool
}

// SearchIntelFTS performs a BM25-ranked text search over intel anchors, doc
// sections, provider-owned root regions, and embedded records.
// Results are deterministic: ordered by score, then path, then title.
func (s *Store) SearchIntelFTS(ctx context.Context, query string, limit int) ([]IntelSearchRow, error) {
	return s.SearchIntelFTSFiltered(ctx, query, limit, IntelSearchFilters{})
}

// SearchIntelFTSFiltered performs the same search as SearchIntelFTS while
// applying path/type eligibility inside the FTS CTE, before candidate limits.
func (s *Store) SearchIntelFTSFiltered(ctx context.Context, query string, limit int, filters IntelSearchFilters) ([]IntelSearchRow, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("query cannot be empty")
	}
	if limit <= 0 {
		limit = 25
	}
	if err := s.ensureAnalyticsTables(ctx); err != nil {
		return nil, err
	}

	statement, args, ok := buildIntelFTSSearchSQL(query, limit, filters)
	if !ok {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []IntelSearchRow
	for rows.Next() {
		var r IntelSearchRow
		if err := rows.Scan(&r.Type, &r.ID, &r.Path, &r.Title, &r.Snippet, &r.TitleHit, &r.BodyHit, &r.Score, &r.Lang, &r.Kind, &r.FQN, &r.SourceNodeID, &r.SectionIndex, &r.StartByte, &r.EndByte, &r.NodeRefJSON, &r.ParentNodeID); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func buildIntelFTSSearchSQL(query string, limit int, filters IntelSearchFilters) (string, []any, bool) {
	baseExpr, digitExpr := sqliteutil.FTS5QueryPartsFromText(query)
	if baseExpr == "" {
		return "", nil, false
	}
	baseQuery := "{path title body} : (" + baseExpr + `) NOT item_type : "` + ontologyNoteIntroFTSType + `"`

	var filterClauses []string
	var filterArgs []any
	if len(filters.PathPrefixes) > 0 {
		var parts []string
		for _, prefix := range filters.PathPrefixes {
			prefix = strings.TrimSpace(prefix)
			if prefix == "" {
				continue
			}
			prefix = strings.TrimSuffix(strings.ReplaceAll(prefix, "\\", "/"), "/")
			if prefix == "" || prefix == "." || prefix == "/" {
				continue
			}
			parts = append(parts, caseSensitivePathPrefixSQL("path"))
			filterArgs = append(filterArgs, prefix, prefix, prefix)
		}
		if len(parts) > 0 {
			filterClauses = append(filterClauses, "("+strings.Join(parts, " OR ")+")")
		}
	}
	if len(filters.Types) > 0 {
		var parts []string
		for _, typ := range filters.Types {
			switch strings.ToLower(strings.TrimSpace(typ)) {
			case "note", "notes", "doc_section":
				parts = append(parts, "?", "?", "?", "?")
				filterArgs = append(filterArgs, "doc_section", noteRegionFTSVisible, noteRegionFTSSupplemental, ontologyRecordFTSType)
			case "code", "anchor":
				parts = append(parts, "?")
				filterArgs = append(filterArgs, "anchor")
			}
		}
		if len(parts) > 0 {
			filterClauses = append(filterClauses, "item_type IN ("+strings.Join(parts, ",")+")")
		}
	}
	if len(filters.NoteTypes) > 0 {
		var parts []string
		for _, typeName := range filters.NoteTypes {
			typeName = strings.TrimSpace(typeName)
			if typeName == "" {
				continue
			}
			parts = append(parts, "?")
			filterArgs = append(filterArgs, typeName)
		}
		if len(parts) > 0 {
			filterClauses = append(filterClauses, "item_type IN ('doc_section', 'note_region_visible', 'note_region_supplemental', 'ontology_record') AND EXISTS (SELECT 1 FROM ontology_note_types nt WHERE nt.note_path = intel_fts.path AND nt.type_name IN ("+strings.Join(parts, ",")+"))")
		}
	}
	if predicate, symbolArgs := exactSymbolFilterSQL(filters.ExactSymbols, "a.symbol", "a.fqn"); predicate != "" {
		filterClauses = append(filterClauses, "item_type = 'anchor' AND EXISTS (SELECT 1 FROM intel_code_anchors a WHERE a.anchor_id = intel_fts.item_id AND "+predicate+")")
		filterArgs = append(filterArgs, symbolArgs...)
	}
	if filters.TestsOnly {
		filterClauses = append(filterClauses, testPathSQL("path"))
	}
	if filters.ExcludeTests {
		filterClauses = append(filterClauses, "NOT "+testPathSQL("path"))
	}

	// The index covers item_type too, so it finds supplemental matches without reading the column.
	supplementalQuery := `item_type : "` + noteRegionFTSSupplemental + `" AND (` + baseQuery + `)`

	filterSuffix := ""
	if len(filterClauses) > 0 {
		filterSuffix = " AND " + strings.Join(filterClauses, " AND ")
	}

	// Broad words match thousands of rows, so rank from the inverted index first.
	// Only rows at or above the limit-th score read their stored columns, and
	// only the final rows build snippets, in a second pass over the base match.
	// When distinguishing single digits are present, digit credit applies only
	// to rows that already match a base term in title or body so path-only code
	// anchors and records never gain bogus body credit or lose pathOnly status.
	var (
		scoredCTE string
		args      []any
	)
	if digitExpr == "" {
		scoredCTE = `
		WITH scored AS MATERIALIZED (
			SELECT
				rowid AS id,
				-- Column weights (item_type, item_id, path, title, body).
				-- We intentionally downweight path hits so searches like "chunker" don't return
				-- every symbol in files named chunker*.go ahead of doc/comment matches.
				bm25(intel_fts, 0.0, 0.0, 0.15, 1.2, 2.5) *
					CASE WHEN rowid IN (SELECT rowid FROM intel_fts WHERE intel_fts MATCH ?) THEN 0.55 ELSE 1 END AS score
			FROM intel_fts
			WHERE intel_fts MATCH ?` + filterSuffix + `
		)`
		args = append(args, supplementalQuery, baseQuery)
		args = append(args, filterArgs...)
	} else {
		digitEligibleQuery := "({title body} : (" + baseExpr + ")) AND ({path title body} : (" + digitExpr + "))"
		baseAndDigitQuery := "{path title body} : ((" + baseExpr + ") AND (" + digitExpr + `)) NOT item_type : "` + ontologyNoteIntroFTSType + `"`
		scoredCTE = `
		WITH digit_eligible AS MATERIALIZED (
			SELECT rowid AS id
			FROM intel_fts
			WHERE intel_fts MATCH ?
		), scored AS MATERIALIZED (
			SELECT
				rowid AS id,
				bm25(intel_fts, 0.0, 0.0, 0.15, 1.2, 2.5) *
					CASE WHEN rowid IN (SELECT rowid FROM intel_fts WHERE intel_fts MATCH ?) THEN 0.55 ELSE 1 END AS score
			FROM intel_fts
			-- Unary plus keeps each branch one FTS scan instead of restarting BM25 per rowid.
			WHERE intel_fts MATCH ? AND +rowid NOT IN (SELECT id FROM digit_eligible)` + filterSuffix + `
			UNION ALL
			SELECT
				rowid AS id,
				bm25(intel_fts, 0.0, 0.0, 0.15, 1.2, 2.5) *
					CASE WHEN rowid IN (SELECT rowid FROM intel_fts WHERE intel_fts MATCH ?) THEN 0.55 ELSE 1 END AS score
			FROM intel_fts
			-- Unary plus prevents SQLite from turning rowid IN (...) into an FTS INDEX 0:= restart.
			WHERE intel_fts MATCH ? AND +rowid IN (SELECT id FROM digit_eligible)` + filterSuffix + `
		)`
		args = append(args, digitEligibleQuery, supplementalQuery, baseQuery)
		args = append(args, filterArgs...)
		args = append(args, supplementalQuery, baseAndDigitQuery)
		args = append(args, filterArgs...)
	}

	statement := scoredCTE + `, top AS MATERIALIZED (
			SELECT f.rowid AS id, s.score, f.item_type, f.item_id, f.path, f.title
			FROM scored s
			CROSS JOIN intel_fts f ON f.rowid = s.id
			WHERE s.score <= COALESCE((SELECT score FROM scored ORDER BY score LIMIT 1 OFFSET ?), s.score)
			ORDER BY s.score, f.path, f.title, f.item_type, f.item_id
			LIMIT ?
		), hits AS (
			SELECT
				t.*,
				snippet(intel_fts, 3, '[', ']', '…', 10) AS title_snippet,
				snippet(intel_fts, 4, '[', ']', '…', 15) AS body_snippet
			FROM intel_fts
			CROSS JOIN top t ON t.id = intel_fts.rowid
			-- Unary plus keeps this one scan instead of restarting the match per row.
			WHERE intel_fts MATCH ? AND +intel_fts.rowid IN (SELECT id FROM top)
		)
		SELECT
			h.item_type,
			h.item_id,
			h.path,
			COALESCE(a.symbol, d.title, h.title) AS title,
			COALESCE(h.body_snippet, '') AS snippet,
			(instr(COALESCE(h.title_snippet, ''), '[') > 0) AS title_hit,
			(instr(COALESCE(h.body_snippet, ''), '[') > 0) AS body_hit,
			h.score,
			COALESCE(a.lang, '') AS lang,
			COALESCE(a.kind, h.item_type) AS kind,
			COALESCE(a.fqn, '') AS fqn,
 COALESCE(d.source_node_id, ''), COALESCE(d.ord, -1),
 COALESCE(d.start_byte, 0), COALESCE(d.end_byte, 0),
			COALESCE(n.node_ref_json, ''), COALESCE(n.parent_node_id, '')
		FROM hits h
		LEFT JOIN intel_code_anchors a ON a.anchor_id = h.item_id
		LEFT JOIN intel_doc_sections d ON d.section_id = h.item_id
		LEFT JOIN ontology_nodes n ON h.item_type = 'ontology_record' AND n.node_id = h.item_id
		ORDER BY h.score, h.path, title, h.title, h.item_type, h.item_id
		LIMIT ?
	`
	args = append(args, limit-1, limit, baseQuery, limit)
	return statement, args, true
}
