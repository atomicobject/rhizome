package store

import (
	"context"
	"database/sql"
	"sort"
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

// TextSearchPendingNote is one surviving note whose lexical or ontology rows
// are pending publication in the same SQLite snapshot as a text search.
type TextSearchPendingNote struct {
	Path        string
	FormatID    string
	CurrentType string
}

// TextSearchPending reports whether a text search observed an in-flight
// structural publication before note metadata and ontology converged.
// When Unbounded is true, the pending set exceeded the scoped checkpoint or
// no checkpoint was active (bulk transition, full metadata rebuild, or recovery).
type TextSearchPending struct {
	Notes     []TextSearchPendingNote
	Unbounded bool
}

// NoteTextSearchResult pairs lexical note hits with pending publication state
// read from the same SQLite transaction snapshot.
type NoteTextSearchResult struct {
	Hits    []NoteTextHit
	Pending TextSearchPending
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
	return searchNotePathsByTextQuery(ctx, s.db, match, noteTypes, limit)
}

// SearchNotePathsByTextWithPending runs SearchNotePathsByText and inspects
// in-flight note/ontology publication state in one read-only SQLite snapshot.
func (s *Store) SearchNotePathsByTextWithPending(ctx context.Context, text string, noteTypes []string, limit int) (NoteTextSearchResult, error) {
	match := sqliteutil.FTS5AllTermsQuery(text)
	if match == "" || len(noteTypes) == 0 || limit <= 0 {
		return NoteTextSearchResult{}, nil
	}
	if err := s.ensureAnalyticsTables(ctx); err != nil {
		return NoteTextSearchResult{}, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return NoteTextSearchResult{}, err
	}
	defer tx.Rollback()
	hits, err := searchNotePathsByTextQuery(ctx, tx, match, noteTypes, limit)
	if err != nil {
		return NoteTextSearchResult{}, err
	}
	pending, err := textSearchPendingTx(ctx, tx)
	if err != nil {
		return NoteTextSearchResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return NoteTextSearchResult{}, err
	}
	return NoteTextSearchResult{Hits: hits, Pending: pending}, nil
}

func searchNotePathsByTextQuery(ctx context.Context, db noteMetadataQueryer, match string, noteTypes []string, limit int) ([]NoteTextHit, error) {
	args := []any{match, "doc_section", noteRegionFTSVisible, noteRegionFTSSupplemental, ontologyRecordFTSType, ontologyNoteIntroFTSType}
	typePlaceholders := strings.TrimRight(strings.Repeat("?,", len(noteTypes)), ",")
	for _, typeName := range noteTypes {
		args = append(args, typeName)
	}
	args = append(args, limit)
	// Column weights and the supplemental-region discount match SearchIntelFTSFiltered.
	// MATERIALIZED keeps bm25 in the FTS scan; SQLite rejects it once the CTE
	// is flattened into the aggregate.
	rows, err := db.QueryContext(ctx, `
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

// RecordTextSearchResult pairs lexical embedded-record hits with pending
// publication state read from the same SQLite transaction snapshot.
type RecordTextSearchResult struct {
	Hits    []RecordTextHit
	Pending TextSearchPending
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
	return searchRecordNodeIDsByTextQuery(ctx, s.db, match, typeNames, limit)
}

// SearchRecordNodeIDsByTextWithPending runs SearchRecordNodeIDsByText and
// inspects in-flight note/ontology publication state in one read-only SQLite
// snapshot.
func (s *Store) SearchRecordNodeIDsByTextWithPending(ctx context.Context, text string, typeNames []string, limit int) (RecordTextSearchResult, error) {
	match := sqliteutil.FTS5AllTermsQuery(text)
	if match == "" || len(typeNames) == 0 || limit <= 0 {
		return RecordTextSearchResult{}, nil
	}
	if err := s.ensureAnalyticsTables(ctx); err != nil {
		return RecordTextSearchResult{}, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return RecordTextSearchResult{}, err
	}
	defer tx.Rollback()
	hits, err := searchRecordNodeIDsByTextQuery(ctx, tx, match, typeNames, limit)
	if err != nil {
		return RecordTextSearchResult{}, err
	}
	pending, err := textSearchPendingTx(ctx, tx)
	if err != nil {
		return RecordTextSearchResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return RecordTextSearchResult{}, err
	}
	return RecordTextSearchResult{Hits: hits, Pending: pending}, nil
}

func searchRecordNodeIDsByTextQuery(ctx context.Context, db noteMetadataQueryer, match string, typeNames []string, limit int) ([]RecordTextHit, error) {
	args := []any{match, ontologyRecordFTSType}
	typePlaceholders := strings.TrimRight(strings.Repeat("?,", len(typeNames)), ",")
	for _, typeName := range typeNames {
		args = append(args, typeName)
	}
	args = append(args, limit)
	// Column weights match SearchNotePathsByText and SearchIntelFTSFiltered.
	// MATERIALIZED keeps bm25 in the FTS scan; SQLite rejects it once the CTE
	// is flattened into the aggregate.
	rows, err := db.QueryContext(ctx, `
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

func textSearchPendingTx(ctx context.Context, tx *sql.Tx) (TextSearchPending, error) {
	var generationRaw, acknowledgedRaw sql.NullString
	var ontologyReady int
	err := tx.QueryRowContext(ctx, `
		SELECT
			(SELECT value FROM index_metadata WHERE key = ?),
			(SELECT value FROM index_metadata WHERE key = ?),
			EXISTS (
				SELECT 1
				FROM ontology_readiness p
				JOIN ontology_schema_state o
					ON p.schema_hash = o.schema_hash
					AND p.notes_hash = o.notes_hash
					AND p.materialization_version = o.materialization_version
					AND p.ontology_loaded_at = o.loaded_at
					AND p.error_json = COALESCE(o.error_json, '')
				JOIN note_metadata_state m
					ON p.notes_hash = m.notes_hash
					AND p.raw_notes_hash = m.raw_notes_hash
					AND p.metadata_loaded_at = m.loaded_at
				WHERE p.id = 1
					AND o.ready = 1
					AND m.ready = 1
					AND (SELECT count(*) FROM ontology_schema_state) = 1
					AND (SELECT count(*) FROM note_metadata_state) = 1
			)
	`, ownershipReconciliationGenerationMetadataKey, ownershipReconciliationAcknowledgedMetadataKey).Scan(
		&generationRaw, &acknowledgedRaw, &ontologyReady,
	)
	if err != nil {
		return TextSearchPending{}, err
	}
	generation, err := parseOwnershipReconciliationGeneration(generationRaw)
	if err != nil {
		return TextSearchPending{}, err
	}
	acknowledged, err := parseOwnershipReconciliationGeneration(acknowledgedRaw)
	if err != nil {
		return TextSearchPending{}, err
	}
	if generation <= acknowledged || ontologyReady != 0 {
		return TextSearchPending{}, nil
	}
	cp, err := captureActiveCheckpointOnlyTx(ctx, tx, generation)
	if err != nil {
		return TextSearchPending{}, err
	}
	if !cp.Valid {
		return TextSearchPending{Unbounded: true}, nil
	}
	pendingPaths := cp.PendingPaths()
	if len(pendingPaths) == 0 {
		return TextSearchPending{Unbounded: true}, nil
	}
	var notes []TextSearchPendingNote
	if err := queryPathBatches(ctx, tx, pendingPaths, `
		SELECT
			n.path,
			COALESCE(n.format_id, ''),
			COALESCE(p.status, ''),
			COALESCE(t.type_name, ''),
			CASE
				WHEN a.note_path IS NOT NULL AND json_valid(a.assessment_json) THEN COALESCE(json_extract(a.assessment_json, '$.sourceContentHash'), '') != n.content_hash
				ELSE 1
			END
		FROM notes n
		LEFT JOIN note_projection_state p ON p.note_id = n.id
		LEFT JOIN ontology_note_types t ON t.note_path = n.path
		LEFT JOIN ontology_note_assessments a ON a.note_path = n.path
		WHERE n.path IN (%s)
	`, func(rows *sql.Rows) error {
		var path, formatID, status, currentType string
		var assessmentStale bool
		if err := rows.Scan(&path, &formatID, &status, &currentType, &assessmentStale); err != nil {
			return err
		}
		if status == string(NoteProjectionStatusFatal) {
			return nil
		}
		if status != string(NoteProjectionStatusCurrent) || assessmentStale {
			notes = append(notes, TextSearchPendingNote{
				Path:        path,
				FormatID:    formatID,
				CurrentType: currentType,
			})
		}
		return nil
	}); err != nil {
		return TextSearchPending{}, err
	}
	sort.Slice(notes, func(i, j int) bool { return notes[i].Path < notes[j].Path })
	return TextSearchPending{Notes: notes}, nil
}
