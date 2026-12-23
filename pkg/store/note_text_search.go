package store

import (
	"context"
	"strings"

	"github.com/atomicobject/rhizome/pkg/sqliteutil"
)

// NoteTextHit is one note whose indexed text matched every query word.
// Score is BM25 relevance, higher is better, and comparable only within one
// query.
type NoteTextHit struct {
	Path  string
	Score float64
}

// SearchNotePathsByText returns notes of the given resolved types with every
// query word in one introduction, section, provider region, or embedded record.
// Hits are grouped by note path, ranked by their best row, and capped at
// limit before the caller applies any other constraint. Text without words
// returns no hits rather than widening to every note.
func (s *Store) SearchNotePathsByText(ctx context.Context, text string, noteTypes []string, limit int) ([]NoteTextHit, error) {
	match := sqliteutil.FTS5AllTermsQuery(text)
	if match == "" || len(noteTypes) == 0 || limit <= 0 {
		return nil, nil
	}
	if err := s.ensureAnalyticsTables(ctx); err != nil {
		return nil, err
	}
	args := []any{match, "doc_section", noteRegionFTSVisible, noteRegionFTSSupplemental, ontologyRecordFTSType, ontologyNoteIntroFTSType}
	typePlaceholders := strings.TrimRight(strings.Repeat("?,", len(noteTypes)), ",")
	for _, typeName := range noteTypes {
		args = append(args, typeName)
	}
	args = append(args, limit)
	// Column weights and the supplemental-region discount match SearchIntelFTSFiltered.
	// MATERIALIZED keeps bm25 in the FTS scan; SQLite rejects it once the CTE
	// is flattened into the aggregate.
	rows, err := s.db.QueryContext(ctx, `
		WITH hits AS MATERIALIZED (
			SELECT path, item_type, bm25(intel_fts, 0.0, 0.0, 0.15, 1.2, 2.5) AS raw_score
			FROM intel_fts
			WHERE intel_fts MATCH ?
				AND item_type IN (?, ?, ?, ?, ?)
				AND EXISTS (SELECT 1 FROM ontology_note_types nt WHERE nt.note_path = intel_fts.path AND nt.type_name IN (`+typePlaceholders+`))
		)
		SELECT path, MIN(CASE item_type WHEN 'note_region_supplemental' THEN raw_score * 0.55 ELSE raw_score END) AS score
		FROM hits
		GROUP BY path
		ORDER BY score, path
		LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NoteTextHit
	for rows.Next() {
		var hit NoteTextHit
		if err := rows.Scan(&hit.Path, &hit.Score); err != nil {
			return nil, err
		}
		hit.Score = -hit.Score
		out = append(out, hit)
	}
	return out, rows.Err()
}

// RecordTextHit is one embedded record whose indexed text matched every query
// word. Score is BM25 relevance, higher is better, and comparable only within
// one query.
type RecordTextHit struct {
	NodeID   string
	NotePath string
	Score    float64
}

// SearchRecordNodeIDsByText returns embedded records of the given concrete
// ontology types whose indexed record text contains every query word. Hits are
// ranked by BM25 relevance and capped at limit before the caller applies any
// other constraint. Text without words returns no hits rather than widening to
// every record.
func (s *Store) SearchRecordNodeIDsByText(ctx context.Context, text string, typeNames []string, limit int) ([]RecordTextHit, error) {
	match := sqliteutil.FTS5AllTermsQuery(text)
	if match == "" || len(typeNames) == 0 || limit <= 0 {
		return nil, nil
	}
	if err := s.ensureAnalyticsTables(ctx); err != nil {
		return nil, err
	}
	args := []any{match, ontologyRecordFTSType}
	typePlaceholders := strings.TrimRight(strings.Repeat("?,", len(typeNames)), ",")
	for _, typeName := range typeNames {
		args = append(args, typeName)
	}
	args = append(args, limit)
	// Column weights match SearchNotePathsByText and SearchIntelFTSFiltered.
	// MATERIALIZED keeps bm25 in the FTS scan; SQLite rejects it once the CTE
	// is flattened into the aggregate.
	rows, err := s.db.QueryContext(ctx, `
		WITH hits AS MATERIALIZED (
			SELECT item_id, path, bm25(intel_fts, 0.0, 0.0, 0.15, 1.2, 2.5) AS raw_score
			FROM intel_fts
			WHERE intel_fts MATCH ?
				AND item_type = ?
				AND EXISTS (SELECT 1 FROM ontology_nodes n WHERE n.node_id = intel_fts.item_id AND n.type_name IN (`+typePlaceholders+`))
		)
		SELECT item_id, path, MIN(raw_score) AS score
		FROM hits
		GROUP BY item_id, path
		ORDER BY score, path, item_id
		LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RecordTextHit
	for rows.Next() {
		var hit RecordTextHit
		if err := rows.Scan(&hit.NodeID, &hit.NotePath, &hit.Score); err != nil {
			return nil, err
		}
		hit.Score = -hit.Score
		out = append(out, hit)
	}
	return out, rows.Err()
}
